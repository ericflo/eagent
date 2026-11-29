package settings

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/ericflo/eagent/internal/config"
	control "github.com/ericflo/eagent/internal/protocol/control"
)

// The twenty-first review: a saved preset beside a pick, and what a pick
// takes the summarizer's route to be.

// r21Route is r20's route for a summarizer or a fallback in the file.
const r21Route = `"protocol":"openai-chat","base_url":"https://api.deepinfra.com/v1/openai","model":"zai-org/GLM-5.2","api_key_env":"DEEPINFRA_API_KEY"`

// r21Four unsets a route's model and how it is reached.
func r21Four(p string) []control.Edit {
	return r20Unset(p+"model", p+"base_url", p+"protocol", p+"api_key_env")
}

// Finding 1. A saved preset is in force and runs the main model at an
// effort of its own. The change removes it and, beside that, picks the
// model: the preset chosen again, or another model set. The model then
// runs at the effort the preset gives, and no effort is written to the
// file: a saved preset the change removes takes its effort with it, as a
// preset the change replaces does. (The pick started from the effort the
// route ran at before, the removed saved preset's, and wrote that into
// the file: the change was reported done with the preset's model at
// "low".)
func TestAPickBesideASavedPresetsRemovalDoesNotKeepItsEffort(t *testing.T) {
	preset := config.Defaults()
	config.Presets["openai-high"](&preset)
	const file = `{"default_config":"mine","preset":"openai-high","model":{"max_tokens":8000}}`
	const saved = `{"model":{` + r21Route + `,"reasoning_effort":"low"}}`
	for _, c := range []struct {
		name, model string
		pick        control.Edit
	}{
		{"the preset chosen again", preset.Model.Model, control.Edit{Op: "set", Key: "/preset", Value: "openai-high"}},
		{"another model set", "gpt-6.1-sol", control.Edit{Op: "set", Key: "/model/model", Value: "gpt-6.1-sol"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			project, err := r17Apply(t, r17Case{file: file, bundle: saved, edits: []control.Edit{c.pick, {Op: "unset", Key: "/default_config"}}})
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := os.ReadFile(config.File(project))
			values, _ := fileValues(string(raw))
			if v, written := pointerValue(values, "/model/reasoning_effort"); written {
				t.Errorf("the file was given an effort of %q for the main model:\n%s", v, raw)
			}
			if cfg, err := config.Load(project, ""); err != nil || cfg.Model.Model != c.model || cfg.Model.ReasoningEffort != preset.Model.ReasoningEffort {
				t.Errorf("the main model runs as %s at effort %q (%v); want %s at the preset's %q", cfg.Model.Model, cfg.Model.ReasoningEffort, err, c.model, preset.Model.ReasoningEffort)
			}
		})
	}
}

// Finding 1, the fallback. The file was written with a fallback of its
// own that names no effort, and a saved preset in force gives that
// fallback one. The change removes the saved preset and the fallback
// (its model and how it is reached; its window is the pick's to take).
// The fallback goes from the file whole, the preset's then runs as the
// preset gives it, and a preset without a fallback can be chosen. (The
// saved preset's effort was written into what was left of the fallback,
// which then stayed: the preset's fallback ran at that effort with no
// reply ceiling, and the choice was refused.)
func TestAFallbackWrittenWholeIsRemovedBesideTheSavedPresetThatGaveItsEffort(t *testing.T) {
	preset := config.Defaults()
	config.Presets["openai-high"](&preset)
	for _, how := range []string{"write", "pin", "save"} {
		t.Run(how, func(t *testing.T) {
			s, project := r20Project(t, how, func(c *config.Config) {
				c.Model.Fallback = &config.ModelRoute{Protocol: "openai-chat", BaseURL: "https://api.deepinfra.com/v1/openai", Model: "zai-org/GLM-5.2", APIKeyEnv: "DEEPINFRA_API_KEY", ContextTokens: 100000}
			})
			raw, _ := os.ReadFile(config.File(project))
			var file map[string]any
			if err := json.Unmarshal(raw, &file); err != nil {
				t.Fatal(err)
			}
			file["default_config"] = "mine"
			raw, _ = json.Marshal(file)
			writeProjectFile(t, project, string(raw))
			r16Bundle(t, project, "mine", `{"model":{"fallback":{"reasoning_effort":"low"}}}`)
			if cfg, err := config.Load(project, ""); err != nil || cfg.Model.Fallback == nil || cfg.Model.Fallback.Model != "zai-org/GLM-5.2" || cfg.Model.Fallback.ReasoningEffort != "low" {
				t.Fatalf("setup: the file loads with %v, fallback %+v", err, cfg.Model.Fallback)
			}
			if err := tryApply(t, s, append(r21Four("/model/fallback/"), control.Edit{Op: "unset", Key: "/default_config"})...); err != nil {
				t.Fatal(err)
			}
			raw, _ = os.ReadFile(config.File(project))
			if cfg, err := config.Load(project, ""); err != nil || !reflect.DeepEqual(cfg.Model.Fallback, preset.Model.Fallback) {
				t.Errorf("the fallback runs as %+v (%v); want the preset's, %+v:\n%s", cfg.Model.Fallback, err, preset.Model.Fallback, raw)
			}
			if err := tryApply(t, s, control.Edit{Op: "set", Key: "/preset", Value: "glm"}); err != nil {
				t.Errorf("a preset without a fallback can no longer be chosen: %v", err)
			}
		})
	}
}

// Finding 2. The summarizer's own model is removed in the app (its model
// and how it is reached, unset) while its entry keeps another field, a
// reply ceiling. The summarizer is then left without a model of its own,
// and its entry is given nothing: only the ceiling stays. That holds
// whatever the main model's route is: one from a preset, one with a
// protocol or a key variable the catalog does not name for it, one at an
// effort its model does not list. (An entry left without a model was
// compared as the main model's route, so the removal was taken for a
// pick of that route, and the entry was given what the catalog says of
// it: an empty effort that later blocked a summarizer of its own, the
// protocol the change had just unset, or a key variable the check then
// refused the whole change for.)
func TestASummarizerLeftWithoutAModelOfItsOwnIsGivenNothing(t *testing.T) {
	const summarizer = `"summarizer":{"mode":"inline","model":{` + r21Route + `,"max_tokens":4000}}`
	for _, c := range []struct {
		name, main string
		env        map[string]string
	}{
		{name: "the main model a preset's"},
		{name: "the main model reached by a protocol of its own", main: `"model":{"protocol":"openai-chat","base_url":"https://openrouter.ai/api/v1","model":"openai/gpt-6-astra","api_key_env":"OPENROUTER_API_KEY"},`, env: map[string]string{"OPENROUTER_API_KEY": "x"}},
		{name: "the main model with a key variable of its own", main: `"model":{"protocol":"openai-responses","base_url":"https://api.openai.com/v1","model":"gpt-6-astra","api_key_env":"MY_OPENAI_KEY"},`, env: map[string]string{"MY_OPENAI_KEY": "x"}},
		{name: "the main model at an effort its model does not list", main: `"model":{"reasoning_effort":"max"},`},
	} {
		t.Run(c.name, func(t *testing.T) {
			project, err := r17Apply(t, r17Case{file: `{` + c.main + summarizer + `}`, env: c.env, edits: r21Four("/summarizer/model/")})
			if err != nil {
				t.Fatalf("removing it is refused: %v", err)
			}
			raw, _ := os.ReadFile(config.File(project))
			values, _ := fileValues(string(raw))
			if got, _ := pointerValue(values, "/summarizer/model"); !reflect.DeepEqual(got, map[string]any{"max_tokens": float64(4000)}) {
				t.Errorf("the file holds %v as the summarizer's model; want its reply ceiling alone:\n%s", got, raw)
			}
			s := &Service{Project: project}
			if err := tryApply(t, s, control.Edit{Op: "unset", Key: "/summarizer/model/max_tokens"}, control.Edit{Op: "set", Key: "/summarizer/mode", Value: "dedicated"}); err != nil {
				t.Errorf("with the ceiling unset too, the summarizer cannot be set to run as a call of its own: %v", err)
			}
		})
	}
}

