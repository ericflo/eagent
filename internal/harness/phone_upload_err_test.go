package harness

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ericflo/eagent/internal/event"
	"github.com/ericflo/eagent/internal/finalechat"
)

func TestUploadFailureReason(t *testing.T) {
	quotaErr := &finalechat.Error{
		Status:  http.StatusRequestEntityTooLarge,
		Code:    "storage_quota",
		Message: "This account's attachment storage is full (5 GiB). Delete threads or messages that carry attachments to free space.",
	}
	if got := uploadFailureReason(quotaErr); got != quotaErr.Message {
		t.Fatalf("got %q, want %q", got, quotaErr.Message)
	}
	if got := uploadFailureReason(&finalechat.Error{Status: 502}); got != "finalechat: HTTP 502" {
		t.Fatalf("got %q, want %q", got, "finalechat: HTTP 502")
	}
	if got := uploadFailureReason(errors.New("line1\nline2")); got != "line1 line2" {
		t.Fatalf("got %q, want %q", got, "line1 line2")
	}
}

func TestPhoneUploadFallbackIncludesServerReason(t *testing.T) {
	var mu sync.Mutex
	var fallbackBody string
	const serverMsg = "This account's attachment storage is full (5 GiB). Delete threads or messages that carry attachments to free space."

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{"code": "storage_quota", "message": serverMsg},
			})
			return
		}
		var req struct {
			Body string `json:"body"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		fallbackBody = req.Body
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]any{"id": "msg-1"},
			"thread":  map[string]any{"id": "thr-1"},
		})
	}))
	defer srv.Close()

	imgPath := filepath.Join(t.TempDir(), "anchors.jpg")
	if err := os.WriteFile(imgPath, []byte("fake-jpeg"), 0o644); err != nil {
		t.Fatal(err)
	}

	p := &phone{
		client:   &finalechat.Client{BaseURL: srv.URL, Token: "fc_test", HTTP: srv.Client()},
		ref:      finalechat.Ref("eagent:test"),
		sid:      "test",
		posted:   map[string]bool{},
		features: map[string]bool{"idempotency": true},
	}

	atts := []event.Attachment{{
		Name:        "anchors.jpg",
		Path:        imgPath,
		ContentType: "image/jpeg",
		Size:        9,
	}}
	p.postMessage(t.Context(), 42, "42", "Here is the render.", "normal", atts)

	mu.Lock()
	got := fallbackBody
	mu.Unlock()
	if !strings.Contains(got, "could not be uploaded: "+serverMsg) {
		t.Fatalf("fallback body did not include server reason:\n%s", got)
	}
}
