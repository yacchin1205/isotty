package open

import (
	_ "embed"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
	"github.com/yazawa/isotty/internal/isotty/host/open/annone"
	runtimecfg "github.com/yazawa/isotty/internal/isotty/runtime"
)

//go:embed assets/isotty-open.py
var clientFile string

var clientScript = gateway.Client(clientFile)

//go:embed assets/SKILL.md
var skillFile string

var skill = withViewer(skillFile)

// withViewer puts into the skill what annone says of itself, from the
// README of the release that is embedded: what the viewer shows, and
// where in a file of each kind a comment can be. A README without either
// is not one the skill was written for, and no isotty is made with it.
func withViewer(skill string) string {
	readme, err := annone.Files.ReadFile("dist/README.md")
	if err != nil {
		panic(err)
	}
	_, after, titled := strings.Cut(string(readme), "\n")
	about, _, sectioned := strings.Cut(after, "\n## ")
	_, anchors, found := strings.Cut(after, "\n### Anchor\n")
	anchors, _, ended := strings.Cut(anchors, "\n#")
	if !titled || !sectioned || !found || !ended {
		panic("annone's README has no introduction or no Anchor section")
	}
	quoted := "> " + strings.ReplaceAll(strings.TrimSpace(about), "\n", "\n> ")
	for mark, text := range map[string]string{"{{annone}}": quoted, "{{anchors}}": strings.TrimSpace(anchors)} {
		if strings.Count(skill, mark) != 1 {
			panic("the skill has no one place for " + mark)
		}
		skill = strings.Replace(skill, mark, text, 1)
	}
	return skill
}

const (
	ClientPath = "/usr/local/bin/isotty-open"
	SkillName  = "isotty-open"
)

// SetupCommand installs `isotty-open` and the skill for each configured
// agent. It runs on every `isotty up`; `isotty attach` names the client as
// BROWSER in the session it opens.
func SetupCommand(agents []string) string {
	parts := []string{
		"set -euo pipefail",
		gateway.WriteFileCommand(ClientPath, gateway.AtPort(clientScript), true),
		"sudo chmod 755 " + ClientPath,
	}
	parts = append(parts, gateway.SkillCommands(runtimecfg.AgentSkillDirs(agents), SkillName, skill)...)
	return strings.Join(parts, " && ")
}
