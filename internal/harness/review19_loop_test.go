package harness

// The nineteenth review, finding 4: a session resumed with no terminal and
// no new message, whose conversation cannot be used as it is.

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ericflo/eagent/internal/state"
	"github.com/ericflo/eagent/internal/store"
)

// r19ResumeBatch resumes a session with no terminal and no new message and
// runs it to its end. It returns the non-dossier requests the model was
// sent, as text, and how many dossiers it was asked for.
func r19ResumeBatch(t *testing.T, project string, sess *store.Session, cites []string) (rt *Runtime, looks []string, dossiers int) {
	t.Helper()
	var mu sync.Mutex
	model := newScripted(func(_ string, msgs []map[string]any) reply {
		mu.Lock()
		defer mu.Unlock()
		if dossierRequest(msgs) != "" {
			dossiers++
			return reply{text: briefing(cites)}
		}
		if msgs[len(msgs)-1]["role"] == "tool" {
			return hold()
		}
		looks = append(looks, allText(msgs))
		return say("The release notes are drafted; the changelog is still to do.")
	})
	t.Cleanup(model.srv.Close)
	rt, err := Resume(testConfig(model.srv.URL), Options{Project: project}, &fakeUI{}, sess.Path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := contextWithCancel()
	t.Cleanup(cancel)
	done := make(chan int, 1)
	go func() { done <- rt.Run(ctx) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the session did not end")
	}
	mu.Lock()
	defer mu.Unlock()
	return rt, looks, dossiers
}

// A session of the earlier design is resumed with no terminal and no new
// message (eagent -p resume <id>). Before eagent says its closing word,
// the session is picked up as on any resume: the dossier is written from
// the old record, and the closing look reads it. (A session that ends at
// its first quiet moment skipped every restart that the provider had not
// forced, the pick-up among them: the closing look ran on the old file,
// where none of the earlier design's work shows, and eagent reported on a
// session it could see nothing of.)
func TestASessionOfTheEarlierDesignResumedWithNothingToDoIsPickedUpBeforeItsClosingWord(t *testing.T) {
	project, sess, files := r4OldSession(t)
	rt, looks, dossiers := r19ResumeBatch(t, project, sess, []string{files[0] + ":3", files[0] + ":4", files[1] + ":3"})
	evs, err := store.Read(rt.sess.Path)
	if err != nil {
		t.Fatal(err)
	}
	if st := state.Replay(evs); dossiers != 1 || !st.Upgraded() {
		t.Errorf("asked for %d dossiers, the session picked up: %v; want its one dossier written from the old record", dossiers, st.Upgraded())
	}
	for i, look := range looks {
		if !strings.Contains(look, "WHAT THE USER WANTS") {
			t.Errorf("look %d of %d was sent a conversation without the dossier: eagent reports on work it cannot see", i+1, len(looks))
		}
	}
}

// A restart was begun (the new file opened) and the run stopped before
// its dossier was written. Resumed with no terminal and no new message,
// the session finishes that restart before its closing word, as any
// resume does before anything else.
func TestARestartLeftUnfinishedIsFinishedBeforeTheClosingWordOfASessionResumedWithNothingToDo(t *testing.T) {
	t.Setenv("EAGENT_TEST_KEY", "x")
	project := t.TempDir()
	model := newScripted(func(_ string, msgs []map[string]any) reply {
		if msgs[len(msgs)-1]["role"] == "tool" {
			return hold()
		}
		return say("Started on the release notes.")
	})
	t.Cleanup(model.srv.Close)
	first, err := New(testConfig(model.srv.URL), Options{Project: project, Prompt: "@e write the release notes for v2"}, &fakeUI{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := contextWithCancel()
	t.Cleanup(cancel)
	first.Run(ctx)
	// The next run opens a new file for a restart and stops there.
	again, err := Resume(testConfig(model.srv.URL), Options{Project: project}, &fakeUI{}, first.sess.Path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := again.openSubsession("context full", "rollover", 12000); err != nil {
		t.Fatal(err)
	}
	if !again.st.Unfinished() {
		t.Fatal("setup: the restart is not unfinished on the record")
	}
	if err := again.sess.Close(); err != nil {
		t.Fatal(err)
	}
	files, _ := first.sess.Files()
	rt, looks, dossiers := r19ResumeBatch(t, project, first.sess, []string{files[0] + ":3", files[0] + ":4", files[0] + ":5"})
	evs, err := store.Read(rt.sess.Path)
	if err != nil {
		t.Fatal(err)
	}
	if st := state.Replay(evs); dossiers != 1 || st.Unfinished() {
		t.Errorf("asked for %d dossiers, the restart still unfinished: %v; want it finished with its one dossier", dossiers, st.Unfinished())
	}
	for i, look := range looks {
		if !strings.Contains(look, "WHAT THE USER WANTS") {
			t.Errorf("look %d of %d was sent the new file's conversation without its dossier", i+1, len(looks))
		}
	}
}
