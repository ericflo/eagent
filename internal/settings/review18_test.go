package settings

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/ericflo/eagent/internal/config"
	"github.com/ericflo/eagent/internal/protocol/control"
)

// The project file makes the summarizer dedicated and writes its route
// whole, and EAGENT_SUMMARIZER_MODE=inline is set where eagent runs. A
// change from the app that takes part of that route away is refused as it
// is without the variable: the file says dedicated, and with the variable
// gone it would not load. (The variable's "inline" was taken for the mode,
// the change accepted, and the file then failed to load without it.)
func TestAModeVariableSayingInlineDoesNotHideADedicatedSummarizerInTheFile(t *testing.T) {
	for name, edits := range map[string][]control.Edit{
		"the model is unset":            {{Op: "unset", Key: "/summarizer/model/model"}},
		"the protocol is unset":         {{Op: "unset", Key: "/summarizer/model/protocol"}},
		"the address and key are unset": {{Op: "unset", Key: "/summarizer/model/base_url"}, {Op: "unset", Key: "/summarizer/model/api_key_env"}},
		"part of a fallback is set":     {{Op: "set", Key: "/summarizer/model/fallback/reasoning_effort", Value: "low"}},
	} {
		t.Run(name, func(t *testing.T) {
			project, err := r17Apply(t, r17Case{file: r17Flash, env: map[string]string{"EAGENT_SUMMARIZER_MODE": "inline"}, edits: edits})
			raw, _ := os.ReadFile(config.File(project))
			os.Unsetenv("EAGENT_SUMMARIZER_MODE")
			_, alone := config.Load(project, "")
			if err == nil || !strings.Contains(err.Error(), "nothing was changed") || string(raw) != r17Flash || alone != nil {
				t.Fatalf("got %v; without the variable the file loads with: %v\n%s", err, alone, raw)
			}
		})
	}
}

// The project file writes the dedicated summarizer's route whole, and a
// variable where eagent runs gives one field of it. A change from the app
// that takes that field out of the file is refused: the file would load
// only while the variable is set. (A field a variable gives was not
// counted as missing from the file, the change was accepted, and the file
// failed to load once the variable was gone.)
func TestAVariableThatGivesPartOfTheSummarizersRouteDoesNotMakeTheFilesOwnWhole(t *testing.T) {
	for name, c := range map[string]struct{ variable, value, key string }{
		"its model":    {"EAGENT_SUMMARIZER_MODEL", "zai-org/GLM-5.3-Flash", "/summarizer/model/model"},
		"its protocol": {"EAGENT_SUMMARIZER_PROTOCOL", "openai-chat", "/summarizer/model/protocol"},
	} {
		t.Run(name, func(t *testing.T) {
			project, err := r17Apply(t, r17Case{file: r17Flash, env: map[string]string{c.variable: c.value}, edits: []control.Edit{{Op: "unset", Key: c.key}}})
			raw, _ := os.ReadFile(config.File(project))
			os.Unsetenv(c.variable)
			_, alone := config.Load(project, "")
			if err == nil || !strings.Contains(err.Error(), "only part of a model of its own") || string(raw) != r17Flash || alone != nil {
				t.Fatalf("got %v; without the variable the file loads with: %v\n%s", err, alone, raw)
			}
		})
	}
}

