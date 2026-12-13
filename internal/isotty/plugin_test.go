package isotty

import (
	"bytes"
	"strings"
	"testing"

	hostreviewer "github.com/yazawa/isotty/internal/isotty/host/reviewer"
	"github.com/yazawa/isotty/internal/isotty/host/reviewer/reviewertest"
)

func TestPluginReviewerIsSetUpByTheHuman(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ISOTTY_HOME", home)
	var out, errOut bytes.Buffer
	app := &App{stdout: &out, stderr: &errOut}
	const nowhere = "http://127.0.0.1:1"
	run := func(args ...string) error { out.Reset(); return app.runPlugin(append([]string{"reviewer"}, args...)) }
	reviewers := func() []hostreviewer.Reviewer {
		cfg, err := hostreviewer.Load(home)
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Reviewers
	}

	// The model and the threshold are the human's to give: isotty has none.
	if err := run("add", "local-jev", "--threshold", "0.4"); err == nil || !strings.Contains(err.Error(), "names no model") {
		t.Fatalf("add without a model: %v", err)
	}
	if err := run("add", "local-jev", "--model", reviewertest.Model); err == nil || !strings.Contains(err.Error(), "has no threshold") {
		t.Fatalf("add without a threshold: %v", err)
	}
	if err := run("add", "other", "--model", "m", "--threshold", "0.4"); err == nil || !strings.Contains(err.Error(), "unknown reviewer") {
		t.Fatalf("add an unknown reviewer: %v", err)
	}
	// Nothing answers: the guide names the model, and nothing is saved.
	if err := run("add", "local-jev", "--url", nowhere, "--model", reviewertest.Model, "--threshold", "0.4"); err == nil || !strings.Contains(err.Error(), "was not set") {
		t.Fatalf("add without local-jev: %v", err)
	}
	if !strings.Contains(errOut.String(), "local-jev serve --model "+reviewertest.Model) || len(reviewers()) != 0 {
		t.Fatalf("guide:\n%s\nreviewers: %+v", errOut.String(), reviewers())
	}

	at := reviewertest.LocalJev(t, t.TempDir(), 0, func(string) float64 { return 0.1 })
	if err := run("add", "local-jev", "--url", at, "--model", reviewertest.Model, "--threshold", "0.4"); err != nil || !strings.Contains(out.String(), "It answered 0.10 in ") || !strings.Contains(out.String(), "threshold 0.40") {
		t.Fatalf("add: %v\n%s", err, out.String())
	}
	// Another threshold keeps the model and where it listens.
	if err := run("add", "local-jev", "--threshold", "0"); err != nil || !strings.Contains(out.String(), "threshold 0.00") {
		t.Fatalf("add another threshold: %v\n%s", err, out.String())
	}
	if got := reviewers(); len(got) != 1 || got[0].Model != reviewertest.Model || got[0].URL != at || *got[0].Threshold != 0 {
		t.Fatalf("reviewers = %+v", got)
	}
	if err := run("add", "local-jev", "--timeout", "soon"); err == nil || !strings.Contains(err.Error(), "not a time") {
		t.Fatalf("a timeout that is no time: %v", err)
	}
	if err := run("add", "local-jev", "--timeout", "2m"); err != nil || reviewers()[0].Timeout != "2m" || !strings.Contains(out.String(), "timeout 2m") {
		t.Fatalf("another timeout: %v, %+v\n%s", err, reviewers(), out.String())
	}
	if err := run("add", "local-jev", "--threshold", "1.5"); err == nil || !strings.Contains(err.Error(), "from 0 to 1") {
		t.Fatalf("a threshold over 1: %v", err)
	}
	if err := run("show"); err != nil || !strings.Contains(out.String(), "threshold 0.00") || !strings.Contains(out.String(), "  up") {
		t.Fatalf("show: %v\n%s", err, out.String())
	}
	if err := run("remove", "local-jev"); err != nil || len(reviewers()) != 0 {
		t.Fatalf("remove: %v, %+v", err, reviewers())
	}
	if err := run("remove", "local-jev"); err == nil {
		t.Fatal("removed twice")
	}
	if err := run("show"); err != nil || !strings.Contains(out.String(), "No reviewer") {
		t.Fatalf("show after remove: %v\n%s", err, out.String())
	}
	if err := run(); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("no verb: %v", err)
	}
}
