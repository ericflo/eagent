package settings

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/ericflo/eagent/internal/config"
	control "github.com/ericflo/eagent/internal/protocol/control"
)

// The twentieth review, finding 1: what a pick of a route's model gives the
// route beside what the change itself unsets.

// r20Project is a project over the preset openai-high whose file was
// written by `eagent config --write` (how "write"), by the local editor's
// pinned save ("pin") or by its ordinary save ("save"), with edit applied
// to the preset's configuration.
func r20Project(t *testing.T, how string, edit func(*config.Config)) (*Service, string) {
	t.Helper()
	over := func(c *config.Config) {
		config.Presets["openai-high"](c)
		c.Preset = "openai-high"
		edit(c)
	}
	if how == "write" {
		project := r19Project(t, how, over)
		t.Setenv("OPENROUTER_API_KEY", "x")
		return &Service{Project: project}, project
	}
	project := r19Project(t, "write", func(*config.Config) {})
	t.Setenv("OPENROUTER_API_KEY", "x")
	cfg := config.Defaults()
	over(&cfg)
	raw, _ := json.Marshal(cfg)
	s := &Service{Project: project}
	if how == "save" {
		how = ""
	}
	if _, err := s.Save(context.Background(), Request{Config: raw, BasePreset: "openai-high", Mode: how}); err != nil {
		t.Fatal(err)
	}
	return s, project
}

func r20Unset(keys ...string) []control.Edit {
	var edits []control.Edit
	for _, k := range keys {
		edits = append(edits, control.Edit{Op: "unset", Key: k})
	}
	return edits
}

