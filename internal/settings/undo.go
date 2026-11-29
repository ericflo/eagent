package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/ericflo/eagent/internal/config"
	"github.com/ericflo/eagent/internal/prompts"
	"github.com/ericflo/eagent/internal/protocol/control"
)

// reversal is the undo of a command journaled as the file before it
// (beforeRaw) and the file it wrote (desiredRaw), and the one place that
// decides what an undo restores. It is every key whose value differs
// between the two files, put back to its value before, or unset where
// that file had none; keys the command did not change are never in it.
// The command's own keys come first, in its order. A route the file before
// had as null that the command wrote one into (a fallback turned off, a
// summarizer route of none), or took out with the route it was in, is one
// edit, a set of the route with no value, which writes the null back; the
// fields under it are not listed.
func reversal(order []control.Edit, beforeRaw, desiredRaw string) ([]control.Edit, error) {
	before, err := fileValues(beforeRaw)
	if err != nil {
		return nil, err
	}
	desired, err := fileValues(desiredRaw)
	if err != nil {
		return nil, err
	}
	var keys []string
	nulls := map[string]bool{}
	var walk func(a, b any, hadA, hadB bool, ptr string)
	walk = func(a, b any, hadA, hadB bool, ptr string) {
		am, aObj := a.(map[string]any)
		bm, bObj := b.(map[string]any)
		// A null route the command wrote a route into, or took out with the
		// part of the file it was in (a file written whole spells, inside
		// the main model's fallback, that it has no fallback of its own;
		// the command removed that fallback): the null is put back.
		if hadA && a == nil && isRoute(ptr) && (bObj || !hadB) {
			keys, nulls[ptr] = append(keys, ptr), true
			return
		}
		// And a null route the command itself put there (an undo of such
		// a removal) is no field to unset: the fields beside it are, and
		// a fallback left with only that goes with them.
		if !hadA && hadB && b == nil && isRoute(ptr) {
			return
		}
		if !aObj && !bObj {
			if hadA != hadB || !reflect.DeepEqual(a, b) {
				keys = append(keys, ptr)
			}
			return
		}
		names := []string{}
		for k := range am {
			names = append(names, k)
		}
		for k := range bm {
			if _, ok := am[k]; !ok {
				names = append(names, k)
			}
		}
		slices.Sort(names)
		for _, k := range names {
			av, ha := am[k]
			bv, hb := bm[k]
			walk(av, bv, ha, hb, ptr+"/"+k)
		}
	}
	walk(before, desired, true, true, "")
	rank := func(key string) int {
		if i := slices.IndexFunc(order, func(e control.Edit) bool { return e.Key == key }); i >= 0 {
			return i
		}
		return len(order)
	}
	slices.SortStableFunc(keys, func(a, b string) int { return rank(a) - rank(b) })
	var edits []control.Edit
	for _, key := range keys {
		value, exists := pointerValue(before, key)
		reverse := control.Edit{Key: key, Op: "unset"}
		switch {
		case nulls[key]:
			reverse.Op = "set"
		case exists && value != nil:
			reverse.Op, reverse.Value = "set", value
		// A field the file cleared with null is cleared again with the
		// value the remote editor clears it with, which loads as the null
		// did (a proposal cannot name a null for a field; where the undo
		// puts back a route the file no longer has, prepare writes the
		// null back). A null
		// replay_reasoning has no such value and is unset, and so is a
		// null context window: a window follows the model in use (a 0
		// would pin it where the null let it follow a changed model).
		case exists && strings.HasSuffix(key, "/reasoning_effort"):
			reverse.Op, reverse.Value = "set", ""
		case exists && strings.HasSuffix(key, "/max_tokens"):
			reverse.Op, reverse.Value = "set", float64(0)
		}
		edits = append(edits, reverse)
	}
	return edits, nil
}

// ConfigInverse is the reversal of a command, as the proposal an undo
// reviews. desiredRaw is the file the command wrote (a journal's desired).
func ConfigInverse(original control.Proposal, beforeRaw, desiredRaw string) (control.Proposal, error) {
	inverse := control.Proposal{Operation: "settings.apply"}
	if original.Operation != "settings.apply" || len(original.Edits) == 0 {
		return inverse, fmt.Errorf("this command has no reversible settings edits")
	}
	edits, err := reversal(original.Edits, beforeRaw, desiredRaw)
	if err != nil {
		return inverse, err
	}
	if len(edits) == 0 {
		return inverse, fmt.Errorf("this command changed no settings")
	}
	inverse.Edits = edits
	return inverse, nil
}

