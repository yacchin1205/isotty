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

// PythonEnv is the environment `runtime pip enable` makes, with the Python
// version the project chose; `pip add` installs into it, and python,
// python3, pip and pip3 in /usr/local/bin run it, ahead of Ubuntu's own
// python3 on PATH, which the system's tools keep using.
const PythonEnv = "/opt/isotty/python"

var pythonVersionPattern = regexp.MustCompile(`^3\.[0-9]+$`)

func PythonVersionPath(projectPath string) string {
	return filepath.Join(projectPath, ".isotty", "python.txt")
}

// PythonVersion is the version of `runtime pip enable`, or "" when pip is
// not enabled.
func PythonVersion(projectPath string) (string, error) {
	return readVersion(PythonVersionPath(projectPath), pythonVersionPattern, "a Python version such as 3.12")
}

// PythonScript installs uv, the Python of $PYTHON_VERSION with it, and the
// environment at PythonEnv, made again when its version differs, with the
// commands that run it; the VM's client runs it too.
const PythonScript = `set -euo pipefail
export UV_PYTHON_INSTALL_DIR=/opt/isotty/uv-python
if ! command -v uv > /dev/null; then
  curl -LsSf https://astral.sh/uv/install.sh -o /tmp/uv-install.sh
  sudo env UV_INSTALL_DIR=/usr/local/bin UV_NO_MODIFY_PATH=1 sh /tmp/uv-install.sh
fi
env="` + PythonEnv + `"
if [ "$("$env/bin/python" -c 'import sys; print("%d.%d" % sys.version_info[:2])' || true)" != "$PYTHON_VERSION" ]; then
  # Not sudo -E: it would keep HOME, and root's uv cache would land in the user's home.
  sudo mkdir -p "$UV_PYTHON_INSTALL_DIR"
  sudo env UV_PYTHON_INSTALL_DIR="$UV_PYTHON_INSTALL_DIR" uv python install "$PYTHON_VERSION"
  sudo rm -rf "$env"
  sudo env UV_PYTHON_INSTALL_DIR="$UV_PYTHON_INSTALL_DIR" uv venv --seed --python "$PYTHON_VERSION" "$env"
  sudo chown -R "$USER" "$env"
fi
for name in python python3 pip pip3; do
  printf '#!/bin/sh\nexec %s/bin/%s "$@"\n' "$env" "$name" | sudo tee "/usr/local/bin/$name" > /dev/null
  sudo chmod 755 "/usr/local/bin/$name"
done`

// PythonCheck holds when the environment runs the version chosen, and the
// commands run it.
func PythonCheck(cfg RuntimeConfig) string {
	return fmt.Sprintf(`[ "$(%s/bin/python -c 'import sys; print("%%d.%%d" %% sys.version_info[:2])')" = %s ] && [ -f /usr/local/bin/python3 ] && grep -q %s /usr/local/bin/python3`,
		PythonEnv, shellJoin([]string{cfg.PythonVersion}), PythonEnv)
}

func PythonCommand(cfg RuntimeConfig) string {
	return "PYTHON_VERSION=" + shellJoin([]string{cfg.PythonVersion}) + "\n" + PythonScript
}

// pipName is the distribution a requirement names: pypdf==4.* names pypdf.
func pipName(spec string) string {
	if i := strings.IndexAny(spec, "=<>!~[;@ "); i > 0 {
		return spec[:i]
	}
	return spec
}

// PipCheck holds when every distribution listed is in the environment, at
// whatever version: one installed keeps its version, as apt's does.
func PipCheck(cfg RuntimeConfig) string {
	names := make([]string, len(cfg.PipPackages))
	for i, spec := range cfg.PipPackages {
		names[i] = pipName(spec)
	}
	return PythonEnv + `/bin/python -c 'import importlib.metadata as m, sys; [m.version(n) for n in sys.argv[1:]]' ` + shellJoin(names)
}

func PipCommand(cfg RuntimeConfig) string {
	return "set -euo pipefail && uv pip install --python " + PythonEnv + "/bin/python " + shellJoin(cfg.PipPackages)
}

// RunPip serves `runtime pip`: enable and disable the Python environment,
// and the list of what is installed into it, which needs it enabled.
func RunPip(projectPath string, args []string, stdout, stderr io.Writer) error {
	if len(args) > 0 {
		switch args[0] {
		case "enable":
			version, err := versionFlag("pip enable", "python", "the Python version, such as 3.12", args[1:], stderr)
			if err != nil {
				return err
			}
			if !pythonVersionPattern.MatchString(version) {
				return fmt.Errorf("--python takes a version such as 3.12, not %q", version)
			}
			if err := writeVersion(PythonVersionPath(projectPath), version); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "pip enabled with Python %s; `isotty up` installs it\n", version)
			return nil
		case "disable":
			if len(args) != 1 {
				return errors.New("runtime pip disable takes no arguments")
			}
			if err := os.Remove(PythonVersionPath(projectPath)); err != nil && !os.IsNotExist(err) {
				return err
			}
			if err := PipList.Clear(projectPath); err != nil {
				return err
			}
			fmt.Fprintln(stdout, "pip disabled, and its requirements forgotten; what is installed stays in the VM until `isotty down`")
			return nil
		case "show":
			version, err := PythonVersion(projectPath)
			if err != nil {
				return err
			}
			if version == "" {
				fmt.Fprintln(stdout, "pip is not enabled")
				return nil
			}
			fmt.Fprintf(stdout, "Python %s\n", version)
		}
	}
	return PipList.Run(projectPath, args, stdout, func() error {
		version, err := PythonVersion(projectPath)
		if err == nil && version == "" {
			err = errors.New("pip is not enabled; run `isotty runtime pip enable --python <version>` first")
		}
		return err
	})
}
