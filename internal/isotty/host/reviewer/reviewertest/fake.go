// Package reviewertest stands in for local-jev in the tests of what asks it.
package reviewertest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yazawa/isotty/internal/isotty/host/reviewer"
)

// Model is the model the fake local-jev answers with.
const Model = "test-model"

// LocalJev makes home ask a local-jev that gives each state the score of
// score, and pass what scores under threshold, until the test ends. It
// returns where the fake listens.
func LocalJev(t *testing.T, home string, threshold float64, score func(state string) float64) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.Write([]byte(`{"ok":true}`))
			return
		}
		var body struct {
			Model string `json:"model"`
			State string `json:"state"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		json.NewEncoder(w).Encode(map[string]any{"model": body.Model, "answers": map[string]any{"personal": map[string]any{"type": "noul", "noul": score(body.State)}}})
	}))
	t.Cleanup(server.Close)
	if err := reviewer.Save(home, reviewer.Config{Reviewers: []reviewer.Reviewer{{Name: reviewer.LocalJev, URL: server.URL, Model: Model, Threshold: &threshold, Timeout: reviewer.DefaultTimeout}}}); err != nil {
		t.Fatal(err)
	}
	return server.URL
}
