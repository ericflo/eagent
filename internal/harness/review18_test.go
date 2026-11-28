package harness

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ericflo/eagent/internal/event"
)

// The eighteenth review, findings 7 to 9: what a session that is ending
// still asks of its model.

// r18TitleComesDue is the timer for the title and summary coming due now
// (summaryDue), from inside a scripted reply: that call is still out.
func r18TitleComesDue(rt *atomic.Pointer[Runtime]) {
	r := rt.Load()
	r.sync(func() {
		k := &r.summary
		if k.timer != nil {
			k.timer.Stop()
		}
		k.due = time.Now()
		r.summaryDue(k.due)
	})
}

// eagent named the thread a moment ago, the agent then finishes, and the
// timer for the title and summary comes due while the last turns of the
// session are out: the one that stops the agent, or the one asked for the
// closing word. The look it asks for is the session's last title and
// summary: asked once, after the closing word, for at most its own wait.
// (It was made as an ordinary look of its own instead. One that failed
// was made again, and the session then told the user, after its report,
// that its model could not be reached, and ended as waiting on them. One
// that hung kept the finished session open. One refused as too long
// restarted the conversation of a session that was over.)
func TestATitleLookThatComesDueAsTheSessionEndsIsItsLastOne(t *testing.T) {
	for _, c := range []struct {
		name, during string
		answer       reply
		hangs        bool
	}{
		{name: "it fails, due during the closing word", during: "closing", answer: sr9ServerError},
		{name: "it hangs, due during the closing word", during: "closing", hangs: true},
		{name: "it is refused as too long, due during the turn that stops the agent", during: "stop", answer: sr2TooLong},
	} {
		t.Run(c.name, func(t *testing.T) {
			coreSummariesOn(t, false)
			setFor(t, &summaryFinalWait, 150*time.Millisecond)
			gate := make(chan struct{})
			t.Cleanup(sync.OnceFunc(func() { close(gate) }))
			var phase, looks, dossiers, closings atomic.Int32
			s, _ := r12Start(t, newFakeSeat("Both coats are on."), func(rt *atomic.Pointer[Runtime], msgs []map[string]any) reply {
				tail, last := lastUserText(msgs), msgs[len(msgs)-1]["role"]
				switch {
				case dossierRequest(msgs) != "":
					dossiers.Add(1)
					return reply{text: "The fence has both coats."}
				case last == "tool":
					return hold()
				case strings.Contains(tail, "this look is only about the thread's title and summary"):
					looks.Add(1)
					if c.hangs {
						return reply{block: gate, calls: hold().calls}
					}
					return c.answer
				case strings.Contains(tail, "The session is ending now"):
					closings.Add(1)
					if c.during == "closing" {
						r18TitleComesDue(rt)
					}
					return hold() // the report covers it
				case strings.Contains(tail, "finished a turn") && phase.CompareAndSwap(0, 1):
					// The first coat: eagent names the thread and asks
					// for the second.
					return reply{calls: []event.ToolCall{
						tc("update_thread", `{"title":"Fence repainting","summary":"The first coat is on; the second is next."}`),
						tc("relay_send", `{"text":"paint the second coat"}`),
					}}
				case strings.Contains(tail, "finished a turn") && phase.CompareAndSwap(1, 2):
					if c.during == "stop" {
						r18TitleComesDue(rt)
					}
					return stopsAndReports("Done: both coats are on.")
				}
				return hold()
			})
			began := time.Now()
			code := coreExit(s)
			if took := time.Since(began); took > 5*time.Second {
				t.Errorf("the session stayed open %s for its last title and summary, which waits %s", took.Round(time.Millisecond), summaryFinalWait)
			}
			if said := s.ui.said(); code != 0 || len(said) != 1 || looks.Load() != 1 || dossiers.Load() != 0 || closings.Load() != 1 {
				t.Fatalf("exit %d, %d title looks, %d dossier calls, %d closing words asked, said %q; want exit 0, the report alone, one title look after one closing word, no restart",
					code, looks.Load(), dossiers.Load(), closings.Load(), said)
			}
		})
	}
}

