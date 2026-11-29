package settings

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/ericflo/eagent/internal/config"
	control "github.com/ericflo/eagent/internal/protocol/control"
	"github.com/ericflo/eagent/internal/relay"
)

// The nineteenth review, findings 6 to 9.

// r19Project is a project whose file was written whole by `eagent config
// --write` (how "write") or by the local editor's pinned save ("pin"),
// with cfg as its configuration. Such a file spells what the main model's
// route and its fallback leave empty: "fallback": null among others.
func r19Project(t *testing.T, how string, edit func(*config.Config)) string {
	t.Helper()
	relay.OfflineCatalogs()
	clearRouteEnv(t)
	t.Setenv("EAGENT_FINALECHAT", "")
	for _, key := range []string{"OPENAI_API_KEY", "TOGETHER_API_KEY", "ANTHROPIC_API_KEY", "DEEPINFRA_API_KEY"} {
		t.Setenv(key, "x")
	}
	project := t.TempDir()
	cfg := config.Defaults()
	edit(&cfg)
	if how == "pin" {
		raw, _ := json.Marshal(cfg)
		if _, err := (&Service{Project: project}).Save(context.Background(), Request{Config: raw, Mode: "pin"}); err != nil {
			t.Fatal(err)
		}
	} else if _, err := config.Write(project, cfg); err != nil {
		t.Fatal(err)
	}
	return project
}

// r19UnsetAll is what the app sends to remove a route: every field under
// prefix that it is shown as saved in the file, unset. (A field the file
// holds as null is not shown as saved.)
func r19UnsetAll(t *testing.T, s *Service, prefix string) []control.Edit {
	t.Helper()
	view, err := s.RemoteSnapshot(s.Grant())
	if err != nil {
		t.Fatal(err)
	}
	var edits []control.Edit
	for _, f := range view.Descriptor.Fields {
		if _, saved := view.Snapshot.Saved[f.Key]; saved && strings.HasPrefix(f.Key, prefix) && f.Writable && f.Unset {
			edits = append(edits, control.Edit{Op: "unset", Key: f.Key})
		}
	}
	if len(edits) == 0 {
		t.Fatalf("setup: the app is shown no field under %s", prefix)
	}
	return edits
}

// Finding 6. The project's file was written whole, and the user then
// removes the main model's fallback in the app, or the summarizer's own
// model: every field of that route unset. The route goes from the file,
// as it does from one written by hand. (A written file spelled, inside
// each route, that the route has no fallback of its own. The app has no
// field for that, so it stayed behind as all that was left of the route:
// an empty route, which does not load. The change was refused, every
// time. The summarizer's routes are no longer spelled so; the main
// model's fallback, written whole, goes with its last value.)
func TestARouteWrittenWholeCanBeRemovedInTheApp(t *testing.T) {
	second := config.ModelRoute{Protocol: "openai-chat", BaseURL: "https://api.deepinfra.com/v1/openai", Model: "zai-org/GLM-5.2", APIKeyEnv: "DEEPINFRA_API_KEY"}
	for _, how := range []string{"write", "pin"} {
		for _, c := range []struct {
			name, prefix string
			edit         func(*config.Config)
			left         func(config.Config) bool
		}{
			{"the fallback", "/model/fallback/",
				func(c *config.Config) { r := second; c.Model.Fallback = &r },
				func(c config.Config) bool { return c.Model.Fallback == nil }},
			{"the summarizer's own model", "/summarizer/model/",
				func(c *config.Config) {
					r := second
					c.Summarizer = config.Summarizer{Mode: config.SummarizerDedicated, Model: &r}
				},
				func(c config.Config) bool {
					return c.Summarizer.Model == nil && c.Summarizer.Mode == config.SummarizerDedicated
				}},
			{"the summarizer's own model, which has a fallback", "/summarizer/model/",
				func(c *config.Config) {
					inner, r := second, second
					inner.Model = "zai-org/GLM-5.1"
					r.Fallback = &inner
					c.Summarizer = config.Summarizer{Mode: config.SummarizerDedicated, Model: &r}
				},
				func(c config.Config) bool { return c.Summarizer.Model == nil }},
		} {
			t.Run(how+", "+c.name, func(t *testing.T) {
				project := r19Project(t, how, c.edit)
				s := &Service{Project: project}
				before, _ := os.ReadFile(config.File(project))
				was, err := config.Load(project, "")
				if err != nil {
					t.Fatal(err)
				}
				edits := r19UnsetAll(t, s, c.prefix)
				if err := tryApply(t, s, edits...); err != nil {
					t.Fatalf("removing it is refused: %v", err)
				}
				cfg, err := config.Load(project, "")
				if err != nil {
					t.Fatalf("the file no longer loads: %v", err)
				}
				desired, _ := os.ReadFile(config.File(project))
				if !c.left(cfg) {
					t.Fatalf("the route is still there:\n%s", desired)
				}
				// And the removal can be undone: the route is back as it was.
				after, err := s.RemoteSnapshot(s.Grant())
				if err != nil {
					t.Fatal(err)
				}
				inverse, err := ConfigInverse(control.Proposal{Operation: "settings.apply", SchemaVersion: SchemaVersion, Edits: edits}, string(before), string(desired))
				if err != nil {
					t.Fatal(err)
				}
				inverse.SchemaVersion, inverse.ExpectedVersion = SchemaVersion, after.Snapshot.Version
				raw, _, _, err := s.PrepareUndo(inverse, string(before), string(desired), s.Grant())
				if err != nil {
					t.Fatalf("the undo %v is refused: %v", inverse.Edits, err)
				}
				writeProjectFile(t, project, raw)
				undone, err := config.Load(project, "")
				if err != nil {
					t.Fatalf("the file the undo writes does not load: %v", err)
				}
				if !reflect.DeepEqual(undone, was) {
					t.Errorf("the undo leaves another configuration than there was:\n%s", raw)
				}
				// And removed again, from the file the undo wrote.
				if err := tryApply(t, s, r19UnsetAll(t, s, c.prefix)...); err != nil {
					t.Errorf("removing it again after the undo is refused: %v\n%s", err, raw)
				}
			})
		}
	}
}

