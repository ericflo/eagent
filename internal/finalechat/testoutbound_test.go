package finalechat

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Under `go test` a client refuses a server that is not on this machine
// before anything is sent, on every path a request takes: a call, a post
// that would be retried patiently, a download, the event stream. (A test
// run in a shell that holds a real account's token paired a connector with
// the public service for every project it started.)
func TestATestCallsOnlyAServerOnThisMachine(t *testing.T) {
	var sent atomic.Int32
	hc := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		sent.Add(1)
		return nil, errors.New("a request left the test")
	})}
	c := &Client{BaseURL: DefaultBaseURL, Token: "fc_real", HTTP: hc, Patient: true}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	_, errMe := c.Me(ctx)
	_, _, errPost := c.Post(ctx, "thread", PostRequest{Body: "hello", ClientKey: "k1"})
	_, _, errGet := c.Download(ctx, "/api/v1/attachments/a", io.Discard)
	errStream := c.Events(ctx, func(string, []byte) error { return nil })
	for what, err := range map[string]error{"a call": errMe, "a patient post": errPost, "a download": errGet, "the event stream": errStream} {
		if !errors.Is(err, ErrTestOutbound) {
			t.Errorf("%s to the public service: %v", what, err)
		}
	}
	if n := sent.Load(); n != 0 {
		t.Fatalf("%d requests were sent", n)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("the refusals took %s: something waited to try again", took)
	}
	if Transient(ErrTestOutbound) {
		t.Fatal("the refusal reads as a failure that passes")
	}
}

func TestOnThisMachine(t *testing.T) {
	for addr, want := range map[string]bool{
		"http://127.0.0.1:8787":         true,
		"http://127.4.5.6":              true,
		"http://localhost:8787/":        true,
		"http://[::1]:9000":             true,
		DefaultBaseURL:                  false,
		"http://192.168.1.20:8787":      false,
		"http://127.0.0.1.example.com":  false,
		"https://localhost.example.com": false,
		"http://0.0.0.0:8787":           false,
		"":                              false,
		"://":                           false,
	} {
		if got := onThisMachine(addr); got != want {
			t.Errorf("onThisMachine(%q) = %v", addr, got)
		}
	}
}
