// Package gmail relays reads of the threads under the pinned Gmail labels,
// and reply drafts there, between the VM and Gmail with the consent of the
// human's Google account kept on the host (see package googleuser),
// filtered of people, contact details and secrets before the answer leaves
// the host, and recorded. See docs/GMAIL.md.
package gmail

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/yazawa/isotty/internal/isotty/host/googleuser"
	"github.com/yazawa/isotty/internal/isotty/host/pin"
	"sigs.k8s.io/yaml"
)

// Name is the file name under .isotty/ and the pin kind.
const Name = "gmail"

// ProjectConfig names the account the VM reads and the labels whose threads
// it may read.
type ProjectConfig struct {
	Account string   `json:"account"`
	Labels  []string `json:"labels"`
	// Draft lets the VM write reply drafts in the pinned threads.
	Draft bool `json:"draft,omitempty"`
	// Approve hands the VM what it reads without the human's review.
	Approve bool `json:"approve,omitempty"`
}

// ValidateLabel accepts a label name as Gmail shows it, nested labels with
// their slashes included.
func ValidateLabel(label string) error {
	if strings.TrimSpace(label) == "" {
		return errors.New("a label name is empty")
	}
	if strings.IndexFunc(label, unicode.IsControl) >= 0 {
		return fmt.Errorf("label %q holds a control character", label)
	}
	return nil
}

// SaltPath is the project's salt, on the host only: with it, a pseudonym
// leads back to the address.
func SaltPath(homeDir, projectHash string) string {
	return filepath.Join(homeDir, "projects", projectHash+"."+Name+"-salt")
}

func ProjectConfigPath(projectPath string) string {
	return filepath.Join(projectPath, ".isotty", Name+".yaml")
}

// LoadProjectConfig reports enabled=false when the project has no Gmail config.
func LoadProjectConfig(projectPath string) (ProjectConfig, bool, error) {
	path := ProjectConfigPath(projectPath)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ProjectConfig{}, false, nil
		}
		return ProjectConfig{}, false, fmt.Errorf("read %s: %w", path, err)
	}
	cfg, err := ParseProjectConfig(data)
	if err != nil {
		return ProjectConfig{}, false, fmt.Errorf("parse %s: %w", path, err)
	}
	return cfg, true, nil
}

func ParseProjectConfig(data []byte) (ProjectConfig, error) {
	var cfg ProjectConfig
	if err := yaml.UnmarshalStrict(data, &cfg); err != nil {
		return ProjectConfig{}, err
	}
	if err := cfg.validate(); err != nil {
		return ProjectConfig{}, err
	}
	return cfg, nil
}

func (c ProjectConfig) validate() error {
	if err := googleuser.ValidateAddress(c.Account); err != nil {
		return err
	}
	if len(c.Labels) == 0 {
		return errors.New("labels must name at least one label")
	}
	seen := map[string]bool{}
	for _, label := range c.Labels {
		if err := ValidateLabel(label); err != nil {
			return err
		}
		if seen[label] {
			return fmt.Errorf("label %s is listed twice", label)
		}
		seen[label] = true
	}
	return nil
}

// Put adds the label unless it is listed already.
func (c *ProjectConfig) Put(label string) {
	if !slices.Contains(c.Labels, label) {
		c.Labels = append(c.Labels, label)
		sort.Strings(c.Labels)
	}
}

// Delete reports whether the label was listed.
func (c *ProjectConfig) Delete(label string) bool {
	i := slices.Index(c.Labels, label)
	if i < 0 {
		return false
	}
	c.Labels = slices.Delete(c.Labels, i, i+1)
	return true
}

func (c ProjectConfig) summary() string {
	summary := c.Account + ": " + strings.Join(c.Labels, ", ")
	if c.Draft {
		summary += ", with drafts"
	}
	if c.Approve {
		summary += ", approved without review"
	}
	return summary
}

func (c ProjectConfig) same(other ProjectConfig) bool {
	a := slices.Sorted(slices.Values(c.Labels))
	b := slices.Sorted(slices.Values(other.Labels))
	return c.Account == other.Account && slices.Equal(a, b) && c.Draft == other.Draft && c.Approve == other.Approve
}

// VerifyPinned returns the synced config only when it matches the host pin.
func VerifyPinned(homeDir, projectHash string, synced ProjectConfig) (ProjectConfig, error) {
	var pinned ProjectConfig
	ok, err := pin.Load(homeDir, projectHash, Name, &pinned)
	if err != nil {
		return ProjectConfig{}, err
	}
	if !ok {
		return ProjectConfig{}, errors.New("Gmail is configured in .isotty/gmail.yaml but not pinned on this host; run `isotty host gmail add` here to accept it")
	}
	if !pinned.same(synced) {
		return ProjectConfig{}, fmt.Errorf(
			".isotty/gmail.yaml (%s) differs from what is pinned on this host (%s); the file is synced from the VM, so something in the VM may have edited it. Review it, then run `isotty host gmail add` or `remove` to accept the change",
			synced.summary(), pinned.summary(),
		)
	}
	return synced, nil
}

// LoadPinned returns the synced project config once it has been checked
// against the pin, or nil when the project reads no Gmail.
func LoadPinned(projectPath, projectHash, homeDir string) (*ProjectConfig, error) {
	synced, enabled, err := LoadProjectConfig(projectPath)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, nil
	}
	cfg, err := VerifyPinned(homeDir, projectHash, synced)
	if err != nil {
		return nil, err
	}
	return &cfg, nil
}

// LoadPin returns what this host has accepted so far, which add and remove
// build on; the synced file may have been edited in the VM.
func LoadPin(homeDir, projectHash string) (ProjectConfig, error) {
	var pinned ProjectConfig
	if _, err := pin.Load(homeDir, projectHash, Name, &pinned); err != nil {
		return ProjectConfig{}, err
	}
	return pinned, nil
}

func PinPath(homeDir, projectHash string) string {
	return pin.Path(homeDir, projectHash, Name)
}

// Save writes the synced file and the pin together; no label is no config
// at all.
func Save(projectPath, projectHash, homeDir string, cfg ProjectConfig) error {
	if len(cfg.Labels) == 0 {
		if err := os.Remove(ProjectConfigPath(projectPath)); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove %s: %w", ProjectConfigPath(projectPath), err)
		}
		return pin.Remove(homeDir, projectHash, Name)
	}
	if err := cfg.validate(); err != nil {
		return err
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal gmail config: %w", err)
	}
	path := ProjectConfigPath(projectPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return err
	}
	return pin.Save(homeDir, projectHash, Name, cfg)
}