// The file gives the summarizer no model of its own, and one change both
// gives it one and replaces the main model that route would start from (a
// preset chosen, or a main model picked). It is refused: made one after
// the other, the summarizer starts from the main model it then follows.
// (It started from the main model the change replaced: an OpenAI model
// was written at Anthropic's address with Anthropic's key, and the change
// was reported saved.)
func TestTheSummarizersFirstModelDoesNotStartFromAMainModelTheSameChangeReplaces(t *testing.T) {
	own := []control.Edit{{Op: "set", Key: "/summarizer/mode", Value: "dedicated"}, {Op: "set", Key: "/summarizer/model/model", Value: "gpt-6.1-sol"}}
	preset := []control.Edit{{Op: "set", Key: "/preset", Value: "openai-high"}}
	for _, c := range []r17Case{
		{name: "a preset is chosen beside it", file: `{"preset":"anthropic-high"}`, edits: append(append([]control.Edit{}, preset...), own...)},
		{name: "a main model is picked beside it", file: `{"tick_seconds":40}`, edits: append([]control.Edit{
			{Op: "set", Key: "/model/base_url", Value: "https://api.openai.com/v1"}, {Op: "set", Key: "/model/model", Value: "gpt-6-astra"}}, own...)},
	} {
		t.Run(c.name, func(t *testing.T) {
			project, err := r17Apply(t, c)
			raw, _ := os.ReadFile(config.File(project))
			cfg, _ := config.Load(project, "")
			if err == nil || !strings.Contains(err.Error(), "one after the other") || !strings.Contains(err.Error(), "nothing was changed") || string(raw) != c.file {
				at := ""
				if cfg.Summarizer.Model != nil {
					at = cfg.Summarizer.Model.Model + " @ " + cfg.Summarizer.Model.BaseURL + " with $" + cfg.Summarizer.Model.APIKeyEnv
				}
				t.Fatalf("got %v; the summarizer runs %s, and the file is:\n%s", err, at, raw)
			}
		})
	}
	// The main model's effort or reply ceiling changed beside it says
	// nothing of which model the main one is: the change is made, and the
	// summarizer starts from the main model. (My first fix refused these
	// too, saying the change "changes the main model too".)
	for name, beside := range map[string]control.Edit{
		"the main model's effort beside it":        {Op: "set", Key: "/model/reasoning_effort", Value: "low"},
		"the main model's reply ceiling beside it": {Op: "set", Key: "/model/max_tokens", Value: float64(4000)},
	} {
		t.Run(name, func(t *testing.T) {
			project, err := r17Apply(t, r17Case{file: `{"preset":"openai-high"}`, edits: append([]control.Edit{beside}, own...)})
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			cfg, err := config.Load(project, "")
			if s := cfg.Summarizer.Model; err != nil || s == nil || s.Model != "gpt-6.1-sol" || s.BaseURL != cfg.Model.BaseURL || s.APIKeyEnv != cfg.Model.APIKeyEnv || s.Protocol != cfg.Model.Protocol {
				raw, _ := os.ReadFile(config.File(project))
				t.Fatalf("%v: the summarizer is %+v:\n%s", err, s, raw)
			}
		})
	}
	t.Run("one after the other", func(t *testing.T) {
		project, err := r17Apply(t, r17Case{file: `{"preset":"anthropic-high"}`, edits: preset})
		if err != nil {
			t.Fatal(err)
		}
		if err := tryApply(t, &Service{Project: project}, own...); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.Load(project, "")
		if s := cfg.Summarizer.Model; err != nil || s == nil || s.Model != "gpt-6.1-sol" || s.BaseURL != "https://api.openai.com/v1" || s.APIKeyEnv != "OPENAI_API_KEY" || s.Protocol != cfg.Model.Protocol {
			raw, _ := os.ReadFile(config.File(project))
			t.Fatalf("%v: the summarizer is %+v:\n%s", err, s, raw)
		}
	})
}

// The file names a preset and keeps a model of its own at another
// provider, and the app chooses that same preset again (it sends the
// preset set and the file's model unset). That is a choice of the preset
// like any other: the file's own address goes, so the preset runs whole,
// and a grant that may not write the address is refused. (The preset was
// the one the file already named, so nothing of a choice was done: the
// preset's model was sent to the file's provider with its key, also on a
// grant of preferences only.)
func TestTheSamePresetChosenAgainIsStillAChoiceOfIt(t *testing.T) {
	pick := []control.Edit{{Op: "set", Key: "/preset", Value: "openai-high"}, {Op: "unset", Key: "/model/model"}}
	for _, named := range []string{"openai-high", "openai-med"} {
		file := `{"preset":"` + named + `",` + r17DeepInfra + `}`
		t.Run(named, func(t *testing.T) {
			project, err := r17Apply(t, r17Case{file: file, edits: pick})
			cfg, _ := config.Load(project, "")
			if err != nil || cfg.Model.Model != "gpt-6-astra" || cfg.Model.BaseURL != "https://api.openai.com/v1" || cfg.Model.APIKeyEnv != "OPENAI_API_KEY" {
				raw, _ := os.ReadFile(config.File(project))
				t.Fatalf("got %v; it runs %s @ %s with $%s, want the preset whole:\n%s", err, cfg.Model.Model, cfg.Model.BaseURL, cfg.Model.APIKeyEnv, raw)
			}
		})
		t.Run(named+" on a grant of preferences only", func(t *testing.T) {
			project, err := r17Apply(t, r17Case{file: file, classes: []string{"preference"}, edits: pick})
			raw, _ := os.ReadFile(config.File(project))
			if err == nil || !strings.Contains(err.Error(), "base_url stays https://api.deepinfra.com/v1/openai") || string(raw) != file {
				cfg, _ := config.Load(project, "")
				t.Fatalf("got %v; it runs %s @ %s with $%s:\n%s", err, cfg.Model.Model, cfg.Model.BaseURL, cfg.Model.APIKeyEnv, raw)
			}
		})
	}
	// Unsetting a preset the file does not name is still no choice: the
	// file's own model stays.
	t.Run("no preset unset", func(t *testing.T) {
		project, err := r17Apply(t, r17Case{file: `{` + r17DeepInfra + `}`, edits: []control.Edit{{Op: "unset", Key: "/preset"}}})
		cfg, _ := config.Load(project, "")
		if err != nil || cfg.Model.Model != "zai-org/GLM-5.2" || cfg.Model.BaseURL != "https://api.deepinfra.com/v1/openai" {
			t.Fatalf("got %v; it runs %s @ %s", err, cfg.Model.Model, cfg.Model.BaseURL)
		}
	})
}

