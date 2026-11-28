package netx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A test binary connects only to this machine, whatever keys and tokens
// the person running it has: a request to anywhere else fails at once,
// before a name is looked up or a connection is tried. (Tests that
// started real sessions posted to the real FinaleChat and called a real
// model provider.) The addresses here are reserved ones that lead nowhere,
// so this test reaches nothing even on a tree without the rule.
func TestATestBinaryConnectsOnlyToThisMachine(t *testing.T) {
	client := &http.Client{Transport: Transport(), Timeout: 10 * time.Second}
	for _, url := range []string{"https://service.invalid/api/status", "http://192.0.2.1:9/", "http://[2001:db8::1]:9/"} {
		start := time.Now()
		resp, err := client.Get(url)
		if err == nil {
			resp.Body.Close()
			t.Fatalf("%s was reached", url)
		}
		if !strings.Contains(err.Error(), "connects only to this machine") || time.Since(start) > 2*time.Second {
			t.Errorf("%s: %v after %s", url, err, time.Since(start).Round(time.Millisecond))
		}
		if Transient(err) {
			t.Errorf("%s: the refusal reads as an outage to wait out: %v", url, err)
		}
	}
	// A proxy in the environment is not a way out either.
	t.Setenv("HTTPS_PROXY", "http://192.0.2.1:9")
	if tr, ok := Transport().(*http.Transport); !ok || tr.Proxy != nil {
		t.Error("the shared transport would use a proxy")
	}
	// Its own servers are reached as before.
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer local.Close()
	resp, err := client.Get(local.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status %d", resp.StatusCode)
	}
}
