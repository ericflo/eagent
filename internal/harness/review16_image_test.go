package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ericflo/eagent/internal/finalechat"
	"github.com/ericflo/eagent/internal/relay"
)

// view_image and send_message attachments follow symlinks with spaces outside
// the project without requiring anyone to have named the path first.
func TestViewImageAndAttachmentsThroughSymlinkWithSpace(t *testing.T) {
	s := startSession(t, "", func(string, []map[string]any) reply { return hold() }, nil)
	real := filepath.Join(t.TempDir(), "Screen Shots")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "shots")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("no symlinks here")
	}
	if err := os.WriteFile(filepath.Join(real, "shot 1.png"), tinyPNG, 0o644); err != nil {
		t.Fatal(err)
	}
	written := filepath.Join(link, "shot 1.png")
	calls := &turnCalls{}
	args, _ := json.Marshal(map[string]string{"path": written})
	if out, isErr, _ := s.rt.runTool(context.Background(), calls, tc("view_image", string(args))); isErr || len(calls.images) != 1 {
		t.Fatalf("view_image: error=%v images=%d %s", isErr, len(calls.images), out)
	}
	atts, err := s.rt.messageAttachments([]any{written})
	if err != nil || len(atts) != 1 {
		t.Fatalf("messageAttachments: err=%v atts=%+v", err, atts)
	}
}

// messageAttachments accepts any regular non-empty file on disk within the
// real limits (<= 8 files, <= 10 MB each), regardless of location or type.
func TestMessageAttachmentsEnforcesRealLimits(t *testing.T) {
	s := startSession(t, "", func(string, []map[string]any) reply { return hold() }, nil)
	dir := t.TempDir()
	notes := filepath.Join(dir, "notes.txt")
	empty := filepath.Join(dir, "empty.txt")
	tooBig := filepath.Join(dir, "big.bin")
	if err := os.WriteFile(notes, []byte("outside project"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tooBig, make([]byte, finalechat.MaxAttachmentSize+1), 0o644); err != nil {
		t.Fatal(err)
	}

	atts, err := s.rt.messageAttachments([]any{notes})
	if err != nil || len(atts) != 1 || atts[0].Name != "notes.txt" {
		t.Fatalf("non-image outside project: err=%v atts=%+v", err, atts)
	}
	if _, err := s.rt.messageAttachments([]any{empty}); err == nil || !strings.Contains(err.Error(), "is empty") {
		t.Fatalf("empty file: %v", err)
	}
	if _, err := s.rt.messageAttachments([]any{tooBig}); err == nil || !strings.Contains(err.Error(), "limit is 10 MB") {
		t.Fatalf("oversized file: %v", err)
	}
	if _, err := s.rt.messageAttachments([]any{dir}); err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Fatalf("directory: %v", err)
	}
	tooMany := make([]any, finalechat.MaxAttachments+1)
	for i := range tooMany {
		tooMany[i] = notes
	}
	if _, err := s.rt.messageAttachments(tooMany); err == nil || !strings.Contains(err.Error(), "at most 8 attachments") {
		t.Fatalf("too many attachments: %v", err)
	}
}

// A finished turn with pictures (in d.Images or named by local path in d.Text)
// tells eagent in the tail not to skip send_message on the phone because the
// folded report only carries paths as text.
func TestTurnEndTailRemindsToAttachPictures(t *testing.T) {
	tailFor := func(t *testing.T, withPhone bool, ev relay.Event) string {
		t.Helper()
		var seen tails
		if withPhone {
			fp := newPhoneFake(false)
			t.Cleanup(fp.srv.Close)
			g := phoneStart(t, fp, "", true, func(_ string, msgs []map[string]any) reply {
				seen.add(lastUserText(msgs))
				return hold()
			}, nil)
			g.seat.emit(ev, relay.Event{Kind: relay.KindState, State: "idle"})
			waitFor(t, "the turn-end look", func() bool { return seen.find("finished a turn") != "" })
			return seen.find("finished a turn")
		}
		s := startSession(t, "", func(_ string, msgs []map[string]any) reply {
			seen.add(lastUserText(msgs))
			return hold()
		}, nil)
		s.seat.emit(ev, relay.Event{Kind: relay.KindState, State: "idle"})
		s.waitFor("the turn-end look", func() bool { return seen.find("finished a turn") != "" })
		return seen.find("finished a turn")
	}

	t.Run("phone with Images", func(t *testing.T) {
		got := tailFor(t, true, relay.Event{Kind: relay.KindTurn, Text: "Done.", Images: []string{"/tmp/probe.png"}})
		if !strings.Contains(got, "folded report carries only paths as text") || !strings.Contains(got, "do not skip send_message") {
			t.Fatalf("phone tail missing folded-report image reminder:\n%s", got)
		}
	})
	t.Run("phone with image path in text", func(t *testing.T) {
		got := tailFor(t, true, relay.Event{Kind: relay.KindTurn, Text: "Stills:\n- /tmp/out/film_sheet.png\n"})
		if !strings.Contains(got, "folded report carries only paths as text") {
			t.Fatalf("phone tail missed image path in text:\n%s", got)
		}
	})
	t.Run("no phone with Images", func(t *testing.T) {
		got := tailFor(t, false, relay.Event{Kind: relay.KindTurn, Text: "Done.", Images: []string{"/tmp/probe.png"}})
		if !strings.Contains(got, "attach the ones worth showing with send_message") || strings.Contains(got, "folded report") {
			t.Fatalf("terminal tail unexpected:\n%s", got)
		}
	})
	t.Run("phone with no local images", func(t *testing.T) {
		got := tailFor(t, true, relay.Event{Kind: relay.KindTurn, Text: "Fixed png decoding; see https://example.com/a.png and preview.png.bak."})
		if strings.Contains(got, "produced or referenced pictures") {
			t.Fatalf("tail falsely reported pictures:\n%s", got)
		}
	})
}

func TestTextMentionsLocalImage(t *testing.T) {
	for _, wantTrue := range []string{
		"Progress image: /tmp/probe.png",
		"Saved out/stills/s51_sheet.jpg.",
		"See ![preview](/tmp/shot.webp)",
		"out=/tmp/frame.gif",
		"Look at '/tmp/Screen Shots/shot 1.JPEG'",
	} {
		if !textMentionsLocalImage(wantTrue) {
			t.Errorf("textMentionsLocalImage(%q) = false, want true", wantTrue)
		}
	}
	for _, wantFalse := range []string{
		"Fixed png decoding",
		"See https://example.com/banner.png",
		"![logo](http://example.com/logo.webp)",
		"Backed up to preview.png.bak",
		"Extension .png is supported",
	} {
		if textMentionsLocalImage(wantFalse) {
			t.Errorf("textMentionsLocalImage(%q) = true, want false", wantFalse)
		}
	}
}