// The same removal where a layer gives a route in the same place: the
// preset the file names, or one a variable or a saved preset names, or a
// saved preset or a variable itself. The file's route goes all the same,
// and the route there is then the layers' as a whole. The file loads with
// that layer and without it, and the app can still read it. (Kept, what
// the file had spelled as empty stood over whatever the layers gave: the
// removal was refused, or wrote a file that loads only under that layer
// and that the app could not read again.)
func TestARouteWrittenWholeCanBeRemovedWhereALayerGivesOne(t *testing.T) {
	second := config.ModelRoute{Protocol: "openai-chat", BaseURL: "https://api.deepinfra.com/v1/openai", Model: "zai-org/GLM-5.2", APIKeyEnv: "DEEPINFRA_API_KEY"}
	fallback := func(c *config.Config) { r := second; c.Model.Fallback = &r }
	for _, c := range []struct {
		name, how, prefix, variable, value string
		edit                               func(*config.Config)
	}{
		{"the fallback, under the preset the file names", "write", "/model/fallback/", "", "",
			func(c *config.Config) {
				config.Presets["openai-high"](c)
				c.Preset = "openai-high"
				fallback(c)
			}},
		{"the fallback, which has an effort of its own, under the preset the file names", "write", "/model/fallback/", "", "",
			func(c *config.Config) {
				config.Presets["openai-high"](c)
				c.Preset = "openai-high"
				c.Model.Fallback = &config.ModelRoute{Protocol: "openai-responses", BaseURL: "https://openrouter.ai/api/v1", Model: "openai/gpt-6.1-sol", APIKeyEnv: "OPENROUTER_API_KEY", ReasoningEffort: "high"}
			}},
		{"the fallback, under a preset a variable names", "pin", "/model/fallback/", "EAGENT_PRESET", "openai-high", fallback},
		{"the fallback, under a saved preset that names a preset", "pin", "/model/fallback/", "EAGENT_CONFIG", "names-a-preset", fallback},
		{"the fallback, under a saved preset that has one", "write", "/model/fallback/", "EAGENT_CONFIG", "has-a-fallback", fallback},
		{"the summarizer's own model, under a variable for its effort", "write", "/summarizer/model/", "EAGENT_SUMMARIZER_REASONING_EFFORT", "low",
			func(c *config.Config) {
				r := second
				c.Summarizer = config.Summarizer{Mode: config.SummarizerDedicated, Model: &r}
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			project := r19Project(t, c.how, c.edit)
			r16Bundle(t, project, "names-a-preset", `{"preset":"openai-high"}`)
			r16Bundle(t, project, "has-a-fallback", `{"model":{"fallback":{"protocol":"openai-chat","base_url":"https://api.together.xyz/v1","model":"zai-org/GLM-5.3","api_key_env":"TOGETHER_API_KEY"}}}`)
			t.Setenv("OPENROUTER_API_KEY", "x")
			if c.variable != "" {
				t.Setenv(c.variable, c.value)
			}
			s := &Service{Project: project}
			if err := tryApply(t, s, r19UnsetAll(t, s, c.prefix)...); err != nil {
				t.Fatalf("removing it is refused: %v", err)
			}
			raw, _ := os.ReadFile(config.File(project))
			values, _ := fileValues(string(raw))
			if v, written := pointerValue(values, strings.TrimSuffix(c.prefix, "/")); written {
				t.Errorf("the file still holds %v there", v)
			}
			if _, err := s.RemoteSnapshot(s.Grant()); err != nil {
				t.Errorf("the app can no longer read the settings: %v", err)
			}
			if c.variable != "" {
				os.Unsetenv(c.variable)
				if _, err := config.Load(project, ""); err != nil {
					t.Errorf("without %s the file no longer loads: %v", c.variable, err)
				}
			}
		})
	}
}

