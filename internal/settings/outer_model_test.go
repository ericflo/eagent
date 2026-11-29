package settings

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ericflo/eagent/internal/config"
	"github.com/ericflo/eagent/internal/protocol/control"
)

// outerStart is the project's session.start action and its lists, with a
// preset saved in the project ("mine").
func outerStart(t *testing.T, project string) (control.Action, map[string][]control.Suggestion) {
	t.Helper()
	if err := os.MkdirAll(config.BundlesDir(project), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.BundlePath(project, "mine"), []byte(`{"preset":"glm","description":"saved"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Service{Project: project}
	view, err := s.RemoteSnapshot(s.Grant())
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range view.Descriptor.Actions {
		if a.Operation == "session.start" {
			return a, view.Descriptor.Suggestions
		}
	}
	t.Fatal("no session.start action")
	return control.Action{}, nil
}

// Where a host starts the sessions, a new one may pick the configuration
// eagent itself runs on ("Outer model"): any the project offers, each with
// what it runs, the host's own by default. It comes before the agent's own
// model and effort ("Inner model").
func TestStartOffersOuterModelWhereAHostStartsSessions(t *testing.T) {
	clearRouteEnv(t)
	project := t.TempDir()
	previous := SetHost(func(p string) (config.Config, error) { return config.LoadBundle(p, "anthropic-med", "") })
	defer SetHost(previous)
	start, lists := outerStart(t, project)
	names := ConfigChoices(project)
	if !slices.Contains(names, "anthropic-med") || !slices.Contains(names, "bundle:mine") {
		t.Fatalf("setup: the project offers %v", names)
	}
	if len(start.Inputs) == 0 || start.Inputs[0].Name != ConfigInput {
		t.Fatalf("the first input is not the configuration: %+v", start.Inputs)
	}
	in := start.Inputs[0]
	if in.Label != "Outer model" || in.Group != "" || in.When != nil || in.Suggest == nil || in.Suggest.List != "configs" || in.Default != "anthropic-med" {
		t.Fatalf("configuration input %+v", in)
	}
	var offered []string
	for _, v := range start.Parameters.Properties[ConfigInput].Enum {
		offered = append(offered, v.(string))
	}
	if !slices.Equal(offered, names) {
		t.Fatalf("the start takes %v; the project offers %v", offered, names)
	}
	// Its list says what each runs and sets nothing of its own.
	configs := lists["configs"]
	if len(configs) != len(names) {
		t.Fatalf("%d configurations listed for %d choices", len(configs), len(names))
	}
	for i, c := range configs {
		if c.Value != names[i] || c.Detail == "" || c.Implies != nil {
			t.Errorf("configuration %d: %+v", i, c)
		}
	}
	// The agent's own model follows, on a card of its own.
	rest := start.Inputs[1:]
	if len(rest) == 0 {
		t.Fatal("no agent inputs beside the configuration")
	}
	for _, r := range rest {
		if r.Group != "Inner model" || len(r.When["relay"]) != 1 {
			t.Errorf("agent input %+v", r)
		}
	}
	// Every agent's list, the saved presets' and the rest still fit.
	if len(lists) > suggestionLists {
		t.Fatalf("%d lists", len(lists))
	}
	for _, name := range []string{"claude_models", "codex_models", "pi_models", "antigravity_models", "models", "providers", "presets", "summarizer_modes", "bundles"} {
		if lists[name] == nil {
			t.Errorf("no %s list", name)
		}
	}
}

// A host whose own configuration is not one the project offers by name
// (a saved preset since deleted) names no default; the choice is still
// there.
func TestStartOuterModelNamesNoDefaultTheProjectDoesNotOffer(t *testing.T) {
	clearRouteEnv(t)
	project := t.TempDir()
	previous := SetHost(func(string) (config.Config, error) {
		cfg := config.Defaults()
		cfg.Name = "gone"
		return cfg, nil
	})
	defer SetHost(previous)
	start, _ := outerStart(t, project)
	if len(start.Inputs) == 0 || start.Inputs[0].Name != ConfigInput || start.Inputs[0].Default != nil {
		t.Fatalf("configuration input %+v", start.Inputs)
	}
}

// A host on a model its project file names itself runs none of the
// configurations on the list: no default is named, where the built-in
// defaults' name would have said a model it does not run. Picking that name
// then is a choice of its own (a default is what a reader leaves out). The
// same host with no model of its own in the file runs the built-in
// defaults, and says so.
func TestStartOuterModelNamesNoDefaultTheHostDoesNotRun(t *testing.T) {
	clearRouteEnv(t)
	previous := SetHost(func(p string) (config.Config, error) { return config.LoadBundle(p, "", "") })
	defer SetHost(previous)

	plain := t.TempDir()
	start, _ := outerStart(t, plain)
	if got := start.Inputs[0].Default; got != "glm" {
		t.Fatalf("a host on the built-in defaults names %v", got)
	}

	own := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(config.File(own)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.File(own), []byte(`{"model":{"model":"some/other-model"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	host, err := config.LoadBundle(own, "", "")
	if err != nil || host.Model.Model != "some/other-model" || config.ChoiceName(host) != "glm" {
		t.Fatalf("setup: host runs %q, named %q (%v)", host.Model.Model, config.ChoiceName(host), err)
	}
	start, _ = outerStart(t, own)
	if in := start.Inputs[0]; in.Name != ConfigInput || in.Default != nil {
		t.Fatalf("configuration input %+v", in)
	}
}

// With no host (a terminal session holding the connector starts batch
// sessions on the project's own configuration), none is asked for and a
// start that names one is refused.
func TestStartAsksNoOuterModelWithoutAHost(t *testing.T) {
	clearRouteEnv(t)
	project := t.TempDir()
	previous := SetHost(nil)
	defer SetHost(previous)
	start, lists := outerStart(t, project)
	for _, in := range start.Inputs {
		if in.Name == ConfigInput {
			t.Fatalf("a configuration is asked for with no host: %+v", in)
		}
	}
	if _, ok := start.Parameters.Properties[ConfigInput]; ok || lists["configs"] != nil {
		t.Fatalf("configuration parameter or list published with no host (%d listed)", len(lists["configs"]))
	}
	s := &Service{Project: project}
	g := s.Grant()
	view, err := s.RemoteSnapshot(g)
	if err != nil {
		t.Fatal(err)
	}
	p := control.Proposal{Operation: "session.start", SchemaVersion: SchemaVersion, ExpectedVersion: view.Snapshot.Version, Parameters: map[string]any{"prompt": "go", ConfigInput: "glm"}}
	if _, err := s.ValidateAction(p, g); err == nil {
		t.Fatal("a start naming a configuration was accepted with no host to start it on")
	}
}

// A start may name only a configuration the project offers.
func TestStartRefusesAnOuterModelTheProjectDoesNotOffer(t *testing.T) {
	clearRouteEnv(t)
	project := t.TempDir()
	previous := SetHost(func(p string) (config.Config, error) { return config.LoadBundle(p, "", "") })
	defer SetHost(previous)
	outerStart(t, project)
	s := &Service{Project: project}
	g := s.Grant()
	view, err := s.RemoteSnapshot(g)
	if err != nil {
		t.Fatal(err)
	}
	for name, ok := range map[string]bool{"anthropic-med": true, "bundle:mine": true, "bundle:nope": false, "no-such-preset": false} {
		p := control.Proposal{Operation: "session.start", SchemaVersion: SchemaVersion, ExpectedVersion: view.Snapshot.Version, Parameters: map[string]any{"prompt": "go", ConfigInput: name}}
		if _, err := s.ValidateAction(p, g); (err == nil) != ok {
			t.Errorf("configuration %q: %v", name, err)
		}
	}
}
