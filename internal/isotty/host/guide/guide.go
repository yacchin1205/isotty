// Package guide gives the agents in the VM what tells how isotty is used
// on the host, so that they can tell the human: the README and the usage
// of the isotty that runs up, and a skill that says only how to read them.
// See docs/AGENT.md.
package guide

import (
	_ "embed"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
	runtimecfg "github.com/yazawa/isotty/internal/isotty/runtime"
)

//go:embed assets/SKILL.md
var skill string

const (
	SkillName  = "isotty"
	ReadmePath = "/usr/local/share/isotty/README.md"
	UsagePath  = "/usr/local/share/isotty/usage.txt"
)

// SetupCommand writes the README and the usage into the VM and, for each
// configured agent, the skill. It runs on every `isotty up`, so the files
// are those of the isotty that set the VM up last.
func SetupCommand(agents []string, readme, usage string) string {
	parts := []string{
		"set -euo pipefail",
		"sudo mkdir -p /usr/local/share/isotty",
		gateway.WriteFileCommand(ReadmePath, readme, true),
		gateway.WriteFileCommand(UsagePath, usage, true),
	}
	parts = append(parts, gateway.SkillCommands(runtimecfg.AgentSkillDirs(agents), SkillName, Skill())...)
	return strings.Join(parts, " && ")
}

// Skill is the skill as the VM gets it.
func Skill() string {
	return strings.NewReplacer("__ISOTTY_README__", ReadmePath, "__ISOTTY_USAGE__", UsagePath).Replace(skill)
}
