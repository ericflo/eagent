package relay

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The eighteenth review, finding 11. Claude leaves a conversation the seat
// has read (/clear) and later comes back to it (/resume). The seat reads
// on from the byte where it stopped reading it, so everything after that
// byte is news: also what Claude wrote there before its hook told the
// seat it was back, a message of the user's that arrived and the turn on
// it. (The seat read on from that byte and then judged what it read by
// the time of the move: lines stamped before the seat learned of the move
// were taken for history. The turn's report never reached eagent, and
// the message was reported unconfirmed.)
func TestWhatClaudeWroteInAConversationItCameBackToIsNews(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	project := filepath.Join(cfg, "projects", "-work")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	a, b := filepath.Join(project, "a-id.jsonl"), filepath.Join(project, "b-id.jsonl")
	writeLines(t, a, claudeTurnLines("sort the shelves", "Sorted.", time.Now().Add(-time.Minute))...)
	state := t.TempDir()
	spool := filepath.Join(state, "after_turn")
	sr4ClaudeHook(t, spool, "a-id", a, "startup")
	s := newSeat(Spec{Spool: spool, StatusFile: filepath.Join(state, "claude-session.json"), Hook: "eagent relay-hook"}, claudeAgent{}, &fakeHost{alive: true}, "r18-back-"+filepath.Base(state), "a-id")
	s.state, s.poll = "idle", piLook
	go s.watch()
	t.Cleanup(s.Close)
	turns := map[string]int{}
	confirmed := false
	deadline := time.After(6 * time.Second)
	until := func(match func(Event) bool) bool {
		for {
			select {
			case ev := <-s.events:
				if ev.Kind == KindTurn {
					turns[ev.Text]++
				}
				confirmed = confirmed || ev.Kind == KindDelivered && ev.OK && ev.SendID == "r1"
				if match(ev) {
					return true
				}
			case <-deadline:
				return false
			}
		}
	}
	turn := func(text string) func(Event) bool {
		return func(ev Event) bool { return ev.Kind == KindTurn && ev.Text == text }
	}
	if !until(func(ev Event) bool { return ev.Kind == KindInner && ev.Transcript == a }) {
		t.Fatal("the seat never found the first conversation")
	}
	sr4ClaudeHook(t, spool, "b-id", b, "clear")
	if !eventually(func() bool { return s.innerID() == "b-id" }) {
		t.Fatal("never followed /clear")
	}
	writeLines(t, b, claudeTurnLines("hello", "Hi.", time.Now())...)
	if !until(turn("Hi.")) {
		t.Fatalf("the turn in the new conversation was not reported: %v", turns)
	}
	// /resume of the first conversation, then the message; looks that
	// still find Claude on the second; then the hook.
	s.track("r1", "now test it", "queue")
	appendLines(t, a, claudeTurnLines("now test it", "Tested.", time.Now())...)
	within(looks(4), func() bool { return false })
	sr4ClaudeHook(t, spool, "a-id", a, "resume")
	if !until(turn("Tested.")) || !confirmed || turns["Tested."] != 1 {
		t.Fatalf("turns %v, r1 confirmed %v; want the message in the conversation Claude came back to confirmed and its turn reported once", turns, confirmed)
	}
}
