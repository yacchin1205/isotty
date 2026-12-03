package isotty

import (
	"os"
	"strings"
	"testing"

	runtimecfg "github.com/yazawa/isotty/internal/isotty/runtime"
)

func TestLoadAttachConfig(t *testing.T) {
	dir := t.TempDir()
	cfg, err := LoadAttachConfig(dir)
	if err != nil || !cfg.UseTmux() {
		t.Fatalf("without a file: cfg %#v, err %v; want tmux", cfg, err)
	}
	if err := os.WriteFile(AttachConfigPath(dir), []byte("tmux: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = LoadAttachConfig(dir)
	if err != nil || cfg.UseTmux() {
		t.Fatalf("tmux: false: cfg %#v, err %v; want a plain shell", cfg, err)
	}
	if err := os.WriteFile(AttachConfigPath(dir), []byte("tmux: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg, err = LoadAttachConfig(dir); err != nil || !cfg.UseTmux() {
		t.Fatalf("tmux: true: cfg %#v, err %v", cfg, err)
	}
	if err := os.WriteFile(AttachConfigPath(dir), []byte("tmux: false\nshell: zsh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadAttachConfig(dir); err == nil || !strings.Contains(err.Error(), "shell") {
		t.Fatalf("unknown key error = %v", err)
	}
}

// up --resume resumes the one agent configured, in the tmux attach, and
// says why otherwise before up starts.
func TestResumableAgent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ISOTTY_HOME", home)
	with := func(agents ...string) Config {
		return Config{Runtime: runtimecfg.RuntimeConfig{Agents: agents}}
	}
	if agent, err := resumableAgent(with("codex")); err != nil || agent != "codex" {
		t.Fatalf("one agent: %q, %v", agent, err)
	}
	for _, agents := range [][]string{nil, {"claude", "codex"}} {
		if _, err := resumableAgent(with(agents...)); err == nil || !strings.Contains(err.Error(), "exactly one agent") {
			t.Fatalf("%v: %v", agents, err)
		}
	}
	if err := os.WriteFile(AttachConfigPath(home), []byte("tmux: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := resumableAgent(with("claude")); err == nil || !strings.Contains(err.Error(), "tmux") {
		t.Fatalf("without tmux: %v", err)
	}
}
