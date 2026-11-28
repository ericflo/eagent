package llm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// The eighteenth review, finding 15. A provider refuses a request in
// words that read as a complaint about a picture, or as a model that
// takes none, and the call then fails with the pictures left out in a way
// that says nothing of the request: refused the same, rate-limited,
// overloaded, or with no answer. Nothing shows that the complaint was
// about a picture. No picture is written down as refused for it, and the
// model is not taken for text-only: the next call sends the pictures
// again. (The pictures were written down as refused before the retry,
// also ones the provider had taken before, and the record then hid them
// from every later call and route as "the provider refused it"; a client
// found text-only that way sent no picture again.)
func TestARefusalThatLeavingThePicturesOutDoesNotGetPastIsNotAboutThem(t *testing.T) {
	const (
		limit    = `{"error":{"message":"Llama-3.2-90B-Vision-Instruct: max_tokens (32768) exceeds maximum output tokens (8192)","type":"invalid_request_error"}}`
		content  = `{"error":{"message":"Invalid content: tool_call_id is required for a tool message.","type":"invalid_request_error"}}`
		tooLarge = `{"error":{"message":"Request body exceeds the 8 MiB limit.","type":"invalid_request_error"}}`
		badImage = `{"error":{"message":"Invalid image.","type":"invalid_request_error","code":"invalid_image"}}`
		busy     = `{"error":{"message":"The service is busy; try again shortly.","type":"server_error"}}`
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
		{"a picture named, then a rate limit without it", []func(http.ResponseWriter){refuse(400, badImage), refuse(429, busy)}},
		{"a picture named, then the provider overloaded without it", []func(http.ResponseWriter){refuse(400, badImage), refuse(503, busy)}},
		{"that limit with the new picture left out too, then a rate limit with none", []func(http.ResponseWriter){refuse(400, limit), refuse(400, limit), refuse(429, busy)}},
		{"words a text-only model uses, then a rate limit without pictures", []func(http.ResponseWriter){refuse(400, content), refuse(429, busy)}},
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

// The eighteenth review, finding 16. A tool call's text may itself name
// the markup a model's arguments can leak in: it reaches the tool whole,
// and nothing in it becomes an argument. Only a value that ends in nothing
// but whole leaked pairs is a leak. (Any "<arg_key>" in a value cut the
// value there: a message to the user or to an agent lost its end, with no
// error, and a pair quoted in it was read as arguments of the call.)
func TestTextThatNamesTheLeakedArgumentMarkupIsNotCut(t *testing.T) {
	for _, text := range []string{
		"Fixed internal/llm/parse.go so <arg_key> in prose is safe; all 42 tests pass.",
		"42 <arg_key> is where the old code cut",
		"A leak looks like <arg_key>mode</arg_key><arg_value>interrupt</arg_value> inside a string; the parser handles it.",
		"Two shapes: <arg_key>a</arg_key><arg_value>1</arg_value> and <arg_key>important</arg_key><arg_value>true</arg_value>",
		"An unfinished one: <arg_key>mode</arg_key><arg_value>interrupt",
	} {
		raw, _ := json.Marshal(map[string]any{"text": text})
		obj, err := ArgsObject(raw)
		if err != nil || len(obj) != 1 || obj["text"] != text {
			t.Errorf("the tool gets %#v, %v; want the text whole and nothing else:\n%s", obj, err, text)
		}
	}
	// A leak is still mended: the value ends in whole pairs and nothing else.
	obj, err := ArgsObject(json.RawMessage(`{"tasks":"[\"t1\"]\n<arg_key>timeout_seconds</arg_key>\n<arg_value>600</arg_value>\n<arg_key>mode</arg_key><arg_value>queue</arg_value>\n"}`))
	if err != nil || len(obj) != 3 || obj["timeout_seconds"] != int64(600) || obj["mode"] != "queue" || fmt.Sprint(obj["tasks"]) != "[t1]" {
		t.Errorf("a leak was not mended: %#v, %v", obj, err)
	}
	// So is one that runs on into more of the model's own markup.
	for _, end := range []string{`</tool_call>`, `\n</tool_call></tool_call>`, `</tool_call><|observation|>`} {
		obj, err = ArgsObject(json.RawMessage(`{"tasks":"[\"t1\"]<arg_key>timeout_seconds</arg_key><arg_value>600</arg_value>` + end + `"}`))
		if err != nil || len(obj) != 2 || obj["timeout_seconds"] != int64(600) || fmt.Sprint(obj["tasks"]) != "[t1]" {
			t.Errorf("a leak that ends in %s was not mended: %#v, %v", end, obj, err)
		}
	}
}
