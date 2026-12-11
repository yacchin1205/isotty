package runtimecfg

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// defaultNodeMajorVersion is what the agents' CLIs run on when the project
// has not enabled npm with a version of its own.
const defaultNodeMajorVersion = "24"

var nodeMajorVersionPattern = regexp.MustCompile(`^[0-9]+$`)

func NodeVersionPath(projectPath string) string {
	return filepath.Join(projectPath, ".isotty", "node.txt")
}

// NodeVersion is the Node.js major version of `runtime npm enable`, or ""
// when npm is not enabled.
func NodeVersion(projectPath string) (string, error) {
	return readVersion(NodeVersionPath(projectPath), nodeMajorVersionPattern, "a Node.js major version such as 22")
}

func readVersion(path string, pattern *regexp.Regexp, what string) (string, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	value := strings.TrimSpace(string(data))
	if !pattern.MatchString(value) {
		return "", fmt.Errorf("%s must hold %s, not %q", path, what, value)
	}
	return value, nil
}

func writeVersion(path, value string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	return os.WriteFile(path, []byte(value+"\n"), 0o644)
}

func NeedsNodeRuntime(cfg RuntimeConfig) bool {
	return cfg.NodeVersion != "" || len(cfg.Agents) > 0
}

func ResolvedNodeVersion(cfg RuntimeConfig) string {
	if cfg.NodeVersion != "" {
		return cfg.NodeVersion
	}
	return defaultNodeMajorVersion
}

// NpmPrefix is npm's global prefix in the VM, owned by the VM's user: the
// agents update themselves with npm's global install, and npm's own prefix
// is root's. It is outside the home, which down saves and up restores, so
// what is installed there is not carried with it. Its bin is on the PATH of
// login shells, which the attach, tmux and isotty-wake start, so whatever
// is installed there, by up, the agent or a human, is found alike.
const NpmPrefix = "/opt/isotty/npm"

const npmProfile = "/etc/profile.d/isotty-npm.sh"

// NodeCheck holds when NodeSource serves the configured major version,
// nodejs is installed, and npm installs globally into NpmPrefix, whose bin
// login shells find.
func NodeCheck(cfg RuntimeConfig) string {
	return fmt.Sprintf(`[ -f /etc/apt/sources.list.d/nodesource.list ] && grep -q "node_%s\.x" /etc/apt/sources.list.d/nodesource.list && %s && test "$(npm config get prefix)" = %s && [ -f %s ] && grep -q %s/bin %s`,
		ResolvedNodeVersion(cfg), AptCheck([]string{"nodejs"}), NpmPrefix, npmProfile, NpmPrefix, npmProfile)
}

// NodeScript installs Node.js of the major version in $NODE_MAJOR from
// NodeSource, and makes NpmPrefix npm's global prefix; the VM's client runs
// it too. The links into /usr/local/bin an earlier isotty made for the
// agents' commands are taken away: PATH finds them now.
const NodeScript = `set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
if [ ! -f /etc/apt/sources.list.d/nodesource.list ] || ! grep -q "node_${NODE_MAJOR}\.x" /etc/apt/sources.list.d/nodesource.list; then
  curl -fsSL "https://deb.nodesource.com/setup_${NODE_MAJOR}.x" -o /tmp/nodesource_setup.sh
  sudo -E bash /tmp/nodesource_setup.sh
fi
sudo -E apt-get install -y --no-upgrade nodejs
sudo install -d -o "$(id -un)" -g "$(id -gn)" ` + NpmPrefix + `
sudo npm config set prefix ` + NpmPrefix + ` --location=global
printf '%s\n' 'case ":$PATH:" in *:` + NpmPrefix + `/bin:*) ;; *) PATH="$PATH:` + NpmPrefix + `/bin" ;; esac' | sudo tee ` + npmProfile + ` > /dev/null
sudo find /usr/local/bin -maxdepth 1 -lname '` + NpmPrefix + `/bin/*' -delete`

func NodeBootstrapCommand(cfg RuntimeConfig) string {
	return "NODE_MAJOR=" + shellJoin([]string{ResolvedNodeVersion(cfg)}) + "\n" + NodeScript
}

// npmName is the package an npm spec names: firebase-tools@15 names
// firebase-tools, @scope/pkg@1 names @scope/pkg.
func npmName(spec string) string {
	if i := strings.LastIndex(spec, "@"); i > 0 {
		return spec[:i]
	}
	return spec
}

// NpmCheck holds when every package listed is installed globally, at
// whatever version: one installed keeps its version, as apt's does.
func NpmCheck(cfg RuntimeConfig) string {
	names := make([]string, len(cfg.NpmPackages))
	for i, spec := range cfg.NpmPackages {
		names[i] = npmName(spec)
	}
	return "npm ls -g --depth=0 " + shellJoin(names) + " > /dev/null"
}

// NpmCommand installs the packages listed globally, as the VM's user, who
// owns NpmPrefix.
func NpmCommand(cfg RuntimeConfig) string {
	return "set -euo pipefail && npm install -g " + shellJoin(cfg.NpmPackages)
}

// RunNpm serves `runtime npm`: enable and disable Node.js, and the list of
// global packages, which needs it enabled.
func RunNpm(projectPath string, args []string, stdout, stderr io.Writer) error {
	if len(args) > 0 {
		switch args[0] {
		case "enable":
			version, err := versionFlag("npm enable", "node", "the Node.js major version, such as 22", args[1:], stderr)
			if err != nil {
				return err
			}
			if !nodeMajorVersionPattern.MatchString(version) {
				return fmt.Errorf("--node takes a major version such as 22, not %q", version)
			}
			if err := writeVersion(NodeVersionPath(projectPath), version); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "npm enabled with Node.js %s; `isotty up` installs it\n", version)
			return nil
		case "disable":
			if len(args) != 1 {
				return errors.New("runtime npm disable takes no arguments")
			}
			if err := os.Remove(NodeVersionPath(projectPath)); err != nil && !os.IsNotExist(err) {
				return err
			}
			if err := NpmList.Clear(projectPath); err != nil {
				return err
			}
			fmt.Fprintln(stdout, "npm disabled, and its packages forgotten; what is installed stays in the VM until `isotty down`")
			return nil
		case "show":
			version, err := NodeVersion(projectPath)
			if err != nil {
				return err
			}
			if version == "" {
				fmt.Fprintln(stdout, "npm is not enabled")
				return nil
			}
			fmt.Fprintf(stdout, "Node.js %s\n", version)
		}
	}
	return NpmList.Run(projectPath, args, stdout, func() error {
		version, err := NodeVersion(projectPath)
		if err == nil && version == "" {
			err = errors.New("npm is not enabled; run `isotty runtime npm enable --node <major>` first")
		}
		return err
	})
}

func versionFlag(command, name, usage string, args []string, stderr io.Writer) (string, error) {
	fs := newFlagSet("runtime "+command, stderr)
	value := fs.String(name, "", usage)
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	if fs.NArg() != 0 || *value == "" {
		return "", fmt.Errorf("usage: isotty runtime %s --%s <version>", command, name)
	}
	return *value, nil
}