// An effort the change unsets beside a pick of the route's model stays
// unset: the route runs at the effort the layers give, as when the effort
// is unset alone. So it is for the main model put back to the preset's
// (the two fields its card shows, both unset), for the main model moved
// to another, and for the summarizer's own model. (The pick started from
// the effort the file had and gave it back to the route: the change was
// reported done with the effort it had removed still in the file.)
func TestAnEffortUnsetBesideAPickOfTheModelStaysUnset(t *testing.T) {
	preset := config.Defaults()
	config.Presets["openai-high"](&preset)
	t.Run("the main model put back to the preset's", func(t *testing.T) {
		s, project := r20Project(t, "save", func(c *config.Config) {
			c.Model.Model, c.Model.ReasoningEffort, c.Model.Fallback = "gpt-6.1-sol", "low", nil
		})
		if cfg, err := config.Load(project, ""); err != nil || cfg.Model.Model != "gpt-6.1-sol" || cfg.Model.ReasoningEffort != "low" {
			t.Fatalf("setup: the saved file loads with %v, model %+v", err, cfg.Model)
		}
		if err := tryApply(t, s, r20Unset("/model/model", "/model/reasoning_effort")...); err != nil {
			t.Fatal(err)
		}
		raw, _ := os.ReadFile(config.File(project))
		if cfg, err := config.Load(project, ""); err != nil || cfg.Model.Model != preset.Model.Model || cfg.Model.ReasoningEffort != preset.Model.ReasoningEffort {
			t.Errorf("the main model runs as %s at effort %q (%v); want the preset's, %s at %q:\n%s", cfg.Model.Model, cfg.Model.ReasoningEffort, err, preset.Model.Model, preset.Model.ReasoningEffort, raw)
		}
	})
	t.Run("the main model moved to another", func(t *testing.T) {
		project, err := r17Apply(t, r17Case{
			file: `{"preset":"openai-high","model":{"reasoning_effort":"low"}}`,
			edits: []control.Edit{
				{Op: "set", Key: "/model/model", Value: "gpt-6.1-sol"},
				{Op: "unset", Key: "/model/reasoning_effort"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := os.ReadFile(config.File(project))
		if cfg, err := config.Load(project, ""); err != nil || cfg.Model.Model != "gpt-6.1-sol" || cfg.Model.ReasoningEffort != preset.Model.ReasoningEffort {
			t.Errorf("the main model runs as %s at effort %q (%v); want gpt-6.1-sol at the preset's %q:\n%s", cfg.Model.Model, cfg.Model.ReasoningEffort, err, preset.Model.ReasoningEffort, raw)
		}
	})
	t.Run("the summarizer's own model moved to another", func(t *testing.T) {
		project, err := r17Apply(t, r17Case{
			file: `{"summarizer":{"mode":"dedicated","model":{"protocol":"openai-chat","base_url":"https://api.deepinfra.com/v1/openai","model":"zai-org/GLM-5.3","api_key_env":"DEEPINFRA_API_KEY","reasoning_effort":"low"}}}`,
			edits: []control.Edit{
				{Op: "set", Key: "/summarizer/model/model", Value: "zai-org/GLM-5.3-Flash"},
				{Op: "unset", Key: "/summarizer/model/reasoning_effort"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := os.ReadFile(config.File(project))
		if cfg, err := config.Load(project, ""); err != nil || cfg.Summarizer.Model == nil || cfg.Summarizer.Model.Model != "zai-org/GLM-5.3-Flash" || cfg.Summarizer.Model.ReasoningEffort != "" {
			t.Errorf("the summarizer's model is %+v (%v); want GLM-5.3-Flash with no effort:\n%s", cfg.Summarizer.Model, err, raw)
		}
	})
}

// A fallback the file was written with, at an effort of its own, is
// removed in the app by unsetting what its card shows of the route: its
// model, address, protocol, key variable and effort. The context window
// the file named for it is left for the pick to take, as a pick does.
// The fallback goes from the file whole, the preset's then runs as the
// preset gives it, and a preset without a fallback can be chosen. (The
// pick wrote the effort back into what was left: the preset's fallback
// ran at that effort with no reply ceiling, and the choice was refused.)
func TestAFallbackWrittenWholeIsRemovedWhenItsEffortIsUnsetBesideItsModel(t *testing.T) {
	preset := config.Defaults()
	config.Presets["openai-high"](&preset)
	for _, how := range []string{"write", "pin", "save"} {
		t.Run(how, func(t *testing.T) {
			s, project := r20Project(t, how, func(c *config.Config) {
				c.Model.Fallback = &config.ModelRoute{Protocol: "openai-chat", BaseURL: "https://api.deepinfra.com/v1/openai", Model: "zai-org/GLM-5.2", APIKeyEnv: "DEEPINFRA_API_KEY", ReasoningEffort: "high", ContextTokens: 100000}
			})
			const p = "/model/fallback/"
			if err := tryApply(t, s, r20Unset(p+"model", p+"base_url", p+"protocol", p+"api_key_env", p+"reasoning_effort")...); err != nil {
				t.Fatal(err)
			}
			raw, _ := os.ReadFile(config.File(project))
			if cfg, err := config.Load(project, ""); err != nil || !reflect.DeepEqual(cfg.Model.Fallback, preset.Model.Fallback) {
				t.Errorf("the fallback runs as %+v (%v); want the preset's, %+v:\n%s", cfg.Model.Fallback, err, preset.Model.Fallback, raw)
			}
			if err := tryApply(t, s, control.Edit{Op: "set", Key: "/preset", Value: "glm"}); err != nil {
				t.Errorf("a preset without a fallback can no longer be chosen: %v", err)
			}
		})
	}
}

// The summarizer's own model is removed in the app by unsetting its
// model, address, protocol and key variable, with the context window the
// file names for it left for the pick to take. The pick takes the window
// and the route is gone from the file: nothing is given to a route the
// change leaves with no field of its own. (The window was the route's
// last field, and the pick went on to write an effort of "" into the
// route it had just emptied. A dedicated summarizer's removal was refused
// for that leftover; an inline one kept it in the file, and setting the
// summarizer to a model of its own was refused from then on.)
func TestASummarizersRouteAPickLeavesEmptyIsGivenNothing(t *testing.T) {
	const route = `{"protocol":"openai-chat","base_url":"https://api.deepinfra.com/v1/openai","model":"zai-org/GLM-5.2","api_key_env":"DEEPINFRA_API_KEY","context_tokens":100000}`
	const p = "/summarizer/model/"
	for _, mode := range []string{"dedicated", "inline"} {
		t.Run(mode, func(t *testing.T) {
			project, err := r17Apply(t, r17Case{
				file:  `{"summarizer":{"mode":"` + mode + `","model":` + route + `}}`,
				edits: r20Unset(p+"model", p+"base_url", p+"protocol", p+"api_key_env"),
			})
			if err != nil {
				t.Fatalf("removing it is refused: %v", err)
			}
			raw, _ := os.ReadFile(config.File(project))
			values, _ := fileValues(string(raw))
			if v, written := pointerValue(values, "/summarizer/model"); written {
				t.Errorf("the file still holds %v as the summarizer's model", v)
			}
			if cfg, err := config.Load(project, ""); err != nil || cfg.Summarizer.Model != nil || cfg.Summarizer.Mode != mode {
				t.Errorf("the summarizer loads as %+v (%v); want mode %s on the main model", cfg.Summarizer, err, mode)
			}
			if err := tryApply(t, &Service{Project: project}, control.Edit{Op: "set", Key: "/summarizer/mode", Value: "dedicated"}); err != nil {
				t.Errorf("the summarizer can no longer be set to run as a call of its own: %v", err)
			}
		})
	}
}

// A route the change leaves with nothing but the word that it has no
// fallback ("fallback": null, as a file written whole says it) has no
// field of its own either, and is given nothing. (Only a fallback that
// is a route counted as that word, so the pick wrote an effort of ""
// beside the null.)
func TestARouteLeftWithOnlyTheWordThatItHasNoFallbackIsGivenNothing(t *testing.T) {
	const p = "/summarizer/model/"
	project, err := r17Apply(t, r17Case{
		file:  `{"summarizer":{"mode":"inline","model":{"protocol":"openai-chat","base_url":"https://api.deepinfra.com/v1/openai","model":"zai-org/GLM-5.2","api_key_env":"DEEPINFRA_API_KEY","fallback":null}}}`,
		edits: r20Unset(p+"model", p+"base_url", p+"protocol", p+"api_key_env"),
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(config.File(project))
	values, _ := fileValues(string(raw))
	if v, written := pointerValue(values, p+"reasoning_effort"); written {
		t.Errorf("the file was given an effort of %q for the summarizer's model:\n%s", v, raw)
	}
}
