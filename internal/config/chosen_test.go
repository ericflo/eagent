package config

import (
	"os"
	"reflect"
	"testing"
)

// A configuration picked by name loads as a running session switched to it
// gets it, and names itself as the pick: a session born on one reads that
// one as its configuration.
func TestChosenLoadsAPickAndNamesIt(t *testing.T) {
	t.Setenv("EAGENT_PRESET", "")
	t.Setenv("EAGENT_CONFIG", "")
	project := t.TempDir()
	if err := os.MkdirAll(BundlesDir(project), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(BundlePath(project, "mine"), []byte(`{"preset":"anthropic-med","description":"saved"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// The project names a model of its own: a built-in preset picked still
	// brings its own (ChosenPreset), where a start with --preset would not.
	if err := os.WriteFile(File(project), []byte(`{"model":{"model":"the-projects-own"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	preset, err := Chosen(project, "glm")
	want, wantErr := ChosenPreset(project, "glm")
	if err != nil || wantErr != nil || !reflect.DeepEqual(preset, want) || preset.Model.Model == "the-projects-own" {
		t.Fatalf("glm: %v %v, model %q", err, wantErr, preset.Model.Model)
	}
	if got := ChoiceName(preset); got != "glm" {
		t.Errorf("a session born on glm reads %q", got)
	}
	saved, err := Chosen(project, "bundle:mine")
	want, wantErr = LoadBundle(project, "", "mine")
	if err != nil || wantErr != nil || !reflect.DeepEqual(saved, want) {
		t.Fatalf("bundle:mine: %v %v", err, wantErr)
	}
	if got := ChoiceName(saved); got != "bundle:mine" {
		t.Errorf("a session born on the saved preset reads %q", got)
	}
	for _, name := range []string{"no-such-preset", "bundle:nope"} {
		if _, err := Chosen(project, name); err == nil {
			t.Errorf("%q loaded", name)
		}
	}
	if got := ChoiceName(Defaults()); got != "glm" {
		t.Errorf("the built-in defaults read %q", got)
	}
}
