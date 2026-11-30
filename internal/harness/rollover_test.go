package harness

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ericflo/eagent/internal/config"
	"github.com/ericflo/eagent/internal/event"
	"github.com/ericflo/eagent/internal/runtimecontrol"
)

// With no number set, the conversation restarts at half the context window
// of the model its calls go to: the configured one, a fallback once the
// route has moved to it, or the one a runtime setting picked. A number in
// the configuration holds whatever the model.
func TestRolloverFollowsTheModelInUse(t *testing.T) {
	t.Setenv("EAGENT_TEST_KEY", "x")
	t.Setenv("OPENROUTER_API_KEY", "x")
	useFakeRelays(t, newFakeSeat("ok"))
	cfg := testConfig("http://127.0.0.1:1") // clients are swapped, never called
	cfg.RolloverTokens = 0
	cfg.Model.ContextTokens, cfg.Model.MaxTokens = 200_000, 32768
	cfg.Model.Fallback = &config.ModelRoute{Protocol: "openai-chat", BaseURL: "http://127.0.0.1:2", Model: "eagent-fallback", APIKeyEnv: "EAGENT_TEST_KEY", ContextTokens: 1_000_000, MaxTokens: 32768}
	rt, err := New(cfg, Options{Project: t.TempDir()}, &fakeUI{input: make(chan string)})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.sess.Close()
	if got := rt.rolloverTokens(); got != 100_000 {
		t.Fatalf("a 200k-window model restarts at %d, want 100000", got)
	}
	// The route moves to the fallback, which has a 1M window.
	m := rt.models[event.ActorEagent]
	m.client = rt.newClient(m.routes[1], event.ActorEagent)
	if got := rt.rolloverTokens(); got != 500_000 {
		t.Fatalf("on the 1M-window fallback it restarts at %d, want 500000", got)
	}
	if w, _ := rt.window(); w != 1_000_000 {
		t.Fatalf("window = %d on the fallback", w)
	}
	// A runtime setting picks a 200k-window model: the size follows it.
	before := runtimecontrol.FromConfig(cfg).Routes
	after := map[string]runtimecontrol.Route{runtimecontrol.RouteEagent: {Provider: "openrouter", Model: "z-ai/glm-5.3", Effort: "high"}}
	swaps, err := rt.routeChanges(before, after)
	if err != nil || len(swaps) != 1 {
		t.Fatalf("pick: %+v %v", swaps, err)
	}
	rt.swapRoute(swaps[0])
	if got := rt.rolloverTokens(); got != 100_000 {
		t.Fatalf("after picking a 200k-window model it restarts at %d, want 100000", got)
	}
	// And a 1M-window one.
	after2 := map[string]runtimecontrol.Route{runtimecontrol.RouteEagent: {Provider: "openrouter", Model: "moonshotai/kimi-k3", Effort: "high"}}
	swaps, err = rt.routeChanges(after, after2)
	if err != nil || len(swaps) != 1 {
		t.Fatalf("second pick: %+v %v", swaps, err)
	}
	rt.swapRoute(swaps[0])
	if got := rt.rolloverTokens(); got != 500_000 {
		t.Fatalf("after picking a 1M-window model it restarts at %d, want 500000", got)
	}
	// A number in the configuration holds whatever the model, while it
	// fits inside what the model's window can take as input.
	rt.cfg.RolloverTokens = 150_000
	if got := rt.rolloverTokens(); got != 150_000 {
		t.Fatalf("a configured 150000 gave %d", got)
	}
	// A configured rollover_tokens larger than the model's input room (such
	// as 300k inherited on a 262k model) falls back to the window's
	// automatic restart size so the conversation still restarts before
	// overflowing the window.
	rt.cfg.RolloverTokens = 300_000
	after3 := map[string]runtimecontrol.Route{runtimecontrol.RouteEagent: {Provider: "openrouter", Model: "z-ai/glm-5.3", Effort: "high"}}
	swaps, err = rt.routeChanges(after2, after3)
	if err != nil || len(swaps) != 1 {
		t.Fatalf("third pick: %+v %v", swaps, err)
	}
	rt.swapRoute(swaps[0])
	if got := rt.rolloverTokens(); got != 100_000 {
		t.Fatalf("300k rollover on a 200k-window model gave %d, want 100000", got)
	}
}

