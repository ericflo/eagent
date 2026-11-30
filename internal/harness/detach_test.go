package harness

import (
	"context"
	"testing"
	"time"

	"github.com/ericflo/eagent/internal/event"
	"github.com/ericflo/eagent/internal/relay"
	"github.com/ericflo/eagent/internal/store"
)

// Detach ends the harness run cleanly with the given reason without killing
// any running coding agent, so a resumed run can reattach to it.
func TestDetachClosesRelaysWithoutKillingAgents(t *testing.T) {
	t.Setenv("EAGENT_TEST_KEY", "test")
	project := t.TempDir()
	seat := newFakeSeat("done")
	oldAttach := attachRelay
	attachRelay = func(relay.Spec, string, string, string, string, time.Time) (relaySeat, error) {
		return seat, nil
	}
	t.Cleanup(func() { attachRelay = oldAttach })

	sess, err := store.Create(store.Root(project), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range []event.Event{
		event.New(event.SessionStart, event.ActorHarness, event.SessionStartData{Session: sess.ID, Cwd: project}),
		event.New(event.RelayStart, event.ActorHarness, event.RelayStartData{
			Name: "codex", Profile: "codex", Agent: "codex", Host: "tmux", Target: "eagent-test", Dir: project,
		}),
	} {
		if _, err := sess.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
	sessPath := sess.Path
	_ = sess.Close()

	cfg := testConfig("http://127.0.0.1:1")
	ui := &fakeUI{}
	rt, err := Resume(cfg, Options{Project: project, Interactive: true}, ui, sessPath)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int, 1)
	go func() { done <- rt.Run(ctx) }()

	// Wait until the loop is running and accepts Detach.
	if !rt.Detach("reloaded") {
		t.Fatal("Detach returned false on a running session")
	}
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runtime did not finish after Detach")
	}
	if rt.Detach("reloaded") {
		t.Fatal("second Detach returned true after shutdown")
	}

	seat.mu.Lock()
	killed, closed := seat.killed, seat.closed
	seat.mu.Unlock()
	if killed {
		t.Fatal("Detach killed the coding agent seat; it must leave the agent running")
	}
	if !closed {
		t.Fatal("Detach did not close the seat watcher")
	}
	if got := rt.State().EndReason; got != "reloaded" {
		t.Fatalf("EndReason = %q, want %q", got, "reloaded")
	}
	evs, err := store.Read(sessPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		if ev.Type == event.RelayEnd {
			t.Fatalf("Detach recorded relay.end (%v); the agent should stay active for reattach", ev.Data)
		}
	}
}
