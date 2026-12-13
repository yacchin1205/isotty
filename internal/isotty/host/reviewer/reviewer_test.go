package reviewer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

const testModel = "test-model"

// fakeLocalJev answers 0.9 for a state that holds "Yamada" and 0.1 for any
// other, and records what it was asked.
var fakeURL string

func fakeLocalJev(t *testing.T) *[]map[string]any {
	t.Helper()
	var asked []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.Write([]byte(`{"ok":true}`))
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		asked = append(asked, body)
		state, _ := body["state"].(string)
		score := 0.1
		if strings.Contains(state, "Yamada") {
			score = 0.9
		}
		if strings.Contains(state, "slow") {
			time.Sleep(200 * time.Millisecond)
		}
		if strings.Contains(state, "cut me") {
			w.Header().Set("x-local-jev-truncated", "true")
		}
		model, _ := body["model"].(string)
		if strings.Contains(state, "other model") {
			model = "nli-deberta-large"
		}
		json.NewEncoder(w).Encode(map[string]any{"model": model, "answers": map[string]any{"personal": map[string]any{"type": "noul", "noul": score}}})
	}))
	t.Cleanup(server.Close)
	fakeURL = server.URL
	return &asked
}

func with(t *testing.T, threshold *float64) string {
	t.Helper()
	home := t.TempDir()
	if err := Save(home, Config{Reviewers: []Reviewer{{Name: LocalJev, URL: fakeURL, Model: testModel, Threshold: threshold, Timeout: DefaultTimeout}}}); err != nil {
		t.Fatal(err)
	}
	return home
}

func under(threshold float64) *float64 { return &threshold }

func TestScreenPassesWhatScoresUnderTheHumansThreshold(t *testing.T) {
	asked := fakeLocalJev(t)
	ctx := context.Background()
	if verdict, err := Screen(ctx, t.TempDir(), "Yamada called"); err != nil || verdict.Reviewer != "" || verdict.Pass {
		t.Fatalf("without a reviewer: %+v, %v", verdict, err)
	}
	if len(*asked) != 0 {
		t.Fatal("asked without a reviewer")
	}
	home := with(t, under(0.36))
	verdict, err := Screen(ctx, home, "The meeting moved to 3 pm.")
	if err != nil || !verdict.Pass || verdict.Reviewer != LocalJev || verdict.Score != 0.1 {
		t.Fatalf("nothing personal: %+v, %v", verdict, err)
	}
	first := (*asked)[0]
	if first["model"] != testModel || !strings.Contains(first["questions"].(map[string]any)["personal"].(map[string]any)["instructions"].(string), "real person's name") {
		t.Fatalf("asked %v", first)
	}
	if verdict, err := Screen(ctx, home, "Yamada called"); err != nil || verdict.Pass || verdict.Score != 0.9 {
		t.Fatalf("a name: %+v, %v", verdict, err)
	}
	// The threshold is the human's: the same score passes under a higher one.
	if verdict, err := Screen(ctx, with(t, under(0.95)), "Yamada called"); err != nil || !verdict.Pass {
		t.Fatalf("under 0.95: %+v, %v", verdict, err)
	}
	if note := Note(verdict, nil); !strings.HasPrefix(note, "local-jev 0.10 in ") {
		t.Fatalf("note = %q", note)
	}
}

// At a threshold of 0 the reviewer passes nothing, and its score is there
// for the human to see what scores go with what.
func TestScreenAtAThresholdOfZeroOnlyScores(t *testing.T) {
	fakeLocalJev(t)
	verdict, err := Screen(context.Background(), with(t, under(0)), "The meeting moved to 3 pm.")
	if err != nil || verdict.Pass || verdict.Score != 0.1 || verdict.Reviewer != LocalJev {
		t.Fatalf("verdict = %+v, %v", verdict, err)
	}
}

// The reviewer is shown "..." for the pseudonyms, which read as names.
func TestScreenShowsTheReviewerNoPseudonyms(t *testing.T) {
	asked := fakeLocalJev(t)
	if _, err := Screen(context.Background(), with(t, under(0)), "Person-3f9a2c wrote to Me about [name]."); err != nil {
		t.Fatal(err)
	}
	if state := (*asked)[0]["state"]; state != "... wrote to ... about [name]." {
		t.Fatalf("state = %q", state)
	}
}

