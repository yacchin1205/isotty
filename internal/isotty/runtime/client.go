package runtimecfg

import (
	_ "embed"
	"encoding/json"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
)

//go:embed assets/isotty-runtime.py
var runtimeClient string

//go:embed assets/isotty-runtime-skill.md
var runtimeSkill string

const RuntimeClientPath = "/usr/local/bin/isotty-runtime"

func pyLiteral(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(data)
}

// renderRuntimeClient gives the client the scripts `up` runs, so that
// what the agent installs now is installed as `up` installs it.
func renderRuntimeClient(workspace string) string {
	containers := map[string]string{}
	for name, engine := range containerEngines {
		containers[name] = "set -euo pipefail\nif ! { " + engine.check + "; }; then " + engine.install + "; fi"
	}
	return strings.NewReplacer(
		"__WORKSPACE__", pyLiteral(workspace),
		"__NODE_SCRIPT__", pyLiteral(NodeScript),
		"__PYTHON_SCRIPT__", pyLiteral(PythonScript),
		"__PYTHON_ENV__", pyLiteral(PythonEnv),
		"__CONTAINERS__", pyLiteral(containers),
	).Replace(runtimeClient)
}

// RuntimeClientCommand installs isotty-runtime and its skill for each agent.
func RuntimeClientCommand(agents []string, workspace string) string {
	parts := []string{
		"set -euo pipefail",
		gateway.WriteFileCommand(RuntimeClientPath, renderRuntimeClient(workspace), true),
		"sudo chmod 755 " + RuntimeClientPath,
	}
	parts = append(parts, gateway.SkillCommands(AgentSkillDirs(agents), "isotty-runtime", runtimeSkill)...)
	return strings.Join(parts, " && ")
}
