package harness

// The twentieth review, finding 2: a message held for the end of Claude's
// turn when Claude exits.

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ericflo/eagent/internal/event"
	"github.com/ericflo/eagent/internal/relay"
)

// A message is held for the end of Claude's turn and still waits in the
// spool, unclaimed, when Claude exits. Its seat says only that the agent
// exited (it takes nothing from the spool at an exit any more). The step
// that records the exit takes the message back and records it not sent,
// once: it may be sent again, and nothing is left where the hook of an
// agent started next under the name reads.
func TestAHeldMessageStillInTheSpoolWhenItsAgentExitsIsNotSent(t *testing.T) {
	seat := newK2FeedSeat(t)
	useGatedLaunches(t, []relaySeat{seat}, nil)
	rt := k3ClaudeRuntime(t)
	rt.sync(func() {
		d := event.UserMessageData{Text: "then run the linter", Delivery: "after_turn"}
		ev := rt.append(event.New(event.UserMessage, event.ActorUser, d))
		rel, why := rt.routeUserMessage(d)
		if rel == nil {
			t.Errorf("not routed: %s", why)
			return
		}
		rt.forwardUserMessage(rel, ev.Seq, d)
	})
	waitFor(t, "the message handed over", func() bool { return len(seat.sentTexts()) == 1 })
	k1QueuesIdle(t, rt)
	id := lastSendID(rt)
	// Where the seat put it (a fake seat writes no spool): unclaimed.
	spool := filepath.Join(rt.sess.Path, "relays", "claude", "after_turn")
	if err := os.MkdirAll(spool, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(spool, fmt.Sprintf("%d-%s.txt", time.Now().UnixNano(), id))
	if err := os.WriteFile(file, []byte("then run the linter"), 0o644); err != nil {
		t.Fatal(err)
	}
	seat.say(relay.Event{Kind: relay.KindState, State: "exited", Detail: "claude: command not found"})
	if got := deliveredFor(rt, id); len(got) != 1 || got[0].Outcome != event.DeliveryNotSent {
		t.Errorf("%s, still unclaimed in the spool when Claude exited: %+v; want its one outcome, not_sent", id, got)
	}
	if left, _ := os.ReadDir(spool); len(left) != 0 {
		t.Errorf("the spool still holds %d file(s) after the exit", len(left))
	}
}
