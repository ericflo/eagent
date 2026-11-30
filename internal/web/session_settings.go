package web

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/ericflo/eagent/internal/config"
	"github.com/ericflo/eagent/internal/harness"
	"github.com/ericflo/eagent/internal/prompts"
	"github.com/ericflo/eagent/internal/protocol/artifact"
	"github.com/ericflo/eagent/internal/protocol/control"
	"github.com/ericflo/eagent/internal/relay"
	"github.com/ericflo/eagent/internal/runtimecontrol"
	"github.com/ericflo/eagent/internal/settings"
	"github.com/ericflo/eagent/internal/store"
)

// sessionSettingsView describes a session's live runtime settings (when
// available via runtimecontrol) alongside the project configuration that a
// non-destructive reload would apply.
type sessionSettingsView struct {
	SessionID  string                      `json:"session_id"`
	Alive      bool                        `json:"alive"`
	Hosted     bool                        `json:"hosted"`
	Available  bool                        `json:"available"`
	Reason     string                      `json:"reason,omitempty"`
	Generation string                      `json:"generation,omitempty"`
	Version    string                      `json:"version,omitempty"`
	Values     *runtimecontrol.Values      `json:"values,omitempty"`
	Configs    []control.Suggestion        `json:"configs,omitempty"`
	Relays     map[string]sessionRelayMeta `json:"relays,omitempty"`
	Project    sessionProjectSummary       `json:"project"`
}

type sessionRelayMeta struct {
	Name    string        `json:"name"`
	Agent   string        `json:"agent"`
	Who     string        `json:"who"`
	Models  []modelChoice `json:"models"`
	Efforts []string      `json:"efforts"`
}

type sessionProjectSummary struct {
	Config       string `json:"config,omitempty"`
	Model        string `json:"model,omitempty"`
	Provider     string `json:"provider,omitempty"`
	Effort       string `json:"effort,omitempty"`
	Summarizer   string `json:"summarizer,omitempty"`
	ServerFlags  bool   `json:"server_flags,omitempty"`
	ServerPreset string `json:"server_preset,omitempty"`
	ServerBundle string `json:"server_bundle,omitempty"`
	LoadError    string `json:"load_error,omitempty"`
}

type putSessionSettingsBody struct {
	Generation      string         `json:"generation"`
	ExpectedVersion string         `json:"expected_version"`
	Edits           []control.Edit `json:"edits"`
}

func (s *Server) buildSessionSettings(info store.Info) sessionSettingsView {
	hosted := s.isHosted(info.ID)
	isAlive := hosted || alive(info.Path)
	out := sessionSettingsView{
		SessionID: info.ID,
		Alive:     isAlive,
		Hosted:    hosted,
		Project:   s.projectSummary(),
	}
	status, err := runtimecontrol.ReadStatus(s.Project, info.ID)
	if err != nil || !status.AvailableUntil.After(time.Now()) {
		if !isAlive {
			out.Reason = "This session is not running. Resume it to start on the current project configuration."
		} else {
			out.Reason = "Live settings are unavailable for this session right now."
		}
		return out
	}
	view, err := runtimecontrol.View(s.Project, info.ID, status.Generation, status.Values, true)
	if err != nil {
		out.Reason = err.Error()
		return out
	}
	vals := status.Values
	_, hasSummarizer := vals.Routes[runtimecontrol.RouteSummarizer]
	configs := settings.SessionConfigSuggestions(s.Project, hasSummarizer)
	if vals.Config == "" {
		for _, c := range configs {
			if len(c.Implies) > 0 && impliedByValues(c.Implies, view.Snapshot.Effective) {
				vals.Config = c.Value
				break
			}
		}
	}
	relaysMeta := map[string]sessionRelayMeta{}
	names := make([]string, 0, len(vals.Relays))
	for name := range vals.Relays {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		rt := vals.Relays[name]
		models := []modelChoice{}
		for _, m := range relay.AgentModels(rt.Agent, s.Project) {
			models = append(models, modelChoice{ID: m.ID, Label: m.Label, Detail: m.Detail})
		}
		efforts := relay.AgentEfforts(rt.Agent)
		if efforts == nil {
			efforts = []string{}
		}
		relaysMeta[name] = sessionRelayMeta{
			Name:    name,
			Agent:   rt.Agent,
			Who:     relay.AgentName(rt.Agent),
			Models:  models,
			Efforts: efforts,
		}
	}
	out.Available = true
	out.Generation = status.Generation
	out.Version = view.Snapshot.Version
	out.Values = &vals
	out.Configs = configs
	out.Relays = relaysMeta
	return out
}

