package extcommand

import (
	_ "embed"
	"errors"
	"strconv"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
	runtimecfg "github.com/yazawa/isotty/internal/isotty/runtime"
)

//go:embed assets/isotty-extcommand.py
var clientScript string

// ClientPath is the one client in the VM; each command is a link to it
// under its own name, which the client reads from argv[0].
const ClientPath = "/usr/local/bin/isotty-extcommand"

// VMSkill is the human's skill as the VM gets it: its front matter names
// it after the command in the VM, whatever name it gave itself, so that it
// meets no skill of the agent's own, and a note at its end says how the
// command runs, which the human, writing about the tool, need not know.
// The human writes the description.
func VMSkill(name, content string) (string, error) {
	rest, ok := strings.CutPrefix(content, "---\n")
	if !ok {
		return "", errors.New("a skill starts with front matter between --- lines, with a description: line saying when to use it")
	}
	front, body, ok := strings.Cut(rest, "\n---\n")
	if !ok {
		return "", errors.New("the skill's front matter has no closing --- line")
	}
	lines := []string{"name: " + Prefix + name}
	described := false
	for _, line := range strings.Split(front, "\n") {
		if strings.HasPrefix(line, "name:") {
			continue
		}
		if strings.HasPrefix(line, "description:") {
			described = true
		}
		lines = append(lines, line)
	}
	if !described {
		return "", errors.New("the skill's front matter has no description: line, which tells the agent when to use it")
	}
	note := "\n## Running it\n\nRun it as `" + Prefix + name + "`. It runs on the human's host, in the host's copy of this workspace and of the directory you run it in, " +
		"with your arguments; your standard input, output and error and its exit code are carried both ways, without a terminal. " +
		"What you wrote is synced to the host before it starts, and what it wrote is synced here before it returns. " +
		"Its code is not in this VM, and you need not look for it.\n"
	return "---\n" + strings.Join(lines, "\n") + "\n---\n" + strings.TrimRight(body, "\n") + "\n" + note, nil
}

// SetupCommand installs the client, a link to it for each command and each
// command's skill for every configured agent. It runs on every `isotty up`
// and first removes what an earlier one installed, so a command removed on
// the host is gone from the VM too.
func SetupCommand(cfg Config, agents []string) (string, error) {
	dirs := runtimecfg.AgentSkillDirs(agents)
	parts := []string{
		"set -euo pipefail",
		"sudo rm -f /usr/local/bin/" + Prefix + "*",
	}
	for _, dir := range dirs {
		parts = append(parts, `rm -rf "$HOME"/`+dir+"/"+Prefix+"*")
	}
	parts = append(parts,
		gateway.WriteFileCommand(ClientPath, render(clientScript), true),
		"sudo chmod 755 "+ClientPath,
	)
	parts = append(parts, gateway.KeepaliveCommands()...)
	for _, name := range cfg.Names() {
		content, err := cfg.Commands[name].ReadSkill()
		if err != nil {
			return "", err
		}
		skill, err := VMSkill(name, content)
		if err != nil {
			return "", errors.New(name + ": " + err.Error())
		}
		parts = append(parts, "sudo ln -s "+ClientPath+" /usr/local/bin/"+Prefix+name)
		parts = append(parts, gateway.SkillCommands(dirs, Prefix+name, skill)...)
	}
	return strings.Join(parts, " && "), nil
}

func render(template string) string {
	return strings.ReplaceAll(template, "__ISOTTY_GATEWAY_PORT__", strconv.Itoa(gateway.VMPort))
}
