package harness

import (
	"strings"
	"testing"

	"github.com/ericflo/eagent/internal/event"
	"github.com/ericflo/eagent/internal/relay"
)

// An agent that writes its findings and a choice for the user in the
// middle of a turn, then works on: the user's phone gets that message as
// the agent wrote it, folded like a report and marked as said mid-turn;
// the record keeps all of it; and eagent's own prompt carries it whole,
// its closing question included. A line on what the agent is about to do
// is not posted. The turn's report follows as it always did.
//
// (Seen 2026-11-29: a 3,170-character write-up ending in four options was
// cut at 2,000 characters in the record, eagent's model read the first
// 1,000 and last 500 of that, and the phone got only its retelling.)
func TestALongMessageMidTurnReachesThePhoneTheRecordAndThePromptWhole(t *testing.T) {
	t.Setenv("EAGENT_TEST_KEY", "x")
	seat := newFakeSeat("All done.")
	seat.hang = true
	useFakeRelays(t, seat)
	fp := newRelayPhone()
	t.Cleanup(fp.srv.Close)
	model := newScripted(func(string, []map[string]any) reply { return hold() })
	t.Cleanup(model.srv.Close)
	project := t.TempDir()
	rt, err := New(relayPhoneConfig(t, project, model.srv.URL, fp), Options{Project: project, Relay: "codex", Interactive: true}, &fakeUI{input: make(chan string, 4)})
	if err != nil {
		t.Fatal(err)
	}
	relayRunLive(t, rt)
	waitFor(t, "the phone poll", func() bool { return fp.getCount() > 0 })
	fp.userReply("Why is the page slow?")
	waitFor(t, "the message at the agent", func() bool { return len(seat.sentTexts()) == 1 })

	const short = "Checking the routes."
	long := "## Why the page is slow\n\n" + strings.Repeat("The list is fetched one row at a time. ", 80) +
		"\n\nWhich should I do?\n1. Fix the list\n2. Remove the rows\n\nSay the word."
	if n := len([]rune(long)); n < 3000 || n < phoneRemarkMin {
		t.Fatalf("setup: the long message is %d characters", n)
	}
	exact := strings.Repeat("é", phoneRemarkMin)
	under := strings.Repeat("é", phoneRemarkMin-1)
	seat.emit(relay.Event{Kind: relay.KindProgress, Text: short},
		relay.Event{Kind: relay.KindProgress, Text: long},
		relay.Event{Kind: relay.KindProgress, Text: under},
		relay.Event{Kind: relay.KindProgress, Text: exact},
		relay.Event{Kind: relay.KindTurn, Text: "All done.", DurationMS: 4000, Tools: 3},
		relay.Event{Kind: relay.KindState, State: "idle"})
	waitFor(t, "the agent's words on the phone", func() bool { return len(relayReports(fp)) == 3 })

	posts := relayReports(fp)
	for i, want := range []string{long, exact} {
		p := posts[i]
		meta, _ := p["meta"].(map[string]any)
		if p["body"] != want {
			t.Errorf("post %d: the phone got %d of %d bytes", i, len(p["body"].(string)), len(want))
		}
		if meta["mid_turn"] != true || meta["relay"] != "codex" || meta["agent"] != "codex" || meta["eagent"] != "relay" || meta["seq"] == nil {
			t.Errorf("post %d: meta %v", i, meta)
		}
		for _, k := range []string{"duration_ms", "tools", "interrupted", "images"} {
			if _, has := meta[k]; has {
				t.Errorf("post %d: a message mid-turn carries the turn's %s", i, k)
			}
		}
		if p["notify"] != false || p["importance"] == "important" {
			t.Errorf("post %d is not quiet: notify %v, importance %v", i, p["notify"], p["importance"])
		}
	}
	end, _ := posts[2]["meta"].(map[string]any)
	if posts[2]["body"] != "All done." || end["mid_turn"] != nil || end["duration_ms"] != float64(4000) || end["tools"] != float64(3) {
		t.Errorf("the turn's report: %q, meta %v", posts[2]["body"], end)
	}
	if n := len(fp.postsWhere(func(p map[string]any) bool {
		body, _ := p["body"].(string)
		return body == short || body == under
	})); n != 0 {
		t.Errorf("%d short remarks were posted as written", n)
	}

	var recorded []string
	var prompt string
	rt.sync(func() {
		for _, ev := range rt.st.Events {
			if ev.Type == event.RelayProgress {
				var d event.RelayProgressData
				_ = ev.Decode(&d)
				recorded = append(recorded, d.Text)
			}
		}
		for _, m := range rt.st.View(&rt.view) {
			prompt += m.Text + "\n"
		}
	})
	if len(recorded) != 4 || recorded[1] != long {
		t.Fatalf("the record kept %d messages, the long one %d of %d bytes", len(recorded), len(recorded[min(1, len(recorded)-1)]), len(long))
	}
	if !strings.Contains(prompt, "<Codex> "+long) {
		t.Errorf("eagent's prompt does not carry the long message whole")
	}
}

// A message mid-turn too long for one post is clipped as a report is, and
// says where the whole of it is.
func TestAMessageMidTurnTooLongForOnePostIsClipped(t *testing.T) {
	t.Setenv("EAGENT_TEST_KEY", "x")
	seat := newFakeSeat("All done.")
	seat.hang = true
	useFakeRelays(t, seat)
	fp := newRelayPhone()
	t.Cleanup(fp.srv.Close)
	model := newScripted(func(string, []map[string]any) reply { return hold() })
	t.Cleanup(model.srv.Close)
	project := t.TempDir()
	rt, err := New(relayPhoneConfig(t, project, model.srv.URL, fp), Options{Project: project, Relay: "codex", Interactive: true}, &fakeUI{input: make(chan string, 4)})
	if err != nil {
		t.Fatal(err)
	}
	relayRunLive(t, rt)
	waitFor(t, "the phone poll", func() bool { return fp.getCount() > 0 })
	fp.userReply("Dump the log")
	waitFor(t, "the message at the agent", func() bool { return len(seat.sentTexts()) == 1 })
	line := strings.Repeat("x", 99) + "\n"
	long := strings.Repeat(line, 3000) + "END" // about 300 KB
	seat.emit(relay.Event{Kind: relay.KindProgress, Text: long})
	waitFor(t, "the post", func() bool { return len(relayReports(fp)) == 1 })
	body, _ := relayReports(fp)[0]["body"].(string)
	const note = "\n\n_(clipped; the whole message is in the session's record)_"
	kept := strings.TrimSuffix(body, note)
	if kept == body || len(kept) > phoneReportMax || !strings.HasPrefix(long, kept+"\n") || len(kept) < phoneReportMax-200 {
		t.Fatalf("the post is %d bytes and ends %q", len(body), body[len(body)-70:])
	}
	var recorded string
	rt.sync(func() {
		for _, ev := range rt.st.Events {
			if ev.Type == event.RelayProgress {
				var d event.RelayProgressData
				_ = ev.Decode(&d)
				recorded = d.Text
			}
		}
	})
	if recorded != long {
		t.Fatalf("the record kept %d of %d bytes", len(recorded), len(long))
	}
}
