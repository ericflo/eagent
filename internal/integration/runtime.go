package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/ericflo/eagent/internal/config"
	"github.com/ericflo/eagent/internal/protocol/artifact"
	"github.com/ericflo/eagent/internal/protocol/control"
	"github.com/ericflo/eagent/internal/runtimecontrol"
	"github.com/ericflo/eagent/internal/settings"
	"github.com/ericflo/eagent/internal/store"
)

// StartConnector runs this project's settings connector. One process per
// project wins the election (every eagent process in the project tries); it
// publishes the project defaults and a live resource for each running
// session, and executes the commands the app queues for either.
func StartConnector(ctx context.Context, project string, logf func(string, ...any)) func() {
	return startConnectorAt(ctx, project, connectorPath(project), filepath.Join(stateDir(project), "connector.lock"), logf)
}

func readConnectorFile(path string, out any) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > 96<<10 {
		return fmt.Errorf("connector state must be a bounded regular file")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("connector state changed while opening")
	}
	raw, err := io.ReadAll(io.LimitReader(f, (96<<10)+1))
	if err != nil {
		return err
	}
	if len(raw) > 96<<10 {
		return fmt.Errorf("connector state exceeds limit")
	}
	return json.Unmarshal(raw, out)
}

func runtimeSnapshot(project, session string, grant control.Grant) (settings.RemoteView, error) {
	status, err := runtimecontrol.ReadStatus(project, session)
	if err != nil {
		return settings.RemoteView{}, err
	}
	view, err := runtimecontrol.View(project, session, status.Generation, status.Values, status.AvailableUntil.After(time.Now()))
	if err != nil {
		return view, err
	}
	if grant.Key != view.Key || grant.Scope != "session" {
		return view, fmt.Errorf("runtime grant identity changed")
	}
	decorateSessionView(project, &view, grant)
	return view, nil
}

// decorateSessionView adds what a reader offers on a session's settings:
// configurations, models and providers to pick from, and the connector's
// own limits on writing them.
func decorateSessionView(project string, view *settings.RemoteView, grant control.Grant) {
	// Each actor's model field offers the known models of the provider
	// picked beside it (picking one picks its provider too); any model id
	// can still be typed in.
	// The configuration field offers each configuration with what it would
	// set the routes to.
	// A session without a summarizer route keeps its summaries inline.
	_, summarizer := view.Snapshot.Saved["/routes/summarizer/model"]
	configs := settings.SessionConfigSuggestions(project, summarizer)
	// A relay's model list (from the view) stays beside them.
	if view.Descriptor.Suggestions == nil {
		view.Descriptor.Suggestions = map[string][]control.Suggestion{}
	}
	for name, list := range map[string][]control.Suggestion{"configs": configs, "models": settings.ModelSuggestions(project), "providers": settings.ProviderSuggestions(project)} {
		view.Descriptor.Suggestions[name] = list
	}
	for i, f := range view.Descriptor.Fields {
		if f.Key == "/config" {
			view.Descriptor.Fields[i].Suggest = &control.Suggest{List: "configs"}
			// A session started before configurations were recorded is
			// named by the one its routes match, if any.
			if view.Snapshot.Effective["/config"] == "" {
				for _, c := range configs {
					if len(c.Implies) > 0 && impliedBy(c.Implies, view.Snapshot.Effective) {
						view.Snapshot.Effective["/config"] = c.Value
						view.Snapshot.Saved["/config"] = c.Value
						break
					}
				}
			}
		}
		if !strings.HasPrefix(f.Key, "/routes/") {
			continue
		}
		if actor, ok := strings.CutSuffix(strings.TrimPrefix(f.Key, "/routes/"), "/model"); ok {
			view.Descriptor.Fields[i].Suggest = &control.Suggest{List: "models", GroupBy: "/routes/" + actor + "/provider"}
		} else if strings.HasSuffix(f.Key, "/provider") {
			view.Descriptor.Fields[i].Suggest = &control.Suggest{List: "providers"}
		}
	}
	// Actions the connector's grant does not allow are not offered (the
	// server would refuse the whole resource).
	actions := []control.Action{}
	for _, a := range view.Descriptor.Actions {
		if slices.Contains(grant.Operations, a.Operation) && slices.Contains(grant.Classes, a.Class) {
			actions = append(actions, a)
		}
	}
	view.Descriptor.Actions = nil
	if len(actions) > 0 {
		view.Descriptor.Actions = actions
	}
	// Each field is writable only under a grant of its own class: a reader
	// refuses the whole resource for a writable field it may not grant.
	canApply := slices.Contains(grant.Operations, "settings.apply")
	for i := range view.Descriptor.Fields {
		f := &view.Descriptor.Fields[i]
		if !canApply || !slices.Contains(grant.Classes, f.Class) {
			f.Writable = false
			f.LockedReason = "This connector has no approval to apply these settings."
		}
	}
}

// impliedBy reports whether values already hold everything implies names.
func impliedBy(implies, values map[string]any) bool {
	for k, v := range implies {
		if values[k] != v {
			return false
		}
	}
	return true
}

// maxSessionResources bounds how many running sessions get a live settings
// resource at once (the server caps a connector's grants at 50). A session
// past it still runs, but the app does not list it as running.
const maxSessionResources = 40

