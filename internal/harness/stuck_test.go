package harness

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ericflo/eagent/internal/event"
)

// stuckGateway is a provider's gateway giving up on a request after its
// own retries: how a request it cannot take shows up behind some.
var stuckGateway = reply{status: 503, body: `{"error":{"message":"Request could not be processed after multiple attempts"}}`}

// stuckPoison is a message the user wrote that the provider fails on,
// every time it is in the conversation. Only the whole of it is: the end
// of it never shows where a dossier quotes the start.
var stuckPoison = "@e here is the whole log " + strings.Repeat("z", dossierUserChars+500) + "END"

func carriesPoison(m []map[string]any) bool {
	for _, msg := range m {
		if s, _ := msg["content"].(string); strings.Contains(s, "zzzEND") {
			return true
		}
	}
	return false
}

// What stalled a session for good: a message in the conversation made
// every call fail, the same way, and the loop tried the same conversation
// again after every wait, for hours. After stuckLooks failed looks in a
// row, the conversation is restarted from a dossier written from the
// record, which leaves the message in the record, and the session goes on.
func TestAConversationTheModelKeepsFailingOnIsRestartedFromTheRecord(t *testing.T) {
	setFor(t, &errorRetryDelays, []time.Duration{0, 5 * time.Millisecond, 5 * time.Millisecond, 5 * time.Millisecond})
	var passes, failed, after atomic.Int32
	var restarted atomic.Bool
	s := startSession(t, "", func(_ string, m []map[string]any) reply {
		if ask := dossierRequest(m); ask != "" {
			passes.Add(1)
			restarted.Store(true)
			p := places(ask)
			return reply{text: briefing(p[max(0, len(p)-3):])}
		}
		if carriesPoison(m) {
			failed.Add(1)
			return stuckGateway
		}
		if restarted.Load() {
			after.Add(1)
		}
		return say("here")
	}, nil)
	s.rt.sync(func() { s.rt.models[event.ActorEagent].client.MaxAttempts = 1 })
	s.type_("@e are you there?")
	s.waitFor("the first answer", func() bool { return len(s.events(event.Assistant)) > 0 })
	s.type_(stuckPoison)
	s.waitFor("a dossier", func() bool { return len(s.events(event.Dossier)) > 0 })
	s.waitFor("a look on the new conversation", func() bool { return after.Load() > 0 })
	if n := failed.Load(); n < stuckLooks {
		t.Fatalf("restarted after %d failed looks, want %d", n, stuckLooks)
	}
	if n := passes.Load(); n != 1 {
		t.Fatalf("%d dossier passes, want 1", n)
	}
	var d event.DossierData
	if err := s.events(event.Dossier)[0].Decode(&d); err != nil {
		t.Fatal(err)
	}
	if d.By != "eagent" || d.Restart == nil || d.Restart.Carried {
		t.Fatalf("dossier by %q, restart %+v: want eagent's, carrying nothing whole", d.By, d.Restart)
	}
	if !strings.Contains(d.Text, "here is the whole log") {
		t.Fatal("the dossier does not point to the message the conversation left behind")
	}
}

// A model that cannot write the dossier either is more likely down than
// stuck on the conversation: the conversation is kept as it is, not
// traded for the harness's briefing, and goes on where it was once the
// model answers again.
func TestAStuckRestartTheModelCannotWriteKeepsTheConversation(t *testing.T) {
	setFor(t, &errorRetryDelays, []time.Duration{0, 5 * time.Millisecond, 5 * time.Millisecond, 5 * time.Millisecond})
	setFor(t, &dossierErrorPause, time.Millisecond)
	var passes atomic.Int32
	var down atomic.Bool
	down.Store(true)
	s := startSession(t, "", func(_ string, m []map[string]any) reply {
		if dossierRequest(m) != "" {
			passes.Add(1)
			return stuckGateway
		}
		if carriesPoison(m) && down.Load() {
			return stuckGateway
		}
		return say("here")
	}, nil)
	s.rt.sync(func() { s.rt.models[event.ActorEagent].client.MaxAttempts = 1 })
	s.type_("@e are you there?")
	s.waitFor("the first answer", func() bool { return len(s.events(event.Assistant)) > 0 })
	s.type_(stuckPoison)
	s.waitFor("a dossier pass", func() bool { return passes.Load() > 0 })
	s.waitFor("the pass given up", func() bool {
		s.ui.mu.Lock()
		defer s.ui.mu.Unlock()
		for _, l := range s.ui.logs {
			if strings.Contains(l, "no briefing was written") {
				return true
			}
		}
		return false
	})
	answered := len(s.events(event.Assistant))
	down.Store(false)
	s.waitFor("an answer on the same conversation", func() bool { return len(s.events(event.Assistant)) > answered })
	if n := len(s.events(event.Dossier, event.SubsessionStart)); n != 1 {
		t.Fatalf("%d dossiers and subsession starts, want the session's first file alone", n)
	}
	if n := passes.Load(); n > 2 {
		t.Fatalf("%d dossier calls: the restart was tried again right away", n)
	}
}

// A conversation none of whose calls went through is not restarted: it
// is as new as a restart would make it, and what fails is the provider.
func TestAConversationThatNeverWentThroughIsNotRestarted(t *testing.T) {
	setFor(t, &errorRetryDelays, []time.Duration{0, 5 * time.Millisecond, 5 * time.Millisecond, 5 * time.Millisecond, time.Hour})
	var failed, passes atomic.Int32
	s := startSession(t, "", func(_ string, m []map[string]any) reply {
		if dossierRequest(m) != "" {
			passes.Add(1)
		}
		failed.Add(1)
		return stuckGateway
	}, nil)
	s.rt.sync(func() { s.rt.models[event.ActorEagent].client.MaxAttempts = 1 })
	s.type_("@e are you there?")
	// The fifth failure waits an hour; a restart would have been asked
	// for after the third.
	s.waitFor("the waits to run out", func() bool { return failed.Load() >= 5 })
	if n := passes.Load(); n != 0 {
		t.Fatalf("%d dossier calls for a conversation that never went through", n)
	}
}
