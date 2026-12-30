package epweave

import (
	"strings"
	"testing"

	"github.com/yazawa/isotty/internal/isotty/host/pin"
)

func TestVerifyPinned(t *testing.T) {
	home := t.TempDir()
	synced := ProjectConfig{Prefixes: []string{"isotty", "common"}}

	if _, err := File.Verify(home, "abc", synced); err == nil || !strings.Contains(err.Error(), "not pinned") {
		t.Fatalf("unpinned error = %v", err)
	}

	if err := pin.Save(home, "abc", PinKind, synced); err != nil {
		t.Fatalf("pin.Save() error = %v", err)
	}
	// A verified setting comes in its one order, whatever the file's.
	if got, err := File.Verify(home, "abc", synced); err != nil || strings.Join(got.Prefixes, ",") != "common,isotty" {
		t.Fatalf("File.Verify() = %#v, %v", got, err)
	}

	// The same prefixes in another order are the same.
	if _, err := File.Verify(home, "abc", ProjectConfig{Prefixes: []string{"common", "isotty"}}); err != nil {
		t.Fatalf("reordered prefixes error = %v", err)
	}
	if _, err := File.Verify(home, "abc", ProjectConfig{Prefixes: []string{"isotty", "common", "other"}}); err == nil || !strings.Contains(err.Error(), "differs from what is pinned") {
		t.Fatalf("tampered prefix error = %v", err)
	}

	if err := pin.Remove(home, "abc", PinKind); err != nil {
		t.Fatalf("pin.Remove() error = %v", err)
	}
	if _, err := File.Verify(home, "abc", synced); err == nil || !strings.Contains(err.Error(), "not pinned") {
		t.Fatalf("error after remove = %v", err)
	}
	if err := pin.Remove(home, "abc", PinKind); err != nil {
		t.Fatalf("second pin.Remove() error = %v", err)
	}
}

func TestVerifyPinnedReadsThePinOfOnePrefix(t *testing.T) {
	home := t.TempDir()
	if err := pin.Save(home, "abc", PinKind, map[string]string{"prefix": "isotty"}); err != nil {
		t.Fatal(err)
	}
	if _, err := File.Verify(home, "abc", ProjectConfig{Prefixes: []string{"isotty"}}); err != nil {
		t.Fatalf("File.Verify() error = %v", err)
	}
}

func TestAddedLines(t *testing.T) {
	prev := []string{"title", "", "a", "b", "#tags"}
	next := []string{"title", "", "a", "b", "c", "d", "#tags", "", ""}
	got := addedLines(prev, next)
	if strings.Join(got, "|") != "c|d||" {
		t.Fatalf("addedLines() = %q", got)
	}
	if got := addedLines(next, next); len(got) != 0 {
		t.Fatalf("addedLines(same) = %q", got)
	}
	if got := addedLines(nil, []string{"x"}); len(got) != 1 || got[0] != "x" {
		t.Fatalf("addedLines(nil) = %q", got)
	}
}
