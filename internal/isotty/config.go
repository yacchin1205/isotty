package isotty

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host"
	"github.com/yazawa/isotty/internal/isotty/host/appstore"
	"github.com/yazawa/isotty/internal/isotty/host/aws"
	"github.com/yazawa/isotty/internal/isotty/host/bitbucket"
	"github.com/yazawa/isotty/internal/isotty/host/browser"
	"github.com/yazawa/isotty/internal/isotty/host/child"
	"github.com/yazawa/isotty/internal/isotty/host/dir"
	"github.com/yazawa/isotty/internal/isotty/host/dns"
	"github.com/yazawa/isotty/internal/isotty/host/docker"
	"github.com/yazawa/isotty/internal/isotty/host/epweave"
	"github.com/yazawa/isotty/internal/isotty/host/extcommand"
	"github.com/yazawa/isotty/internal/isotty/host/gas"
	"github.com/yazawa/isotty/internal/isotty/host/github"
	"github.com/yazawa/isotty/internal/isotty/host/gitlab"
	"github.com/yazawa/isotty/internal/isotty/host/gmail"
	"github.com/yazawa/isotty/internal/isotty/host/google"
	"github.com/yazawa/isotty/internal/isotty/host/redmine"
	"github.com/yazawa/isotty/internal/isotty/host/sshhost"
	"github.com/yazawa/isotty/internal/isotty/host/xcode"
	"github.com/yazawa/isotty/internal/isotty/opeco"
	runtimecfg "github.com/yazawa/isotty/internal/isotty/runtime"
	vmcfg "github.com/yazawa/isotty/internal/isotty/vm"
)

type Config struct {
	ProjectPath  string
	ProjectHash  string
	GCPProjectID string
	Zone         string
	HomeDir      string
	Runtime      runtimecfg.RuntimeConfig
	VM           vmcfg.VMConfig
	// Epweave is nil when the project has not enabled ep_weave.
	Epweave *epweave.ProjectConfig
	// GitHub is nil when the project has not enabled the GitHub relay.
	GitHub *github.ProjectConfig
	// GitLab is nil when the project has no pinned GitLab project.
	GitLab *gitlab.ProjectConfig
	// Bitbucket is nil when the project has no pinned Bitbucket repository.
	Bitbucket *bitbucket.ProjectConfig
	// Redmine is nil when the project has no pinned Redmine project.
	Redmine *redmine.ProjectConfig
	// Gmail is nil when the project pins no Gmail label.
	Gmail *gmail.ProjectConfig
	// Dir is nil when the project names no directory of the host.
	Dir *dir.ProjectConfig
	// AppStore names the apps of App Store Connect the VM may read.
	AppStore *appstore.ProjectConfig
	// Docker is nil when the project has no pinned image repository.
	Docker *docker.ProjectConfig
	// Google is nil when the project has not enabled the Google token gateway.
	Google *google.ProjectConfig
	// AWS is nil when the project has not enabled the AWS credentials gateway.
	AWS *aws.ProjectConfig
	// GAS is nil when the project has not enabled the Apps Script relay.
	GAS *gas.ProjectConfig
	// DNS is nil when the project has no pinned DNS name.
	DNS *dns.ProjectConfig
	// Children is nil when the project may not create child VMs.
	Children *child.ProjectConfig
	// Xcode is nil when the project has no Xcode relay.
	Xcode *xcode.ProjectConfig
	// SSH is nil when the project names no machine to log in to.
	SSH *sshhost.ProjectConfig
	// Browser is nil when the project names no origin for the agent to
	// operate in a browser of the host.
	Browser *browser.ProjectConfig
	// Extcommand is nil when the host registered no command for the project.
	Extcommand *extcommand.Config
	Opeco      opeco.Settings
}

