package relay

import (
	"path/filepath"
	"testing"
	"time"
)

// The twentieth review, finding 2: a message held for the end of the turn
// and a seat that is being closed.

// r20Held is a Claude seat with one message held for the end of its turn,
// unclaimed in the spool.
func r20Held(t *testing.T, h Host, fh *fakeHost) (*Seat, string) {
	t.Helper()
	spool := filepath.Join(t.TempDir(), "after_turn")
	s := newSeat(Spec{Name: "claude", Spool: spool, Hook: "eagent relay-hook"}, claudeAgent{}, h, "r20-held", "")
	s.state = "working"
	fh.mu.Lock()
	fh.alive = true
	fh.mu.Unlock()
	if _, err := s.Send("r1", "then run the linter", "after_turn"); err != nil {
		t.Fatal(err)
	}
	if !spoolWaits(spoolNames(spool), "r1") {
		t.Fatalf("setup: the message is not held in the spool: %v", spoolNames(spool))
	}
	return s, spool
}

// The agent's terminal goes, and the seat is closed while its watcher
// takes its last look at that terminal (a stop, a restart or the
// session's end, a moment after the exit). The held message stays in the
// spool, where the closer takes it back and records it not sent. (The
// watcher went on to take it from the spool itself, after the close, and
// its word on that was dropped or came with nobody left to record it:
// the closer found the spool empty and recorded the message as one whose
// arrival was never confirmed, which shows as sent and is not sent again.)
func TestASeatClosedAsItsAgentExitsLeavesAHeldMessageToBeTakenBack(t *testing.T) {
	saved := aliveEvery
	aliveEvery = time.Millisecond
	t.Cleanup(func() { aliveEvery = saved })
	fh := &fakeHost{}
	h := r19SlowLastLook{fakeHost: fh, looking: make(chan struct{}), release: make(chan struct{})}
	s, spool := r20Held(t, h, fh)
	s.poll = time.Millisecond
	fh.mu.Lock()
	fh.alive = false
	fh.mu.Unlock()
	go s.watch()
	select {
	case <-h.looking: // the watcher has seen the pane gone and is in its last steps
	case <-time.After(5 * time.Second):
		t.Fatal("setup: the seat never saw its agent gone")
	}
	closed := make(chan struct{})
	go func() { s.Close(); close(closed) }()
	select {
	case <-s.stop: // the close has begun, and waits for the watcher
	case <-time.After(5 * time.Second):
		t.Fatal("setup: the close never began")
	}
	close(h.release)
	<-closed
	if !Unspool(spool, "r1") {
		t.Errorf("the message can no longer be taken back from the spool: %v", spoolNames(spool))
	}
}

// What a seat says of its sends as it is being closed still goes out
// while there is room for it: the stop that closes it, or the start that
// replaces it, records how its sends went from that. (Between room for
// the event and the close, either was taken: a message the seat had just
// taken back unread from the spool went unreported about every other
// time.)
func TestWhatAClosingSeatSaysOfItsSendsStillGoesOut(t *testing.T) {
	s := newSeat(Spec{Name: "claude"}, claudeAgent{}, &fakeHost{}, "r20-word", "")
	s.stopOnce.Do(func() { close(s.stop) })
	const n = 64
	for i := 0; i < n; i++ {
		s.emit(Event{Kind: KindDelivered, SendID: "r1", Outcome: OutcomeNotSent})
	}
	if got := len(s.events); got != n {
		t.Errorf("%d of %d events went out", got, n)
	}
}

// A seat that is closed takes nothing more from the spool: a message
// left there when its agent's turn ended stays for the closer to take
// back, or for the seat a resume attaches. (A watcher that was in the
// middle of a look when the close began went on to take the message and
// say so to nobody.)
func TestAClosedSeatTakesNothingFromTheSpool(t *testing.T) {
	fh := &fakeHost{}
	s, spool := r20Held(t, fh, fh)
	now := time.Now()
	s.mu.Lock()
	s.state, s.turnEndAt = "idle", now.Add(-2*heldGrace)
	s.closed = true
	s.mu.Unlock()
	s.reportLeftOvers(now)
	if got := len(s.events); got != 0 {
		t.Errorf("the closed seat said %d things of its sends", got)
	}
	if !Unspool(spool, "r1") {
		t.Errorf("the message can no longer be taken back from the spool: %v", spoolNames(spool))
	}
}
