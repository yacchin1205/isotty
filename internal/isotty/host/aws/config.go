// Package aws hands the VM short-lived credentials of an IAM role the human
// chose, assumed on the host with the human's AWS login. See docs/AWS.md.
package aws

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"sigs.k8s.io/yaml"

	"github.com/yazawa/isotty/internal/isotty/host/pin"
)

// PinKind names the host pin of the project config; see package pin.
const PinKind = "aws"

var (
	roleARNPattern = regexp.MustCompile(`^arn:aws[a-z-]*:iam::([0-9]{12}):role/[A-Za-z0-9+=,.@_/-]{1,512}$`)
	profilePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
)

// ProjectConfig names the role the VM acts as; the account is the role's.
type ProjectConfig struct {
	RoleARN string `json:"role_arn"`
}

// HostConfig is which of the host's AWS logins assumes the role, the host's
// own matter and never synced. An empty profile is the aws CLI's default.
type HostConfig struct {
	Profile string `json:"profile,omitempty"`
}

func HostConfigPath(homeDir, projectHash string) string {
	return filepath.Join(homeDir, "projects", projectHash+".aws-host.yaml")
}

// Account is the account in the role's ARN.
func (c ProjectConfig) Account() string {
	return roleARNPattern.FindStringSubmatch(c.RoleARN)[1]
}

func (c ProjectConfig) Validate() error {
	if !roleARNPattern.MatchString(c.RoleARN) {
		return fmt.Errorf("invalid role_arn %q: expected arn:aws:iam::<account>:role/<name>", c.RoleARN)
	}
	return nil
}

func (c HostConfig) Validate() error {
	if c.Profile != "" && !profilePattern.MatchString(c.Profile) {
		return fmt.Errorf("invalid profile %q", c.Profile)
	}
	return nil
}

// File is the project's setting of this kind and its pin.
var File = pin.File[ProjectConfig]{
	Kind:  pin.Kind{Name: PinKind, Title: "AWS", Accept: "`isotty host aws enable` again"},
	Check: ProjectConfig.Validate,
}

// Empty is never so: the kind is on with its role, or it has no file.
func (c ProjectConfig) Empty() bool { return false }

// Save writes the synced file, the pin and the host config together.
func Save(projectPath, projectHash, homeDir string, cfg ProjectConfig, host HostConfig) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if err := host.Validate(); err != nil {
		return err
	}
	// The pin goes first and comes back last: stopped part way, the role
	// is not served, rather than served with the profile of another time.
	if err := pin.Remove(homeDir, projectHash, PinKind); err != nil {
		return err
	}
	if err := writeYAML(HostConfigPath(homeDir, projectHash), host); err != nil {
		return err
	}
	return File.Save(projectPath, projectHash, homeDir, cfg)
}

// Remove forgets the role: the synced file, the pin and the host config.
func Remove(projectPath, projectHash, homeDir string) error {
	if err := File.Disable(projectPath, projectHash, homeDir); err != nil {
		return err
	}
	if err := os.Remove(HostConfigPath(homeDir, projectHash)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func LoadHostConfig(homeDir, projectHash string) (HostConfig, error) {
	path := HostConfigPath(homeDir, projectHash)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return HostConfig{}, fmt.Errorf("%s does not exist; run `isotty host aws enable` on this host", path)
		}
		return HostConfig{}, fmt.Errorf("read %s: %w", path, err)
	}
	var host HostConfig
	if err := yaml.UnmarshalStrict(data, &host); err != nil {
		return HostConfig{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return host, host.Validate()
}

// Canonical is the config itself: it has nothing that could be said two ways.
func (c ProjectConfig) Canonical() ProjectConfig { return c }

func (c ProjectConfig) Summary() string { return c.RoleARN }

func writeYAML(path string, value any) error {
	data, err := yaml.Marshal(value)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// SessionName names the role session after the project, so CloudTrail tells
// this project's calls from the human's own.
func SessionName(projectHash string) string {
	return "isotty-" + projectHash
}
