package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ericflo/eagent/internal/config"
	"github.com/ericflo/eagent/internal/protocol/artifact"
)

// The configuration picked for eagent itself travels with the start to the
// host; left alone, none does; one the project does not offer is refused
// before anything starts.
func TestSessionStartCarriesThePickedConfiguration(t *testing.T) {
	t.Setenv("EAGENT_FINALECHAT", "")
	s, g, _ := routeFixture(t, func(w http.ResponseWriter, r *http.Request) { t.Error("no provider call expected") })
	bundle := config.BundlePath(s.Project, "work")
	if err := os.MkdirAll(filepath.Dir(bundle), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bundle, []byte(`{"description":"saved"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var got *SessionRequest
	restore := SetSessionStarter(func(_ context.Context, _ string, req SessionRequest) (SessionStart, error) {
		got = &req
		return SessionStart{ID: "1788000000078", Host: "in_process", Interactive: true}, nil
	}, func(project string) (config.Config, error) { return config.LoadBundle(project, "", "") })
	defer restore()
	for _, pick := range []string{"anthropic-med", "bundle:work", ""} {
		q := sessionStartCommand(t, s, g, "go")
		if pick != "" {
			q.Proposal.Parameters["config"] = pick
		}
		raw, _ := json.Marshal(q.Proposal)
		q.Digest = artifact.Digest(raw)
		got = nil
		res, err := executeCommand(context.Background(), s, g, q, false)
		if err != nil || res.Status != "succeeded" || got == nil || got.Config != pick || got.Prompt != "go" {
			t.Fatalf("pick %q: %s %v, the host was asked for %+v (%v)", pick, res.Status, res.Result, got, err)
		}
	}
	q := sessionStartCommand(t, s, g, "go")
	q.Proposal.Parameters["config"] = "bundle:nope"
	raw, _ := json.Marshal(q.Proposal)
	q.Digest = artifact.Digest(raw)
	got = nil
	res, err := executeCommand(context.Background(), s, g, q, false)
	if err != nil || res.Status != "rejected" || got != nil {
		t.Fatalf("a configuration the project does not offer: %s %v (the host ran: %v) %v", res.Status, res.Result, got != nil, err)
	}
}

// A batch process cannot start on a picked configuration (none is offered
// where one starts the sessions); asked to, it starts nothing and says so.
func TestDetachedStartRefusesAPickedConfiguration(t *testing.T) {
	previous := spawnCommand
	defer func() { spawnCommand = previous }()
	spawnCommand = func(string, SessionRequest, string) (*exec.Cmd, error) {
		t.Error("a process was started")
		return nil, os.ErrInvalid
	}
	_, err := spawnDetachedSession(context.Background(), t.TempDir(), SessionRequest{Prompt: "go", Config: "anthropic-med"})
	if err == nil || !strings.Contains(err.Error(), "anthropic-med") {
		t.Fatalf("err = %v", err)
	}
}
