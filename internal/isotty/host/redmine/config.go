// Package redmine relays reads of the pinned Redmine projects from the VM
// to the Redmine with the host's API key, filtered of people, contact
// details and secrets before the answer leaves the host, and recorded. See
// docs/REDMINE.md.
package redmine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/pin"
	"github.com/yazawa/isotty/internal/isotty/host/redact"
	"sigs.k8s.io/yaml"
)

// Name is the file name under .isotty/ and the pin kind.
const Name = "redmine"

// HostConfig holds the Redmine URL and the API key. It lives on the host
// only and is never synced into the VM.
type HostConfig struct {
	URL    string `json:"url"`
	APIKey string `json:"api_key"`
}

// ProjectConfig names the Redmine projects the VM may read, by identifier.
type ProjectConfig struct {
	Projects []string `json:"projects"`
	// Approved are the projects of which the VM is handed what it reads
	// without the human's review.
	Approved []string `json:"approved,omitempty"`
	// An earlier isotty approved every project at once, pinned or yet to
	// be: what it wrote is not heeded, so each waits for the human until
	// they approve it.
	ApprovedAll pin.Forgotten `json:"approve,omitzero"`
}

// Redmine identifiers are lower-case letters, digits, dashes and
// underscores, and start with a letter or a digit.
var identifierPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

func ValidateIdentifier(identifier string) error {
	if !identifierPattern.MatchString(identifier) {
		return fmt.Errorf("invalid project identifier %q: expected the identifier shown in the project's URL, such as infra or help-desk", identifier)
	}
	return nil
}

func HostConfigPath(homeDir string) string {
	return filepath.Join(homeDir, Name+".yaml")
}

func LoadHostConfig(homeDir string) (HostConfig, error) {
	path := HostConfigPath(homeDir)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return HostConfig{}, fmt.Errorf("%s does not exist; run `isotty host redmine login <url>` first", path)
		}
		return HostConfig{}, fmt.Errorf("read %s: %w", path, err)
	}
	var cfg HostConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return HostConfig{}, fmt.Errorf("parse %s: %w", path, err)
	}
	for key, value := range map[string]string{"url": cfg.URL, "api_key": cfg.APIKey} {
		if strings.TrimSpace(value) == "" {
			return HostConfig{}, fmt.Errorf("%s does not define %s", path, key)
		}
	}
	cfg.URL = strings.TrimRight(cfg.URL, "/")
	return cfg, nil
}

// SaveHostConfig writes the host config for the host only to read.
func SaveHostConfig(homeDir string, cfg HostConfig) error {
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal redmine config: %w", err)
	}
	path := HostConfigPath(homeDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	return os.WriteFile(path, data, 0o600)
}

// SaltPath is the project's salt, on the host only: with it, a pseudonym
// leads back to the Redmine user id.
func SaltPath(homeDir, projectHash string) string {
	return filepath.Join(homeDir, "projects", projectHash+"."+Name+"-salt")
}

// LoadSalt reads the project's salt, making one the first time.
func LoadSalt(path string) ([]byte, error) {
	return redact.LoadSalt(path)
}

// File is the project's setting of this kind and its pin.
var File = pin.File[ProjectConfig]{
	Kind:  pin.Kind{Name: Name, Title: "Redmine", Accept: "`isotty host redmine add` or `remove`"},
	Check: ProjectConfig.validate,
}

func (c ProjectConfig) Empty() bool { return len(c.Projects) == 0 }

func (c ProjectConfig) validate() error {
	if len(c.Projects) == 0 {
		return errors.New("projects must name at least one project")
	}
	seen := map[string]bool{}
	for _, identifier := range c.Projects {
		if err := ValidateIdentifier(identifier); err != nil {
			return err
		}
		if seen[identifier] {
			return fmt.Errorf("project %s is listed twice", identifier)
		}
		seen[identifier] = true
	}
	for _, identifier := range c.Approved {
		if !seen[identifier] {
			return fmt.Errorf("project %s is approved and not among the projects", identifier)
		}
	}
	return nil
}

// Pinned reports whether the project identifier is in the list.
func (c ProjectConfig) Pinned(identifier string) bool {
	for _, pinned := range c.Projects {
		if pinned == identifier {
			return true
		}
	}
	return false
}

// Put adds the project unless it is listed already.
func (c *ProjectConfig) Put(identifier string) {
	if !c.Pinned(identifier) {
		c.Projects = append(c.Projects, identifier)
		sort.Strings(c.Projects)
	}
}

// Delete reports whether the project was listed; its approval goes with
// it.
func (c *ProjectConfig) Delete(identifier string) bool {
	c.SetApproved(identifier, false)
	for i, pinned := range c.Projects {
		if pinned == identifier {
			c.Projects = append(c.Projects[:i], c.Projects[i+1:]...)
			return true
		}
	}
	return false
}

// Approves reports whether the project's answers go to the VM without the
// human's review.
func (c ProjectConfig) Approves(identifier string) bool {
	return slices.Contains(c.Approved, identifier)
}

// SetApproved approves a pinned project, or takes its approval off.
func (c *ProjectConfig) SetApproved(identifier string, approved bool) {
	c.Approved = slices.DeleteFunc(c.Approved, func(p string) bool { return p == identifier })
	if approved {
		c.Approved = append(c.Approved, identifier)
		sort.Strings(c.Approved)
	}
}

// Canonical puts the projects in order, and those approved.
func (c ProjectConfig) Canonical() ProjectConfig {
	return ProjectConfig{Projects: slices.Sorted(slices.Values(c.Projects)), Approved: slices.Sorted(slices.Values(c.Approved))}
}

func (c ProjectConfig) Summary() string {
	projects := slices.Sorted(slices.Values(c.Projects))
	for i, identifier := range projects {
		if c.Approves(identifier) {
			projects[i] += " (read without review)"
		}
	}
	return strings.Join(projects, ", ")
}
