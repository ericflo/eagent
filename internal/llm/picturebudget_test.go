package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// pictureFiles writes n pictures of size bytes each, every one different,
// and returns their paths and base64 encodings, oldest first.
func pictureFiles(t *testing.T, n, size int) (paths, encoded []string) {
	t.Helper()
	dir := t.TempDir()
	for i := range n {
		raw := bytes.Repeat([]byte{byte('a' + i)}, size)
		p := writeFile(t, filepath.Join(dir, fmt.Sprintf("shot%02d.png", i)), raw)
		paths = append(paths, p)
		encoded = append(encoded, base64.StdEncoding.EncodeToString(raw))
	}
	return paths, encoded
}

// onePicturePerTurn is a conversation in which each user message brings
// one of the pictures, as a session that looks at screenshots one by one.
func onePicturePerTurn(paths []string) []Message {
	var msgs []Message
	for i, p := range paths {
		msgs = append(msgs,
			Message{Role: "user", Text: fmt.Sprintf("look %d", i), Images: []Image{{Path: p, MediaType: "image/png"}}},
			Message{Role: "assistant", Text: "seen"})
	}
	return append(msgs, Message{Role: "user", Text: "and now?"})
}

// sizeLimited answers ok while a request's body is at most limit bytes,
// and with status otherwise, as a gateway in front of a provider that
// takes bodies up to a size does. It keeps every body it was sent.
func sizeLimited(t *testing.T, limit *atomic.Int64, status int) (*httptest.Server, func() []string) {
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		if int64(len(raw)) > limit.Load() {
			w.WriteHeader(status)
			fmt.Fprint(w, `{"error":{"message":"Request could not be processed after multiple attempts"}}`)
			return
		}
		chatOK(w)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), bodies...)
	}
}

// A conversation keeps every picture it was shown, and a request carries
// only the newest of them: at most maxRequestImages, however small. The
// older ones are named, with their files, where they were.
func TestARequestCarriesOnlyItsNewestPictures(t *testing.T) {
	paths, encoded := pictureFiles(t, maxRequestImages+5, 64)
	var limit atomic.Int64
	limit.Store(1 << 30)
	srv, bodies := sizeLimited(t, &limit, 500)
	c := NewClient(Endpoint{Protocol: ProtocolChat, BaseURL: srv.URL, Model: "m", APIKey: "k"})
	c.MaxAttempts = 1
	if _, err := c.Complete(context.Background(), Request{Messages: onePicturePerTurn(paths)}, nil); err != nil {
		t.Fatal(err)
	}
	body := bodies()[0]
	for i, enc := range encoded {
		sent := strings.Contains(body, enc)
		if old := i < 5; sent == old {
			t.Fatalf("picture %d of %d: sent = %v", i, len(paths), sent)
		}
		if named := strings.Contains(body, filepath.Base(paths[i])+" was shown earlier"); named != (i < 5) {
			t.Fatalf("picture %d: a note in its place = %v", i, named)
		}
	}
	for i, p := range paths {
		if c.Dropped(p) {
			t.Fatalf("picture %d was never sent, so the requests have not dropped it", i)
		}
	}
}

// The budget keeps a run of pictures from the newest back: once one does
// not fit, none older than it goes, even one that would fit in what is
// left. So a picture leaves the requests once, and every request before
// that renders it the same. Unless strict, the newest picture goes
// whatever its size.
func TestThePictureBudgetKeepsARunFromTheNewest(t *testing.T) {
	dir := t.TempDir()
	file := func(name string, size int) Image {
		return Image{Path: writeFile(t, filepath.Join(dir, name), bytes.Repeat([]byte{'x'}, size)), MediaType: "image/png"}
	}
	// Encoded: tiny 8, big 400, mid 400, newest 136.
	tiny, big, mid, newest := file("tiny.png", 6), file("big.png", 300), file("mid.png", 300), file("newest.png", 100)
	req := Request{Messages: []Message{
		{Role: "user", Text: "a", Images: []Image{tiny, big}},
		{Role: "user", Text: "b", Images: []Image{mid, newest}},
	}}
	kept := func(r Request) []string {
		var out []string
		for _, m := range r.Messages {
			for _, im := range m.Images {
				out = append(out, filepath.Base(im.Path))
			}
		}
		return out
	}
	got := budgetImages(req, 10, 600, true)
	if k := kept(got); strings.Join(k, ",") != "mid.png,newest.png" {
		t.Fatalf("kept %v, want mid and newest: big does not fit, and tiny is older than it", k)
	}
	if !strings.Contains(got.Messages[0].Text, "tiny.png was shown earlier") || !strings.Contains(got.Messages[0].Text, "big.png was shown earlier") {
		t.Fatalf("the first message does not name what it left out: %q", got.Messages[0].Text)
	}
	if len(req.Messages[0].Images) != 2 || req.Messages[0].Text != "a" {
		t.Fatal("budgetImages changed the request it was given")
	}
	if k := kept(budgetImages(req, 10, 100, false)); strings.Join(k, ",") != "newest.png" {
		t.Fatalf("kept %v, want the newest alone, over the budget as it is", k)
	}
	if k := kept(budgetImages(req, 10, 100, true)); len(k) != 0 {
		t.Fatalf("kept %v under a strict budget smaller than any picture", k)
	}
	if k := kept(budgetImages(req, 1, 1<<20, true)); strings.Join(k, ",") != "newest.png" {
		t.Fatalf("kept %v, want one picture", k)
	}
	if got := budgetImages(req, 10, 1<<20, true); len(got.Messages[0].Images) != 2 || got.Messages[0].Text != "a" {
		t.Fatal("a request inside the budget was changed")
	}
}