// And beside an unset of the preset the file names, in either order.
func TestARouteWrittenWholeCanBeRemovedBesideAnUnsetOfThePreset(t *testing.T) {
	for _, presetFirst := range []bool{true, false} {
		project := r19Project(t, "write", func(c *config.Config) {
			config.Presets["openai-high"](c)
			c.Preset = "openai-high"
			c.Model.Fallback = &config.ModelRoute{Protocol: "openai-chat", BaseURL: "https://api.deepinfra.com/v1/openai", Model: "zai-org/GLM-5.2", APIKeyEnv: "DEEPINFRA_API_KEY"}
		})
		s := &Service{Project: project}
		edits := r19UnsetAll(t, s, "/model/fallback/")
		if preset := (control.Edit{Op: "unset", Key: "/preset"}); presetFirst {
			edits = append([]control.Edit{preset}, edits...)
		} else {
			edits = append(edits, preset)
		}
		if err := tryApply(t, s, edits...); err != nil {
			t.Errorf("with the preset unset first %v, the removal is refused: %v", presetFirst, err)
		} else if cfg, err := config.Load(project, ""); err != nil || cfg.Model.Fallback != nil {
			t.Errorf("with the preset unset first %v: the file loads with %v, fallback %+v; want none", presetFirst, err, cfg.Model.Fallback)
		}
	}
}

// r19NoEffort is a file written by hand that clears one field of the
// fallback its preset gives: that fallback runs with no effort, where the
// preset's own runs at xhigh.
const r19NoEffort = `{"preset":"openai-high","model":{"fallback":{"reasoning_effort":null}}}`

