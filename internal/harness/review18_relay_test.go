package harness

// The eighteenth review, finding 10: a message being typed into an agent
// that is stopped and then started again under the same name.

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ericflo/eagent/internal/event"
	"github.com/ericflo/eagent/internal/relay"
	"github.com/ericflo/eagent/internal/state"
	"github.com/ericflo/eagent/internal/store"
)

// r18Typing starts a session whose agent, Claude, is still taking a
// message of the user's (mode: "queue", or "after_turn" for one held for
// the end of its turn) when the test goes on: the typing ends when
// seat.release is closed. A second agent stands by for a start under the
// same name, whose launch, like the real one, first clears the spool
// under that name. It returns the message's id and where it is in the
// record.
func r18Typing(t *testing.T, mode string) (rt *Runtime, seat *r17HeldSeat, g *gatedLaunches, done chan int, id string, seq int64) {
	t.Helper()
	setFor(t, &oldSendSettle, 50*time.Millisecond)
	seat = &r17HeldSeat{fakeSeat: newFakeSeat("one"), entered: make(chan string, 1), release: make(chan struct{})}
	seat.spool = func() string { return filepath.Join(rt.sess.Path, "relays", "claude", "after_turn") }
	g = useGatedLaunches(t, []relaySeat{seat, newFakeSeat("two")}, nil)
	gated := launchRelay
	setFor(t, &launchRelay, func(spec relay.Spec, innerID string, resume bool) (relaySeat, relay.Started, error) {
		list, _ := os.ReadDir(spec.Spool)
		for _, e := range list {
			_ = os.Remove(filepath.Join(spec.Spool, e.Name()))
		}
		return gated(spec, innerID, resume)
	})
	t.Setenv("EAGENT_TEST_KEY", "x")
	relayAgentHomes(t)
	var err error
	rt, err = New(testConfig("http://127.0.0.1:1"), Options{Project: t.TempDir(), Relay: "claude", Interactive: true}, &fakeUI{input: make(chan string, 16)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	done = make(chan int, 1)
	ended := make(chan struct{})
	go func() { done <- rt.Run(ctx); close(ended) }()
	t.Cleanup(func() {
		// The session is over before its project folder is removed.
		cancel()
		select {
		case <-ended:
		case <-time.After(20 * time.Second):
			t.Error("the session did not stop")
		}
	})
	rt.sync(func() {
		rt.st.Relays["claude"].State = "working"
		d := event.UserMessageData{Text: "then run the linter", Delivery: mode}
		ev := rt.append(event.New(event.UserMessage, event.ActorUser, d))
		seq = ev.Seq
		if rel, _ := rt.routeUserMessage(d); rel != nil {
			rt.forwardUserMessage(rel, ev.Seq, d)
		}
	})
	select {
	case id = <-seat.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the message was never being typed")
	}
	return rt, seat, g, done, id, seq
}

// r18StopThenStart stops Claude and starts it again under its name: a
// restart, which continues its conversation, or a start of a new one.
func r18StopThenStart(t *testing.T, rt *Runtime, g *gatedLaunches, again string) {
	t.Helper()
	agent := func(what string, cond func(*state.Relay) bool) {
		t.Helper()
		waitFor(t, what, func() (ok bool) {
			rt.sync(func() { ok = cond(rt.st.Relays["claude"]) })
			return ok
		})
	}
	tool := func(name string, args map[string]any) <-chan string {
		out := make(chan string, 1)
		go func() {
			text, _ := rt.relayTool(name, argStr(args), argNum(args), argList(args), false)
			out <- text
		}()
		return out
	}
	recv(t, tool("relay_control", map[string]any{"action": "stop", "reason": "the user stopped it"}), "the stop")
	agent("the stop recorded", func(rel *state.Relay) bool { return rel.Ended })
	g.release <- struct{}{}
	if again == "restart" {
		recv(t, tool("relay_control", map[string]any{"action": "restart"}), "the restart")
	} else {
		recv(t, tool("relay_start", map[string]any{"profile": "claude"}), "the start")
	}
	agent("the agent started again", func(rel *state.Relay) bool { return !rel.Ended && rel.State != "exited" })
}

// A message is being typed into the agent when the user stops it, the
// agent is started again under its name, and the user quits before that
// typing has ended. The agent that runs now never waited on the message,
// so no seat a resume attaches will confirm it: the session's end records
// how it went, dated at the agent's last news. (Nothing was recorded: an
// agent runs under the name. The message stayed "waiting" for good, and
// eagent was refused when it tried to send it again: "already on its
// way".)
func TestAMessageTypedIntoAnAgentStoppedAndStartedAgainHasAnOutcomeWhenTheSessionEnds(t *testing.T) {
	for _, c := range []struct {
		name, mode, again string
		want              state.SendOutcome
	}{
		{"typed whole, the agent restarted", "queue", "restart", state.SendUnconfirmed},
		{"typed whole, a new agent started", "queue", "start", state.SendUnconfirmed},
		{"held for the end of the turn, the agent restarted", "after_turn", "restart", state.SendNotSent},
	} {
		t.Run(c.name, func(t *testing.T) {
			rt, seat, g, done, id, _ := r18Typing(t, c.mode)
			r18StopThenStart(t, rt, g, c.again)
			rt.sync(func() { rt.beginShutdown("quit", 0) })
			// The typing ends once the loop takes nothing more.
			waitFor(t, "the loop's end", func() bool { return !rt.enqueue(func() {}) })
			closed := time.Now()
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
			if o := st.SendOutcome(id); o != c.want {
				t.Errorf("the record a resume reads says of the message: %q, want %q", o, c.want)
			}
			if rel.LastEventAt.After(closed) {
				t.Errorf("the running agent's last news is dated %v after the loop closed: a resume would take what it wrote since as read", rel.LastEventAt.Sub(closed))
			}
			var ended bool
			for _, ev := range evs {
				var d event.RelayDeliveredData
				switch {
				case ev.Type == event.SessionEnd:
					ended = true
				case ev.Type == event.RelayDelivered && ev.Decode(&d) == nil && d.ID == id && ended:
					t.Errorf("its outcome was written after the session's end")
				}
			}
		})
	}
}

// A message held for the end of the agent's turn is still being handed
// over when the user stops the agent, and the agent is started again
// under its name. The start clears the spool the message waits in, so it
// takes the message back first: it certainly did not go, and the phone
// offers to send it again. (The start took back only what a running agent
// held. The message's file was deleted unread with the rest, and when its
// hand-over ended it was recorded as unconfirmed, with no way to retry.)
func TestAHeldMessageOfAStoppedAgentIsTakenBackBeforeAStartClearsItsSpool(t *testing.T) {
	for _, again := range []string{"restart", "start"} {
		t.Run(again, func(t *testing.T) {
			rt, seat, g, _, id, seq := r18Typing(t, "after_turn")
			spool := seat.spool()
			if held, _ := filepath.Glob(filepath.Join(spool, "*-"+id+".txt")); len(held) != 1 {
				t.Fatalf("setup: the message is not held in the spool: %v", held)
			}
			r18StopThenStart(t, rt, g, again)
			close(seat.release)
			var o state.SendOutcome
			waitFor(t, "the message's outcome", func() bool {
				rt.sync(func() { o = rt.st.SendOutcome(id) })
				return o != state.SendWaiting && o != state.SendHeld
			})
			var receipt string
			rt.sync(func() { receipt = sendsReceipt(rt.st, map[string]int64{id: seq}, seq) })
			if o != state.SendNotSent || receipt != "failed" {
				t.Errorf("the message is recorded as %q and the phone shows it as %q; want not sent, failed (which offers to send it again)", o, receipt)
			}
			if left, _ := filepath.Glob(filepath.Join(spool, "*"+id+"*")); len(left) != 0 {
				t.Errorf("the held message is still on disk: %v", left)
			}
			var n int
			rt.sync(func() {
				for _, ev := range rt.st.Events {
					var d event.RelayDeliveredData
					if ev.Type == event.RelayDelivered && ev.Decode(&d) == nil && d.ID == id {
						n++
					}
				}
			})
			if n != 1 {
				t.Errorf("%d outcomes recorded for the message, want one", n)
			}
		})
	}
}

// A message is held for the end of Claude's turn when eagent switches to
// Codex: Codex gets it in the switch's brief, which quotes it whole. The
// session is stopped and resumed, and eagent switches back to Claude. The
// message stays the brief's. (A start took back whatever the record still
// held for the agent last under its name, and knew what a brief carried
// only until the session stopped: the message was recorded as not sent,
// the phone offered to send it again, and eagent was told nothing of it
// had reached an agent.)
func TestAMessageASwitchsBriefCarriedStaysTheBriefsWhenItsFirstAgentIsStartedAgainAfterAResume(t *testing.T) {
	setFor(t, &oldSendSettle, 50*time.Millisecond)
	var rt *Runtime
	claude := &r17HeldSeat{fakeSeat: newFakeSeat("one"), entered: make(chan string, 1), release: make(chan struct{})}
	close(claude.release) // nothing is held up: the message is written to the spool and its hand-over ends
	claude.spool = func() string { return filepath.Join(rt.sess.Path, "relays", "claude", "after_turn") }
	g := useGatedLaunches(t, []relaySeat{claude, newFakeSeat("two"), newFakeSeat("three")}, nil)
	setFor(t, &attachRelay, func(relay.Spec, string, string, string, string, time.Time) (relaySeat, error) {
		return newFakeSeat("two, attached again"), nil
	})
	t.Setenv("EAGENT_TEST_KEY", "x")
	relayAgentHomes(t)
	project := t.TempDir()
	run := func(r *Runtime) (stop func()) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		ended := make(chan struct{})
		go func() { r.Run(ctx); close(ended) }()
		stop = sync.OnceFunc(func() {
			cancel()
			select {
			case <-ended:
			case <-time.After(20 * time.Second):
				t.Error("the session did not stop")
			}
		})
		t.Cleanup(stop)
		return stop
	}
	switchTo := func(r *Runtime, profile string) {
		t.Helper()
		done := relayToolAsync(r, map[string]any{"action": "switch", "profile": profile})
		g.waitEntered(t)
		g.release <- struct{}{}
		recv(t, done, "the switch to "+profile)
		waitFor(t, profile+" running", func() (ok bool) {
			r.sync(func() { rel := r.st.Relays[profile]; ok = rel != nil && rel.Active() })
			return ok
		})
	}
	var err error
	rt, err = New(testConfig("http://127.0.0.1:1"), Options{Project: project, Relay: "claude", Interactive: true}, &fakeUI{input: make(chan string, 16)})
	if err != nil {
		t.Fatal(err)
	}
	stop := run(rt)
	rt.sync(func() {
		rt.st.Relays["claude"].State = "working"
		d := event.UserMessageData{Text: "then run the linter", Delivery: "after_turn"}
		ev := rt.append(event.New(event.UserMessage, event.ActorUser, d))
		if rel, _ := rt.routeUserMessage(d); rel != nil {
			rt.forwardUserMessage(rel, ev.Seq, d)
		}
	})
	id := recv(t, claude.entered, "the message held for the end of Claude's turn")
	switchTo(rt, "codex")
	var brief string
	rt.sync(func() { brief = rt.leftToBrief(id) })
	if brief == "" {
		t.Fatal("setup: the switch's brief does not carry the message")
	}
	stop()

	resumed, err := Resume(testConfig("http://127.0.0.1:1"), Options{Project: project, Interactive: true}, &fakeUI{input: make(chan string, 16)}, rt.sess.Path)
	if err != nil {
		t.Fatal(err)
	}
	run(resumed)
	switchTo(resumed, "claude")
	resumed.sync(func() {
		for _, ev := range resumed.st.Events {
			var d event.RelayDeliveredData
			if ev.Type == event.RelayDelivered && ev.Decode(&d) == nil && d.ID == id {
				t.Errorf("the message Codex was given in its brief is now recorded as %s: %s", d.Outcome, d.Detail)
			}
		}
	})
}

// eagent switches from Claude to Codex and later brings Claude back on its
// own conversation. A message is then held for the end of Claude's turn
// when Claude is restarted: the restart clears the spool it waits in, so
// it is taken back first and recorded as not sent, as for any running
// agent. (Asked of the record, "left to a switch's brief" was true of
// every message to an agent that had once been handed over: the message
// was deleted unread and recorded as unconfirmed, with no way to retry.)
func TestAHeldMessageOfAnAgentBroughtBackAfterASwitchIsTakenBackAtItsRestart(t *testing.T) {
	setFor(t, &oldSendSettle, 50*time.Millisecond)
	var rt *Runtime
	back := &r17HeldSeat{fakeSeat: newFakeSeat("three"), entered: make(chan string, 1), release: make(chan struct{})}
	close(back.release)
	back.spool = func() string { return filepath.Join(rt.sess.Path, "relays", "claude", "after_turn") }
	g := useGatedLaunches(t, []relaySeat{newFakeSeat("one"), newFakeSeat("two"), back, newFakeSeat("four")}, nil)
	gated := launchRelay
	setFor(t, &launchRelay, func(spec relay.Spec, innerID string, resume bool) (relaySeat, relay.Started, error) {
		list, _ := os.ReadDir(spec.Spool)
		for _, e := range list {
			_ = os.Remove(filepath.Join(spec.Spool, e.Name()))
		}
		return gated(spec, innerID, resume)
	})
	t.Setenv("EAGENT_TEST_KEY", "x")
	relayAgentHomes(t)
	var err error
	rt, err = New(testConfig("http://127.0.0.1:1"), Options{Project: t.TempDir(), Relay: "claude", Interactive: true}, &fakeUI{input: make(chan string, 16)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	ended := make(chan struct{})
	go func() { rt.Run(ctx); close(ended) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-ended:
		case <-time.After(20 * time.Second):
			t.Error("the session did not stop")
		}
	})
	control := func(what, name string, args map[string]any) {
		t.Helper()
		done := relayToolAsync(rt, args)
		g.waitEntered(t)
		g.release <- struct{}{}
		recv(t, done, what)
		waitFor(t, what, func() (ok bool) {
			rt.sync(func() { rel := rt.st.Relays[name]; ok = rel != nil && rel.Active() })
			return ok
		})
	}
	rt.sync(func() { rt.st.Relays["claude"].InnerID = "conversation-1" })
	control("the switch to Codex", "codex", map[string]any{"action": "switch", "profile": "codex"})
	control("Claude brought back", "claude", map[string]any{"action": "restart", "relay": "claude"})
	var seq int64
	rt.sync(func() {
		rt.st.Relays["claude"].State = "working"
		d := event.UserMessageData{Text: "then run the linter", Delivery: "after_turn"}
		ev := rt.append(event.New(event.UserMessage, event.ActorUser, d))
		seq = ev.Seq
		rt.forwardUserMessage(rt.st.Relays["claude"], ev.Seq, d)
	})
	id := recv(t, back.entered, "the message held for the end of Claude's turn")
	waitFor(t, "its hand-over to end", func() (ok bool) {
		rt.relays.mu.Lock()
		defer rt.relays.mu.Unlock()
		for _, q := range rt.relays.queues {
			if q.typing == id {
				return false
			}
		}
		return true
	})
	control("Claude's restart", "claude", map[string]any{"action": "restart", "relay": "claude"})
	var o state.SendOutcome
	var receipt string
	rt.sync(func() { o, receipt = rt.st.SendOutcome(id), sendsReceipt(rt.st, map[string]int64{id: seq}, seq) })
	if o != state.SendNotSent || receipt != "failed" {
		t.Errorf("the message is recorded as %q and the phone shows it as %q; want not sent, failed (which offers to send it again)", o, receipt)
	}
}

// The user stops Claude while a message held for the end of its turn is
// still being handed over, and Claude is started again while its terminal
// is still closing. The hand-over ends, and then the start takes the
// message back unread; eagent is busy and gets to both afterwards, the
// hand-over's end first. The message is recorded as not sent, once. (The
// hand-over's end found the message gone from where it waited and
// recorded it as unconfirmed, which the phone shows as sent; the start's
// own record of taking it back then found an outcome and wrote nothing.)
func TestAMessageAStartTookBackIsNotSentWhenItsHandOverEndsBeforeThatIsRecorded(t *testing.T) {
	rt, seat, g, _, id, seq := r18Typing(t, "after_turn")
	seat.closing = make(chan struct{})
	relayToolAsync(rt, map[string]any{"action": "stop", "reason": "the user stopped it"})
	waitFor(t, "the stop recorded", func() (ok bool) {
		rt.sync(func() { ok = rt.st.Relays["claude"].Ended })
		return ok
	})
	restarted := relayToolAsync(rt, map[string]any{"action": "restart"})
	waitFor(t, "the start begun", func() bool {
		rt.relays.mu.Lock()
		defer rt.relays.mu.Unlock()
		return rt.relays.launching["claude"] != nil
	})
	// eagent is busy: what is handed to its loop from here waits in order.
	busy, free := make(chan struct{}), make(chan struct{})
	rt.enqueue(func() { close(busy); <-free })
	<-busy
	close(seat.release)
	waitFor(t, "the hand-over's end to wait for the loop", func() bool { return len(rt.loop) >= 1 })
	close(seat.closing)
	waitFor(t, "the start's record of the take-back to wait behind it", func() bool { return len(rt.loop) >= 2 })
	close(free)
	g.release <- struct{}{}
	recv(t, restarted, "the restart")
	var outcomes int
	var o state.SendOutcome
	var receipt string
	rt.sync(func() {
		for _, ev := range rt.st.Events {
			var d event.RelayDeliveredData
			if ev.Type == event.RelayDelivered && ev.Decode(&d) == nil && d.ID == id {
				outcomes++
			}
		}
		o, receipt = rt.st.SendOutcome(id), sendsReceipt(rt.st, map[string]int64{id: seq}, seq)
	})
	if o != state.SendNotSent || receipt != "failed" || outcomes != 1 {
		t.Errorf("the message is recorded as %q (%d outcomes) and the phone shows it as %q; want not sent once, failed (which offers to send it again)", o, outcomes, receipt)
	}
}
