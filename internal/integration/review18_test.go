package integration

import (
	"context"
	"slices"
	"testing"
	"time"
)

// The eighteenth review, finding 13. A serve that starts brings back a
// session the last one was running, with the earliest reply that waits in
// its thread: a /quit, after which the user wrote once more. The session
// stops at once on the /quit, and its closing note is then the thread's
// latest message, so no sweep finds the thread. The serve tells the
// watcher which sessions it brought back with a reply, and the watcher
// looks at those once they have stopped, as it does at the ones it resumes
// itself: the message after the /quit resumes the session. (It waited in
// the thread until the user wrote yet again.)
func TestAMessageAfterAQuitTheServeBroughtASessionBackWithResumesIt(t *testing.T) {
	sid, f, host, _ := r13QuitWaiting(t, "/quit", "actually fix the login bug")
	t.Setenv("FINALECHAT_URL", f.srv.URL)
	t.Setenv("FINALECHAT_TOKEN", "fc_fixture")
	// The serve's restore: the session comes back with the reply that
	// waited longest, and has stopped again before the watch begins.
	info := r6Info(t, host.project, sid)
	reply, ok, err := PendingReply(context.Background(), host.project, info)
	if err != nil || !ok || reply.ID != "m1" || reply.Text != "/quit" {
		t.Fatalf("setup: the restore would bring it back with %#v, %v, %v; want the /quit", reply, ok, err)
	}
	if err := host.Resume(sid, reply); err != nil {
		t.Fatal(err)
	}
	if p := r10Preview(f, sid); p != "system" || host.Hosted(sid) {
		t.Fatalf("setup: the thread's latest message is from %q and the session runs: %v; want its closing note, stopped", p, host.Hosted(sid))
	}
	ctx, cancel := context.WithCancel(context.Background())
	stop := StartResumeWatcher(ctx, host.project, host, t.Logf, Resumed{Session: info, Reply: reply.ID})
	defer func() { cancel(); stop() }()
	for deadline := time.Now().Add(5 * time.Second); !slices.Contains(r13Resumed(host), "m2"); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("resumed with %v; want the /quit and then the message after it", r13Resumed(host))
		}
	}
	if got := r13Resumed(host); len(got) != 2 {
		t.Fatalf("resumed with %v; want the /quit and the message after it, once each", got)
	}
}
