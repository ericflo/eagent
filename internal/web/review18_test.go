package web

import (
	"context"
	"testing"
)

// The eighteenth review, finding 13: the serve says which sessions it
// brought back with a reply from the phone, and with which reply, so the
// reply watcher it then starts looks at them once they have stopped. One
// brought back with no reply is not among them.
func TestARestoreSaysWhichSessionsCameBackWithAPhoneReply(t *testing.T) {
	s, project := newTestServer(t)
	var ids []string
	for range 2 {
		sess := newSession(t, project)
		_ = sess.Close()
		ids = append(ids, sess.ID)
		s.running[sess.ID] = fakeHosted()
	}
	s.rememberHosted()
	stubRestore(t, map[string]string{ids[1]: "/quit"}, nil)
	resumed := New(project, nil).restoreHosted(context.Background())
	if len(resumed) != 1 || resumed[0].Session.ID != ids[1] || resumed[0].Reply != "m-"+ids[1] {
		t.Fatalf("the restore names %+v; want the session it resumed with a reply, by that reply's id", resumed)
	}
}
