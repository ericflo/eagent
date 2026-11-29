package harness

// The nineteenth review, findings 2 and 3: what the session's end records
// of messages to an agent that was stopped.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ericflo/eagent/internal/event"
	"github.com/ericflo/eagent/internal/state"
	"github.com/ericflo/eagent/internal/store"
)

// Finding 2. A message held for the end of Claude's turn is being handed
// over when Claude is stopped, a new Claude is started under the name, and
// the user quits. The hand-over ends after the loop has: the message is
// taken back from where it waited and recorded as not sent, dated at the
// running agent's last news like every outcome written then. (It was dated
// at the moment of writing, which moved the running agent's last news past
// whatever it wrote after the loop closed: a resume that goes by that time
// took those turns as read.)
func TestAMessageTakenBackAsTheSessionEndsLeavesTheRunningAgentsLastNewsAlone(t *testing.T) {
	rt, seat, g, done, id, _ := r18Typing(t, "after_turn")
	// The hand-over has not written the message yet.
	spool := seat.spool()
	list, err := os.ReadDir(spool)
	if err != nil || len(list) != 1 {
		t.Fatalf("setup: the spool holds %v (%v), want the one message", list, err)
	}
	if err := os.Remove(filepath.Join(spool, list[0].Name())); err != nil {
		t.Fatal(err)
	}
	r18StopThenStart(t, rt, g, "start")
	rt.sync(func() { rt.beginShutdown("quit", 0) })
	waitFor(t, "the loop's end", func() bool { return !rt.enqueue(func() {}) })
	time.Sleep(2 * time.Millisecond) // what follows is dated after the loop's end
	closed := time.Now()
	if err := os.WriteFile(filepath.Join(spool, fmt.Sprintf("%d-%s.txt", time.Now().UnixNano(), id)), []byte("then run the linter"), 0o644); err != nil {
		t.Fatal(err)
	}
	close(seat.release)
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the session did not end")
	}
	evs, err := store.Read(rt.sess.Path)
	if err != nil {
		t.Fatal(err)
	}
	st := state.Replay(evs)
	rel := st.Relays["claude"]
	if rel == nil || rel.Ended || rel.State == "exited" {
		t.Fatalf("setup: no agent runs under the name at the session's end: %+v", rel)
	}
	if o := st.SendOutcome(id); o != state.SendNotSent {
		t.Fatalf("the record says of the message: %q, want %q (taken back)", o, state.SendNotSent)
	}
	if left, _ := os.ReadDir(spool); len(left) != 0 {
		t.Errorf("the message is still where the running agent's hook reads")
	}
	if rel.LastEventAt.After(closed) {
		t.Errorf("the running agent's last news is dated %v after the loop closed: a resume would take what it wrote since as read", rel.LastEventAt.Sub(closed))
	}
}

// Finding 3. Claude was typed a message it has not yet shown, and is being
// restarted, when it is stopped (relay_control stop, or Stop session). A
// stop leaves what the stopped agent was typed for the start under way to
// settle. That start is still not up when the session's end stops waiting
// for starts, so it settles nothing: the session's end does, and the
// record says the message's arrival is unconfirmed. (Nothing was recorded.
// The message stayed "waiting" on an agent that is stopped, for good: no
// resume looks at a stopped agent again, the phone kept showing it as
// sent, and eagent was refused when it tried to send it again.)
func TestAMessageToAnAgentStoppedDuringAStartThatNeverEndsHasAnOutcomeWhenTheSessionEnds(t *testing.T) {
	for _, how := range []string{"relay_control stop", "Stop session"} {
		t.Run(how, func(t *testing.T) {
			setFor(t, &relayOpsGrace, 10*time.Millisecond)
			seat := newK2FeedSeat(t)
			g := useGatedLaunches(t, []relaySeat{seat, newFakeSeat("two")}, nil)
			t.Setenv("EAGENT_TEST_KEY", "x")
			relayAgentHomes(t)
			rt, err := New(testConfig("http://127.0.0.1:1"), Options{Project: t.TempDir(), Relay: "claude", Interactive: true}, &fakeUI{input: make(chan string, 16)})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			t.Cleanup(cancel)
			done := make(chan int, 1)
			go func() { done <- rt.Run(ctx) }()
			rt.sync(func() { rt.st.Relays["claude"].State = "idle" })
			_, id := k2Forward(t, rt, seat, "run the tests", "queue")
			rt.sync(func() {
				if err := rt.restartRelayWith(rt.st.Relays["claude"], relayPick{"opus", ""}); err != nil {
					t.Errorf("restart: %v", err)
				}
			})
			seat.waitGone(t)
			seat.end()
			g.waitEntered(t) // the start is under way, and stays so
			if how == "Stop session" {
				rt.sync(func() { rt.stopSession("stopped from the app") })
			} else {
				recv(t, relayToolAsync(rt, map[string]any{"action": "stop"}), "the stop")
				rt.sync(func() { rt.beginShutdown("quit", 0) })
			}
			select {
			case <-done:
			case <-time.After(20 * time.Second):
				t.Fatal("the session did not end")
			}
			g.release <- struct{}{} // the start ends after the session has
			evs, err := store.Read(rt.sess.Path)
			if err != nil {
				t.Fatal(err)
			}
			st := state.Replay(evs)
			if rel := st.Relays["claude"]; rel == nil || !rel.Ended {
				t.Fatalf("setup: the agent is not stopped on the record: %+v", rel)
			}
			if o := st.SendOutcome(id); o != state.SendUnconfirmed {
				t.Errorf("the record a resume reads says of the message: %q, want %q", o, state.SendUnconfirmed)
			}
			var n int
			var ended bool
			for _, ev := range evs {
				var d event.RelayDeliveredData
				switch {
				case ev.Type == event.SessionEnd:
					ended = true
				case ev.Type == event.RelayDelivered && ev.Decode(&d) == nil && d.ID == id:
					if n++; ended {
						t.Errorf("its outcome was written after the session's end")
					}
				}
			}
			if n > 1 {
				t.Errorf("%d outcomes recorded for the message, want one", n)
			}
		})
	}
}
