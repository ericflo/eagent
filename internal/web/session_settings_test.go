package web

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ericflo/eagent/internal/config"
	"github.com/ericflo/eagent/internal/event"
	"github.com/ericflo/eagent/internal/harness"
	"github.com/ericflo/eagent/internal/protocol/control"
	"github.com/ericflo/eagent/internal/runtimecontrol"
	"github.com/ericflo/eagent/internal/store"
)

func hostLiveSession(t *testing.T, s *Server, project string) store.Info {
	t.Helper()
	info := r11Session(t, project)
	s.resuming.Lock()
	err := s.host(info.Path, harness.Options{Project: project, Interactive: true}, "", "", false)
	s.resuming.Unlock()
	if err != nil {
		t.Fatalf("host live session: %v", err)
	}
	t.Cleanup(func() {
		s.Shutdown(5 * time.Second)
	})
	// Wait for the runtimecontrol heartbeat to become available.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if st, err := runtimecontrol.ReadStatus(project, info.ID); err == nil && st.AvailableUntil.After(time.Now()) {
			return info
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("runtimecontrol status never became available")
	return info
}

func writeProjectConfig(t *testing.T, project string, body map[string]any) {
	t.Helper()
	dir := filepath.Join(project, ".agents", "eagent")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.MarshalIndent(body, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), append(raw, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func doWebJSON(t *testing.T, s *Server, method, path string, body any, withToken bool) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, "http://127.0.0.1:7331"+path, &buf)
	req.Host = "127.0.0.1:7331"
	req.RemoteAddr = "127.0.0.1:54321"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if withToken {
		req.Header.Set("X-Eagent-Token", s.token)
	}
	rec := httptest.NewRecorder()
	s.loopbackOnly(s.Handler()).ServeHTTP(rec, req)
	return rec
}

