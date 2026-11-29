package harness

// The nineteenth review, finding 5: the last title and summary of a
// session with no terminal.

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ericflo/eagent/internal/event"
)

// r19Ending runs the fence session of the eighteenth review's tests to
// its end: eagent names the thread after the first coat, the agent
// finishes, eagent stops it and reports, is asked its closing word, and
// then the last title and summary. closing and title are the model's
// answers to those two looks. It returns how many title looks were made
// and the session.
func r19Ending(t *testing.T, closing, title func(rt *atomic.Pointer[Runtime]) reply) (looks int32, s *session) {
	t.Helper()
	coreSummariesOn(t, false)
	setFor(t, &summaryFinalWait, 80*time.Millisecond)
	var phase, n atomic.Int32
	s, _ = r12Start(t, newFakeSeat("Both coats are on."), func(rt *atomic.Pointer[Runtime], msgs []map[string]any) reply {
		tail, last := lastUserText(msgs), msgs[len(msgs)-1]["role"]
		switch {
		case last == "tool":
			return hold()
		case strings.Contains(tail, "this look is only about the thread's title and summary"):
			n.Add(1)
			return title(rt)
		case strings.Contains(tail, "The session is ending now"):
			return closing(rt)
		case strings.Contains(tail, "finished a turn") && phase.CompareAndSwap(0, 1):
			return reply{calls: []event.ToolCall{
				tc("update_thread", `{"title":"Fence repainting","summary":"The first coat is on; the second is next."}`),
				tc("relay_send", `{"text":"paint the second coat"}`),
			}}
		case strings.Contains(tail, "finished a turn") && phase.CompareAndSwap(1, 2):
			return stopsAndReports("Done: both coats are on.")
		}
		return hold()
	})
	began := time.Now()
	if code := coreExit(s); code != 0 {
		t.Errorf("the session ended with %d, want 0", code)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("the session stayed open %s for its last title and summary, which waits %s", took.Round(time.Millisecond), summaryFinalWait)
	}
	return n.Load(), s
}

// The timer for the title and summary comes due while the session's last
// look at them is out, and that look fails. It was the one attempt: the
// session ends. (The timer asked for another look, and the session made
// it: a second call with a second full wait.)
func TestATimerComingDueDuringTheLastTitleLookAsksForNoSecondOne(t *testing.T) {
	var fired atomic.Bool
	looks, _ := r19Ending(t,
		func(*atomic.Pointer[Runtime]) reply { return hold() },
		func(rt *atomic.Pointer[Runtime]) reply {
			if fired.CompareAndSwap(false, true) {
				r18TitleComesDue(rt)
			}
			return sr9ServerError
		})
	if looks != 1 {
		t.Errorf("%d looks at the title and summary as the session ended, want the one attempt", looks)
	}
}

// The timer for the title and summary comes due while the closing word is
// out, and the model sets them in that same turn without being asked.
// Nothing is left to look at: no look of their own follows, and none is
// still marked as due when the session ends.
func TestATitleSetUnaskedDuringTheClosingWordLeavesNoLookDue(t *testing.T) {
	looks, s := r19Ending(t,
		func(rt *atomic.Pointer[Runtime]) reply {
			r18TitleComesDue(rt)
			return reply{calls: []event.ToolCall{tc("update_thread", `{"summary":"Both coats are on; the fence is done."}`)}}
		},
		func(*atomic.Pointer[Runtime]) reply { return hold() })
	if due := s.rt.turns.threadDue; looks != 0 || due {
		t.Errorf("%d looks at the title and summary after the model had set them, a look still marked due at the end: %v; want none", looks, due)
	}
}

// r19ThreeSilences is a session in which eagent is asked about the title
// and summary three times and says nothing each time; the third silence
// is taken for "they still fit". While that third call is out, during
// runs and then the timer for the title and summary comes due. It returns
// once the third silence is on record.
func r19ThreeSilences(t *testing.T, during func(*Runtime)) (*session, *atomic.Int32) {
	t.Helper()
	coreSummariesOn(t, true)
	summaryRetry = 10 * time.Millisecond // coreSummariesOn puts it back
	var rt atomic.Pointer[Runtime]
	var asks atomic.Int32
	s := startSession(t, "", func(_ string, msgs []map[string]any) reply {
		if strings.Contains(lastUserText(msgs), coreThreadAsk) && asks.Add(1) == 1+threadAskAgain {
			during(rt.Load())
			r18TitleComesDue(&rt)
		}
		return hold()
	}, nil)
	rt.Store(s.rt)
	s.seat.mu.Lock()
	s.seat.hang = true
	s.seat.mu.Unlock()
	s.type_("run the unit tests")
	s.waitFor("the third silence taken for \"they still fit\"", func() bool {
		for _, d := range coreTitles(s.events(event.ThreadTitle)) {
			if d.By == "summary" && d.Title == "" && d.SeenSeq > 0 {
				return true
			}
		}
		return false
	})
	return s, &asks
}

// The timer came due during the third unanswered ask, on news that call
// had in front of it. Nothing is left to look at, and no look is left
// marked as due. (One stayed marked: a call of its own followed, with
// nothing new in it.)
func TestATimerComingDueDuringTheLastUnansweredAskLeavesNoLookDue(t *testing.T) {
	s, asks := r19ThreeSilences(t, func(*Runtime) {})
	// A look still due is marked, or already under way as a call.
	var due bool
	s.rt.sync(func() { due = s.rt.turns.threadDue })
	s.waitFor("no call under way", func() bool {
		var busy bool
		s.rt.sync(func() { busy = s.rt.turns.busy })
		return !busy
	})
	if n := asks.Load(); due || n != 1+threadAskAgain {
		t.Errorf("after the third unanswered ask: a look still marked due %v, %d asks in all; want none marked and %d", due, n, 1+threadAskAgain)
	}
}

// The agent reported progress while the third unanswered ask was out, and
// then the timer came due: news that call did not have. The look the
// timer asked for is still owed, and is made.
func TestNewsDuringTheLastUnansweredAskIsStillLookedAt(t *testing.T) {
	_, asks := r19ThreeSilences(t, func(r *Runtime) {
		r.sync(func() {
			r.append(event.New(event.RelayProgress, event.ActorHarness, event.RelayProgressData{Name: "codex", Text: "the second suite is running"}))
		})
	})
	waitFor(t, "a look at the news the third ask did not have", func() bool { return asks.Load() > 1+threadAskAgain })
}
