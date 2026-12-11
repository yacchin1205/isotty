//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAgentsCanUpdateThemselves guards that the agents' CLIs are the VM
// user's to update: up installs them where npm's global installs go and the
// VM's user owns, which is how Claude Code and Codex update themselves, and
// their commands are on the PATH of a login shell, which the attach and tmux
// start. A VM an earlier up installed them in as
// root is moved over on the next up, leaving one copy of each.
func TestAgentsCanUpdateThemselves(t *testing.T) {
	h := newHarness(t)
	if err := os.WriteFile(filepath.Join(h.project, ".isotty", "agent.yaml"), []byte("agents:\n  claude: {}\n  codex: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const prefix = "/opt/isotty/npm"

	h.isotty("up", "--no-attach")
	installed := func() {
		t.Helper()
		if got := strings.TrimSpace(h.mustVM("npm config get prefix")); got != prefix {
			t.Fatalf("npm's global prefix is %q", got)
		}
		for _, pkg := range []string{"@anthropic-ai/claude-code", "@openai/codex"} {
			if owner := strings.TrimSpace(h.mustVM("stat -c %U " + prefix + "/lib/node_modules/" + pkg)); owner != vmUser {
				t.Fatalf("%s is owned by %s", pkg, owner)
			}
		}
		h.mustVM("bash -lc 'claude --version'")
		h.mustVM("bash -lc 'codex --version'")
		// What an agent's own update runs, as the VM's user.
		h.mustVM("npm install -g @openai/codex")
	}
	installed()

	// Lay the VM out as an earlier up did: the agents installed by root
	// under npm's own prefix.
	h.mustVM("sudo npm config delete prefix --location=global" +
		" && sudo npm install -g @anthropic-ai/claude-code @openai/codex && test -x /usr/bin/claude")
	h.isotty("up", "--no-attach")
	installed()
	if out, err := h.vm("test -e /usr/lib/node_modules/@anthropic-ai/claude-code || test -e /usr/bin/claude"); err == nil {
		t.Fatalf("the agents installed by an earlier up are still there: %s", out)
	}
}