// The closing look of a session with no terminal cannot reach its model.
// The session ends when the closing word's time is up, in eagent's own
// words, and says nothing else. (Part-way through that time it also told
// the user that what they write is kept and that it keeps trying and will
// pick up where it left off, and then ended.)
func TestAClosingLookThatCannotReachItsModelDoesNotSayItKeepsTrying(t *testing.T) {
	setFor(t, &offlineWait, 5*time.Millisecond)
	setFor(t, &offlineSwitch, 40*time.Millisecond)
	setFor(t, &finalReportTimeout, 400*time.Millisecond)
	var model *scripted
	var tries atomic.Int32
	model = audit2Model(t, func(_ string, msgs []map[string]any) reply {
		tail := lastUserText(msgs)
		switch {
		case strings.Contains(tail, "The session is ending now"):
			// The provider is out of reach: the connection drops with no
			// answer, this time and every time after.
			tries.Add(1)
			model.srv.CloseClientConnections()
			return reply{}
		case strings.Contains(tail, "finished a turn") && msgs[len(msgs)-1]["role"] != "tool":
			return reply{calls: []event.ToolCall{tc("relay_control", `{"action":"stop","reason":"the work is done"}`)}}
		}
		return hold()
	})
	s := audit2Start(t, testConfig(model.srv.URL), Options{Prompt: brief}, newFakeSeat("Both coats are on."), model, func(r *Runtime) {
		r.models[event.ActorEagent].client.MaxAttempts = 1
	})
	coreExit(s)
	said := s.ui.said()
	if tries.Load() < 3 {
		t.Fatalf("the closing look was tried %d times; the test needs it out of reach past the time the user is told", tries.Load())
	}
	if len(said) != 1 || !strings.HasPrefix(said[0], "This session is ending and I could not write a proper closing report.") || strings.Contains(strings.Join(said, "\n"), "keep trying") {
		t.Fatalf("said %q; want eagent's own closing words alone", said)
	}
}

// eagent's model failed two looks in a row while an agent worked, longer
// ago than the wait before the next try, and the user then stops the
// agent. In the moment before the look at that is made, the session ends
// as one whose model fails: eagent says so in its own words and the
// session ends as waiting on the user. No call is made after those words.
// (Having said its model kept failing, it asked that model for a last
// title and summary. The look at the stop went out with it, the model
// answered, and the session ended as done.)
func TestASessionThatEndsAsDownAsksNothingMoreOfTheModelThatFails(t *testing.T) {
	coreSummariesOn(t, false)
	setFor(t, &narrateGap, 0)
	setFor(t, &wakeSettle, 200*time.Millisecond)
	setFor(t, &errorRetryDelays, []time.Duration{0, 10 * time.Millisecond, time.Hour})
	var failing, over atomic.Bool
	var after atomic.Int32
	model := audit2Model(t, func(_ string, msgs []map[string]any) reply {
		if failing.Load() {
			return sr9ServerError
		}
		if over.Load() {
			after.Add(1)
		}
		return hold()
	})
	seat := newFakeSeat("Both coats are on.")
	seat.hang = true
	cfg := testConfig(model.srv.URL)
	cfg.QuietSeconds = 3600
	s := audit2Start(t, cfg, Options{Prompt: brief}, seat, model, func(r *Runtime) {
		r.models[event.ActorEagent].client.MaxAttempts = 1
	})
	s.waitFor("the brief to reach the agent", func() bool { return len(seat.sentTexts()) == 1 })
	s.settled()
	failing.Store(true)
	for want := 1; want <= 2; want++ {
		var before int
		s.rt.sync(func() { before, _ = s.rt.relays.stepped(time.Time{}) })
		seat.emit(agentDoes("running gh pr checks 4" + string(rune('0'+want))))
		s.waitFor("the agent's step", func() bool { n, _ := s.rt.relays.stepped(time.Time{}); return n > before })
		s.rt.sync(func() { s.rt.maybeLook() })
		s.waitFor("a failed look", func() (ok bool) {
			s.rt.sync(func() { ok = s.rt.turns.failures == want && !s.rt.turns.busy })
			return ok
		})
	}
	s.waitFor("the wait before the next try to pass", func() (ok bool) {
		s.rt.sync(func() { ok = time.Now().After(s.rt.turns.retryAt) && !s.rt.turns.busy })
		return ok
	})
	failing.Store(false)
	over.Store(true)
	s.rt.sync(func() { s.rt.onInputFrom("/stop-relay", "web", "", "", nil) })
	code := coreExit(s)
	said := s.ui.said()
	if code != 2 || after.Load() != 0 || len(said) == 0 || !strings.HasPrefix(said[len(said)-1], "This session is ending and I could not write a proper closing report.") {
		t.Fatalf("exit %d, %d calls after the agent was stopped, said %q; want exit 2 and no call after eagent's own closing words", code, after.Load(), said)
	}
}
