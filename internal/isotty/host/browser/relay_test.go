package browser

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A browser that ends as it starts is told, at once and to every try,
// and leaves nothing behind.
func TestRelayTellsOfABrowserThatDoesNotStart(t *testing.T) {
	notChrome := filepath.Join(t.TempDir(), "chrome")
	if err := os.WriteFile(notChrome, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var events []Event
	relay := NewRelay(ProjectConfig{Origins: []string{"https://review.example.dev"}}, notChrome, nil, func(e Event) { events = append(events, e) })
	server := httptest.NewServer(relay.Handler())
	defer server.Close()
	client := &http.Client{Timeout: 10 * time.Second}
	for range 2 {
		resp, err := client.Get(server.URL + "/devtools")
		if err != nil {
			t.Fatal(err)
		}
		body := make([]byte, 512)
		n, _ := resp.Body.Read(body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(body[:n]), "the browser did not start") {
			t.Fatalf("connecting: %d %s", resp.StatusCode, body[:n])
		}
	}
	if resp, err := client.Get(server.URL + "/status"); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("the status after it: %v, %v", resp, err)
	}
	relay.Close("the test ended")
	if len(events) != 0 {
		t.Fatalf("a window that never opened is in the record: %+v", events)
	}
}
