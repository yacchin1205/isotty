package forwardrequest

import (
	_ "embed"
	"strconv"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
	runtimecfg "github.com/yazawa/isotty/internal/isotty/runtime"
)

//go:embed assets/isotty-forward.py
var clientScript string

//go:embed assets/SKILL.md
var skill string

const (
	ClientPath = "/usr/local/bin/isotty-forward"
	SkillName  = "isotty-forward"
)

// SetupCommand installs the client and the skill for each configured agent.
func SetupCommand(agents []string) string {
	parts := []string{
		"set -euo pipefail",
		gateway.WriteFileCommand(ClientPath, strings.ReplaceAll(clientScript, "__ISOTTY_GATEWAY_PORT__", strconv.Itoa(gateway.VMPort)), true),
		"sudo chmod 755 " + ClientPath,
	}
	parts = append(parts, gateway.SkillCommands(runtimecfg.AgentSkillDirs(agents), SkillName, skill)...)
	return strings.Join(parts, " && ")
}