// A model is picked at another provider and the route's protocol is unset
// beside it. The unset gives the route no protocol of the change's own, so
// the route gets the picked model's, as it does when the protocol is left
// alone. (An unset counted as a value given: the preset's protocol stayed,
// and an Anthropic model was written to be called as OpenAI chat.)
func TestAFieldUnsetBesideAPickStillGetsThePickedModels(t *testing.T) {
	project, err := r17Apply(t, r17Case{
		file: `{"preset":"glm","model":{"protocol":"openai-chat","base_url":"https://api.together.xyz/v1","model":"zai-org/GLM-5.3","api_key_env":"TOGETHER_API_KEY"}}`,
		edits: []control.Edit{{Op: "set", Key: "/model/base_url", Value: "https://api.anthropic.com/v1"}, {Op: "set", Key: "/model/model", Value: "claude-opus-5-5"},
			{Op: "unset", Key: "/model/protocol"}},
	})
	cfg, _ := config.Load(project, "")
	if err != nil || cfg.Model.Model != "claude-opus-5-5" || cfg.Model.Protocol != "anthropic" || cfg.Model.APIKeyEnv != "ANTHROPIC_API_KEY" {
		raw, _ := os.ReadFile(config.File(project))
		t.Fatalf("got %v; it runs %s @ %s (%s, $%s):\n%s", err, cfg.Model.Model, cfg.Model.BaseURL, cfg.Model.Protocol, cfg.Model.APIKeyEnv, raw)
	}
}

// `eagent config --write` spells out what the configuration leaves empty,
// so the layer below does not fill it in: no default agent is "default":
// "". A change of such a field from the app is undone to what the file
// held. (The undo set the field to "", which the editor's own choices do
// not include, so the advertised undo always failed.)
func TestUndoPutsBackWhatConfigWriteSpelledAsEmpty(t *testing.T) {
	for _, c := range []struct {
		key   string
		value any
	}{
		{"/relay/default", "codex"},
		{"/preset", "openai-high"},
		{"/persona", "terse"},
		{"/model/reasoning_effort", "low"},
	} {
		t.Run(c.key, func(t *testing.T) {
			clearRouteEnv(t)
			t.Setenv("EAGENT_FINALECHAT", "")
			t.Setenv("OPENAI_API_KEY", "x")
			t.Setenv("TOGETHER_API_KEY", "x")
			project := t.TempDir()
			if _, err := config.Write(project, config.Defaults()); err != nil {
				t.Fatal(err)
			}
			s := &Service{Project: project}
			before, _ := os.ReadFile(config.File(project))
			edits := []control.Edit{{Op: "set", Key: c.key, Value: c.value}}
			view := apply(t, s, edits...)
			desired, _ := os.ReadFile(config.File(project))
			after, err := s.RemoteSnapshot(s.Grant())
			if err != nil {
				t.Fatal(err)
			}
			inverse, err := ConfigInverse(control.Proposal{Operation: "settings.apply", SchemaVersion: SchemaVersion, ExpectedVersion: view.Snapshot.Version, Edits: edits}, string(before), string(desired))
			if err != nil {
				t.Fatal(err)
			}
			inverse.SchemaVersion, inverse.ExpectedVersion = SchemaVersion, after.Snapshot.Version
			raw, _, _, err := s.PrepareUndo(inverse, string(before), string(desired), s.Grant())
			if err != nil {
				t.Fatalf("the undo %v is refused: %v", inverse.Edits, err)
			}
			was, _ := fileValues(string(before))
			now, _ := fileValues(raw)
			a, _ := pointerValue(was, c.key)
			b, _ := pointerValue(now, c.key)
			if a != b {
				t.Fatalf("%s was %#v and the undo leaves %#v", c.key, a, b)
			}
		})
	}
}