func (s *Server) projectSummary() sessionProjectSummary {
	res := config.Resolve(s.Project, s.Preset, s.Bundle)
	sum := sessionProjectSummary{
		Model:        res.Effective.Model.Model,
		Effort:       res.Effective.Model.ReasoningEffort,
		Summarizer:   res.Effective.Summarizer.Mode,
		ServerFlags:  s.Preset != "" || s.Bundle != "",
		ServerPreset: s.Preset,
		ServerBundle: s.Bundle,
		LoadError:    res.LoadError,
	}
	if res.Active.Name != "" {
		if res.Active.Kind == "bundle" {
			sum.Config = "bundle:" + res.Active.Name
		} else {
			sum.Config = res.Active.Name
		}
	}
	if pr, ok := config.ProviderForURLFor(s.Project, res.Effective.Model.BaseURL); ok {
		sum.Provider = cmp.Or(pr.Label, pr.ID)
	}
	return sum
}

func impliedByValues(implies, values map[string]any) bool {
	for k, v := range implies {
		if values[k] != v {
			return false
		}
	}
	return true
}

func (s *Server) getSessionSettings(w http.ResponseWriter, r *http.Request) {
	info, err := s.resolve(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, s.buildSessionSettings(info))
}

func (s *Server) putSessionSettings(w http.ResponseWriter, r *http.Request) {
	info, err := s.resolve(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var b putSessionSettingsBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&b); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("bad request: %w", err))
		return
	}
	if b.Generation == "" || b.ExpectedVersion == "" {
		writeErr(w, http.StatusBadRequest, errors.New("generation and expected_version are required"))
		return
	}
	if len(b.Edits) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("at least one edit is required"))
		return
	}
	grant, err := runtimecontrol.Grant(s.Project, info.ID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// Stop is handled by POST /api/sessions/{id}/stop; this route only applies settings.
	grant = runtimecontrol.WithoutStop(grant)
	proposal := control.Proposal{
		Operation:       "settings.apply",
		SchemaVersion:   runtimecontrol.Schema,
		Generation:      b.Generation,
		ExpectedVersion: b.ExpectedVersion,
		Edits:           b.Edits,
	}
	raw, err := json.Marshal(proposal)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	req := runtimecontrol.Request{
		ID:       "web-" + newToken(),
		UserID:   "web",
		Digest:   artifact.Digest(raw),
		Expires:  time.Now().Add(5 * time.Second),
		Grant:    grant,
		Proposal: proposal,
	}
	outcome, err := runtimecontrol.Deliver(r.Context(), s.Project, info.ID, req, false)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	msg, _ := outcome.Result["message"].(string)
	wantVersion, _ := outcome.Result["version"].(string)
	fresh := s.buildSessionSettings(info)
	if outcome.Status == "succeeded" && wantVersion != "" && fresh.Version != wantVersion {
		// Controller writes the outcome just before its updated status
		// heartbeat; wait briefly so the returned snapshot has the new values
		// and version.
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) && fresh.Version != wantVersion {
			time.Sleep(5 * time.Millisecond)
			fresh = s.buildSessionSettings(info)
		}
	}
	switch outcome.Status {
	case "succeeded":
		s.logf("web: live settings applied to session %s", info.ID)
		writeJSON(w, map[string]any{
			"status":   outcome.Status,
			"message":  cmp.Or(msg, "Applied to this session."),
			"result":   outcome.Result,
			"settings": fresh,
		})
	case "conflicted":
		writeJSONStatus(w, http.StatusConflict, map[string]any{
			"error":    cmp.Or(msg, "The session settings changed; reload and try again."),
			"status":   outcome.Status,
			"settings": fresh,
		})
	case "rejected":
		writeJSONStatus(w, http.StatusUnprocessableEntity, map[string]any{
			"error":    cmp.Or(msg, "The session rejected this settings change."),
			"status":   outcome.Status,
			"settings": fresh,
		})
	case "expired":
		writeJSONStatus(w, http.StatusGatewayTimeout, map[string]any{
			"error":    cmp.Or(msg, "The settings change expired before the session applied it."),
			"status":   outcome.Status,
			"settings": fresh,
		})
	default:
		writeJSONStatus(w, http.StatusBadGateway, map[string]any{
			"error":    cmp.Or(msg, "The session did not acknowledge this settings change."),
			"status":   outcome.Status,
			"settings": fresh,
		})
	}
}

