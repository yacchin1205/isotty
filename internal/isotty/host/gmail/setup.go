package gmail

import (
	_ "embed"
	"strconv"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
	"github.com/yazawa/isotty/internal/isotty/host/review"
	runtimecfg "github.com/yazawa/isotty/internal/isotty/runtime"
)

//go:embed assets/isotty-gmail.py
var clientScript string

//go:embed assets/SKILL.md
var skill string

const (
	ClientPath = "/usr/local/bin/isotty-gmail"
	SkillName  = "isotty-gmail"
)

// SetupCommand installs the VM-side client, the sshd keepalive and, for
// each configured agent, the skill describing the client. It runs on
// every `isotty up`.
func SetupCommand(agents []string) string {
	parts := []string{
		"set -euo pipefail",
		gateway.WriteFileCommand(ClientPath, render(clientScript), true),
		"sudo chmod 755 " + ClientPath,
	}
	parts = append(parts, gateway.KeepaliveCommands()...)
	parts = append(parts, gateway.SkillCommands(runtimecfg.AgentSkillDirs(agents), SkillName, review.RenderSkill(render(skill)))...)
	return strings.Join(parts, " && ")
}

func render(template string) string {
	return strings.ReplaceAll(template, "__ISOTTY_GATEWAY_PORT__", strconv.Itoa(gateway.VMPort))
}
