// Package host configures what the host side provides to the VM while it
// runs, held by the isotty daemon: port forwards into the VM and the
// services of the host gateway, such as ep_weave.
package host

import (
	"errors"
	"fmt"
	"io"

	"github.com/yazawa/isotty/internal/isotty/host/epweave"
)

func Run(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("host requires a subcommand: forward, epweave, github, gitlab, bitbucket, redmine, gmail, dir, appstore, docker, google, google-user, aws, gas, dns, children, xcode, ssh, browser, extcommand, opeco, or sync")
	}

	switch args[0] {
	case "forward":
		return runForward(projectPath, args[1:], stdout, stderr)
	case "epweave":
		return runEpweave(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "github":
		return runGitHub(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "gitlab":
		return runGitLab(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "bitbucket":
		return runBitbucket(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "redmine":
		return runRedmine(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "gmail":
		return runGmail(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "dir":
		return runDir(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "appstore":
		return runAppStore(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "docker":
		return runDocker(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "google":
		return runGoogle(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "google-user":
		return runGoogleUser(projectPath, homeDir, args[1:], stdout, stderr)
	case "aws":
		return runAWS(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "gas":
		return runGAS(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "dns":
		return runDNS(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "children":
		return runChildren(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "xcode":
		return runXcode(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "ssh":
		return runSSH(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "browser":
		return runBrowser(projectPath, projectHash, homeDir, args[1:], stdout)
	case "extcommand":
		return runExtcommand(projectHash, homeDir, args[1:], stdout, stderr)
	case "opeco":
		return runOpeco(projectPath, homeDir, args[1:], stdout, stderr)
	case "sync":
		return runSync(projectPath, projectHash, homeDir, args[1:], stdout)
	default:
		return fmt.Errorf("unknown host subcommand %q", args[0])
	}
}

// LoadEpweaveProjectConfig returns the synced project config once it has
// been checked against the pin this host recorded at `isotty host epweave
// add`, with the project's author name, or nil when the project does not
// use ep_weave.
func LoadEpweaveProjectConfig(projectPath, projectHash, homeDir string) (*epweave.ProjectConfig, error) {
	synced, enabled, err := epweave.LoadProjectConfig(projectPath)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, nil
	}
	cfg, err := epweave.VerifyPinned(homeDir, projectHash, synced)
	if err != nil {
		return nil, err
	}
	cfg.Author = epweave.AuthorName(projectPath)
	return &cfg, nil
}