// preflightReloadConfig validates that the target configuration can start a
// resumed session before detaching a running one.
func (s *Server) preflightReloadConfig(bundle, preset string) (config.Config, error) {
	cfg, err := s.loadConfig(bundle, preset)
	if err != nil {
		return config.Config{}, err
	}
	if _, err := prompts.Load(s.Project); err != nil {
		return config.Config{}, fmt.Errorf("prompts: %w", err)
	}
	if _, err := cfg.Model.Routes(); err != nil {
		return config.Config{}, fmt.Errorf("model: %w", err)
	}
	if cfg.Summarizer.Mode == config.SummarizerDedicated {
		if _, err := cfg.Summarizer.Route(cfg.Model).Routes(); err != nil {
			return config.Config{}, fmt.Errorf("summarizer: %w", err)
		}
	}
	return cfg, nil
}

// postReload cleanly detaches a hosted session without stopping its coding
// agents, then resumes it on the latest configuration so it reattaches to
// those agents with the new settings, prompts and model routes in force.
func (s *Server) postReload(w http.ResponseWriter, r *http.Request) {
	info, err := s.resolve(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var b messageBody
	if r.ContentLength != 0 {
		if b, err = readBody(r); err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("bad request: %w", err))
			return
		}
	}
	bundle, preset := b.Config, b.Preset
	if b.UseProject {
		bundle, preset = "-", "-"
	}
	cfg, err := s.preflightReloadConfig(bundle, preset)
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err)
		return
	}
	s.mu.Lock()
	h := s.running[info.ID]
	s.mu.Unlock()
	if h == nil {
		if alive(info.Path) {
			writeErr(w, http.StatusConflict, errors.New("this session is running in another process and cannot be reloaded from the web server"))
			return
		}
		writeErr(w, http.StatusConflict, errors.New("session is not running"))
		return
	}
	var oldGen string
	if st, err := runtimecontrol.ReadStatus(s.Project, info.ID); err == nil {
		oldGen = st.Generation
	}
	if h.rt != nil {
		if !h.rt.Detach("reloaded") {
			writeErr(w, http.StatusConflict, errEnding)
			return
		}
	} else {
		h.cancel()
	}
	// Finish waiting and resuming even if the HTTP client disconnects, so we
	// never leave a session detached after starting a reload.
	<-h.done
	s.resuming.Lock()
	if s.stopping {
		s.resuming.Unlock()
		writeErr(w, http.StatusServiceUnavailable, errStopping)
		return
	}
	if !s.isHosted(info.ID) && !alive(info.Path) {
		if err := s.host(info.Path, harness.Options{Project: s.Project, Interactive: true, Verbose: s.Verbose}, bundle, preset, h.mirror); err != nil {
			s.resuming.Unlock()
			writeErr(w, deliverCode(err), err)
			return
		}
	}
	s.resuming.Unlock()
	// Wait briefly for the resumed session's fresh runtimecontrol heartbeat so
	// an immediate GET /settings sees the new generation.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if st, err := runtimecontrol.ReadStatus(s.Project, info.ID); err == nil && st.AvailableUntil.After(time.Now()) && st.Generation != oldGen {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	s.logf("web: reloaded session %s", info.ID)
	writeJSON(w, map[string]any{"ok": true, "id": info.ID, "models": map[string]string{"eagent": cfg.Model.Model}})
}
