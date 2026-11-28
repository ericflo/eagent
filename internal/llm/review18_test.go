package llm

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// The eighteenth review, finding 15. A provider refuses a request in
// words that read as a complaint about a picture, or as a model that
// takes none, and the retry with the pictures left out is refused in the
// same way, or gets no answer: nothing shows that the complaint was about
// a picture. No picture is written down as refused for it, and the model
// is not taken for text-only: the next call sends the pictures again.
// (The pictures were written down as refused before the retry, also ones
// the provider had taken before, and the record then hid them from every
// later call and route as "the provider refused it"; a client found
// text-only that way sent no picture again.)
func TestARefusalThatLeavingThePicturesOutDoesNotGetPastIsNotAboutThem(t *testing.T) {
	const (
		limit    = `{"error":{"message":"Llama-3.2-90B-Vision-Instruct: max_tokens (32768) exceeds maximum output tokens (8192)","type":"invalid_request_error"}}`
		content  = `{"error":{"message":"Invalid content: tool_call_id is required for a tool message.","type":"invalid_request_error"}}`
		tooLarge = `{"error":{"message":"Request body exceeds the 8 MiB limit.","type":"invalid_request_error"}}`
		badImage = `{"error":{"message":"Invalid image.","type":"invalid_request_error","code":"invalid_image"}}`
	)
	refuse := func(status int, body string) func(http.ResponseWriter) {
		return func(w http.ResponseWriter) { w.WriteHeader(status); fmt.Fprint(w, body) }
	}
	drop := func(w http.ResponseWriter) {
		if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
			conn.Close()
		}
	}
	for _, tc := range []struct {
		name string
		// The answers to the failing call's posts, in order; the last one
		// answers every post after it.
		answers []func(http.ResponseWriter)
	}{
		{"a limit that is no picture's, in words that name one", []func(http.ResponseWriter){refuse(400, limit)}},
		{"a fault of the request's own, in words a text-only model uses", []func(http.ResponseWriter){refuse(400, content)}},
		{"too large, then the same fault with the new picture left out", []func(http.ResponseWriter){refuse(413, tooLarge), refuse(400, content)}},
		{"a picture named, then no answer without it", []func(http.ResponseWriter){refuse(400, badImage), drop}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			a := writeFile(t, filepath.Join(dir, "a.png"), pngOf(t, 10, 10))
			b := writeFile(t, filepath.Join(dir, "b.png"), pngOf(t, 20, 20))
			aData := base64.StdEncoding.EncodeToString(mustRead(t, a))
			bData := base64.StdEncoding.EncodeToString(mustRead(t, b))
			var failing atomic.Bool
			var failed atomic.Int32
			url, bodies := scripted(t, func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
				if !failing.Load() {
					chatOK(w)
					return
				}
				n := int(failed.Add(1))
				tc.answers[min(n, len(tc.answers))-1](w)
			})
			c := NewClient(Endpoint{Protocol: ProtocolChat, BaseURL: url, Model: "m", APIKey: "k"})
			c.MaxAttempts = 1
			first := Message{Role: "user", Text: "first", Images: []Image{{Path: a, MediaType: "image/png"}}}
			// The provider takes a.
			if _, err := c.Complete(context.Background(), Request{Messages: []Message{first}}, nil); err != nil {
				t.Fatal(err)
			}
			req := Request{Messages: []Message{first, {Role: "assistant", Text: "seen"},
				{Role: "user", Text: "second", Images: []Image{{Path: b, MediaType: "image/png"}}}}}
			failing.Store(true)
			if _, err := c.Complete(context.Background(), req, nil); err == nil {
				t.Fatal("the call should have failed")
			}
			if got := c.TakeRefusedImages(); len(got) != 0 {
				t.Errorf("%v reported refused, though leaving pictures out got past nothing: the record would hide them for good", got)
			}
			if c.rejectsImages.Load() {
				t.Error("the model is taken for text-only, though the request was refused the same without pictures")
			}
			failing.Store(false)
			if _, err := c.Complete(context.Background(), req, nil); err != nil {
				t.Fatal(err)
			}
			got := bodies()
			if last := got[len(got)-1]; !strings.Contains(last, aData) || !strings.Contains(last, bData) {
				t.Errorf("the next call went out without a picture: a sent %v, b sent %v", strings.Contains(last, aData), strings.Contains(last, bData))
			}
		})
	}
}
