package harness

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/ericflo/eagent/internal/store"
)

// The eighteenth review, finding 12. A stop is written to the session's
// inbox between the two looks Take makes: after the look that reads what
// already waits, and before Take's own file, so it is read first and ends
// the run. Take's file is then not the ending run's to take: Take reports
// nothing taken and no error, as it does behind a stop that already
// waited, so the server waits for the run to end and resumes the session
// with it. (Words were recorded into the run that was stopping and
// reported delivered: the run ended with no call made on them, and
// nothing resumed the session. A command or a dismissal came back as an
// error.)
func TestTakeBehindAStopThatLandsBetweenItsLooksTakesNothing(t *testing.T) {
	for _, msg := range []InboxMessage{
		{Type: "message", Text: "one more thing", From: "web"},
		{Type: "answer", Text: "rebase it", From: "web"},
		{Type: "message", Text: "/restart", From: "web"},
		{Type: "dismiss", QuestionID: "q1", From: "web"},
	} {
		t.Run(msg.Type+" "+msg.Text, func(t *testing.T) {
			t.Setenv("EAGENT_TEST_KEY", "x")
			ui := &fakeUI{input: make(chan string)}
			rt, err := New(testConfig("http://127.0.0.1:1"), Options{Project: t.TempDir(), Interactive: true}, ui)
			if err != nil {
				t.Fatal(err)
			}
			ran := make(chan struct{})
			go func() { rt.Run(context.Background()); close(ran) }()
			stamp := inboxStamp
			var once sync.Once
			setFor(t, &inboxStamp, func() (string, error) {
				// Take asks for its file's name after its first look: the
				// stop is written now, under an earlier name.
				once.Do(func() {
					dir := InboxDir(rt.sess.Path)
					name, err := stamp()
					if err == nil {
						err = os.MkdirAll(dir, 0o755)
					}
					if err == nil {
						err = writeInbox(dir, name, InboxMessage{Type: "stop", From: "web"})
					}
					if err != nil {
						t.Error(err)
					}
				})
				return stamp()
			})
			took, err := rt.Take(msg)
			<-ran
			if took || err != nil {
				t.Errorf("Take behind a stop written between its looks: took %v, error %v; want nothing taken and no error (the run is ending)", took, err)
			}
			if left, _ := os.ReadDir(InboxDir(rt.sess.Path)); len(left) != 0 {
				t.Errorf("%d file(s) left in the inbox", len(left))
			}
			evs, err := store.Read(rt.sess.Path)
			if err != nil {
				t.Fatal(err)
			}
			for _, ev := range evs {
				if msg.Text != "" && strings.Contains(string(ev.Data), msg.Text) {
					t.Errorf("the run that was stopping recorded it (%s): the session resumed with it would hold it twice", ev.Type)
				}
			}
		})
	}
}