// What the reviewer could not judge is no pass.
func TestScreenDoesNotPassWhatItCouldNotJudge(t *testing.T) {
	fakeLocalJev(t)
	ctx := context.Background()
	home := with(t, under(0.36))
	for text, want := range map[string]string{"cut me": "cut the text short", "other model": "not " + testModel} {
		verdict, err := Screen(ctx, home, text)
		if err == nil || !strings.Contains(err.Error(), want) || verdict.Pass || verdict.Reviewer != LocalJev {
			t.Fatalf("%s: %+v, %v", text, verdict, err)
		}
	}
	if _, _, err := Check(ctx, Reviewer{Name: LocalJev, URL: fakeURL, Model: testModel, Threshold: under(0.4), Timeout: DefaultTimeout}); err != nil {
		t.Fatalf("Check: %v", err)
	}
	if err := Alive(Reviewer{URL: fakeURL, Timeout: DefaultTimeout}); err != nil {
		t.Fatalf("Alive: %v", err)
	}
	fakeURL = "http://127.0.0.1:1"
	home = with(t, under(0.36))
	verdict, err := Screen(ctx, home, "anything")
	if err == nil || verdict.Pass || !strings.Contains(Note(verdict, err), "could not judge") {
		t.Fatalf("unreachable: %+v, %v", verdict, err)
	}
	if _, _, err := Check(ctx, Reviewer{Name: LocalJev, URL: fakeURL, Model: testModel, Threshold: under(0.4), Timeout: DefaultTimeout}); err == nil {
		t.Fatal("Check passed an unreachable reviewer")
	}
	if err := Alive(Reviewer{URL: fakeURL, Timeout: DefaultTimeout}); err == nil {
		t.Fatal("Alive passed an unreachable reviewer")
	}
}

func TestConfigRefusesWhatIsNotAReviewer(t *testing.T) {
	for name, r := range map[string]Reviewer{
		"unknown reviewer":   {Name: "other", URL: LocalJevURL, Model: testModel, Threshold: under(0.4), Timeout: DefaultTimeout},
		"not an http(s) URL": {Name: LocalJev, URL: "localhost:8765", Model: testModel, Threshold: under(0.4), Timeout: DefaultTimeout},
		"names no model":     {Name: LocalJev, URL: LocalJevURL, Threshold: under(0.4), Timeout: DefaultTimeout},
		"has no threshold":   {Name: LocalJev, URL: LocalJevURL, Model: testModel, Timeout: DefaultTimeout},
		"from 0 to 1":        {Name: LocalJev, URL: LocalJevURL, Model: testModel, Threshold: under(1.5), Timeout: DefaultTimeout},
		"not a time":         {Name: LocalJev, URL: LocalJevURL, Model: testModel, Threshold: under(0.4)},
	} {
		home := t.TempDir()
		if err := Save(home, Config{Reviewers: []Reviewer{r}}); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(home); err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("%s: Load = %v", name, err)
		}
	}
	// A file that cannot be read is said to the human, not passed over.
	bad := t.TempDir()
	if err := os.WriteFile(ConfigPath(bad), []byte("reviewers:\n  - local-jev\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	verdict, err := Screen(context.Background(), bad, "anything")
	if err == nil || verdict.Pass || !strings.Contains(Note(verdict, err), "could not be asked") {
		t.Fatalf("a file of another shape: %+v, %v", verdict, err)
	}
	fakeURL = LocalJevURL
	home := with(t, under(0.4))
	if cfg, err := Load(home); err != nil || len(cfg.Reviewers) != 1 || *cfg.Reviewers[0].Threshold != 0.4 {
		t.Fatalf("Load = %+v, %v", cfg, err)
	}
	if err := Save(home, Config{}); err != nil {
		t.Fatal(err)
	}
	if cfg, err := Load(home); err != nil || len(cfg.Reviewers) != 0 {
		t.Fatalf("after clearing: %+v, %v", cfg, err)
	}
}

// A reviewer that takes longer than its timeout leaves the answer to the
// human.
func TestScreenGivesUpAfterTheTimeout(t *testing.T) {
	fakeLocalJev(t)
	home := t.TempDir()
	threshold := 0.36
	if err := Save(home, Config{Reviewers: []Reviewer{{Name: LocalJev, URL: fakeURL, Model: testModel, Threshold: &threshold, Timeout: "50ms"}}}); err != nil {
		t.Fatal(err)
	}
	verdict, err := Screen(context.Background(), home, "slow")
	if err == nil || verdict.Pass || !strings.Contains(err.Error(), "did not answer within 50ms") {
		t.Fatalf("verdict = %+v, %v", verdict, err)
	}
	if verdict, err := Screen(context.Background(), home, "quick"); err != nil || !verdict.Pass {
		t.Fatalf("within the timeout: %+v, %v", verdict, err)
	}
}
