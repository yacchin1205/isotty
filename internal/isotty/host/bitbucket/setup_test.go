package bitbucket

import (
	"strings"
	"testing"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
)

func TestSetupCommand(t *testing.T) {
	command := SetupCommand([]string{"claude", "codex"})
	for _, want := range []string{"set -euo pipefail", "command -v git", "sudo tee " + ClientPath, "sudo chmod 755 " + ClientPath, "sshd_config.d/00-isotty.conf", "systemctl reload ssh", ".claude/skills/" + SkillName + "/SKILL.md", ".codex/skills/" + SkillName + "/SKILL.md"} {
		if !strings.Contains(command, want) {
			t.Fatalf("SetupCommand() missing %q:\n%s", want, command)
		}
	}
	if strings.Contains(SetupCommand(nil), "SKILL.md") {
		t.Fatal("SetupCommand() should not install the skill without an agent")
	}
	rendered := gateway.AtPort(clientScript)
	if !strings.Contains(rendered, "http://127.0.0.1:61001/bitbucket") || strings.Contains(rendered, "__ISOTTY_") {
		t.Fatalf("rendered client script not substituted:\n%s", rendered)
	}
	if strings.Contains(gateway.AtPort(skill), "__ISOTTY_") {
		t.Fatal("rendered skill not substituted")
	}
}