// runningSessions lists sessions in the project whose harness is alive right
// now, proven by a live runtime-status heartbeat, most recently active first.
// Every session in the project is checked (never truncated by creation time),
// so long-running, restored or resumed sessions keep their controls and stop
// action even after hundreds of newer sessions have been created.
func runningSessions(project string) []string {
	infos, err := store.List(store.Root(project))
	if err != nil {
		return nil
	}
	return runningSessionsFrom(project, infos)
}

func runningSessionsFrom(project string, infos []store.Info) []string {
	if len(infos) == 0 {
		return nil
	}
	ordered := sortedSessionsByRecent(infos)
	ids := make([]string, len(ordered))
	for i, info := range ordered {
		ids[i] = info.ID
	}
	return runtimecontrol.Live(project, ids)
}

func sessionActivityTime(info store.Info) time.Time {
	if !info.Modified.IsZero() {
		return info.Modified
	}
	return info.Started
}

func sortedSessionsByRecent(infos []store.Info) []store.Info {
	ordered := append([]store.Info(nil), infos...)
	sort.Slice(ordered, func(i, j int) bool {
		ti, tj := sessionActivityTime(ordered[i]), sessionActivityTime(ordered[j])
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		if !ordered[i].Started.Equal(ordered[j].Started) {
			return ordered[i].Started.After(ordered[j].Started)
		}
		return ordered[i].ID > ordered[j].ID
	})
	return ordered
}

// sessionGrants is the grant set the project connector should hold: its
// project grant, any unrelated grant the server already issued, and one
// session grant per running session (newest first, bounded), which may stop
// it when the server supports that. Session grants of sessions that have
// stopped are dropped, so they never accumulate.
func sessionGrants(project string, held []control.Grant, projectGrant control.Grant, live []string, canStop bool) []control.Grant {
	out := []control.Grant{projectGrant}
	for _, g := range held {
		if g.Key != projectGrant.Key && !strings.HasPrefix(g.Key, projectGrant.Key+"-session-") {
			out = append(out, g)
		}
	}
	for _, sid := range live {
		if len(out) > maxSessionResources {
			break
		}
		if g, err := runtimecontrol.Grant(project, sid); err == nil {
			if !canStop {
				g = runtimecontrol.WithoutStop(g)
			}
			out = append(out, g)
		}
	}
	return out
}

// sameGrantKeys reports whether two grant sets name the same resources with
// the same operations and classes, ignoring order.
func sameGrantKeys(a, b []control.Grant) bool {
	if len(a) != len(b) {
		return false
	}
	index := map[string]string{}
	for _, g := range a {
		raw, _ := json.Marshal(g)
		index[g.Key] = string(raw)
	}
	for _, g := range b {
		raw, _ := json.Marshal(g)
		if index[g.Key] != string(raw) {
			return false
		}
	}
	return true
}

// sessionOfGrant returns the session a session grant of this project names.
func sessionOfGrant(projectKey string, g control.Grant) (string, bool) {
	if g.Scope != "session" {
		return "", false
	}
	sid, ok := strings.CutPrefix(g.Key, projectKey+"-session-")
	return sid, ok && sid != ""
}

// The connector records its intent before handing a command to the owner.
// A reclaimed intent may read an acknowledgement, but cannot enqueue again.
// The project editor lock protects only the shared audit append, never the wait.
func executeRuntimeCommand(ctx context.Context, project, session string, grant control.Grant, q command, reconcile bool) (commandJournal, error) {
	if !artifact.ValidPath(q.ID) || strings.Contains(q.ID, "/") || len(q.ID) > 80 {
		return commandJournal{}, fmt.Errorf("invalid command id")
	}
	path := filepath.Join(stateDir(project), "runtime-commands", q.ID+".json")
	journal := commandJournal{}
	existing := false
	if err := readConnectorFile(path, &journal); err == nil {
		existing = true
		if journal.CommandID != q.ID || journal.Digest != q.Digest || journal.ResourceKey != grant.Key {
			return journal, fmt.Errorf("runtime command identity changed")
		}
	} else if !os.IsNotExist(err) {
		return journal, err
	}
	if !existing {
		journal = commandJournal{CommandID: q.ID, Digest: q.Digest, ResourceKey: grant.Key, Status: "prepared"}
		if err := writeJSONAtomic(path, journal); err != nil {
			return journal, err
		}
	}
	if journal.Status == "prepared" {
		outcome, err := runtimecontrol.Deliver(ctx, project, session, runtimecontrol.Request{ID: q.ID, UserID: q.UserID, Digest: q.Digest, Expires: q.Expires, Grant: grant, Proposal: q.Proposal}, reconcile || existing)
		if err != nil {
			return journal, err
		}
		journal.Status, journal.Result = outcome.Status, outcome.Result
		if err := writeJSONAtomic(path, journal); err != nil {
			return journal, err
		}
	}
	if !journal.AuditRecorded {
		editor, err := config.LockEditor(ctx, project)
		if err != nil {
			return journal, err
		}
		defer editor.Close()
		if err := appendControlAudit(project, q, journal.Status, journal.Result); err != nil {
			return journal, err
		}
		journal.AuditRecorded = true
		if err := writeJSONAtomic(path, journal); err != nil {
			return journal, err
		}
	}
	return journal, nil
}