func TestSessionLiveSettingsGetAndPut(t *testing.T) {
	t.Setenv("EAGENT_FINALECHAT", "off")
	t.Setenv("TOGETHER_API_KEY", "test-together")
	t.Setenv("OPENAI_API_KEY", "test-openai")
	t.Setenv("ANTHROPIC_API_KEY", "")
	oldProbe := config.SetLiveProbe(func(context.Context, config.Provider) ([]config.Model, error) {
		return nil, nil
	})
	t.Cleanup(func() { config.SetLiveProbe(oldProbe) })

	s, project := newTestServer(t)
	writeProjectConfig(t, project, map[string]any{"preset": "glm"})
	info := hostLiveSession(t, s, project)

	// 1. GET returns live settings with generation, version, values, configs.
	rec := doWebJSON(t, s, http.MethodGet, "/api/sessions/"+info.ID+"/settings", nil, false)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET settings: %d %s", rec.Code, rec.Body.String())
	}
	var view sessionSettingsView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if !view.Available || !view.Alive || !view.Hosted || view.Values == nil {
		t.Fatalf("unexpected settings view: %+v", view)
	}
	if view.Values.Config != "glm" {
		t.Fatalf("config = %q, want glm", view.Values.Config)
	}

	// 2. Guard rejects PUT without X-Eagent-Token.
	rec = doWebJSON(t, s, http.MethodPut, "/api/sessions/"+info.ID+"/settings", putSessionSettingsBody{
		Generation:      view.Generation,
		ExpectedVersion: view.Version,
		Edits:           []control.Edit{{Op: "set", Key: "/tick_seconds", Value: 45}},
	}, false)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unguarded PUT: %d, want 403", rec.Code)
	}

	// 3. Apply live route switch + timer updates.
	rec = doWebJSON(t, s, http.MethodPut, "/api/sessions/"+info.ID+"/settings", putSessionSettingsBody{
		Generation:      view.Generation,
		ExpectedVersion: view.Version,
		Edits: []control.Edit{
			{Op: "set", Key: "/config", Value: "openai-high"},
			{Op: "set", Key: "/tick_seconds", Value: 45},
			{Op: "set", Key: "/quiet_seconds", Value: 600},
		},
	}, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT settings: %d %s", rec.Code, rec.Body.String())
	}
	var putResp struct {
		Status   string              `json:"status"`
		Message  string              `json:"message"`
		Settings sessionSettingsView `json:"settings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &putResp); err != nil {
		t.Fatal(err)
	}
	if putResp.Status != "succeeded" {
		t.Fatalf("status = %q, want succeeded", putResp.Status)
	}
	if putResp.Settings.Values.TickSeconds != 45 || putResp.Settings.Values.QuietSeconds != 600 {
		t.Fatalf("timers not updated: %+v", putResp.Settings.Values)
	}
	if got := putResp.Settings.Values.Routes[runtimecontrol.RouteEagent]; got.Provider != "openai" || got.Model != "gpt-6-astra" {
		t.Fatalf("route = %+v, want openai gpt-6-astra", got)
	}

	// Verify session log recorded settings.changed and route events.
	evs, err := store.Read(info.Path)
	if err != nil {
		t.Fatal(err)
	}
	sawChanged, sawRoute := false, false
	for _, ev := range evs {
		if ev.Type == runtimecontrol.EventType {
			sawChanged = true
		}
		if ev.Type == event.Route {
			var rd event.RouteData
			if ev.Decode(&rd) == nil && rd.Model == "gpt-6-astra" {
				sawRoute = true
			}
		}
	}
	if !sawChanged || !sawRoute {
		t.Fatalf("expected settings.changed (%v) and route (%v) events in log", sawChanged, sawRoute)
	}

	// 4. Stale version returns 409 conflict with fresh settings.
	rec = doWebJSON(t, s, http.MethodPut, "/api/sessions/"+info.ID+"/settings", putSessionSettingsBody{
		Generation:      view.Generation,
		ExpectedVersion: view.Version, // stale!
		Edits:           []control.Edit{{Op: "set", Key: "/tick_seconds", Value: 50}},
	}, true)
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale PUT: %d %s, want 409", rec.Code, rec.Body.String())
	}

	// 5. Missing API key provider is rejected with 422.
	rec = doWebJSON(t, s, http.MethodPut, "/api/sessions/"+info.ID+"/settings", putSessionSettingsBody{
		Generation:      putResp.Settings.Generation,
		ExpectedVersion: putResp.Settings.Version,
		Edits:           []control.Edit{{Op: "set", Key: "/config", Value: "anthropic-high"}},
	}, true)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unkeyed provider PUT: %d %s, want 422", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "ANTHROPIC_API_KEY") {
		t.Fatalf("expected ANTHROPIC_API_KEY in refusal, got %s", rec.Body.String())
	}

	// 6. Save running session as a reusable preset without altering config.json.
	rec = doWebJSON(t, s, http.MethodPut, "/api/sessions/"+info.ID+"/settings", putSessionSettingsBody{
		Generation:      putResp.Settings.Generation,
		ExpectedVersion: putResp.Settings.Version,
		Edits:           []control.Edit{{Op: "set", Key: "/save_preset", Value: "session-snap"}},
	}, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("save preset PUT: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(config.BundlesDir(project), "session-snap.json")); err != nil {
		t.Fatalf("expected bundle file to exist: %v", err)
	}
	rawCfg, err := os.ReadFile(config.File(project))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawCfg), `"glm"`) {
		t.Fatalf("project config.json was altered unexpectedly: %s", rawCfg)
	}
}

func TestSessionReloadNonDestructive(t *testing.T) {
	t.Setenv("EAGENT_FINALECHAT", "off")
	t.Setenv("TOGETHER_API_KEY", "test-together")
	t.Setenv("OPENAI_API_KEY", "test-openai")
	oldProbe := config.SetLiveProbe(func(context.Context, config.Provider) ([]config.Model, error) {
		return nil, nil
	})
	t.Cleanup(func() { config.SetLiveProbe(oldProbe) })

	s, project := newTestServer(t)
	writeProjectConfig(t, project, map[string]any{"preset": "glm", "tick_seconds": 30})
	info := hostLiveSession(t, s, project)

	rec := doWebJSON(t, s, http.MethodGet, "/api/sessions/"+info.ID+"/settings", nil, false)
	var before sessionSettingsView
	if err := json.Unmarshal(rec.Body.Bytes(), &before); err != nil {
		t.Fatal(err)
	}

	// 1. Broken config.json fails preflight with 422 without detaching the running session.
	if err := os.WriteFile(config.File(project), []byte("{invalid json"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec = doWebJSON(t, s, http.MethodPost, "/api/sessions/"+info.ID+"/reload", map[string]any{}, true)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("reload with broken config: %d %s, want 422", rec.Code, rec.Body.String())
	}
	if !s.Hosted(info.ID) {
		t.Fatal("failed preflight detached the running session")
	}
	rec = doWebJSON(t, s, http.MethodGet, "/api/sessions/"+info.ID+"/settings", nil, false)
	var stillBefore sessionSettingsView
	_ = json.Unmarshal(rec.Body.Bytes(), &stillBefore)
	if stillBefore.Generation != before.Generation {
		t.Fatalf("generation changed on failed preflight: %q -> %q", before.Generation, stillBefore.Generation)
	}

	// 2. Write a valid updated config and reload the running session.
	writeProjectConfig(t, project, map[string]any{"preset": "openai-high", "tick_seconds": 77})
	rec = doWebJSON(t, s, http.MethodPost, "/api/sessions/"+info.ID+"/reload", map[string]any{}, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST reload: %d %s", rec.Code, rec.Body.String())
	}
	if !s.Hosted(info.ID) {
		t.Fatal("session is no longer hosted after reload")
	}

	// Wait briefly for the new generation's heartbeat.
	var after sessionSettingsView
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rec = doWebJSON(t, s, http.MethodGet, "/api/sessions/"+info.ID+"/settings", nil, false)
		_ = json.Unmarshal(rec.Body.Bytes(), &after)
		if after.Available && after.Generation != before.Generation {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !after.Available || after.Generation == before.Generation {
		t.Fatalf("expected new generation after reload; before=%q after=%+v", before.Generation, after)
	}
	if after.Values.TickSeconds != 77 {
		t.Fatalf("tick_seconds = %d, want 77", after.Values.TickSeconds)
	}
	if got := after.Values.Routes[runtimecontrol.RouteEagent]; got.Model != "gpt-6-astra" {
		t.Fatalf("reloaded model = %+v, want gpt-6-astra", got)
	}

	// Verify log recorded session.end (reloaded) followed by session.resume and no relay.end.
	evs, err := store.Read(info.Path)
	if err != nil {
		t.Fatal(err)
	}
	sawReloadEnd, sawResume := false, false
	for _, ev := range evs {
		if ev.Type == event.SessionEnd {
			var d event.SessionEndData
			if ev.Decode(&d) == nil && d.Reason == "reloaded" {
				sawReloadEnd = true
			}
		}
		if ev.Type == event.SessionResume && sawReloadEnd {
			sawResume = true
		}
		if ev.Type == event.RelayEnd {
			t.Fatal("reload unexpectedly recorded relay.end")
		}
	}
	if !sawReloadEnd || !sawResume {
		t.Fatalf("expected session.end(reloaded)=%v followed by session.resume=%v", sawReloadEnd, sawResume)
	}

	// 3. use_project: true overrides server --preset flag.
	s.Preset = "glm"
	writeProjectConfig(t, project, map[string]any{"preset": "openai-low", "tick_seconds": 55})
	rec = doWebJSON(t, s, http.MethodPost, "/api/sessions/"+info.ID+"/reload", map[string]any{"use_project": true}, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST reload use_project: %d %s", rec.Code, rec.Body.String())
	}
	var afterProj sessionSettingsView
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rec = doWebJSON(t, s, http.MethodGet, "/api/sessions/"+info.ID+"/settings", nil, false)
		_ = json.Unmarshal(rec.Body.Bytes(), &afterProj)
		if afterProj.Available && afterProj.Generation != after.Generation {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if afterProj.Values == nil || afterProj.Values.TickSeconds != 55 || afterProj.Values.Routes[runtimecontrol.RouteEagent].Model != "gpt-6.1-sol" {
		t.Fatalf("use_project reload did not pick up project file: %+v", afterProj.Values)
	}

	// 4. Stopped session returns 409.
	stopped := r11Session(t, project)
	rec = doWebJSON(t, s, http.MethodPost, "/api/sessions/"+stopped.ID+"/reload", map[string]any{}, true)
	if rec.Code != http.StatusConflict {
		t.Fatalf("reload stopped session: %d %s, want 409", rec.Code, rec.Body.String())
	}

	// 5. External running session (lock held elsewhere, not hosted in Server) returns 409.
	extLock, _, err := store.Open(stopped.Path, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer extLock.Close()
	rec = doWebJSON(t, s, http.MethodPost, "/api/sessions/"+stopped.ID+"/reload", map[string]any{}, true)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "another process") {
		t.Fatalf("reload external session: %d %s, want 409 mentioning another process", rec.Code, rec.Body.String())
	}
}

// TestBrowserSessionLiveSettingsAndReload exercises the live session Settings
// tab, toolbar Reload button, and #/config running-sessions reload modal in
// real Chromium when EAGENT_PLAYWRIGHT_MODULE is set.
func TestBrowserSessionLiveSettingsAndReload(t *testing.T) {
	module := os.Getenv("EAGENT_PLAYWRIGHT_MODULE")
	if module == "" {
		t.Skip("set EAGENT_PLAYWRIGHT_MODULE to run the browser test")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	t.Setenv("EAGENT_FINALECHAT", "off")
	t.Setenv("TOGETHER_API_KEY", "test-together")
	t.Setenv("OPENAI_API_KEY", "test-openai")
	oldProbe := config.SetLiveProbe(func(context.Context, config.Provider) ([]config.Model, error) {
		return nil, nil
	})
	t.Cleanup(func() { config.SetLiveProbe(oldProbe) })

	oldTick := streamStatusEvery
	streamStatusEvery = 150 * time.Millisecond
	t.Cleanup(func() { streamStatusEvery = oldTick })

	s, project := newTestServer(t)
	writeProjectConfig(t, project, map[string]any{"preset": "glm", "tick_seconds": 30})
	info := hostLiveSession(t, s, project)

	srv := httptest.NewServer(s.loopbackOnly(s.Handler()))
	defer srv.Close()

	cmd := exec.Command("node", filepath.Join("testdata", "session-settings-browser.mjs"), srv.URL, info.ID)
	cmd.Env = append(os.Environ(), "EAGENT_PLAYWRIGHT_MODULE="+module)
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("browser test failed: %v\nstdout:\n%s\nstderr:\n%s", err, out.String(), stderr.String())
	}
	sc := bufio.NewScanner(&out)
	var lines []string
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	if len(lines) == 0 || lines[len(lines)-1] != "ok" {
		t.Fatalf("unexpected output: %v\nstderr:\n%s", lines, stderr.String())
	}
}