// Only a route written whole takes its nulls with it. A null written by
// hand over a preset's route is said of the preset's route, and is still
// said of it when the app unsets what else the file had there: one part
// it overrode, or a whole route the app itself put there since.
func TestANullOverAPresetsRouteStaysWhenWhatTheFileHadBesideItIsUnset(t *testing.T) {
	for _, c := range []struct {
		name, file string
		then       []control.Edit // made first, as a change of its own
		unset      string
	}{
		{name: "nothing else, and the app unsets a model the file does not name", file: r19NoEffort, unset: "model"},
		{name: "the route's model", file: `{"preset":"openai-high","model":{"fallback":{"model":"openai/gpt-6.1-sol","reasoning_effort":null}}}`, unset: "model"},
		{name: "the route's address", file: `{"preset":"openai-high","model":{"fallback":{"base_url":"https://openrouter.ai/api/v1","reasoning_effort":null}}}`, unset: "base_url"},
		{name: "a whole route the app added", file: r19NoEffort, then: []control.Edit{
			{Op: "set", Key: "/model/fallback/base_url", Value: "https://api.deepinfra.com/v1/openai"},
			{Op: "set", Key: "/model/fallback/model", Value: "zai-org/GLM-5.2"},
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			edits := []control.Edit{{Op: "unset", Key: "/model/fallback/" + c.unset}}
			if c.then != nil {
				edits = c.then
			}
			project, err := r17Apply(t, r17Case{file: c.file, env: map[string]string{"OPENROUTER_API_KEY": "x"}, edits: edits})
			if err != nil {
				t.Fatal(err)
			}
			if c.then != nil {
				s := &Service{Project: project}
				if err := tryApply(t, s, r19UnsetAll(t, s, "/model/fallback/")...); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := config.Load(project, "")
			if err != nil {
				t.Fatal(err)
			}
			if fb := cfg.Model.Fallback; fb == nil || fb.Model != "openai/gpt-6-astra" || fb.ReasoningEffort != "" {
				raw, _ := os.ReadFile(config.File(project))
				t.Errorf("the fallback runs as %+v; want the preset's model, still with no effort:\n%s", fb, raw)
			}
		})
	}
}

// And an undo puts those nulls back with the rest. The app gave the
// fallback a model, or a whole route at another provider, over a file
// that cleared the preset fallback's effort; undone, the preset's
// fallback runs with no effort again.
func TestUndoingARouteSetOverNullsLeavesTheNulls(t *testing.T) {
	for _, c := range []struct {
		name  string
		edits []control.Edit
	}{
		{"a model", []control.Edit{{Op: "set", Key: "/model/fallback/model", Value: "openai/gpt-6.1-sol"}}},
		{"a route at another provider", []control.Edit{
			{Op: "set", Key: "/model/fallback/base_url", Value: "https://api.deepinfra.com/v1/openai"},
			{Op: "set", Key: "/model/fallback/model", Value: "zai-org/GLM-5.2"},
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			project, err := r17Apply(t, r17Case{file: r19NoEffort, env: map[string]string{"OPENROUTER_API_KEY": "x"}, edits: c.edits})
			if err != nil {
				t.Fatalf("setup: %v", err)
			}
			s := &Service{Project: project}
			desired, _ := os.ReadFile(config.File(project))
			after, err := s.RemoteSnapshot(s.Grant())
			if err != nil {
				t.Fatal(err)
			}
			inverse, err := ConfigInverse(control.Proposal{Operation: "settings.apply", SchemaVersion: SchemaVersion, Edits: c.edits}, r19NoEffort, string(desired))
			if err != nil {
				t.Fatal(err)
			}
			inverse.SchemaVersion, inverse.ExpectedVersion = SchemaVersion, after.Snapshot.Version
			raw, _, _, err := s.PrepareUndo(inverse, r19NoEffort, string(desired), s.Grant())
			if err != nil {
				t.Fatalf("the undo %v is refused: %v", inverse.Edits, err)
			}
			writeProjectFile(t, project, raw)
			undone, err := config.Load(project, "")
			if err != nil {
				t.Fatal(err)
			}
			if fb := undone.Model.Fallback; fb == nil || fb.Model != "openai/gpt-6-astra" || fb.ReasoningEffort != "" {
				t.Errorf("undone, the fallback runs as %+v; want the preset's model with no effort, as before:\n%s", fb, raw)
			}
		})
	}
}

// The summarizer's routes go the same in two changes, the model first.
// With the summarizer running on the main model (inline), the app can
// unset the model of the route the file keeps for it, or of that route's
// fallback, and the rest afterwards; or set the summarizer inline and
// unset its model in one change. Nothing is left of the route, and the
// summarizer can be given its own model again.
func TestASummarizersRouteWrittenWholeCanBeRemovedInTwoChanges(t *testing.T) {
	route := config.ModelRoute{Protocol: "openai-chat", BaseURL: "https://api.deepinfra.com/v1/openai", Model: "zai-org/GLM-5.2", APIKeyEnv: "DEEPINFRA_API_KEY"}
	for _, c := range []struct {
		name, mode, gone string
		fallback         bool
		first            []control.Edit
	}{
		{"its own model", "inline", "/summarizer/model", false, []control.Edit{{Op: "unset", Key: "/summarizer/model/model"}}},
		{"its fallback", "inline", "/summarizer/model/fallback", true, []control.Edit{{Op: "unset", Key: "/summarizer/model/fallback/model"}}},
		{"its own model, set inline in the same change", "dedicated", "/summarizer/model", false,
			[]control.Edit{{Op: "set", Key: "/summarizer/mode", Value: "inline"}, {Op: "unset", Key: "/summarizer/model/model"}}},
	} {
		for _, how := range []string{"write", "pin"} {
			t.Run(c.name+", "+how, func(t *testing.T) {
				project := r19Project(t, how, func(cfg *config.Config) {
					own := route
					if c.fallback {
						second := route
						second.Model = "zai-org/GLM-5.1"
						own.Fallback = &second
					}
					cfg.Summarizer = config.Summarizer{Mode: c.mode, Model: &own}
				})
				s := &Service{Project: project}
				if err := tryApply(t, s, c.first...); err != nil {
					t.Fatalf("setup: %v", err)
				}
				if err := tryApply(t, s, r19UnsetAll(t, s, c.gone+"/")...); err != nil {
					t.Fatal(err)
				}
				raw, _ := os.ReadFile(config.File(project))
				values, _ := fileValues(string(raw))
				if v, written := pointerValue(values, c.gone); written && v != nil {
					t.Errorf("the file still holds %v at %s", v, c.gone)
				}
				if err := tryApply(t, s, control.Edit{Op: "set", Key: "/summarizer/mode", Value: "dedicated"}); err != nil {
					t.Errorf("the summarizer can no longer be given its own model: %v", err)
				}
			})
		}
	}
}

// A fallback written whole goes the same when it is removed in two
// changes: under a preset that has a fallback of its own, the app can
// unset the file's model there alone (the preset's then runs at the
// file's address), and the rest afterwards. The file names no model
// there by then, and the route is still one written whole. (Its nulls
// stayed: the preset's fallback ran with no effort and no ceiling, and a
// preset without a fallback could no longer be chosen.)
func TestAFallbackWrittenWholeCanBeRemovedInTwoChanges(t *testing.T) {
	project := r19Project(t, "write", func(c *config.Config) {
		config.Presets["openai-high"](c)
		c.Preset = "openai-high"
		c.Model.Fallback = &config.ModelRoute{Protocol: "openai-chat", BaseURL: "https://api.deepinfra.com/v1/openai", Model: "zai-org/GLM-5.2", APIKeyEnv: "DEEPINFRA_API_KEY"}
	})
	t.Setenv("OPENROUTER_API_KEY", "x")
	s := &Service{Project: project}
	if err := tryApply(t, s, control.Edit{Op: "unset", Key: "/model/fallback/model"}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := tryApply(t, s, r19UnsetAll(t, s, "/model/fallback/")...); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(config.File(project))
	values, _ := fileValues(string(raw))
	if v, written := pointerValue(values, "/model/fallback"); written {
		t.Errorf("the file still holds %v there", v)
	}
	if err := tryApply(t, s, control.Edit{Op: "set", Key: "/preset", Value: "glm"}); err != nil {
		t.Errorf("a preset without a fallback can no longer be chosen: %v", err)
	}
}

// And when its last value goes by a pick. The fallback is at the preset's
// address with a model of its own; the app unsets where it is reached
// first, then the model. The window the file named was the old model's
// and goes with that pick (a window follows the model), which leaves the
// route with nothing: it goes in that same change, and a later change of
// something else changes nothing of the fallback. (Its nulls stayed until
// the next change of anything, which then removed it: the preset's
// fallback ran with no effort and no ceiling in between.)
func TestAFallbackWrittenWholeGoesWhenAPickTakesItsLastValue(t *testing.T) {
	project := r19Project(t, "write", func(c *config.Config) {
		config.Presets["openai-high"](c)
		c.Preset = "openai-high"
		c.Model.Fallback = &config.ModelRoute{Protocol: "openai-responses", BaseURL: "https://openrouter.ai/api/v1", Model: "openai/gpt-6.1-sol", APIKeyEnv: "OPENROUTER_API_KEY", ContextTokens: 1_050_000}
	})
	t.Setenv("OPENROUTER_API_KEY", "x")
	s := &Service{Project: project}
	if err := tryApply(t, s,
		control.Edit{Op: "unset", Key: "/model/fallback/base_url"},
		control.Edit{Op: "unset", Key: "/model/fallback/protocol"},
		control.Edit{Op: "unset", Key: "/model/fallback/api_key_env"}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := tryApply(t, s, control.Edit{Op: "unset", Key: "/model/fallback/model"}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(config.File(project))
	values, _ := fileValues(string(raw))
	if v, written := pointerValue(values, "/model/fallback"); written {
		t.Errorf("the file still holds %v there", v)
	}
	was, err := config.Load(project, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := tryApply(t, s, control.Edit{Op: "set", Key: "/tick_seconds", Value: float64(30)}); err != nil {
		t.Fatal(err)
	}
	if now, err := config.Load(project, ""); err != nil || !reflect.DeepEqual(now.Model.Fallback, was.Model.Fallback) {
		t.Errorf("a change of something else changed the fallback from %+v to %+v (%v)", was.Model.Fallback, now.Model.Fallback, err)
	}
}

// A preset chosen in that same change is still checked. A variable keeps
// the main model at the old preset's while the app chooses another preset
// and unsets the fallback's model: the choice is refused, as it is when
// the fallback is not touched. (The check after the picks read the file
// with the fallback's nulls still in it; under a preset with no fallback
// that file does not load, and the check was passed over: the variable's
// model was then sent to the new preset's provider.)
func TestAPresetChosenBesideAPickThatTakesTheFallbacksLastValueIsStillChecked(t *testing.T) {
	project := r19Project(t, "write", func(c *config.Config) {
		config.Presets["openai-high"](c)
		c.Preset = "openai-high"
		c.Model.Fallback = &config.ModelRoute{Protocol: "openai-responses", BaseURL: "https://openrouter.ai/api/v1", Model: "openai/gpt-6.1-sol", APIKeyEnv: "OPENROUTER_API_KEY", ContextTokens: 1_050_000}
	})
	t.Setenv("OPENROUTER_API_KEY", "x")
	t.Setenv("EAGENT_MODEL", "gpt-6-astra")
	s := &Service{Project: project}
	if err := tryApply(t, s,
		control.Edit{Op: "unset", Key: "/model/fallback/base_url"},
		control.Edit{Op: "unset", Key: "/model/fallback/protocol"},
		control.Edit{Op: "unset", Key: "/model/fallback/api_key_env"}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	err := tryApply(t, s,
		control.Edit{Op: "set", Key: "/preset", Value: "glm"},
		control.Edit{Op: "unset", Key: "/model/model"},
		control.Edit{Op: "unset", Key: "/model/fallback/model"})
	if err == nil || !strings.Contains(err.Error(), "EAGENT_MODEL sets it") || !strings.Contains(err.Error(), "nothing was changed") {
		cfg, _ := config.Load(project, "")
		t.Errorf("got %v; want the choice refused. It runs %s @ %s", err, cfg.Model.Model, cfg.Model.BaseURL)
	}
}

// The undo's own check reads the file the undo would write, without a
// route it removes. The app picked a main model and added a fallback in
// one change; the local editor saved the file pinned; the main model's
// address was then moved, or its key variable cleared, in the app. The
// undo of the first change would put the default model back at that
// address, or with no key: a conflict. (Read with the save's nulls still
// in it, the file the undo would write did not load, the check was
// passed over, and the undo was written.)
func TestUndoingAfterAPinnedSaveStillConflictsWithWhatChangedSince(t *testing.T) {
	for _, since := range []control.Edit{
		{Op: "set", Key: "/model/base_url", Value: "https://api.deepinfra.com/v1/openai"},
		{Op: "set", Key: "/model/api_key_env", Value: ""},
	} {
		t.Run(since.Key, func(t *testing.T) {
			command := []control.Edit{
				{Op: "set", Key: "/model/model", Value: "zai-org/GLM-5.2"},
				{Op: "set", Key: "/model/fallback/base_url", Value: "https://api.deepinfra.com/v1/openai"},
				{Op: "set", Key: "/model/fallback/model", Value: "zai-org/GLM-5.2"},
			}
			project, err := r17Apply(t, r17Case{file: `{}`, edits: command})
			if err != nil {
				t.Fatalf("setup: %v", err)
			}
			s := &Service{Project: project}
			desired, _ := os.ReadFile(config.File(project))
			cfg, err := config.Load(project, "")
			if err != nil {
				t.Fatal(err)
			}
			whole, _ := json.Marshal(cfg)
			if _, err := s.Save(context.Background(), Request{Config: whole, Mode: "pin"}); err != nil {
				t.Fatalf("setup: %v", err)
			}
			if err := tryApply(t, s, since); err != nil {
				t.Fatalf("setup: %v", err)
			}
			now, err := s.RemoteSnapshot(s.Grant())
			if err != nil {
				t.Fatal(err)
			}
			inverse, err := ConfigInverse(control.Proposal{Operation: "settings.apply", SchemaVersion: SchemaVersion, Edits: command}, `{}`, string(desired))
			if err != nil {
				t.Fatal(err)
			}
			inverse.SchemaVersion, inverse.ExpectedVersion = SchemaVersion, now.Snapshot.Version
			raw, _, _, err := s.PrepareUndo(inverse, `{}`, string(desired), s.Grant())
			if conflict := new(*config.ErrConflict); !errors.As(err, conflict) {
				t.Errorf("the undo %v gave %v and would write:\n%s\nwant a conflict", inverse.Edits, err, raw)
			}
		})
	}
}

// An undo that takes a route's values out of a file written whole since
// removes the route too. The app added a fallback, the local editor then
// saved the file pinned (whole, the fallback's empty fields spelled as
// nulls), and the app's change is undone: there is no fallback again.
// (Left to the nulls, the undo was refused: an empty route does not
// load.)
func TestUndoingAnAddedRouteInAFileWrittenWholeSinceRemovesIt(t *testing.T) {
	add := []control.Edit{
		{Op: "set", Key: "/model/fallback/base_url", Value: "https://api.deepinfra.com/v1/openai"},
		{Op: "set", Key: "/model/fallback/model", Value: "zai-org/GLM-5.2"},
	}
	project, err := r17Apply(t, r17Case{file: `{}`, edits: add})
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	s := &Service{Project: project}
	desired, _ := os.ReadFile(config.File(project))
	cfg, err := config.Load(project, "")
	if err != nil {
		t.Fatal(err)
	}
	whole, _ := json.Marshal(cfg)
	if _, err := s.Save(context.Background(), Request{Config: whole, Mode: "pin"}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	now, err := s.RemoteSnapshot(s.Grant())
	if err != nil {
		t.Fatal(err)
	}
	inverse, err := ConfigInverse(control.Proposal{Operation: "settings.apply", SchemaVersion: SchemaVersion, Edits: add}, `{}`, string(desired))
	if err != nil {
		t.Fatal(err)
	}
	inverse.SchemaVersion, inverse.ExpectedVersion = SchemaVersion, now.Snapshot.Version
	raw, _, _, err := s.PrepareUndo(inverse, `{}`, string(desired), s.Grant())
	if err != nil {
		t.Fatalf("the undo %v is refused: %v", inverse.Edits, err)
	}
	writeProjectFile(t, project, raw)
	if undone, err := config.Load(project, ""); err != nil || undone.Model.Fallback != nil {
		t.Errorf("undone, the file loads with %v, fallback %+v; want none:\n%s", err, undone.Model.Fallback, raw)
	}
}

// r19Saved is a project whose file the local editor saved in its ordinary
// way, as the difference from the preset openai-high, with the preset's
// fallback changed by edit. A fallback that differs from the preset's is
// written whole, null for what it leaves empty.
func r19Saved(t *testing.T, edit func(*config.ModelRoute)) (*Service, string) {
	t.Helper()
	project := r19Project(t, "write", func(*config.Config) {})
	t.Setenv("OPENROUTER_API_KEY", "x")
	cfg := config.Defaults()
	config.Presets["openai-high"](&cfg)
	edit(cfg.Model.Fallback)
	raw, _ := json.Marshal(cfg)
	s := &Service{Project: project}
	if _, err := s.Save(context.Background(), Request{Config: raw, BasePreset: "openai-high"}); err != nil {
		t.Fatal(err)
	}
	return s, project
}

// The file gives a fallback a reply ceiling and no effort
// ("reasoning_effort": null) over a preset whose fallback has both:
// written by hand as those two fields alone, or saved by the local editor
// as the preset's fallback so changed. The app unsets the ceiling. What
// is left still stands over the preset's fallback, so it stays: the
// fallback keeps running with no effort. (Only a fallback a writer wrote
// whole, once nothing but nulls is left of it, takes them with it.)
func TestAFallbackThatClearsPartOfAPresetsStaysWhenItsLastValueIsUnset(t *testing.T) {
	byHand, err := r17Apply(t, r17Case{
		file:  `{"preset":"openai-high","model":{"fallback":{"max_tokens":5000,"reasoning_effort":null}}}`,
		env:   map[string]string{"OPENROUTER_API_KEY": "x"},
		edits: []control.Edit{{Op: "unset", Key: "/model/fallback/max_tokens"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s, saved := r19Saved(t, func(r *config.ModelRoute) { r.MaxTokens, r.ReasoningEffort = 5000, "" })
	if err := tryApply(t, s, control.Edit{Op: "unset", Key: "/model/fallback/max_tokens"}); err != nil {
		t.Fatal(err)
	}
	for how, project := range map[string]string{"written by hand": byHand, "saved by the local editor": saved} {
		cfg, err := config.Load(project, "")
		if err != nil {
			t.Fatal(err)
		}
		if fb := cfg.Model.Fallback; fb == nil || fb.ReasoningEffort != "" || fb.MaxTokens == 5000 {
			raw, _ := os.ReadFile(config.File(project))
			t.Errorf("%s: the fallback runs as %+v; want the preset's ceiling again and still no effort:\n%s", how, fb, raw)
		}
	}
}

// A fallback the local editor saved over a preset's stands as it is when
// a preset without a fallback is chosen, whether it is at a model of its
// own or keeps the preset's model with another reply ceiling. (The save
// wrote it as its difference from the preset's fallback, leaving out what
// the two share: under a preset with nothing there it was a route with no
// address, the file did not load, and the choice was refused.)
func TestAFallbackTheEditorSavedStandsUnderAPresetWithoutOne(t *testing.T) {
	for name, edit := range map[string]func(*config.ModelRoute){
		"another model at the preset's address": func(r *config.ModelRoute) { r.Model = "openai/gpt-6.1-sol" },
		"the preset's model, another ceiling":   func(r *config.ModelRoute) { r.MaxTokens = 5000 },
	} {
		t.Run(name, func(t *testing.T) {
			s, project := r19Saved(t, edit)
			saved, err := config.Load(project, "")
			if err != nil {
				t.Fatal(err)
			}
			if err := tryApply(t, s, control.Edit{Op: "set", Key: "/preset", Value: "glm"}); err != nil {
				t.Fatalf("choosing a preset without a fallback is refused: %v", err)
			}
			cfg, err := config.Load(project, "")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(cfg.Model.Fallback, saved.Model.Fallback) || cfg.Model.Model != "zai-org/GLM-5.3" {
				t.Errorf("under the new preset the model is %s and the fallback %+v; want the preset's model and the fallback as saved, %+v", cfg.Model.Model, cfg.Model.Fallback, saved.Model.Fallback)
			}
		})
	}
}

// A fallback saved by the local editor over a preset that has one is
// removed in the app like one `eagent config --write` wrote: the nulls
// the save wrote for what it leaves empty (no effort, no ceiling, where
// the preset's fallback has both) go with it, the preset's fallback then
// runs as the preset gives it, and a preset without a fallback can be
// chosen. (The save wrote the fallback as its difference from the
// preset's, with no sign that the nulls were its own, so they stayed: the
// preset's fallback ran with no effort and no ceiling, and the choice was
// refused.)
func TestAFallbackOfItsOwnSavedOverAPresetsCanBeRemovedInTheApp(t *testing.T) {
	s, project := r19Saved(t, func(r *config.ModelRoute) {
		*r = config.ModelRoute{Protocol: "openai-chat", BaseURL: "https://api.deepinfra.com/v1/openai", Model: "zai-org/GLM-5.2", APIKeyEnv: "DEEPINFRA_API_KEY"}
	})
	if cfg, err := config.Load(project, ""); err != nil || cfg.Model.Fallback.Model != "zai-org/GLM-5.2" || cfg.Model.Fallback.ReasoningEffort != "" || cfg.Model.Fallback.MaxTokens != 0 {
		t.Fatalf("setup: the saved file loads with %v, fallback %+v", err, cfg.Model.Fallback)
	}
	if err := tryApply(t, s, r19UnsetAll(t, s, "/model/fallback/")...); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(config.File(project))
	preset := config.Defaults()
	config.Presets["openai-high"](&preset)
	if cfg, err := config.Load(project, ""); err != nil || !reflect.DeepEqual(cfg.Model.Fallback, preset.Model.Fallback) {
		t.Errorf("the fallback runs as %+v (%v); want the preset's, %+v:\n%s", cfg.Model.Fallback, err, preset.Model.Fallback, raw)
	}
	if err := tryApply(t, s, control.Edit{Op: "set", Key: "/preset", Value: "glm"}); err != nil {
		t.Errorf("a preset without a fallback can no longer be chosen: %v", err)
	}
}

// Finding 7. A preset is chosen, and in the same change the summarizer's
// own route gets another model with its protocol unset (the pick gives it
// the new model's). Whether the preset would run whole is decided as for
// the preset chosen alone: where a part of the main route that stays would
// send the preset's model somewhere else, the choice is refused and
// nothing is written. (The summarizer's protocol is missing until the
// pick has given it, and the check of the preset was skipped for a file
// that did not load yet: the choice was accepted, and the preset's model
// was sent to the file's old provider with that provider's key.)
func TestAPresetChosenBesideAPickOfAnotherRouteIsStillChecked(t *testing.T) {
	const summarizer = `,"summarizer":{"mode":"dedicated","model":{"protocol":"openai-chat","base_url":"https://api.together.xyz/v1","model":"zai-org/GLM-5.3","api_key_env":"TOGETHER_API_KEY"}}}`
	edits := []control.Edit{{Op: "set", Key: "/preset", Value: "openai-high"}, {Op: "unset", Key: "/model/model"},
		{Op: "set", Key: "/summarizer/model/model", Value: "deepseek-ai/DeepSeek-V4.1-Flash-1017"}, {Op: "unset", Key: "/summarizer/model/protocol"}}
	const glm = `"model":{"model":"zai-org/GLM-5.2"}`
	for _, c := range []struct {
		r17Case
		says string // "" when the choice runs whole and is written
	}{
		{r17Case{name: "the file reaches its model at another provider", file: `{` + r17DeepInfra + summarizer, edits: edits}, ""},
		{r17Case{name: "a grant that may not write the address", file: `{` + r17DeepInfra + summarizer, classes: []string{"preference"}, edits: edits}, "base_url stays https://api.deepinfra.com/v1/openai"},
		{r17Case{name: "a variable sets the address", file: `{` + glm + summarizer,
			env: map[string]string{"EAGENT_BASE_URL": "https://api.together.xyz/v1", "EAGENT_API_KEY_ENV": "TOGETHER_API_KEY"}, edits: edits}, "EAGENT_BASE_URL sets it"},
		{r17Case{name: "the default saved preset names a preset", file: `{"default_config":"mine",` + glm + summarizer, bundle: `{"preset":"glm"}`, edits: edits}, `the saved preset "mine" sets it`},
	} {
		t.Run(c.name, func(t *testing.T) {
			project, err := r17Apply(t, c.r17Case)
			raw, _ := os.ReadFile(config.File(project))
			cfg, _ := config.Load(project, "")
			if c.says == "" {
				if own := cfg.Summarizer.Model; err != nil || cfg.Model.Model != "gpt-6-astra" || cfg.Model.BaseURL != "https://api.openai.com/v1" || own == nil || own.Protocol != "openai-chat" {
					t.Fatalf("got %v; it runs %s @ %s, want the preset whole and the summarizer's route given its protocol:\n%s", err, cfg.Model.Model, cfg.Model.BaseURL, raw)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.says) || !strings.Contains(err.Error(), "nothing was changed") {
				t.Errorf("got %v; want the choice refused. It runs %s @ %s (%s, $%s)", err, cfg.Model.Model, cfg.Model.BaseURL, cfg.Model.Protocol, cfg.Model.APIKeyEnv)
			}
			if string(raw) != c.file {
				t.Errorf("the file was written: %s", raw)
			}
		})
	}
}

// Finding 9. The project file gives the summarizer an empty route of its
// own, `"model": {}`, which is harmless while the summarizer runs on the
// main model. Under a saved preset that gives a whole route, the app sets
// the summarizer to a model of its own. The file would then load only
// while that saved preset is in force, so the change is refused, as it is
// for a route with only some of its parts. (An empty route was taken for
// no route: the change was written, and without the saved preset the file
// no longer loaded, in a session or in the app.)
func TestASummarizerMadeDedicatedOverAnEmptyRouteIsRefused(t *testing.T) {
	const file = `{"summarizer":{"model":{}}}`
	project, err := r17Apply(t, r17Case{
		file:   file,
		bundle: `{"summarizer":{"model":{"protocol":"openai-chat","base_url":"https://api.together.xyz/v1","model":"zai-org/GLM-5.3","api_key_env":"TOGETHER_API_KEY"}}}`,
		env:    map[string]string{"EAGENT_CONFIG": "mine"},
		edits:  []control.Edit{{Op: "set", Key: "/summarizer/mode", Value: "dedicated"}},
	})
	raw, _ := os.ReadFile(config.File(project))
	if err == nil || !strings.Contains(err.Error(), "nothing was changed") || string(raw) != file {
		t.Errorf("got %v; want the change refused and nothing written. The file:\n%s", err, raw)
	}
	os.Unsetenv("EAGENT_CONFIG")
	if _, err := config.Load(project, ""); err != nil {
		t.Errorf("without the saved preset the file no longer loads: %v", err)
	}
}

// Finding 8. A preset is chosen in the app; then the main model's protocol
// is set in the file, or its key variable cleared. Undoing the choice of
// preset would put the earlier preset's model back under that protocol, or
// with no key: the settings have changed since in a way the undo would run
// into, so it is a conflict, as it is when the model or its address was
// changed meanwhile. (Only those two were compared: the undo went through,
// and Claude at Anthropic's address was then spoken to in OpenAI's
// protocol, or with no key.)
func TestUndoingAPresetChoiceConflictsWithAProtocolOrKeySetSince(t *testing.T) {
	for _, c := range []struct {
		name  string
		since control.Edit
	}{
		{"the protocol was set", control.Edit{Op: "set", Key: "/model/protocol", Value: "openai-chat"}},
		{"the key variable was cleared", control.Edit{Op: "set", Key: "/model/api_key_env", Value: ""}},
	} {
		t.Run(c.name, func(t *testing.T) {
			relay.OfflineCatalogs()
			clearRouteEnv(t)
			t.Setenv("EAGENT_FINALECHAT", "")
			for _, key := range []string{"OPENAI_API_KEY", "TOGETHER_API_KEY", "ANTHROPIC_API_KEY"} {
				t.Setenv(key, "x")
			}
			const before = `{"preset":"anthropic-high"}`
			project := t.TempDir()
			writeProjectFile(t, project, before)
			s := &Service{Project: project}
			choice := []control.Edit{{Op: "set", Key: "/preset", Value: "glm"}}
			apply(t, s, choice...)
			desired, _ := os.ReadFile(config.File(project))
			apply(t, s, c.since)
			view, err := s.RemoteSnapshot(s.Grant())
			if err != nil {
				t.Fatal(err)
			}
			inverse, err := ConfigInverse(control.Proposal{Operation: "settings.apply", SchemaVersion: SchemaVersion, Edits: choice}, before, string(desired))
			if err != nil {
				t.Fatal(err)
			}
			inverse.SchemaVersion, inverse.ExpectedVersion = SchemaVersion, view.Snapshot.Version
			raw, _, _, err := s.PrepareUndo(inverse, before, string(desired), s.Grant())
			var conflict *config.ErrConflict
			if !errors.As(err, &conflict) {
				writeProjectFile(t, project, raw)
				cfg, _ := config.Load(project, "")
				t.Errorf("got %v; want a conflict. The undo would run %s @ %s (%s, $%s)", err, cfg.Model.Model, cfg.Model.BaseURL, cfg.Model.Protocol, cfg.Model.APIKeyEnv)
			}
		})
	}
}