// What stalled this session: every picture the model looked at stays in
// the conversation, so the requests grew past what the gateway takes, and
// it answered each with a 503 after its own retries. The call went out
// again as it was, and failed again, for good. Now requests with pictures
// that keep failing get smaller, the newest pictures kept, until one goes
// through; the client keeps the smaller budget, and a picture it no
// longer sends is reported as dropped.
func TestPicturesThatKeepFailingAreSentFewerUntilTheCallGoesThrough(t *testing.T) {
	const size = 300 << 10 // 400 KB encoded
	paths, encoded := pictureFiles(t, 4, size)
	var limit atomic.Int64
	limit.Store(1 << 30)
	srv, bodies := sizeLimited(t, &limit, 503)
	var notes []string
	c := NewClient(Endpoint{Protocol: ProtocolChat, BaseURL: srv.URL, Model: "m", APIKey: "k"})
	c.MaxAttempts = 1
	var mu sync.Mutex
	c.OnRetry = func(_ int, err error, _ time.Duration) {
		mu.Lock()
		defer mu.Unlock()
		notes = append(notes, err.Error())
	}
	req := Request{Messages: onePicturePerTurn(paths)}
	if _, err := c.Complete(context.Background(), req, nil); err != nil {
		t.Fatal(err)
	}
	// The gateway now takes a little over two pictures' worth.
	limit.Store(2*size*4/3 + 64<<10)
	for i := range 2 {
		if _, err := c.Complete(context.Background(), req, nil); err == nil {
			t.Fatalf("call %d went through with every picture", i+2)
		}
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "keep failing") || !strings.Contains(notes[0], "newest pictures") {
		t.Fatalf("notes = %q, want one saying the pictures are cut down after the second failure", notes)
	}
	if _, err := c.Complete(context.Background(), req, nil); err != nil {
		t.Fatalf("the call with half the pictures failed: %v", err)
	}
	body := bodies()[3]
	for i, enc := range encoded {
		if sent := strings.Contains(body, enc); sent != (i >= 2) {
			t.Fatalf("picture %d sent = %v, want the two newest alone", i, sent)
		}
	}
	if !c.Dropped(paths[0]) || !c.Dropped(paths[1]) || c.Dropped(paths[3]) {
		t.Fatalf("dropped = %v %v %v %v, want the two oldest", c.Dropped(paths[0]), c.Dropped(paths[1]), c.Dropped(paths[2]), c.Dropped(paths[3]))
	}
	// The budget stays lowered: the next call is not refused first.
	before := len(bodies())
	if _, err := c.Complete(context.Background(), req, nil); err != nil {
		t.Fatal(err)
	}
	if n := len(bodies()) - before; n != 1 {
		t.Fatalf("%d requests for the next call, want 1", n)
	}
}

// A gateway that takes no picture at all ends with the text alone: the
// budget halves down to nothing, and the notes say the text goes alone.
func TestPicturesThatAlwaysFailEndWithTheTextAlone(t *testing.T) {
	paths, encoded := pictureFiles(t, 2, 300<<10)
	var limit atomic.Int64
	limit.Store(64 << 10)
	srv, bodies := sizeLimited(t, &limit, 502)
	c := NewClient(Endpoint{Protocol: ProtocolChat, BaseURL: srv.URL, Model: "m", APIKey: "k"})
	c.MaxAttempts = 1
	req := Request{Messages: onePicturePerTurn(paths)}
	var err error
	for range 8 {
		if _, err = c.Complete(context.Background(), req, nil); err == nil {
			break
		}
	}
	if err != nil {
		t.Fatalf("no call went through: %v", err)
	}
	last := bodies()[len(bodies())-1]
	for _, enc := range encoded {
		if strings.Contains(last, enc) {
			t.Fatal("a picture is still sent")
		}
	}
	if !strings.Contains(last, "the text alone for now") {
		t.Fatal("the request does not say its pictures are left out")
	}
}

// An outage, a rate limit or a key the provider refuses says nothing of
// the request: no picture is given up for it.
func TestFailuresThatAreNotTheRequestsCostNoPicture(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
	}{
		{"rate limit", 429},
		{"bad key", 401},
		{"no credits", 402},
		{"no route", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			paths, encoded := pictureFiles(t, 3, 300<<10)
			var fail atomic.Bool
			fail.Store(true)
			var mu sync.Mutex
			var bodies []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				mu.Lock()
				bodies = append(bodies, string(raw))
				mu.Unlock()
				if fail.Load() {
					w.WriteHeader(tc.status)
					fmt.Fprint(w, `{"error":{"message":"no"}}`)
					return
				}
				chatOK(w)
			}))
			t.Cleanup(srv.Close)
			url := srv.URL
			if tc.status == 0 {
				dead := httptest.NewServer(http.NotFoundHandler())
				url = dead.URL
				dead.Close()
			}
			c := NewClient(Endpoint{Protocol: ProtocolChat, BaseURL: url, Model: "m", APIKey: "k"})
			c.MaxAttempts = 1
			req := Request{Messages: onePicturePerTurn(paths)}
			for range 4 {
				if _, err := c.Complete(context.Background(), req, nil); err == nil {
					t.Fatal("the call went through")
				}
			}
			if b, lowered := c.images.budgetFor(); lowered {
				t.Fatalf("the budget was lowered to %d", b)
			}
			fail.Store(false)
			c.Endpoint.BaseURL = srv.URL
			if _, err := c.Complete(context.Background(), req, nil); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			last := bodies[len(bodies)-1]
			mu.Unlock()
			for i, enc := range encoded {
				if !strings.Contains(last, enc) {
					t.Fatalf("picture %d was left out", i)
				}
			}
		})
	}
}
