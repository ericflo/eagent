package web

import (
	"context"
	"testing"
	"time"

	"github.com/ericflo/eagent/internal/integration"
)

// A session the phone starts on a picked configuration runs on it.
func TestPhoneStartRunsOnThePickedConfiguration(t *testing.T) {
	s, project := newTestServer(t)
	t.Cleanup(func() { s.Shutdown(5 * time.Second) })
	own, other := k15Project(t, project)
	started, err := s.startFromPhone(context.Background(), project, integration.SessionRequest{Prompt: "hello", Config: "bundle:other"})
	if err != nil || !s.isHosted(started.ID) {
		t.Fatalf("start: %+v %v", started, err)
	}
	k15Calls(t, other, own, "the session started on the picked configuration")
}

// One it starts with none picked runs on the server's own, and one it asks
// for on a configuration that is not there does not start.
func TestPhoneStartWithNoPickRunsOnTheServersOwn(t *testing.T) {
	s, project := newTestServer(t)
	t.Cleanup(func() { s.Shutdown(5 * time.Second) })
	own, other := k15Project(t, project)
	if started, err := s.startFromPhone(context.Background(), project, integration.SessionRequest{Prompt: "hello", Config: "bundle:nope"}); err == nil {
		t.Fatalf("a session started on a configuration that is not there: %+v", started)
	}
	started, err := s.startFromPhone(context.Background(), project, integration.SessionRequest{Prompt: "hello"})
	if err != nil || !s.isHosted(started.ID) {
		t.Fatalf("start: %+v %v", started, err)
	}
	k15Calls(t, own, other, "the session started with none picked")
}