func LoadConfig(projectPath string) (Config, error) {
	projectHash := hashProjectPath(projectPath)

	homeDir, err := isottyHome()
	if err != nil {
		return Config{}, fmt.Errorf("resolve isotty home: %w", err)
	}
	if err := os.MkdirAll(homeDir, 0o755); err != nil {
		return Config{}, fmt.Errorf("create isotty home: %w", err)
	}

	gcp, err := resolveGCPContext(homeDir, projectHash)
	if err != nil {
		return Config{}, err
	}

	runtimeConfig, err := runtimecfg.Load(projectPath)
	if err != nil {
		return Config{}, err
	}
	vmConfig, err := vmcfg.Load(projectPath)
	if err != nil {
		return Config{}, err
	}
	epweaveConfig, err := host.LoadEpweaveProjectConfig(projectPath, projectHash, homeDir)
	if err != nil {
		return Config{}, err
	}
	githubConfig, err := github.Kind.File().LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return Config{}, err
	}
	gitlabConfig, err := gitlab.Kind.File().LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return Config{}, err
	}
	bitbucketConfig, err := bitbucket.Kind.File().LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return Config{}, err
	}
	redmineConfig, err := redmine.File.LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return Config{}, err
	}
	gmailConfig, err := gmail.File.LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return Config{}, err
	}
	dirConfig, err := dir.File.LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return Config{}, err
	}
	appstoreConfig, err := appstore.File.LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return Config{}, err
	}
	dockerConfig, err := docker.Kind.File().LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return Config{}, err
	}
	googleConfig, err := google.File.LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return Config{}, err
	}
	awsConfig, err := aws.File.LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return Config{}, err
	}
	gasConfig, err := gas.File.LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return Config{}, err
	}
	dnsConfig, err := dns.File.LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return Config{}, err
	}
	childConfig, err := child.File.LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return Config{}, err
	}
	xcodeConfig, err := xcode.File.LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return Config{}, err
	}
	sshConfig, err := sshhost.File.LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return Config{}, err
	}
	browserConfig, err := browser.File.LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return Config{}, err
	}
	extcommandConfig, err := extcommand.Load(homeDir, projectHash)
	if err != nil {
		return Config{}, err
	}

	opecoSettings, err := opeco.LoadSettings(homeDir, projectPath)
	if err != nil {
		return Config{}, err
	}

	return Config{
		ProjectPath:  projectPath,
		ProjectHash:  projectHash,
		GCPProjectID: gcp.Project,
		Zone:         gcp.Zone,
		HomeDir:      homeDir,
		Runtime:      runtimeConfig,
		VM:           vmConfig,
		Epweave:      epweaveConfig,
		GitHub:       githubConfig,
		GitLab:       gitlabConfig,
		Bitbucket:    bitbucketConfig,
		Redmine:      redmineConfig,
		Gmail:        gmailConfig,
		Dir:          dirConfig,
		AppStore:     appstoreConfig,
		Docker:       dockerConfig,
		Google:       googleConfig,
		AWS:          awsConfig,
		GAS:          gasConfig,
		DNS:          dnsConfig,
		Children:     childConfig,
		Xcode:        xcodeConfig,
		SSH:          sshConfig,
		Browser:      browserConfig,
		Extcommand:   extcommandConfig,
		Opeco:        opecoSettings,
	}, nil
}

func hashProjectPath(projectPath string) string {
	sum := sha256.Sum256([]byte(projectPath))
	return hex.EncodeToString(sum[:])[:12]
}

func isottyHome() (string, error) {
	if home := strings.TrimSpace(os.Getenv("ISOTTY_HOME")); home != "" {
		return home, nil
	}
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(homeDir, ".isotty"), nil
}

func resolveSetting(envKey string, gcloudProperty string) (string, error) {
	if value := strings.TrimSpace(os.Getenv(envKey)); value != "" {
		return value, nil
	}
	return gcloudSetting(envKey, gcloudProperty)
}

// gcloudSetting reads a property of the active gcloud configuration.
func gcloudSetting(envKey, property string) (string, error) {
	output, err := exec.Command("gcloud", "config", "get-value", property).Output()
	if err != nil {
		return "", err
	}
	value := strings.TrimSpace(string(output))
	if value == "" || value == "(unset)" {
		return "", fmt.Errorf("%s is not set and gcloud returned no value", envKey)
	}
	return value, nil
}
