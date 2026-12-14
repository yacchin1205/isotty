package runtimecfg

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTimeZoneOfTheHost(t *testing.T) {
	dir := t.TempDir()
	link := func(target string) string {
		path := filepath.Join(dir, filepath.Base(target)+".link")
		os.Remove(path)
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		return path
	}
	zones := filepath.Join(dir, "zoneinfo")
	for _, name := range []string{"Asia/Tokyo", "Nowhere/Land"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(zones, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(zones, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	copied := filepath.Join(dir, "localtime")
	if err := os.WriteFile(copied, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		tz, localtime, want string
		ok                  bool
	}{
		{"", link(filepath.Join(zones, "Asia/Tokyo")), "Asia/Tokyo", true},
		{"Europe/Paris", link(filepath.Join(zones, "Asia/Tokyo")), "Europe/Paris", true},
		{":America/New_York", copied, "America/New_York", true},
		// A zone the host does not name: a copy, a name nobody knows, an offset.
		{"", copied, "", false},
		{"", link(filepath.Join(zones, "Nowhere/Land")), "", false},
		{"JST-9", copied, "", false},
		{"", filepath.Join(dir, "missing"), "", false},
	} {
		if got, ok := timeZoneOf(c.tz, c.localtime); got != c.want || ok != c.ok {
			t.Errorf("TZ=%q, %s: %q, %v; want %q, %v", c.tz, c.localtime, got, ok, c.want, c.ok)
		}
	}
}