// Reproduces an overstated context_tokens (1M) + rollover_tokens (300k)
// hitting a 262,144-token server that refuses with "request exceeds the
// context window ... in the context (262144)". The refusal triggers a
// dossier pass from the files, teaches the runtime the real 262,144 window,
// lowers the rollover threshold to 131,000 so later subsessions roll over
// proactively inside the conversation, and forgets the learned window if the
// session switches to another model.
func TestContextWindowOverflowTriggersDossierAndLearnsRealWindow(t *testing.T) {
	t.Setenv("OPENROUTER_API_KEY", "x")
	var phase atomic.Int32 // 0=normal, 1=overflow once, 2=after overflow
	var passes atomic.Int32
	var prompt atomic.Int64
	var firstPassFromFiles, secondPassFromFiles atomic.Bool
	s := startSession(t, brief, func(_ string, msgs []map[string]any) reply {
		if ask := dossierRequest(msgs); ask != "" {
			switch passes.Add(1) {
			case 1:
				firstPassFromFiles.Store(strings.Contains(ask, fromTheFiles))
			case 2:
				secondPassFromFiles.Store(strings.Contains(ask, fromTheFiles))
			}
			p := places(ask)
			return reply{text: briefing(p[max(0, len(p)-3):])}
		}
		if phase.CompareAndSwap(1, 2) {
			return reply{
				status: 400,
				body:   `{"error":{"type":"invalid_request_error","message":"request exceeds the context window: prompt (262450 tokens) leaves no room to answer in the context (262144); requests are never truncated"}}`,
			}
		}
		r := hold()
		if strings.Contains(lastUserText(msgs), "kept for you") && msgs[len(msgs)-1]["role"] != "tool" {
			r = say("Back on track.")
		}
		if p := prompt.Swap(0); p > 0 {
			r.prompt = int(p)
		}
		return r
	}, func(c *config.Config) {
		c.Model.ContextTokens, c.Model.MaxTokens = 1_000_000, 32_768
		c.RolloverTokens = 300_000
	})
	s.waitFor("the agent's turn", func() bool { return len(s.events(event.RelayTurn)) == 1 })
	s.settled()

	// Next look hits the 262,144 context window refusal while the user writes
	// directly to eagent.
	phase.Store(1)
	s.type_("@e Dossier time?")
	s.waitFor("first dossier after overflow", func() bool { return len(s.dossiers()) == 1 })
	s.waitFor("answer after recovery", func() bool { return s.ui.answerCount() >= 1 })
	s.settled()

	if !firstPassFromFiles.Load() {
		t.Fatal("first dossier after overflow was not written from the files")
	}
	var win, limit int
	s.rt.sync(func() {
		w, _ := s.rt.window()
		win = int(w)
		limit = int(s.rt.rolloverTokens())
	})
	if win != 262_144 {
		t.Fatalf("learned window = %d, want 262144", win)
	}
	if limit != 131_000 {
		t.Fatalf("rolloverTokens after learning 262144 = %d, want 131000", limit)
	}
	if errs := s.events(event.Error); len(errs) != 0 {
		t.Fatalf("recorded %d error events on a recoverable context overflow, want 0", len(errs))
	}

	// In the new subsession, growing past 131k triggers a proactive dossier
	// inside the conversation (not waiting to crash at 262k again).
	prompt.Store(135_000)
	s.type_("@e status check")
	s.waitFor("second proactive dossier", func() bool { return len(s.dossiers()) == 2 })
	s.settled()
	if secondPassFromFiles.Load() {
		t.Fatal("second dossier fell back to files instead of writing proactively inside the conversation")
	}

	// Switching to another 1M model forgets the learned 262k window, so the
	// configured 300k rollover applies there.
	s.rt.sync(func() {
		before := s.rt.activeSettings.Routes
		after := map[string]runtimecontrol.Route{runtimecontrol.RouteEagent: {Provider: "openrouter", Model: "moonshotai/kimi-k3", Effort: "high"}}
		swaps, err := s.rt.routeChanges(before, after)
		if err != nil || len(swaps) != 1 {
			t.Fatalf("pick: %+v %v", swaps, err)
		}
		s.rt.swapRoute(swaps[0])
		w, _ := s.rt.window()
		win = int(w)
		limit = int(s.rt.rolloverTokens())
	})
	if win != 1_000_000 || limit != 300_000 {
		t.Fatalf("after switching to 1M model: window=%d rollover=%d, want 1000000 and 300000", win, limit)
	}
}

// End to end with no number set: a prompt under half the window carries
// on, and one over it restarts the conversation from a dossier.
func TestConversationRestartsAtHalfTheWindowByDefault(t *testing.T) {
	var prompt atomic.Int64
	s := startSession(t, brief, func(_ string, msgs []map[string]any) reply {
		if ask := dossierRequest(msgs); ask != "" {
			return reply{text: briefing(places(ask)[:3])}
		}
		r := hold()
		if strings.Contains(lastUserText(msgs), "kept for you") && msgs[len(msgs)-1]["role"] != "tool" {
			r = say("Here.")
		}
		if p := prompt.Swap(0); p > 0 {
			r.prompt = int(p)
		}
		return r
	}, func(c *config.Config) {
		// Half of 80,000 is 40,000, and the rest leaves the restart its room.
		c.RolloverTokens = 0
		c.Model.ContextTokens, c.Model.MaxTokens = 80_000, 4096
	})
	s.waitFor("the agent's turn", func() bool { return len(s.events(event.RelayTurn)) == 1 })
	s.settled()
	var limit int
	s.rt.sync(func() { limit = int(s.rt.rolloverTokens()) })
	if limit != 40_000 {
		t.Fatalf("an 80k window restarts at %d, want 40000", limit)
	}
	prompt.Store(25_000)
	s.type_("@e hello")
	s.waitFor("the answer", func() bool { return s.ui.messageCount() == 1 })
	s.settled()
	if n := len(s.dossiers()); n != 0 {
		t.Fatalf("%d dossier(s) at 25,000 of an 80,000 window", n)
	}
	prompt.Store(41_000)
	s.type_("@e and again")
	s.waitFor("the dossier", func() bool { return len(s.dossiers()) == 1 })
}
