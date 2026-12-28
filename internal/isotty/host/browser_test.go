package host

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yazawa/isotty/internal/isotty/host/browser"
)

func TestHostBrowserNamesTheOriginsTheAgentMayOperate(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the test stands a Chrome in on PATH, where Linux looks for one")
	}
	project, home, bin := t.TempDir(), t.TempDir(), t.TempDir()
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := Run(project, "abc123", home, append([]string{"browser"}, args...), &out, io.Discard)
		return out.String(), err
	}

	t.Setenv("PATH", bin)
	if _, err := run("add", "https://review.example.dev"); err == nil || !strings.Contains(err.Error(), "no Chrome or Chromium is on PATH") {
		t.Fatalf("add on a host without Chrome: %v", err)
	}
	if err := os.WriteFile(filepath.Join(bin, "chromium"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	if out, err := run("show"); err != nil || out != "No origin is named for this project.\n" {
		t.Fatalf("show before any: %v\n%s", err, out)
	}
	if _, err := run("add", "https://review.example.dev/pulls"); err == nil || !strings.Contains(err.Error(), "without a path") {
		t.Fatalf("an origin with a path: %v", err)
	}
	out, err := run("add", "https://Review.example.dev/", "http://localhost:5173")
	if err != nil || !strings.Contains(out, "the agent acts as you") || !strings.Contains(out, "  http://localhost:5173\n  https://review.example.dev\n") || !strings.Contains(out, "Run `isotty up`") {
		t.Fatalf("add: %v\n%s", err, out)
	}
	if cfg, err := browser.File.LoadPinned(project, "abc123", home); err != nil || cfg == nil || len(cfg.Origins) != 2 {
		t.Fatalf("pinned: %v, %v", cfg, err)
	}
	if out, err := run("show"); err != nil || !strings.Contains(out, "  https://review.example.dev\n") {
		t.Fatalf("show: %v\n%s", err, out)
	}
	if _, err := run("remove", "https://mail.example.com"); err == nil || !strings.Contains(err.Error(), "is not named for this project") {
		t.Fatalf("removing what was not added: %v", err)
	}
	if out, err := run("remove", "http://localhost:5173"); err != nil || strings.Contains(out, "localhost") || !strings.Contains(out, "  https://review.example.dev\n") {
		t.Fatalf("remove: %v\n%s", err, out)
	}
	if out, err := run("clear"); err != nil || !strings.Contains(out, "No origin is named for this project any more.") {
		t.Fatalf("clear: %v\n%s", err, out)
	}
	if cfg, err := browser.File.LoadPinned(project, "abc123", home); err != nil || cfg != nil {
		t.Fatalf("after clear: %v, %v", cfg, err)
	}
	if out, err := run("add", "--help"); err != nil || !strings.Contains(out, "usage: isotty host browser add <origin>...") || !strings.Contains(out, "the agent acts as you") {
		t.Fatalf("help: %v\n%s", err, out)
	}
}