// PrepareUndo writes a reversal under the caller's project lock. It is a
// conflict when any key of the reversal now differs from the file the
// command wrote, or when the reversal changes the model or address a route
// resolves to and that route resolves otherwise now than the command left
// it (or would end otherwise than before the command, its protocol and
// key variable included), and nothing else is; the file it writes is
// checked as a
// person's save of it would be, except that a route pairing an address and
// a key variable as a route in force at the command did (inForce, the
// journal's in_force) is checked as one saved here: the command may have
// removed the one place its address was written. beforeRaw and desiredRaw
// are the journal's before_raw and desired.
func (s *Service) PrepareUndo(inverse control.Proposal, beforeRaw, desiredRaw string, grant control.Grant, inForce ...[2]string) (string, string, RemoteView, error) {
	desired, err := fileValues(desiredRaw)
	if err != nil {
		return "", "", RemoteView{}, err
	}
	res := config.Resolve(s.Project, s.Preset, s.Bundle)
	current, err := fileValues(res.File.Raw)
	if err != nil {
		return "", "", RemoteView{}, err
	}
	for _, edit := range inverse.Edits {
		want, wantExists := pointerValue(desired, edit.Key)
		got, gotExists := pointerValue(current, edit.Key)
		if wantExists != gotExists || !reflect.DeepEqual(want, got) {
			return "", "", RemoteView{}, &config.ErrConflict{ETag: res.File.ETag}
		}
	}
	// A route's model goes to its address. Each route is resolved, over
	// today's layers, as the command left the file (wrote), as it is now, as
	// the undo would leave it (undone) and as it was before the command
	// (was). An undo that changes how a route resolves conflicts when the
	// route resolves otherwise now than the command left it, or when the
	// undo would leave it otherwise than it was: at another model or
	// address, or called there in another protocol or with another key
	// variable (set in the file since, and left by the undo).
	load := s.loaded
	before, err := fileValues(beforeRaw)
	if err != nil {
		return "", "", RemoteView{}, err
	}
	undoneValues, err := fileValues(res.File.Raw)
	if err != nil {
		return "", "", RemoteView{}, err
	}
	for _, e := range inverse.Edits {
		setPointer(undoneValues, e.Key, e.Value, e.Op == "unset")
	}
	dropSpentFallback(undoneValues) // as prepare will write it
	resolved := func(cfg config.Config, ptr string) [3]string {
		if r := routeAt(cfg, ptr); r != nil {
			return [3]string{"route", r.Model, strings.TrimRight(r.BaseURL, "/")}
		}
		return [3]string{}
	}
	// A side is a file and what it loads to. Two sides are the same at a
	// route when they resolve alike there as they load. They are the same
	// too where one has an entry that names no model and no address (what
	// is left of an inline summarizer's own, a reply ceiling say), the
	// other has no entry, and they resolve alike with the first loaded
	// without that entry: it names no route of its own, so the entry and
	// its going are no change of route for an undo to conflict over.
	type side struct {
		cfg  config.Config
		file map[string]any
	}
	bare := func(a side, beside map[string]any, ptr string) config.Config {
		entry, _ := pointerValue(a.file, ptr)
		other, _ := pointerValue(beside, ptr)
		if own, is := entry.(map[string]any); is && other == nil {
			model, _ := own["model"].(string)
			address, _ := own["base_url"].(string)
			if model == "" && address == "" {
				var file map[string]any
				b, _ := json.Marshal(a.file)
				_ = json.Unmarshal(b, &file)
				setPointer(file, ptr, nil, true)
				if cfg, err := load(file); err == nil {
					return cfg
				}
			}
		}
		return a.cfg
	}
	same := func(a, b side, ptr string) bool {
		return resolved(a.cfg, ptr) == resolved(b.cfg, ptr) ||
			resolved(bare(a, b.file, ptr), ptr) == resolved(bare(b, a.file, ptr), ptr)
	}
	// spoken is how a route's model is called there: its protocol and key
	// variable.
	spoken := func(cfg config.Config, ptr string) [2]string {
		if r := routeAt(cfg, ptr); r != nil {
			return [2]string{r.Protocol, r.APIKeyEnv}
		}
		return [2]string{}
	}
	// Every side is resolved by the loader, as a session runs it (a bundle
	// in force through EAGENT_CONFIG or default_config included), so they
	// compare alike. A file the undo would write that does not load is
	// refused below.
	running, nowErr := load(current)
	if undone, err := load(undoneValues); err == nil && nowErr == nil {
		now, after := side{running, current}, side{undone, undoneValues}
		var wrote, was *side
		for _, base := range []string{"/model", "/summarizer/model"} {
			for ptr := base; len(ptr) < len(base)+4*len("/fallback"); ptr += "/fallback" {
				if same(now, after, ptr) {
					continue
				}
				if wrote == nil {
					cfg, err := load(desired)
					if err != nil {
						return "", "", RemoteView{}, fmt.Errorf("this undo cannot tell where it would send the model, because the settings the command wrote no longer load here (%v); nothing was changed, so put those settings back by hand instead", err)
					}
					wrote = &side{cfg, desired}
					// The file before the command is compared when it still
					// loads here.
					if cfg, err := load(before); err == nil {
						was = &side{cfg, before}
					}
				}
				if !same(now, *wrote, ptr) || was != nil && (!same(after, *was, ptr) || spoken(undone, ptr) != spoken(was.cfg, ptr)) {
					return "", "", RemoteView{}, &config.ErrConflict{ETag: res.File.ETag}
				}
			}
		}
	}
	raw, etag, view, err := s.prepare(inverse, grant, before, inForce)
	var conflict *config.ErrConflict
	if err != nil && !errors.As(err, &conflict) {
		err = fmt.Errorf("this undo would write settings that cannot be saved from here now (%v); nothing was changed, so put those settings back by hand instead", err)
	}
	return raw, etag, view, err
}

