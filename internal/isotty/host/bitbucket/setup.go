package bitbucket

import (
	_ "embed"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
	runtimecfg "github.com/yazawa/isotty/internal/isotty/runtime"
)

//go:embed assets/isotty-bitbucket.py
var clientFile string

var clientScript = gateway.Client(clientFile)

//go:embed assets/SKILL.md
var skill string

const (
	ClientPath = "/usr/local/bin/isotty-bitbucket"
	SkillName  = "isotty-bitbucket"
)

// SetupCommand installs the VM-side client, git if the image lacks it, the
// sshd keepalive and, for each configured agent, the skill describing the
// client. It runs on every `isotty up`.
func SetupCommand(agents []string) string {
	parts := []string{
		"set -euo pipefail",
		"command -v git >/dev/null || (sudo apt-get update && sudo apt-get install -y git)",
		gateway.WriteFileCommand(ClientPath, gateway.AtPort(clientScript), true),
		"sudo chmod 755 " + ClientPath,
	}
	parts = append(parts, gateway.KeepaliveCommands()...)
	parts = append(parts, gateway.SkillCommands(runtimecfg.AgentSkillDirs(agents), SkillName, gateway.AtPort(skill))...)
	return strings.Join(parts, " && ")
}
