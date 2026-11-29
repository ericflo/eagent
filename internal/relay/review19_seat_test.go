package relay

import (
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// The nineteenth review, finding 1: a message on its way into an agent
// that exits.

// r19Exit is the agent's exit at a chosen step of a send: its pane goes,
// the seat sees that (its watcher starts here, so nothing but the send
// touches the terminal before), and then an agent is up again in a
// terminal of the same name, showing next (a restart reuses the name, and
// the spool).
type r19Exit struct {
	t      *testing.T
	host   *fakeHost
	seat   *Seat
	next   string
	exited chan struct{}
	done   atomic.Bool
}

func (x *r19Exit) now() {
	if !x.done.CompareAndSwap(false, true) {
		return
	}
	x.host.mu.Lock()
	x.host.alive = false
	x.host.mu.Unlock()
	go x.seat.watch()
	x.t.Cleanup(x.seat.Close)
	<-x.exited
	x.host.mu.Lock()
	x.host.alive, x.host.typed, x.host.keys, x.host.screen = true, nil, nil, x.next
	x.host.mu.Unlock()
}

// r19ExitsAtAKey is a terminal whose agent exits as a send's first key
// reaches it (its interrupt, or its answer to a dialog).
type r19ExitsAtAKey struct {
	*fakeHost
	exit *r19Exit
}

func (h r19ExitsAtAKey) Keys(target string, keys ...string) error {
	err := h.fakeHost.Keys(target, keys...)
	h.exit.now()
	return err
}

// r19ExitsBeforeHandOver is an agent that exits just before a message held
// for the end of its turn is handed over.
type r19ExitsBeforeHandOver struct {
	Agent
	exit *r19Exit
}

func (a r19ExitsBeforeHandOver) afterTurn(s *Seat, id, text string) error {
	a.exit.now()
	return a.Agent.afterTurn(s, id, text)
}

// The agent exits while a message is on its way into it: eagent has
// pressed Escape to interrupt it, or has answered a dialog it showed, or
// is about to hand over a message held for the end of the turn. Once the
// seat has seen the pane gone, the rest of that send does nothing: no
// text, no key, and nothing left where a held message waits. The
// terminal's name and that folder are the next agent's as soon as one is
// started under the name. (A seat whose agent had exited did not count as
// closed, so the send went on: its text was typed and entered into the
// agent started next, or written where that agent's hook reads, and it was
// recorded as unconfirmed, so a Retry sent it twice. A send waiting on a
// dialog it had answered looked again whether or not the seat was closed,
// and answered what the next agent showed.)
func TestASendOnItsWayWhenTheAgentExitsDoesNothingMore(t *testing.T) {
	savedAlive, savedSettle, savedPause, savedDialog := aliveEvery, typeSettle, interruptPause, dialogPause
	aliveEvery, typeSettle, interruptPause, dialogPause = time.Millisecond, 0, 0, 0
	t.Cleanup(func() {
		aliveEvery, typeSettle, interruptPause, dialogPause = savedAlive, savedSettle, savedPause, savedDialog
	})
	for _, c := range []struct{ name, mode, state, screen, next string }{
		{"it was interrupted first", "interrupt", "working", "", ""},
		{"it was held for the end of the turn", "after_turn", "working", "", ""},
		{"a dialog was answered first", "queue", "idle", claudeTrustScreen, claudeBypassScreen},
	} {
		t.Run(c.name, func(t *testing.T) {
			spool := filepath.Join(t.TempDir(), "after_turn")
			fh := &fakeHost{alive: true, screen: c.screen}
			exit := &r19Exit{t: t, host: fh, next: c.next, exited: make(chan struct{})}
			s := newSeat(Spec{Name: "claude", Spool: spool, Hook: "eagent relay-hook"},
				r19ExitsBeforeHandOver{Agent: claudeAgent{}, exit: exit}, r19ExitsAtAKey{fakeHost: fh, exit: exit}, "r19-"+c.mode, "")
			exit.seat = s
			s.state, s.poll = c.state, time.Millisecond
			go func() {
				for ev := range s.Events() {
					if ev.Kind == KindState && ev.State == "exited" {
						close(exit.exited)
					}
				}
			}()
			msg, err := s.Send("r1", "then run the tests", c.mode)
			if !exit.done.Load() {
				t.Fatal("setup: the agent never exited during the send")
			}
			if !errors.Is(err, ErrClosed) {
				t.Errorf("Send returned %q, %v; want ErrClosed", msg, err)
			}
			fh.mu.Lock()
			typed, keys := fh.typed, fh.keys
			fh.mu.Unlock()
			if names := spoolNames(spool); len(typed) != 0 || len(keys) != 0 || len(names) != 0 {
				t.Errorf("into the next agent's terminal: typed %q, pressed %q; left where its hook reads: %v", typed, keys, names)
			}
		})
	}
}

// r19SlowLastLook is a terminal whose last look, once its pane is gone,
// takes until release is closed.
type r19SlowLastLook struct {
	*fakeHost
	looking, release chan struct{}
}

func (h r19SlowLastLook) Capture(target string, lines int) (string, error) {
	if !h.fakeHost.Alive(target) {
		close(h.looking)
		<-h.release
	}
	return h.fakeHost.Capture(target, lines)
}

// Closing a seat whose agent has exited still waits for its watcher's last
// steps, as closing any seat does: a restart starts the next agent under
// the terminal's name once Kill returns, and the old watcher, which looks
// at that terminal once more as it ends, must be done with it by then.
func TestClosingASeatWhoseAgentExitedWaitsForItsWatcher(t *testing.T) {
	saved := aliveEvery
	aliveEvery = time.Millisecond
	t.Cleanup(func() { aliveEvery = saved })
	h := r19SlowLastLook{fakeHost: &fakeHost{}, looking: make(chan struct{}), release: make(chan struct{})}
	s := newSeat(Spec{Name: "claude"}, claudeAgent{}, h, "r19-close", "")
	s.state, s.poll = "working", time.Millisecond
	go s.watch()
	select {
	case <-h.looking: // the watcher has seen the pane gone and is in its last steps
	case <-time.After(5 * time.Second):
		t.Fatal("setup: the seat never saw its agent gone")
	}
	time.AfterFunc(20*time.Millisecond, func() { close(h.release) })
	s.Close()
	select {
	case <-s.done:
	default:
		t.Error("Close returned while the watcher was still in its last steps")
	}
	s.Close() // closing it again is harmless, as it was
}