// Finding 2's twin. The summarizer's own model is the same model, at the
// same address, as the main one, and the file names a context window for
// it. Removing it in the app (its model and how it is reached, unset)
// takes the window with it, as for a summarizer on any other model: the
// route is gone from the file. (Compared as the main model's route, this
// one had not moved and kept its window: a dedicated summarizer's
// removal was refused for that leftover, and an inline one kept it in
// the file.)
func TestASummarizersModelTheSameAsTheMainOneIsRemovedWithItsWindow(t *testing.T) {
	main := config.Defaults().Model
	route, _ := json.Marshal(map[string]any{"protocol": main.Protocol, "base_url": main.BaseURL, "model": main.Model, "api_key_env": main.APIKeyEnv, "context_tokens": 100000})
	for _, mode := range []string{"dedicated", "inline"} {
		t.Run(mode, func(t *testing.T) {
			project, err := r17Apply(t, r17Case{
				file:  `{"summarizer":{"mode":"` + mode + `","model":` + string(route) + `}}`,
				edits: r21Four("/summarizer/model/"),
			})
			if err != nil {
				t.Fatalf("removing it is refused: %v", err)
			}
			raw, _ := os.ReadFile(config.File(project))
			values, _ := fileValues(string(raw))
			if v, written := pointerValue(values, "/summarizer/model"); written {
				t.Errorf("the file still holds %v as the summarizer's model", v)
			}
		})
	}
}

// Found reading this round's fix: the same for the summarizer's
// fallback. The summarizer has a model of its own and a fallback, and
// the file names a context window for each. Both are removed in the app
// in one change (each one's model and how it is reached, unset). The
// windows go with their models and nothing is left of the route. (The
// fallback of a summarizer left without a model was not looked at, so
// its window stayed: a dedicated summarizer's removal was refused for
// that leftover, and an inline one kept it in the file.)
func TestASummarizerRemovedWithItsFallbackLeavesNothing(t *testing.T) {
	const fallback = `"fallback":{"protocol":"openai-chat","base_url":"https://api.together.xyz/v1","model":"zai-org/GLM-5.3","api_key_env":"TOGETHER_API_KEY","context_tokens":200000}`
	for _, mode := range []string{"dedicated", "inline"} {
		t.Run(mode, func(t *testing.T) {
			project, err := r17Apply(t, r17Case{
				file:  `{"summarizer":{"mode":"` + mode + `","model":{` + r21Route + `,"context_tokens":100000,` + fallback + `}}}`,
				edits: append(r21Four("/summarizer/model/"), r21Four("/summarizer/model/fallback/")...),
			})
			if err != nil {
				t.Fatalf("removing them is refused: %v", err)
			}
			raw, _ := os.ReadFile(config.File(project))
			values, _ := fileValues(string(raw))
			if v, written := pointerValue(values, "/summarizer/model"); written {
				t.Errorf("the file still holds %v as the summarizer's model", v)
			}
		})
	}
}

// And the other way. An inline summarizer's entry keeps where it was
// reached and names no model, so it runs on the main model's route. It
// is given a fallback in the app: an address and a model. The fallback
// is written with that provider's protocol and key variable, as a
// fallback given to any other route is; also where it is the same
// fallback the main model has, which is not this entry's. (The fallback
// of a summarizer without a model was compared with the main model's:
// it was written with no protocol and no key variable.) The same holds
// for a summarizer with no entry at all, whose first route is started
// from the main model's without its fallback: that one held at the
// reviewed head and had no test.
func TestAFallbackGivenToASummarizerWithoutAModelIsMatched(t *testing.T) {
	const entry = `,"summarizer":{"mode":"inline","model":{"protocol":"openai-chat","base_url":"https://api.deepinfra.com/v1/openai","api_key_env":"DEEPINFRA_API_KEY"}}`
	for _, c := range []struct{ name, summarizer, model string }{
		{"an entry, another fallback than the main model's", entry, "z-ai/glm-5.3"},
		{"an entry, the main model's fallback", entry, "openai/gpt-6-astra"},
		{"no entry, the main model's fallback", "", "openai/gpt-6-astra"},
	} {
		t.Run(c.name, func(t *testing.T) {
			project, err := r17Apply(t, r17Case{file: `{"preset":"openai-high"` + c.summarizer + `}`, env: map[string]string{"OPENROUTER_API_KEY": "x"}, edits: []control.Edit{
				{Op: "set", Key: "/summarizer/model/fallback/base_url", Value: "https://openrouter.ai/api/v1"},
				{Op: "set", Key: "/summarizer/model/fallback/model", Value: c.model},
			}})
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := os.ReadFile(config.File(project))
			values, _ := fileValues(string(raw))
			got, _ := pointerValue(values, "/summarizer/model/fallback")
			if f, _ := got.(map[string]any); f["api_key_env"] != "OPENROUTER_API_KEY" || f["protocol"] == nil || f["protocol"] == "" {
				t.Errorf("the file holds %v as the summarizer's fallback; want OpenRouter's protocol and key variable with it:\n%s", got, raw)
			}
		})
	}
}

// Found reading this round's fix. An inline summarizer's entry keeps
// where it was reached (an address, a protocol, a key variable) and names
// no model. In the app it is moved to the main model's provider: the
// address set, with the main model's own model or with none. The entry
// gets that provider's key variable, as it does when another model is
// set with the address. (An entry without a model was compared as the
// main model's route, so a move to that very route was no move: the old
// provider's key variable stayed at the new address, and the change was
// refused for the pair; from a server that takes no key it was accepted,
// and the summarizer would have called the provider with no key.)
func TestASummarizerEntryWithoutAModelIsMatchedWhereItIsMoved(t *testing.T) {
	const together = "https://api.together.xyz/v1"
	const deepinfra = `"protocol":"openai-chat","base_url":"https://api.deepinfra.com/v1/openai","api_key_env":"DEEPINFRA_API_KEY"`
	const box = `"protocol":"openai-chat","base_url":"http://127.0.0.1:9","api_key_env":""`
	address := control.Edit{Op: "set", Key: "/summarizer/model/base_url", Value: together}
	model := control.Edit{Op: "set", Key: "/summarizer/model/model", Value: config.Defaults().Model.Model}
	for _, c := range []struct {
		name, entry string
		edits       []control.Edit
	}{
		{"with the main model's own model", deepinfra, []control.Edit{address, model}},
		{"the address alone", deepinfra, []control.Edit{address}},
		{"from a server that takes no key", box, []control.Edit{address, model}},
	} {
		t.Run(c.name, func(t *testing.T) {
			project, err := r17Apply(t, r17Case{file: `{"summarizer":{"mode":"inline","model":{` + c.entry + `}}}`, servers: true, edits: c.edits})
			if err != nil {
				t.Fatalf("the move is refused: %v", err)
			}
			raw, _ := os.ReadFile(config.File(project))
			values, _ := fileValues(string(raw))
			got, _ := pointerValue(values, "/summarizer/model")
			if m, _ := got.(map[string]any); m["base_url"] != together || m["api_key_env"] != "TOGETHER_API_KEY" || m["protocol"] != "openai-chat" {
				t.Errorf("the file holds %v as the summarizer's model; want Together's address, protocol and key variable:\n%s", got, raw)
			}
		})
	}
}

