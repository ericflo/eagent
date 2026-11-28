package config

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The nineteenth review, finding 6: what the writers spell of the
// summarizer's own route, and how the editor's ordinary save writes a
// route of its own.

func r19Summarizer() Summarizer {
	route := ModelRoute{Protocol: "openai-chat", BaseURL: "https://api.deepinfra.com/v1/openai", Model: "zai-org/GLM-5.2", APIKeyEnv: "DEEPINFRA_API_KEY", ContextTokens: 100000}
	second := route
	second.Model = "zai-org/GLM-5.1"
	route.Fallback = &second
	return Summarizer{Mode: SummarizerDedicated, Model: &route}
}

// The project file is written with no null inside the summarizer's own
// route, by `eagent config --write` and by the pinned save. Nothing gives
// the summarizer a route under that file (no preset does), so a null
// there would clear nothing; and the app, which is not shown a null as
// saved, would leave it behind as a route that does not load when it
// removes the route's values. The file still loads back to what it was
// given.
func TestTheProjectFileIsWrittenWithNoNullInsideTheSummarizersRoute(t *testing.T) {
	noEagentEnv(t)
	for name, preset := range Presets {
		base := Defaults()
		preset(&base)
		if base.Summarizer.Model != nil {
			t.Errorf("the preset %s gives the summarizer a route of its own, which the project file would have to spell its empty fields over", name)
		}
	}
	cfg := Defaults()
	cfg.Summarizer = r19Summarizer()
	for _, how := range []string{"config --write", "a pinned save"} {
		project := t.TempDir()
		var err error
		if how == "a pinned save" {
			_, err = SaveFile(project, Pin(cfg, ""), "", false)
		} else {
			_, err = Write(project, cfg)
		}
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := os.ReadFile(File(project))
		var file struct {
			Summarizer struct{ Model json.RawMessage }
		}
		if err := json.Unmarshal(raw, &file); err != nil {
			t.Fatal(err)
		}
		if route := string(file.Summarizer.Model); route == "" || strings.Contains(route, "null") {
			t.Errorf("%s writes the summarizer's route as %s", how, route)
		}
		got, err := Load(project, "")
		if err != nil {
			t.Fatal(err)
		}
		sameValues(t, how, got, cfg)
	}
}

// A saved preset still spells them: it loads over the project file, whose
// summarizer can have a route with an effort and a reply ceiling.
func TestASavedPresetStillClearsWhatTheFilesSummarizerRouteHas(t *testing.T) {
	noEagentEnv(t)
	project := t.TempDir()
	writeConfig(t, project, `{"summarizer":{"mode":"dedicated","model":{"protocol":"openai-chat","base_url":"https://api.deepinfra.com/v1/openai","model":"zai-org/GLM-5.2","api_key_env":"DEEPINFRA_API_KEY","reasoning_effort":"high","max_tokens":5000}}}`)
	cfg := Defaults()
	cfg.Summarizer = r19Summarizer()
	if _, err := SaveBundle(project, "mine", "", cfg); err != nil {
		t.Fatal(err)
	}
	got, err := LoadBundle(project, "", "mine")
	if err != nil {
		t.Fatal(err)
	}
	sameValues(t, "a saved preset", got, cfg)
}

// The editor's ordinary save writes a route inside as its difference from
// the one below. One at another model or address is a route of its own
// and says so, as a route written whole does: it has no fallback of its
// own ("fallback": null). One that keeps the model below only changes
// fields of that route, and says nothing of the kind. A fallback the
// route does have is written as it is.
func TestADifferenceSaysWhichRouteIsOneOfItsOwn(t *testing.T) {
	const below = `{"route":{"model":"a","base_url":"https://one.example/v1","reasoning_effort":"high"}}`
	for _, c := range []struct{ name, want, fallback string }{
		{"another model", `{"route":{"model":"b","base_url":"https://one.example/v1"}}`, "null"},
		{"the same model, its effort cleared", `{"route":{"model":"a","base_url":"https://one.example/v1"}}`, ""},
		{"another model, with a fallback", `{"route":{"model":"b","base_url":"https://one.example/v1","fallback":{"model":"c"}}}`, `{"model":"c"}`},
	} {
		diff := diffObjects(json.RawMessage(below), json.RawMessage(c.want))
		route := object(diff["route"])
		if got := string(route["fallback"]); got != c.fallback || string(route["reasoning_effort"]) != "null" {
			t.Errorf("%s: written as %s; want its fallback as %q and its effort null", c.name, diff["route"], c.fallback)
		}
	}
}
