package host

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yazawa/isotty/internal/isotty/host/extcommand"
)

func TestExtcommandAddRemove(t *testing.T) {
	home := t.TempDir()
	skill := filepath.Join(t.TempDir(), "SKILL.md")
	if err := os.WriteFile(skill, []byte("---\ndescription: Use for X.\n---\n# Tool\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	run := func(args ...string) error { return runExtcommand("abc", home, args, &stdout, &stderr) }

	if err := run("add", "tool", "--skill", skill, "--", "sh", "-c", "echo hi"); err != nil {
		t.Fatal(err)
	}
	cfg, err := extcommand.Load(home, "abc")
	if err != nil || cfg == nil || !filepath.IsAbs(cfg.Commands["tool"].Argv[0]) || strings.Join(cfg.Commands["tool"].Argv[1:], " ") != "-c echo hi" {
		t.Fatalf("config = %#v, %v", cfg, err)
	}
	if err := run("add", "tool2", "--skill", skill, "--", "no-such-command-here"); err == nil {
		t.Fatal("a command not on PATH was added")
	}
	bad := filepath.Join(t.TempDir(), "SKILL.md")
	if err := os.WriteFile(bad, []byte("# no front matter\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run("add", "tool2", "--skill", bad, "--", "sh"); err == nil {
		t.Fatal("a skill without front matter was added")
	}
	if err := run("add", "Bad", "--skill", skill, "--", "sh"); err == nil {
		t.Fatal("a bad name was added")
	}
	if err := run("remove", "other"); err == nil {
		t.Fatal("removed a command that is not there")
	}
	if err := run("remove", "tool"); err != nil {
		t.Fatal(err)
	}
	if cfg, err := extcommand.Load(home, "abc"); err != nil || cfg != nil {
		t.Fatalf("after remove: %#v, %v", cfg, err)
	}
}