// Found checking that rule. Such an entry has an effort of its own, and
// is given a model in the app. It keeps its effort; one that names none
// is given none. (Compared as the main model's route, the entry was
// given the main model's effort, over its own where it had one.)
func TestASummarizerEntryWithoutAModelKeepsItsEffortWhenGivenOne(t *testing.T) {
	const entry = `"protocol":"openai-chat","base_url":"https://api.deepinfra.com/v1/openai","api_key_env":"DEEPINFRA_API_KEY"`
	for _, c := range []struct {
		name, effort string
		want         any
	}{
		{"an effort of its own", `,"reasoning_effort":"low"`, "low"},
		{"no effort", ``, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			project, err := r17Apply(t, r17Case{
				file:  `{"summarizer":{"mode":"inline","model":{` + entry + c.effort + `}}}`,
				edits: []control.Edit{{Op: "set", Key: "/summarizer/model/model", Value: "zai-org/GLM-5.3-Flash"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := os.ReadFile(config.File(project))
			values, _ := fileValues(string(raw))
			if got, _ := pointerValue(values, "/summarizer/model/reasoning_effort"); got != c.want {
				t.Errorf("the file holds the effort %v for the summarizer; want %v:\n%s", got, c.want, raw)
			}
		})
	}
}

// Found reading this round's fix, beside finding 1's fallback. The file
// was written with a fallback of its own by `eagent config --write` or
// by the editor's save (a pinned save spells it the same). The fallback
// is removed in the app, the removal is undone, and the fallback is
// removed again. It goes from the file whole the second time as it did
// the first, and a preset without a fallback can be chosen. (The undo
// put the fallback back without the file's sign that it was written
// whole, and with "" and 0 where the file had spelled an empty effort
// and reply ceiling as nulls. The second removal left those two behind:
// the preset's fallback ran with them, and the choice was refused. The
// undo now writes the three nulls back.) The undo can itself be undone,
// which leaves the file as the removal did.
func TestAFallbackWrittenWholeIsRemovedAgainAfterItsRemovalIsUndone(t *testing.T) {
	for _, how := range []string{"write", "save"} {
		t.Run(how, func(t *testing.T) {
			s, project := r20Project(t, how, func(c *config.Config) {
				c.Model.Fallback = &config.ModelRoute{Protocol: "openai-chat", BaseURL: "https://api.deepinfra.com/v1/openai", Model: "zai-org/GLM-5.2", APIKeyEnv: "DEEPINFRA_API_KEY", ContextTokens: 100000}
			})
			file := func() string {
				raw, _ := os.ReadFile(config.File(project))
				return string(raw)
			}
			before := file()
			was, _ := config.Load(project, "")
			removal := control.Proposal{Operation: "settings.apply", SchemaVersion: SchemaVersion, Edits: r21Four("/model/fallback/")}
			if err := tryApply(t, s, removal.Edits...); err != nil {
				t.Fatal(err)
			}
			removed := file()
			undo, undone, _, _, err := rv16Undo(t, s, s.Grant(), removal, before, removed, nil)
			if err != nil {
				t.Fatalf("the undo is refused: %v", err)
			}
			writeProjectFile(t, project, undone)
			if cfg, err := config.Load(project, ""); err != nil || !reflect.DeepEqual(cfg.Model.Fallback, was.Model.Fallback) {
				t.Fatalf("undone, the fallback runs as %+v (%v); want it as it was, %+v", cfg.Model.Fallback, err, was.Model.Fallback)
			}
			back, _ := fileValues(undone)
			for _, leaf := range []string{"reasoning_effort", "max_tokens", "fallback"} {
				if v, written := pointerValue(back, "/model/fallback/"+leaf); !written || v != nil {
					t.Errorf("undone, the file holds %v for the fallback's %s; want the null it had", v, leaf)
				}
			}
			_, again, _, _, err := rv16Undo(t, s, s.Grant(), undo, removed, undone, nil)
			got, _ := fileValues(again)
			if want, _ := fileValues(removed); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("the undo of that undo (%v) writes\n%s\nwant the file as the removal left it:\n%s", err, again, removed)
			}
			if err := tryApply(t, s, removal.Edits...); err != nil {
				t.Fatalf("removing it again is refused: %v", err)
			}
			values, _ := fileValues(file())
			if v, written := pointerValue(values, "/model/fallback"); written {
				t.Errorf("removed again, the file still holds %v as the fallback", v)
			}
			if err := tryApply(t, s, control.Edit{Op: "set", Key: "/preset", Value: "glm"}); err != nil {
				t.Errorf("a preset without a fallback can no longer be chosen: %v", err)
			}
		})
	}
}

// Why the undo writes the nulls back, and the rule that removes a
// fallback is left counting only nulls: an effort and a reply ceiling a
// person cleared in the app ("" and 0: send none) are theirs. Such a
// fallback, its model and address then removed, stays in the file with
// those two, the preset's fallback runs with them, and a later change
// to something else leaves them.
func TestAnEffortAndCeilingClearedInTheAppStayWhenTheFallbacksModelIsRemoved(t *testing.T) {
	s, project := r20Project(t, "write", func(c *config.Config) {
		c.Model.Fallback = &config.ModelRoute{Protocol: "openai-chat", BaseURL: "https://api.deepinfra.com/v1/openai", Model: "zai-org/GLM-5.2", APIKeyEnv: "DEEPINFRA_API_KEY", ReasoningEffort: "low", MaxTokens: 5000}
	})
	for _, edits := range [][]control.Edit{
		{{Op: "set", Key: "/model/fallback/reasoning_effort", Value: ""}, {Op: "set", Key: "/model/fallback/max_tokens", Value: float64(0)}},
		r21Four("/model/fallback/"),
		{{Op: "set", Key: "/tick_seconds", Value: float64(45)}},
	} {
		if err := tryApply(t, s, edits...); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := config.Load(project, "")
	if f := cfg.Model.Fallback; err != nil || f == nil || f.Model != "openai/gpt-6-astra" || f.ReasoningEffort != "" || f.MaxTokens != 0 {
		raw, _ := os.ReadFile(config.File(project))
		t.Errorf("the fallback runs as %+v (%v); want the preset's with no effort and no reply ceiling, as set in the app:\n%s", f, err, raw)
	}
}

// Found reading this round's fix: what the undo of a fallback's removal
// must not change. A fallback written whole is given an effort and a
// reply ceiling in the app, then its model and address are removed: it
// stays, holding the two. The first change is undone, and then the
// second. The fallback runs as it did before either, and a change to
// something else between the two undos moves nothing. (With a null
// written back wherever the file had held one, the first undo left the
// fallback only its nulls and it went from the file; the second put the
// model back without them, and it ran at the preset's effort and reply
// ceiling.)
func TestAFallbacksModelIsPutBackAfterWhatWasGivenToItIsUndone(t *testing.T) {
	for _, how := range []string{"write", "save"} {
		t.Run(how, func(t *testing.T) {
			s, project := r20Project(t, how, func(c *config.Config) {
				c.Model.Fallback = &config.ModelRoute{Protocol: "openai-chat", BaseURL: "https://api.deepinfra.com/v1/openai", Model: "zai-org/GLM-5.2", APIKeyEnv: "DEEPINFRA_API_KEY", ContextTokens: 100000}
			})
			file := func() string {
				raw, _ := os.ReadFile(config.File(project))
				return string(raw)
			}
			fallback := func() *config.ModelRoute {
				cfg, err := config.Load(project, "")
				if err != nil {
					t.Fatalf("%v\n%s", err, file())
				}
				return cfg.Model.Fallback
			}
			was, before := fallback(), file()
			given := control.Proposal{Operation: "settings.apply", SchemaVersion: SchemaVersion, Edits: []control.Edit{
				{Op: "set", Key: "/model/fallback/reasoning_effort", Value: "low"},
				{Op: "set", Key: "/model/fallback/max_tokens", Value: float64(5000)},
			}}
			if err := tryApply(t, s, given.Edits...); err != nil {
				t.Fatal(err)
			}
			desired := file()
			removal := control.Proposal{Operation: "settings.apply", SchemaVersion: SchemaVersion, Edits: r21Four("/model/fallback/")}
			if err := tryApply(t, s, removal.Edits...); err != nil {
				t.Fatal(err)
			}
			removed := file()
			_, undone, _, _, err := rv16Undo(t, s, s.Grant(), given, before, desired, nil)
			if err != nil {
				t.Fatalf("the first undo is refused: %v", err)
			}
			writeProjectFile(t, project, undone)
			left := fallback()
			if err := tryApply(t, s, control.Edit{Op: "set", Key: "/tick_seconds", Value: float64(45)}); err != nil {
				t.Fatal(err)
			}
			if got := fallback(); !reflect.DeepEqual(got, left) {
				t.Errorf("a change to something else moved the fallback from %+v to %+v", left, got)
			}
			if _, undone, _, _, err = rv16Undo(t, s, s.Grant(), removal, desired, removed, nil); err != nil {
				t.Fatalf("the second undo is refused: %v\n%s", err, file())
			}
			writeProjectFile(t, project, undone)
			if got := fallback(); !reflect.DeepEqual(got, was) {
				t.Errorf("after both undos the fallback runs as %+v; want it as it was, %+v\n%s", got, was, undone)
			}
		})
	}
}

// Found reading this round's fix. A summarizer with a model of its own
// is given a reply ceiling in the app. It is then set to run inline and
// its model is removed, which leaves the ceiling (finding 2). The first
// change can still be undone: the ceiling goes, and with it the entry.
// (The undo's check of where each model would go read an entry that
// names no model as a route, and its going as that route changed after
// the command: the undo was refused as a conflict. At the reviewed head
// the removal left an empty effort in the entry, which kept it.) It is
// so with a summarizer variable set in eagent's shell too, where the
// loader makes a copy of the main model's route of no entry.
func TestASummarizersCeilingIsUndoneAfterItsModelWasRemoved(t *testing.T) {
	for _, variable := range []string{"", "EAGENT_SUMMARIZER_REASONING_EFFORT"} {
		t.Run(variable, func(t *testing.T) {
			s, project := r20Project(t, "write", func(c *config.Config) {
				c.Summarizer.Mode = config.SummarizerDedicated
				c.Summarizer.Model = &config.ModelRoute{Protocol: "openai-chat", BaseURL: "https://api.deepinfra.com/v1/openai", Model: "zai-org/GLM-5.2", APIKeyEnv: "DEEPINFRA_API_KEY"}
			})
			file := func() string {
				raw, _ := os.ReadFile(config.File(project))
				return string(raw)
			}
			before := file()
			ceiling := control.Proposal{Operation: "settings.apply", SchemaVersion: SchemaVersion, Edits: []control.Edit{{Op: "set", Key: "/summarizer/model/max_tokens", Value: float64(4000)}}}
			if err := tryApply(t, s, ceiling.Edits...); err != nil {
				t.Fatal(err)
			}
			desired := file()
			for _, edits := range [][]control.Edit{{{Op: "set", Key: "/summarizer/mode", Value: "inline"}}, r21Four("/summarizer/model/")} {
				if err := tryApply(t, s, edits...); err != nil {
					t.Fatal(err)
				}
			}
			if variable != "" {
				t.Setenv(variable, "low")
			}
			_, undone, _, _, err := rv16Undo(t, s, s.Grant(), ceiling, before, desired, nil)
			if err != nil {
				t.Fatalf("the undo is refused: %v\n%s", err, file())
			}
			values, _ := fileValues(undone)
			if v, written := pointerValue(values, "/summarizer/model"); written {
				t.Errorf("undone, the file holds %v as the summarizer's model; want none", v)
			}
		})
	}
}

// And on the other sides of that check: an entry without a model is
// none as the command left the file, and as the file was before it. An
// inline summarizer is given an effort, its model is removed, the effort
// is undone (the entry goes), and the removal can then be undone too.
// A removal that left a reply ceiling in the entry can be undone as
// well. And an entry that held only a reply ceiling is given a model and
// an address, which can be undone. So can a model and an address given
// to a summarizer with no entry, after a context window was set beside
// them (the window stays).
func TestUndosAroundASummarizerEntryWithoutAModelAreNoConflicts(t *testing.T) {
	apply := func(t *testing.T, s *Service, project string, edits ...control.Edit) (control.Proposal, string, string) {
		t.Helper()
		before, _ := os.ReadFile(config.File(project))
		if err := tryApply(t, s, edits...); err != nil {
			t.Fatal(err)
		}
		desired, _ := os.ReadFile(config.File(project))
		return control.Proposal{Operation: "settings.apply", SchemaVersion: SchemaVersion, Edits: edits}, string(before), string(desired)
	}
	undo := func(t *testing.T, s *Service, project string, p control.Proposal, before, desired string) any {
		t.Helper()
		_, undone, _, _, err := rv16Undo(t, s, s.Grant(), p, before, desired, nil)
		if err != nil {
			t.Fatalf("the undo of %+v is refused: %v", p.Edits, err)
		}
		writeProjectFile(t, project, undone)
		values, _ := fileValues(undone)
		entry, _ := pointerValue(values, "/summarizer/model")
		return entry
	}
	t.Run("its model's removal, after what that left was undone", func(t *testing.T) {
		clearRouteEnv(t)
		project := t.TempDir()
		writeProjectFile(t, project, `{"preset":"openai-high","summarizer":{"mode":"inline","model":{`+r21Route+`}}}`)
		s := &Service{Project: project}
		effort, b1, d1 := apply(t, s, project, control.Edit{Op: "set", Key: "/summarizer/model/reasoning_effort", Value: "low"})
		removal, b2, d2 := apply(t, s, project, r21Four("/summarizer/model/")...)
		undo(t, s, project, effort, b1, d1)
		var want any
		_ = json.Unmarshal([]byte(`{`+r21Route+`}`), &want)
		if got := undo(t, s, project, removal, b2, d2); !reflect.DeepEqual(got, want) {
			t.Errorf("the removal undone, the summarizer's entry is %v; want %v", got, want)
		}
	})
	t.Run("its model's removal, where a reply ceiling stayed", func(t *testing.T) {
		clearRouteEnv(t)
		project := t.TempDir()
		writeProjectFile(t, project, `{"preset":"openai-high","summarizer":{"mode":"inline","model":{`+r21Route+`,"max_tokens":4000}}}`)
		s := &Service{Project: project}
		removal, b, d := apply(t, s, project, r21Four("/summarizer/model/")...)
		var want any
		_ = json.Unmarshal([]byte(`{`+r21Route+`,"max_tokens":4000}`), &want)
		if got := undo(t, s, project, removal, b, d); !reflect.DeepEqual(got, want) {
			t.Errorf("the removal undone, the summarizer's entry is %v; want %v", got, want)
		}
	})
	t.Run("a model given to one that held a reply ceiling", func(t *testing.T) {
		clearRouteEnv(t)
		project := t.TempDir()
		writeProjectFile(t, project, `{"preset":"openai-high","summarizer":{"mode":"inline","model":{"max_tokens":4000}}}`)
		s := &Service{Project: project}
		given, b, d := apply(t, s, project, control.Edit{Op: "set", Key: "/summarizer/model/base_url", Value: "https://api.deepinfra.com/v1/openai"}, control.Edit{Op: "set", Key: "/summarizer/model/model", Value: "zai-org/GLM-5.3-Flash"})
		if got := undo(t, s, project, given, b, d); !reflect.DeepEqual(got, map[string]any{"max_tokens": float64(4000)}) {
			t.Errorf("undone, the summarizer's entry is %v; want the reply ceiling alone", got)
		}
	})
	t.Run("a model given to one with no entry, after a context window was set", func(t *testing.T) {
		clearRouteEnv(t)
		project := t.TempDir()
		writeProjectFile(t, project, `{"preset":"openai-high","summarizer":{"mode":"inline"}}`)
		s := &Service{Project: project}
		given, b, d := apply(t, s, project, control.Edit{Op: "set", Key: "/summarizer/model/base_url", Value: "https://api.deepinfra.com/v1/openai"}, control.Edit{Op: "set", Key: "/summarizer/model/model", Value: "zai-org/GLM-5.3-Flash"})
		apply(t, s, project, control.Edit{Op: "set", Key: "/summarizer/model/context_tokens", Value: float64(100000)})
		if got := undo(t, s, project, given, b, d); !reflect.DeepEqual(got, map[string]any{"context_tokens": float64(100000)}) {
			t.Errorf("undone, the summarizer's entry is %v; want the context window alone", got)
		}
	})
}

// What that leaves as it was: an entry the undo would give an address or
// a model is still compared. An inline summarizer's entry holds no model
// (or no address). What it does hold of the two is unset in the app, and
// the entry's protocol is then changed in the file by hand. The undo
// would put the address (or the model) back under a protocol it did not
// have, and is refused as a conflict.
func TestAnUndoStillComparesASummarizerEntryItGivesAnAddressOrAModel(t *testing.T) {
	for name, c := range map[string]struct {
		entry string
		unset []string
	}{
		"an address": {`"protocol":"openai-chat","base_url":"https://api.deepinfra.com/v1/openai","api_key_env":"DEEPINFRA_API_KEY"`, []string{"/summarizer/model/base_url", "/summarizer/model/api_key_env"}},
		"a model":    {`"protocol":"openai-chat","model":"zai-org/GLM-5.2","max_tokens":4000`, []string{"/summarizer/model/model"}},
	} {
		t.Run(name, func(t *testing.T) {
			clearRouteEnv(t)
			project := t.TempDir()
			before := `{"preset":"openai-high","summarizer":{"mode":"inline","model":{` + c.entry + `}}}` + "\n"
			writeProjectFile(t, project, before)
			s := &Service{Project: project}
			unset := control.Proposal{Operation: "settings.apply", SchemaVersion: SchemaVersion, Edits: r20Unset(c.unset...)}
			if err := tryApply(t, s, unset.Edits...); err != nil {
				t.Fatal(err)
			}
			desired, _ := os.ReadFile(config.File(project))
			values, _ := fileValues(string(desired))
			setPointer(values, "/summarizer/model/protocol", "openai-responses", false)
			b, _ := json.Marshal(values)
			writeProjectFile(t, project, string(b))
			var conflict *config.ErrConflict
			if _, undone, _, _, err := rv16Undo(t, s, s.Grant(), unset, before, string(desired), nil); !errors.As(err, &conflict) {
				t.Errorf("the undo (%v) is not refused as a conflict; it writes\n%s", err, undone)
			}
		})
	}
}

// And so is the summarizer's route where the saved preset in force gives
// it and the file names no model and no address of its own. The file's
// default_config is moved from one saved preset to another, which gives
// the summarizer another model (or another address, or nothing). The
// protocol in the file's own entry is then changed by hand. The undo
// would put the first saved preset back, and the summarizer's calls
// would go to that one's model in a protocol set while the other was in
// force: it is refused as a conflict, as at the reviewed head. It is so
// too where the saved presets name a preset of their own that loading
// does not lay (EAGENT_PRESET names one), and so do not load alone.
func TestAnUndoStillComparesASummarizersRouteThatASavedPresetGives(t *testing.T) {
	const deepinfra, together = `"base_url":"https://api.deepinfra.com/v1/openai"`, `"base_url":"https://api.together.xyz/v1"`
	const kimi, glm = deepinfra + `,"model":"moonshotai/Kimi-K3"`, deepinfra + `,"model":"zai-org/GLM-5.2"`
	gives := func(route string) string { return `"summarizer":{"model":{` + route + `}}}` }
	for name, c := range map[string]struct{ first, second, preset string }{
		"a model and an address":  {`{` + gives(kimi), `{` + gives(glm), ""},
		"a model":                 {`{` + gives(`"model":"moonshotai/Kimi-K3"`), `{` + gives(`"model":"zai-org/GLM-5.2"`), ""},
		"an address":              {`{` + gives(together), `{` + gives(deepinfra), ""},
		"only the first gives it": {`{` + gives(kimi), `{"description":"nothing for the summarizer"}`, ""},
		"they do not load alone":  {`{"preset":"no-such-preset",` + gives(kimi), `{"preset":"no-such-preset",` + gives(glm), "openai-high"},
	} {
		t.Run(name, func(t *testing.T) {
			clearRouteEnv(t)
			if c.preset != "" {
				t.Setenv("EAGENT_PRESET", c.preset)
			}
			project := t.TempDir()
			r16Bundle(t, project, "first", c.first)
			r16Bundle(t, project, "second", c.second)
			before := `{"preset":"openai-high","default_config":"first","summarizer":{"mode":"inline","model":{"protocol":"openai-chat"}}}` + "\n"
			writeProjectFile(t, project, before)
			s := &Service{Project: project}
			moved := control.Proposal{Operation: "settings.apply", SchemaVersion: SchemaVersion, Edits: []control.Edit{{Op: "set", Key: "/default_config", Value: "second"}}}
			if err := tryApply(t, s, moved.Edits...); err != nil {
				t.Fatal(err)
			}
			desired, _ := os.ReadFile(config.File(project))
			values, _ := fileValues(string(desired))
			setPointer(values, "/summarizer/model/protocol", "openai-responses", false)
			b, _ := json.Marshal(values)
			writeProjectFile(t, project, string(b))
			var conflict *config.ErrConflict
			if _, undone, _, _, err := rv16Undo(t, s, s.Grant(), moved, before, string(desired), nil); !errors.As(err, &conflict) {
				t.Errorf("the undo (%v) is not refused as a conflict; it writes\n%s", err, undone)
			}
		})
	}
}

// And an undo that moves nothing there is none. The saved preset in
// force gives the summarizer its model and address, and the file's own
// entry names the same two. They are unset in the app (the saved
// preset's still run), the entry's protocol is changed, and the first
// change is undone: the file names the two again, and the summarizer is
// called where it was before the undo, in the protocol set since.
func TestAnUndoUnderASavedPresetThatGivesTheSummarizersRouteMovesNothing(t *testing.T) {
	clearRouteEnv(t)
	t.Setenv("DEEPINFRA_API_KEY", "x")
	project := t.TempDir()
	r16Bundle(t, project, "mine", `{"summarizer":{"mode":"dedicated","model":{"base_url":"https://api.deepinfra.com/v1/openai","model":"zai-org/GLM-5.2"}}}`)
	before := `{"preset":"openai-high","default_config":"mine","summarizer":{"mode":"inline","model":{` + r21Route + `}}}` + "\n"
	writeProjectFile(t, project, before)
	s := &Service{Project: project}
	unset := control.Proposal{Operation: "settings.apply", SchemaVersion: SchemaVersion, Edits: r20Unset("/summarizer/model/model", "/summarizer/model/base_url")}
	if err := tryApply(t, s, unset.Edits...); err != nil {
		t.Fatal(err)
	}
	desired, _ := os.ReadFile(config.File(project))
	if err := tryApply(t, s, control.Edit{Op: "set", Key: "/summarizer/model/protocol", Value: "openai-responses"}); err != nil {
		t.Fatal(err)
	}
	_, undone, _, _, err := rv16Undo(t, s, s.Grant(), unset, before, string(desired), nil)
	if err != nil {
		t.Fatalf("the undo is refused: %v", err)
	}
	values, _ := fileValues(undone)
	if model, _ := pointerValue(values, "/summarizer/model/model"); model != "zai-org/GLM-5.2" {
		t.Errorf("undone, the file names %v as the summarizer's model:\n%s", model, undone)
	}
}

// Nor is an entry whose model is the empty string a route there. A
// saved preset in force gives the summarizer its model, and the file's
// default_config is moved to one that gives it nothing. The file's
// summarizer entry is then given an empty model, which sends nothing
// anywhere. The first change can be undone: the summarizer goes back to
// the route it had. (The reviewed head refused this as a conflict.)
func TestAnEmptyModelInTheSummarizersEntryIsNoRouteToAnUndo(t *testing.T) {
	clearRouteEnv(t)
	project := t.TempDir()
	r16Bundle(t, project, "first", `{"summarizer":{"model":{"base_url":"https://api.deepinfra.com/v1/openai","model":"moonshotai/Kimi-K3"}}}`)
	r16Bundle(t, project, "second", `{"description":"nothing for the summarizer"}`)
	before := `{"preset":"openai-high","default_config":"first"}` + "\n"
	writeProjectFile(t, project, before)
	s := &Service{Project: project}
	moved := control.Proposal{Operation: "settings.apply", SchemaVersion: SchemaVersion, Edits: []control.Edit{{Op: "set", Key: "/default_config", Value: "second"}}}
	if err := tryApply(t, s, moved.Edits...); err != nil {
		t.Fatal(err)
	}
	desired, _ := os.ReadFile(config.File(project))
	values, _ := fileValues(string(desired))
	setPointer(values, "/summarizer", map[string]any{"mode": "inline", "model": map[string]any{"model": ""}}, false)
	b, _ := json.Marshal(values)
	writeProjectFile(t, project, string(b))
	if _, _, _, _, err := rv16Undo(t, s, s.Grant(), moved, before, string(desired), nil); err != nil {
		t.Errorf("the undo is refused: %v", err)
	}
}

// An undo still compares the route the loader makes for a summarizer
// from the main model's. A dedicated summarizer has no entry in the
// file, and a summarizer variable in eagent's shell names its model (or
// its address): it runs at the main model's address (or runs the main
// model's model). default_config is moved to a saved preset that gives
// the summarizer a route, the main model is then changed by hand, and
// the move is undone. The summarizer would call the variable's model at
// the main model's new address (or the main model's new model at the
// variable's address): refused as a conflict, as at the reviewed head.
// An entry that names an address and no model is a route too, the
// variable's model at its address. It is removed in the app, the main
// model's address is changed, and the removal is undone: the summarizer
// does not run now where the removal left it, a conflict as well.
func TestAnUndoStillComparesASummarizersRouteCopiedFromTheMainModels(t *testing.T) {
	const plain = `{"preset":"openai-high","default_config":"plain","summarizer":{"mode":"dedicated"}}`
	const address = `{"preset":"openai-high","summarizer":{"mode":"inline","model":{"protocol":"openai-chat","base_url":"https://api.deepinfra.com/v1/openai","api_key_env":"DEEPINFRA_API_KEY"}}}`
	saved := []control.Edit{{Op: "set", Key: "/default_config", Value: "own"}}
	for name, c := range map[string]struct {
		before                       string
		edits                        []control.Edit
		variable, value, changed, to string
	}{
		"its model is the variable's":           {plain, saved, "EAGENT_SUMMARIZER_MODEL", "zai-org/GLM-5.3-Flash", "/model/base_url", "https://eu.api.openai.com/v1"},
		"its address is the variable's":         {plain, saved, "EAGENT_SUMMARIZER_BASE_URL", "https://api.deepinfra.com/v1/openai", "/model/model", "gpt-6.1-sol"},
		"an entry with an address and no model": {address, r20Unset("/summarizer/model/protocol", "/summarizer/model/base_url", "/summarizer/model/api_key_env"), "EAGENT_SUMMARIZER_MODEL", "zai-org/GLM-5.3-Flash", "/model/base_url", "https://eu.api.openai.com/v1"},
	} {
		t.Run(name, func(t *testing.T) {
			clearRouteEnv(t)
			t.Setenv("OPENAI_API_KEY", "x")
			t.Setenv("DEEPINFRA_API_KEY", "x")
			project := t.TempDir()
			r16Bundle(t, project, "plain", `{"description":"nothing for the summarizer"}`)
			r16Bundle(t, project, "own", `{"summarizer":{"model":{`+r21Route+`}}}`)
			before := c.before + "\n"
			writeProjectFile(t, project, before)
			s := &Service{Project: project}
			command := control.Proposal{Operation: "settings.apply", SchemaVersion: SchemaVersion, Edits: c.edits}
			if err := tryApply(t, s, command.Edits...); err != nil {
				t.Fatal(err)
			}
			desired, _ := os.ReadFile(config.File(project))
			t.Setenv(c.variable, c.value) // eagent is started again with it
			values, _ := fileValues(string(desired))
			setPointer(values, c.changed, c.to, false)
			b, _ := json.Marshal(values)
			writeProjectFile(t, project, string(b))
			var conflict *config.ErrConflict
			if _, undone, _, _, err := rv16Undo(t, s, s.Grant(), command, before, string(desired), nil); !errors.As(err, &conflict) {
				t.Errorf("the undo (%v) is not refused as a conflict; it writes\n%s", err, undone)
			}
		})
	}
}

// An entry without a model on both sides of an undo is compared as it
// loads. An inline summarizer's entry holds only a reply ceiling. It is
// given a model in the app, eagent is restarted with a summarizer
// variable in its shell, the main model's address is changed by hand,
// and the first change is undone: the entry is as it was, and the undo
// is no conflict, as at the reviewed head. (Loaded without the entry,
// each side is the loader's copy of the main model's route, which has
// moved since.)
func TestAnUndoBackToASummarizerEntryWithoutAModelIsNoConflictAfterTheMainModelMoved(t *testing.T) {
	for variable, value := range map[string]string{"EAGENT_SUMMARIZER_REASONING_EFFORT": "low", "EAGENT_SUMMARIZER_MAX_TOKENS": "2048"} {
		t.Run(variable, func(t *testing.T) {
			clearRouteEnv(t)
			t.Setenv("OPENAI_API_KEY", "x")
			t.Setenv("DEEPINFRA_API_KEY", "x")
			project := t.TempDir()
			before := `{"preset":"openai-high","summarizer":{"mode":"inline","model":{"max_tokens":4096}}}` + "\n"
			writeProjectFile(t, project, before)
			s := &Service{Project: project}
			given := control.Proposal{Operation: "settings.apply", SchemaVersion: SchemaVersion, Edits: []control.Edit{
				{Op: "set", Key: "/summarizer/model/protocol", Value: "openai-chat"},
				{Op: "set", Key: "/summarizer/model/base_url", Value: "https://api.deepinfra.com/v1/openai"},
				{Op: "set", Key: "/summarizer/model/model", Value: "zai-org/GLM-5.2"},
				{Op: "set", Key: "/summarizer/model/api_key_env", Value: "DEEPINFRA_API_KEY"},
			}}
			if err := tryApply(t, s, given.Edits...); err != nil {
				t.Fatal(err)
			}
			desired, _ := os.ReadFile(config.File(project))
			t.Setenv(variable, value)
			values, _ := fileValues(string(desired))
			setPointer(values, "/model/base_url", "https://eu.api.openai.com/v1", false)
			b, _ := json.Marshal(values)
			writeProjectFile(t, project, string(b))
			_, undone, _, _, err := rv16Undo(t, s, s.Grant(), given, before, string(desired), nil)
			if err != nil {
				t.Fatalf("the undo is refused: %v", err)
			}
			values, _ = fileValues(undone)
			if entry, _ := pointerValue(values, "/summarizer/model"); !reflect.DeepEqual(entry, map[string]any{"max_tokens": float64(4096)}) {
				t.Errorf("undone, the summarizer's entry is %v:\n%s", entry, undone)
			}
		})
	}
}

// An entry without a model is compared without it only beside a side
// that has no entry. An inline summarizer's entry names the main
// model's own model and address, in a protocol of its own. The two are
// unset in the app, eagent is started again with a summarizer variable,
// the entry's protocol is changed by hand, and the removal is undone:
// the model would be put back under a protocol it did not have, a
// conflict as at the reviewed head. (Loaded without what is left of the
// entry, the summarizer is the loader's copy of the main model's route,
// the same model and address as the undo gives back.)
func TestAnUndoStillComparesAnEntryWithoutAModelBesideOneThatNamesIt(t *testing.T) {
	clearRouteEnv(t)
	t.Setenv("OPENAI_API_KEY", "x")
	project := t.TempDir()
	writeProjectFile(t, project, `{"preset":"openai-high"}`)
	main, err := config.LoadBundle(project, "", "")
	if err != nil {
		t.Fatal(err)
	}
	entry, _ := json.Marshal(map[string]any{"protocol": "openai-chat", "base_url": main.Model.BaseURL, "model": main.Model.Model, "api_key_env": main.Model.APIKeyEnv})
	before := `{"preset":"openai-high","summarizer":{"mode":"inline","model":` + string(entry) + `}}` + "\n"
	writeProjectFile(t, project, before)
	s := &Service{Project: project}
	unset := control.Proposal{Operation: "settings.apply", SchemaVersion: SchemaVersion, Edits: r20Unset("/summarizer/model/model", "/summarizer/model/base_url", "/summarizer/model/api_key_env")}
	if err := tryApply(t, s, unset.Edits...); err != nil {
		t.Fatal(err)
	}
	desired, _ := os.ReadFile(config.File(project))
	t.Setenv("EAGENT_SUMMARIZER_REASONING_EFFORT", "low")
	values, _ := fileValues(string(desired))
	setPointer(values, "/summarizer/model/protocol", "openai-responses", false)
	b, _ := json.Marshal(values)
	writeProjectFile(t, project, string(b))
	var conflict *config.ErrConflict
	if _, undone, _, _, err := rv16Undo(t, s, s.Grant(), unset, before, string(desired), nil); !errors.As(err, &conflict) {
		t.Errorf("the undo (%v) is not refused as a conflict; it writes\n%s", err, undone)
	}
}

// Nor is an undo refused whose sides resolve alike as they load. A saved
// preset in force gives the summarizer only a reply ceiling, and the
// file has no entry for it. The summarizer is given a model in the app.
// Later default_config is moved to a saved preset that gives it nothing
// (or is removed) and a reply ceiling is set in the file's own entry.
// The first change is undone: before it and after the undo the
// summarizer has a reply ceiling and no model of its own, no conflict,
// as at the reviewed head. (Loaded without the entry the undo leaves,
// that side has no route at all, and the file before the command loads
// to the saved preset's ceiling.)
func TestAnUndoThatLeavesAReplyCeilingWhereASavedPresetGaveOneIsNoConflict(t *testing.T) {
	for name, move := range map[string]control.Edit{
		"moved to a saved preset that gives nothing": {Op: "set", Key: "/default_config", Value: "plain"},
		"default_config removed":                     {Op: "unset", Key: "/default_config"},
	} {
		t.Run(name, func(t *testing.T) {
			clearRouteEnv(t)
			t.Setenv("DEEPINFRA_API_KEY", "x")
			project := t.TempDir()
			r16Bundle(t, project, "ceiling", `{"summarizer":{"model":{"max_tokens":1000}}}`)
			r16Bundle(t, project, "plain", `{"description":"nothing for the summarizer"}`)
			before := `{"preset":"openai-high","default_config":"ceiling","summarizer":{"mode":"inline"}}` + "\n"
			writeProjectFile(t, project, before)
			s := &Service{Project: project}
			given := control.Proposal{Operation: "settings.apply", SchemaVersion: SchemaVersion, Edits: []control.Edit{
				{Op: "set", Key: "/summarizer/model/base_url", Value: "https://api.deepinfra.com/v1/openai"},
				{Op: "set", Key: "/summarizer/model/model", Value: "zai-org/GLM-5.3-Flash"},
			}}
			if err := tryApply(t, s, given.Edits...); err != nil {
				t.Fatal(err)
			}
			desired, _ := os.ReadFile(config.File(project))
			if err := tryApply(t, s, move, control.Edit{Op: "set", Key: "/summarizer/model/max_tokens", Value: float64(4000)}); err != nil {
				t.Fatal(err)
			}
			_, undone, _, _, err := rv16Undo(t, s, s.Grant(), given, before, string(desired), nil)
			if err != nil {
				t.Fatalf("the undo is refused: %v", err)
			}
			values, _ := fileValues(undone)
			if entry, _ := pointerValue(values, "/summarizer/model"); !reflect.DeepEqual(entry, map[string]any{"max_tokens": float64(4000)}) {
				t.Errorf("undone, the summarizer's entry is %v:\n%s", entry, undone)
			}
		})
	}
}

// Found reading this round's fix, beside finding 1. A file written whole
// has a fallback of its own with a context window, and a saved preset in
// force (it stays) gives that fallback an effort the preset's own
// fallback model does not list. The fallback's model and how it is
// reached are removed in the app. The fallback goes from the file whole.
// (The pick that followed gave what was left the nearest effort the
// preset's fallback model accepts, before the rule that removes a
// fallback left with only nulls had looked at it: it stayed, holding
// that effort.)
func TestAFallbackWrittenWholeIsRemovedUnderASavedPresetThatGivesItAnEffort(t *testing.T) {
	for _, how := range []string{"write", "pin", "save"} {
		t.Run(how, func(t *testing.T) {
			s, project := r20Project(t, how, func(c *config.Config) {
				c.Model.Fallback = &config.ModelRoute{Protocol: "openai-chat", BaseURL: "https://api.deepinfra.com/v1/openai", Model: "zai-org/GLM-5.2", APIKeyEnv: "DEEPINFRA_API_KEY", ContextTokens: 100000}
			})
			raw, _ := os.ReadFile(config.File(project))
			values, _ := fileValues(string(raw))
			setPointer(values, "/default_config", "mine", false)
			raw, _ = json.Marshal(values)
			writeProjectFile(t, project, string(raw))
			r16Bundle(t, project, "mine", `{"model":{"fallback":{"reasoning_effort":"none"}}}`)
			if _, err := config.Load(project, ""); err != nil {
				t.Fatal(err)
			}
			if err := tryApply(t, s, r21Four("/model/fallback/")...); err != nil {
				t.Fatal(err)
			}
			raw, _ = os.ReadFile(config.File(project))
			values, _ = fileValues(string(raw))
			if v, written := pointerValue(values, "/model/fallback"); written {
				t.Errorf("the file still holds %v as the fallback:\n%s", v, raw)
			}
		})
	}
}

// Found reading this round's fix: what finding 1's condition must not
// change. The file sets the main model's effort itself, and no saved
// preset is in force. One is chosen in the same change as a model is
// picked, and it sets an effort the picked model does not list. The
// file's own effort is the person's, and stays: the pick starts from it,
// as at the reviewed head. (Started from the saved preset's, the nearest
// effort the model accepts was written over the file's own.)
func TestASavedPresetChosenBesideAPickLeavesTheFilesOwnEffort(t *testing.T) {
	project, err := r17Apply(t, r17Case{
		file:   `{"preset":"openai-high","model":{"reasoning_effort":"high"}}`,
		bundle: `{"model":{"reasoning_effort":"none"}}`,
		edits: []control.Edit{
			{Op: "set", Key: "/default_config", Value: "mine"},
			{Op: "set", Key: "/model/model", Value: "gpt-6.1-sol"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(config.File(project))
	values, _ := fileValues(string(raw))
	if v, _ := pointerValue(values, "/model/reasoning_effort"); v != "high" {
		t.Errorf("the file's own effort is now %v; want high:\n%s", v, raw)
	}
}

// Found reading this round's fix: what the summarizer's rule must not
// change. A saved preset in force gives the summarizer an entry that
// names no model (a reply ceiling), and the file has none. In the app
// the summarizer is set to run as a call of its own and given the main
// model's own model. Its first route is started from the main model's,
// and stays as started: the main model's protocol, key variable and
// effort. (Compared with the saved preset's entry, the model it was just
// started with read as a pick: the effort was written as empty, and a
// protocol of the main model's own was replaced by the catalog's.)
func TestASummarizersFirstRouteStaysAsStartedOverASavedPresetsEntryWithoutAModel(t *testing.T) {
	const openrouter = `"protocol":"openai-chat","base_url":"https://openrouter.ai/api/v1","model":"openai/gpt-6-astra","api_key_env":"OPENROUTER_API_KEY",`
	for _, c := range []struct{ name, main, model string }{
		{"the main model the defaults'", ``, config.Defaults().Model.Model},
		{"the main model reached by a protocol of its own", openrouter, "openai/gpt-6-astra"},
	} {
		t.Run(c.name, func(t *testing.T) {
			project, err := r17Apply(t, r17Case{
				file:   `{"default_config":"mine","model":{` + c.main + `"reasoning_effort":"high"}}`,
				bundle: `{"summarizer":{"model":{"max_tokens":4000}}}`,
				env:    map[string]string{"OPENROUTER_API_KEY": "x"},
				edits: []control.Edit{
					{Op: "set", Key: "/summarizer/mode", Value: "dedicated"},
					{Op: "set", Key: "/summarizer/model/model", Value: c.model},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := os.ReadFile(config.File(project))
			cfg, err := config.Load(project, "")
			if r := cfg.Summarizer.Model; err != nil || r == nil || r.Model != c.model || r.BaseURL != cfg.Model.BaseURL || r.Protocol != cfg.Model.Protocol || r.APIKeyEnv != cfg.Model.APIKeyEnv || r.ReasoningEffort != "high" {
				t.Errorf("the summarizer runs as %+v (%v); want the main model's route, %+v:\n%s", r, err, cfg.Model, raw)
			}
		})
	}
}

// And where the saved preset's entry does name a model, that model runs
// whatever the file holds. The first route started in the file is then
// left as started, with the model sent: it is no pick of the saved
// preset's route, and nothing of that route is matched into the file.
func TestASummarizersFirstRouteIsLeftAsStartedUnderASavedPresetsOwnModel(t *testing.T) {
	main := config.Defaults().Model
	project, err := r17Apply(t, r17Case{
		file:   `{"default_config":"mine","model":{"reasoning_effort":"max"}}`,
		bundle: `{"summarizer":{"model":{"protocol":"openai-chat","base_url":"https://api.deepinfra.com/v1/openai","model":"zai-org/GLM-5.3-Flash","api_key_env":"DEEPINFRA_API_KEY"}}}`,
		edits: []control.Edit{
			{Op: "set", Key: "/summarizer/mode", Value: "dedicated"},
			{Op: "set", Key: "/summarizer/model/model", Value: main.Model},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(config.File(project))
	values, _ := fileValues(string(raw))
	got, _ := pointerValue(values, "/summarizer/model")
	if m, _ := got.(map[string]any); m["model"] != main.Model || m["base_url"] != main.BaseURL || m["api_key_env"] != main.APIKeyEnv || m["reasoning_effort"] != "max" {
		t.Errorf("the file holds %v as the summarizer's model; want the main model's route as started, at its effort:\n%s", got, raw)
	}
}