// The project file names a saved preset as its default while EAGENT_CONFIG
// names another, so the file's own choice is not the one in force. The app
// changes the file's default, the preset it named before is deleted, and
// the first change is undone: the undo is refused, as the preset it would
// name is gone, and the file is left as it is. (An undo was let put back
// any value the file had held: it named the deleted preset, and eagent
// then failed to start without the variable.)
func TestUndoDoesNotNameADeletedPresetAsTheFilesDefault(t *testing.T) {
	clearRouteEnv(t)
	t.Setenv("EAGENT_FINALECHAT", "")
	project := t.TempDir()
	r16Bundle(t, project, "a", `{"tick_seconds":45}`)
	r16Bundle(t, project, "y", `{"tick_seconds":50}`)
	r16Bundle(t, project, "z", `{"tick_seconds":55}`)
	writeProjectFile(t, project, `{"default_config":"y"}`)
	t.Setenv("EAGENT_CONFIG", "a")
	s := &Service{Project: project}
	before, _ := os.ReadFile(config.File(project))
	edits := []control.Edit{{Op: "set", Key: "/default_config", Value: "z"}}
	view := apply(t, s, edits...)
	desired, _ := os.ReadFile(config.File(project))
	if err := os.Remove(config.BundlePath(project, "y")); err != nil {
		t.Fatal(err)
	}
	after, err := s.RemoteSnapshot(s.Grant())
	if err != nil {
		t.Fatal(err)
	}
	inverse, err := ConfigInverse(control.Proposal{Operation: "settings.apply", SchemaVersion: SchemaVersion, ExpectedVersion: view.Snapshot.Version, Edits: edits}, string(before), string(desired))
	if err != nil {
		t.Fatal(err)
	}
	inverse.SchemaVersion, inverse.ExpectedVersion = SchemaVersion, after.Snapshot.Version
	raw, _, _, err := s.PrepareUndo(inverse, string(before), string(desired), s.Grant())
	if err == nil || !strings.Contains(err.Error(), "put those settings back by hand") {
		t.Fatalf("the undo %v got %v and would write %s, which names a preset that is gone", inverse.Edits, err, raw)
	}
	if now, _ := os.ReadFile(config.File(project)); string(now) != string(desired) {
		t.Fatalf("the refused undo changed the file to %s", now)
	}
}

// A saved preset made on this machine holds what a save from the app may
// not write: Together reached with OpenRouter's key variable, an address
// no list knows, a key variable of the user's own, a FinaleChat address.
// It is deleted from the app, and the delete is undone: the undo puts
// eagent's own record of the file back. (The checks a save from the app
// gets refused each of these, which no file held any more once the preset
// was deleted, so the advertised undo always failed. The same bytes sent
// as a save of the app's own are still refused.)
func TestUndoPutsBackADeletedPresetMadeOnThisMachine(t *testing.T) {
	for name, c := range map[string]struct{ mine, refusal string }{
		"another provider's key variable": {`{"model":{"protocol":"openai-chat","base_url":"https://api.together.xyz/v1","model":"zai-org/GLM-5.3","api_key_env":"OPENROUTER_API_KEY"}}`, "OPENROUTER_API_KEY is not the key variable for"},
		"an address no list knows":        {`{"model":{"protocol":"openai-chat","base_url":"https://llm.internal.example/v1","model":"m","api_key_env":"TOGETHER_API_KEY"}}`, "is not a catalog provider or registered server"},
		"a key variable of the user's":    {`{"model":{"protocol":"openai-chat","base_url":"https://api.together.xyz/v1","model":"zai-org/GLM-5.3","api_key_env":"MY_OWN_KEY"}}`, "MY_OWN_KEY is not a key variable"},
		"a FinaleChat address":            {`{"finalechat":{"base_url":"https://chat.internal.example"}}`, "a custom service address is added by editing"},
	} {
		t.Run(name, func(t *testing.T) {
			clearRouteEnv(t)
			t.Setenv("EAGENT_FINALECHAT", "")
			s := &Service{Project: t.TempDir()}
			view, err := s.RemoteSnapshot(s.Grant())
			if err != nil {
				t.Fatal(err)
			}
			editor, err := config.LockEditor(context.Background(), s.Project)
			if err != nil {
				t.Fatal(err)
			}
			defer editor.Close()
			change := ResourceChange{Kind: "bundle", Name: "mine", Before: []byte(c.mine), BeforeExists: true}
			inverse, err := change.Inverse()
			if err != nil {
				t.Fatal(err)
			}
			inverse.SchemaVersion, inverse.ExpectedVersion = SchemaVersion, view.Snapshot.Version
			restore, err := s.PrepareRestore(editor, inverse, s.Grant(), []byte(c.mine))
			if err != nil || string(restore.After) != c.mine {
				t.Fatalf("the undo: %v, to write %q", err, restore.After)
			}
			if _, err := s.PrepareResource(editor, inverse, s.Grant()); err == nil || !strings.Contains(err.Error(), c.refusal) {
				t.Fatalf("the same bytes as a save from the app: %v", err)
			}
		})
	}
}
