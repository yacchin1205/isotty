package redmine

import (
	_ "embed"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
	"github.com/yazawa/isotty/internal/isotty/host/review"
	runtimecfg "github.com/yazawa/isotty/internal/isotty/runtime"
)

//go:embed assets/isotty-redmine.py
var clientFile string

var clientScript = gateway.Client(clientFile)

//go:embed assets/SKILL.md
var skill string

const (
	ClientPath = "/usr/local/bin/isotty-redmine"
	SkillName  = "isotty-redmine"
)

// SetupCommand installs the VM-side client, the sshd keepalive and, for
// each configured agent, the skill describing the client. It runs on
// every `isotty up`.
func SetupCommand(agents []string) string {
	parts := []string{
		"set -euo pipefail",
		gateway.WriteFileCommand(ClientPath, gateway.AtPort(clientScript), true),
		"sudo chmod 755 " + ClientPath,
	}
	parts = append(parts, gateway.KeepaliveCommands()...)
	parts = append(parts, gateway.SkillCommands(runtimecfg.AgentSkillDirs(agents), SkillName, review.RenderSkill(gateway.AtPort(skill)))...)
	return strings.Join(parts, " && ")
}