// isRoute says whether a pointer names a route: /model or
// /summarizer/model, or a fallback of one.
func isRoute(ptr string) bool {
	rest, ok := strings.CutPrefix(ptr, "/summarizer/model")
	if !ok {
		rest, ok = strings.CutPrefix(ptr, "/model")
	}
	for ok && rest != "" {
		rest, ok = strings.CutPrefix(rest, "/fallback")
	}
	return ok
}

// routeAt is the route of cfg a pointer names (/model or /summarizer/model,
// and their fallbacks), or nil. A summarizer with no route of its own is
// nil here, though it runs on the main route: that route is compared as
// /model, and reading it under the summarizer too would make a person's
// change of it a conflict for an undo that only gives the summarizer its
// own route back or takes it out.
func routeAt(cfg config.Config, ptr string) *config.ModelRoute {
	r := &cfg.Model
	rest, ok := strings.CutPrefix(ptr, "/summarizer/model")
	if ok {
		r = cfg.Summarizer.Model
	} else if rest, ok = strings.CutPrefix(ptr, "/model"); !ok {
		return nil
	}
	for rest != "" && r != nil {
		if rest, ok = strings.CutPrefix(rest, "/fallback"); !ok {
			return nil
		}
		r = r.Fallback
	}
	return r
}

// RunningPairs are the route pairs of what a session would run now: the
// configuration as the loader lays it (a bundle in force through
// EAGENT_CONFIG or default_config included), or as res shows it when that
// does not load. A command's journal records them as in force.
func (s *Service) RunningPairs(res config.Resolution) [][2]string {
	if cfg, err := config.LoadBundle(s.Project, s.Preset, s.Bundle); err == nil {
		return RoutePairs(cfg)
	}
	return RoutePairs(res.Effective)
}

// RoutePairs are the (address, key variable) pairs of a configuration's
// routes and their fallbacks, in order: what a command's journal records as
// in force when the command is applied.
func RoutePairs(cfg config.Config) [][2]string {
	var out [][2]string
	for _, a := range configRoutes(cfg) {
		for cur := &a; cur != nil; cur = cur.Fallback {
			if pair := [2]string{strings.TrimRight(cur.BaseURL, "/"), cur.APIKeyEnv}; !slices.Contains(out, pair) {
				out = append(out, pair)
			}
		}
	}
	slices.SortFunc(out, func(a, b [2]string) int { return strings.Compare(a[0]+"\x00"+a[1], b[0]+"\x00"+b[1]) })
	return out
}

func (change ResourceChange) Inverse() (control.Proposal, error) {
	p := control.Proposal{Parameters: map[string]any{"name": change.Name}}
	switch change.Kind {
	case "prompt":
		p.Operation = "prompt.reset"
		if change.BeforeExists && slices.Contains(prompts.Retired, change.Name) {
			// Undo would write the override back, and a retired prompt's
			// override can only be deleted.
			return p, fmt.Errorf("a deleted override of a retired prompt cannot be restored")
		}
		if change.BeforeExists {
			p.Operation = "prompt.set"
			p.Parameters["text"] = string(change.Before)
		}
	case "bundle":
		p.Operation = "bundle.delete"
		if change.BeforeExists {
			p.Operation = "bundle.save"
			p.Parameters["config_json"] = string(change.Before)
		}
	default:
		return p, fmt.Errorf("this resource does not support undo")
	}
	return p, nil
}
