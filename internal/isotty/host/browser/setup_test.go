package browser

import (
	"strings"
	"testing"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
)

func TestSetupCommand(t *testing.T) {
	command := SetupCommand([]string{"claude", "codex"})
	for _, want := range []string{"set -euo pipefail", "sudo tee " + ClientPath, "sudo chmod 755 " + ClientPath, "sshd_config.d/00-isotty.conf", ".claude/skills/" + SkillName + "/SKILL.md", ".codex/skills/" + SkillName + "/SKILL.md"} {
		if !strings.Contains(command, want) {
			t.Fatalf("SetupCommand() missing %q:\n%s", want, command)
		}
	}
	if strings.Contains(SetupCommand(nil), "SKILL.md") {
		t.Fatal("SetupCommand() should not install the skill without an agent")
	}
	for _, rendered := range []string{gateway.AtPort(clientScript), gateway.AtPort(skill)} {
		if !strings.Contains(rendered, "ws://127.0.0.1:61001/browser/devtools") || strings.Contains(rendered, "__ISOTTY_") {
			t.Fatalf("not substituted:\n%s", rendered)
		}
	}
}
