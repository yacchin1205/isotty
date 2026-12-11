package runtimecfg

import (
	"fmt"
	"strings"
)

// containerEngines are the engines `runtime container add` installs: the
// command that checks one is usable by the login user, and the one that
// installs it.
var containerEngines = map[string]struct{ check, install string }{
	"docker": {
		check: `command -v docker > /dev/null && systemctl is-enabled --quiet docker && id -nG "$USER" | grep -qw docker`,
		install: strings.Join([]string{
			`curl -fsSL https://get.docker.com -o /tmp/get-docker.sh`,
			`sudo sh /tmp/get-docker.sh`,
			`sudo systemctl enable --now docker`,
			`sudo usermod -aG docker "$USER"`,
		}, " && "),
	},
}

func validateContainer(name string) error {
	if _, ok := containerEngines[name]; !ok {
		return fmt.Errorf("unsupported container engine %q; docker is the one there is", name)
	}
	return nil
}

// ContainerCheck holds when every engine listed is installed and usable by
// the login user.
func ContainerCheck(cfg RuntimeConfig) string {
	checks := []string{"true"}
	for _, name := range cfg.Containers {
		checks = append(checks, containerEngines[name].check)
	}
	return strings.Join(checks, " && ")
}

// ContainerCommand installs the engines listed that are not yet usable.
func ContainerCommand(cfg RuntimeConfig) string {
	commands := []string{"set -euo pipefail"}
	for _, name := range cfg.Containers {
		engine := containerEngines[name]
		commands = append(commands, fmt.Sprintf("if ! { %s; }; then %s; fi", engine.check, engine.install))
	}
	return strings.Join(commands, " && ")
}
