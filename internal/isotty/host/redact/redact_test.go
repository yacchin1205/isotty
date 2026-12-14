package redact

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSalt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "projects", "hash.salt")
	first, err := LoadSalt(path)
	if err != nil || len(first) != saltSize {
		t.Fatalf("LoadSalt = %x, %v", first, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("salt file = %v, %v", info, err)
	}
	again, err := LoadSalt(path)
	if err != nil || string(again) != string(first) {
		t.Fatalf("LoadSalt again = %x, %v", again, err)
	}
	if err := os.WriteFile(path, []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSalt(path); err == nil || !strings.Contains(err.Error(), "not a salt") {
		t.Fatalf("short salt = %v", err)
	}
}

func TestPhonePattern(t *testing.T) {
	for _, phone := range []string{"03-1234-5678", "0120-123-456", "090 1234 5678", "090(1234)5678", "(03)1234-5678", "09012345678", "0312345678", "+81-90-1234-5678", "+819012345678", "+81 (0)3 1234 5678"} {
		if found := phonePattern.FindString("tel " + phone + " ok"); found != phone {
			t.Errorf("%q found as %q", phone, found)
		}
	}
	if found := phonePattern.FindString("Suzuki (090-9876-5432) confirmed"); found != "090-9876-5432" {
		t.Errorf("a number in parentheses found as %q", found)
	}
	for _, other := range []string{"2026-11-17", "v0.12.3", "0157-3310", "1234-5678"} {
		if found := phonePattern.FindString("x " + other + " y"); found != "" {
			t.Errorf("%q matched %q", other, found)
		}
	}
}

func TestTextHidingListedWords(t *testing.T) {
	f, err := NewFilter("")
	if err != nil {
		t.Fatal(err)
	}
	text, marks := f.TextHiding("申込者氏名（カナ）：ヤザワ サトシ 様、Yazawa さん 090-1234-5678", []string{"ヤザワ サトシ", "ヤザワ", "yazawa", "a.b"})
	if text != "申込者氏名（カナ）：[hidden] 様、[hidden] さん [phone]" && text != "申込者氏名（[name]）：[hidden] 様、[hidden] さん [phone]" {
		t.Fatalf("text = %q", text)
	}
	var kinds []string
	for _, m := range marks {
		kinds = append(kinds, m.Kind)
	}
	if !slices.Contains(kinds, "hidden") || !slices.Contains(kinds, "phone") {
		t.Fatalf("marks = %+v", marks)
	}
	if text, _ := f.TextHiding("axb", []string{"a.b"}); text != "axb" {
		t.Fatalf("a word is taken as a pattern: %q", text)
	}
}

// The rules isotty adds to gitleaks' own hide where a machine is and what
// it is called, also right after a colour sequence, and the longer of two
// addresses that start alike.
func TestTextHidesAddressesAndDomainNames(t *testing.T) {
	f, err := NewFilter("")
	if err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]string{
		"db at 192.168.0.100 and 192.168.0.1":     "db at [ip] and [ip]",
		"\x1b[0;33m10.0.0.1\x1b[0m up":            "\x1b[0;33m[ip]\x1b[0m up",
		"see api.example.com for pip and the api": "see [domain] for pip and the api",
		"listening on 127.0.0.1 and 0.0.0.0":      "listening on 127.0.0.1 and 0.0.0.0",
	} {
		if got, _ := f.Text(text); got != want {
			t.Errorf("%q -> %q, want %q", text, got, want)
		}
	}
}

// The host's own gitleaks rules are added to the default ones, and a file
// of them that cannot be parsed is an error, not a filter without them.
func TestFilterTakesTheHostsOwnRules(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gitleaks.toml")
	rules := "[[rules]]\nid = \"ticket\"\ndescription = \"internal ticket numbers\"\nregex = '''TICKET-[0-9]{4}'''\n"
	if err := os.WriteFile(path, []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := NewFilter(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := f.Text("see TICKET-1234 at 10.1.2.3"); got != "see [secret] at [ip]" {
		t.Fatalf("got %q", got)
	}
	if err := os.WriteFile(path, []byte("[[rules]\nid ="), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewFilter(path); err == nil || !strings.Contains(err.Error(), "gitleaks") {
		t.Fatalf("a file that does not parse: %v", err)
	}
}
