package browser

import (
	"os"
	"strings"
	"testing"
)

func TestParseOriginTakesASiteAndNothingOfAPage(t *testing.T) {
	for raw, want := range map[string]string{
		"https://review.example.dev":      "https://review.example.dev",
		"https://Review.Example.dev/":     "https://review.example.dev",
		"https://review.example.dev:443":  "https://review.example.dev",
		"https://review.example.dev:8443": "https://review.example.dev:8443",
		"http://localhost:5173":           "http://localhost:5173",
		"http://[::1]:8080":               "http://[::1]:8080",
	} {
		if got, err := ParseOrigin(raw); err != nil || got != want {
			t.Errorf("ParseOrigin(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"review.example.dev", "ftp://example.dev", "https://example.dev/app", "https://example.dev/?q=1", "https://user@example.dev", "https://", "file:///etc/passwd"} {
		if got, err := ParseOrigin(raw); err == nil {
			t.Errorf("ParseOrigin(%q) = %q, want a refusal", raw, got)
		}
	}
}

func TestWithinGoesByTheOriginAlone(t *testing.T) {
	cfg := ProjectConfig{Origins: []string{"https://review.example.dev", "http://localhost:5173"}}
	for raw, want := range map[string]bool{
		"https://review.example.dev/pulls/1?tab=files#L3": true,
		"https://REVIEW.example.dev:443/":                 true,
		"http://localhost:5173/":                          true,
		"http://review.example.dev/":                      false,
		"https://review.example.dev.evil.test/":           false,
		"https://evil.test/https://review.example.dev/":   false,
		"https://sub.review.example.dev/":                 false,
		"http://localhost:5174/":                          false,
		"about:blank":                                     false,
	} {
		if got := cfg.Within(raw); got != want {
			t.Errorf("Within(%q) = %v, want %v", raw, got, want)
		}
	}
}

// The origins are pinned on the host: the synced file, which the VM can
// write, is served only while it says what the human accepted.
func TestOriginsArePinned(t *testing.T) {
	project, home := t.TempDir(), t.TempDir()
	if cfg, err := File.LoadPinned(project, "abc", home); err != nil || cfg != nil {
		t.Fatalf("no origin yet: %v, %v", cfg, err)
	}
	var cfg ProjectConfig
	if !cfg.Add("https://review.example.dev") || cfg.Add("https://review.example.dev") {
		t.Fatal("an origin is added once")
	}
	if err := File.Save(project, "abc", home, cfg); err != nil {
		t.Fatal(err)
	}
	if pinned, err := File.LoadPinned(project, "abc", home); err != nil || pinned == nil || pinned.Summary() != "https://review.example.dev" {
		t.Fatalf("pinned: %v, %v", pinned, err)
	}
	if err := os.WriteFile(File.Path(project), []byte("origins:\n- https://review.example.dev\n- https://mail.example.com\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := File.LoadPinned(project, "abc", home); err == nil || !strings.Contains(err.Error(), "differs from what is pinned on this host") {
		t.Fatalf("an origin written in the VM: %v", err)
	}
	// The origins are a set: in another order they are what was pinned,
	// and come in the one order.
	cfg.Add("https://mail.example.com")
	if err := File.Save(project, "abc", home, cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(File.Path(project), []byte("origins:\n- https://review.example.dev\n- https://mail.example.com\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := File.LoadPinned(project, "abc", home); err != nil || strings.Join(got.Origins, " ") != "https://mail.example.com https://review.example.dev" {
		t.Fatalf("the origins in another order: %v, %v", got, err)
	}
	cfg.Remove("https://mail.example.com")
	if !cfg.Remove("https://review.example.dev") || cfg.Remove("https://review.example.dev") {
		t.Fatal("an origin is removed once")
	}
	if err := File.Save(project, "abc", home, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(File.Path(project)); !os.IsNotExist(err) {
		t.Fatalf("no origin is no file: %v", err)
	}
}
