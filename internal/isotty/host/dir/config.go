// Package dir relays reads of the directories of the host that the human
// named for a project from the VM, read only, filtered of people, contact
// details and secrets before the answer leaves the host, and recorded. See
// docs/DIR.md.
package dir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/pin"
	"sigs.k8s.io/yaml"
)

// Name is the file name under .isotty/ and the pin kind.
const Name = "dir"

// Dir is a directory of the host and the name the VM reads it by.
type Dir struct {
	Name string `json:"name"`
	Path string `json:"path"`
	// Approve hands the VM what it reads of the directory without the
	// human's review.
	Approve bool `json:"approve,omitempty"`
}

// ProjectConfig lists the directories the VM may read.
type ProjectConfig struct {
	Dirs []Dir `json:"dirs,omitempty"`
	// An earlier isotty approved every directory at once, named or yet to
	// be: what it wrote is not heeded, so each waits for the human until
	// they approve it.
	ApprovedAll pin.Forgotten `json:"approve,omitzero"`
}

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// ValidateName accepts a name a directory can be read by: it is part of
// the relay's paths and of the VM's command lines.
func ValidateName(name string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("invalid name %q: expected lowercase letters, digits, - and _, such as notes or team-wiki", name)
	}
	return nil
}

func (c ProjectConfig) validate() error {
	if len(c.Dirs) == 0 {
		return errors.New("dirs must name at least one directory")
	}
	seen := map[string]bool{}
	for _, d := range c.Dirs {
		if err := ValidateName(d.Name); err != nil {
			return err
		}
		if !filepath.IsAbs(d.Path) {
			return fmt.Errorf("the path of %s is %q, which is not absolute", d.Name, d.Path)
		}
		if seen[d.Name] {
			return fmt.Errorf("the name %s is listed twice", d.Name)
		}
		seen[d.Name] = true
	}
	return nil
}

// Find returns the directory read by the name.
func (c ProjectConfig) Find(name string) (Dir, bool) {
	for _, d := range c.Dirs {
		if d.Name == name {
			return d, true
		}
	}
	return Dir{}, false
}

// Put names the directory, in place of what the name stood for.
func (c *ProjectConfig) Put(d Dir) {
	c.Delete(d.Name)
	c.Dirs = append(c.Dirs, d)
	slices.SortFunc(c.Dirs, func(a, b Dir) int { return strings.Compare(a.Name, b.Name) })
}

// Delete reports whether the name was listed.
func (c *ProjectConfig) Delete(name string) bool {
	before := len(c.Dirs)
	c.Dirs = slices.DeleteFunc(c.Dirs, func(d Dir) bool { return d.Name == name })
	return len(c.Dirs) != before
}

func (c ProjectConfig) summary() string {
	parts := make([]string, len(c.Dirs))
	for i, d := range c.Dirs {
		parts[i] = d.Name + "=" + d.Path
		if d.Approve {
			parts[i] += " (read without review)"
		}
	}
	return strings.Join(parts, ", ")
}

func ProjectConfigPath(projectPath string) string {
	return filepath.Join(projectPath, ".isotty", Name+".yaml")
}

// LoadProjectConfig reports enabled=false when the project names no directory.
func LoadProjectConfig(projectPath string) (ProjectConfig, bool, error) {
	path := ProjectConfigPath(projectPath)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ProjectConfig{}, false, nil
		}
		return ProjectConfig{}, false, fmt.Errorf("read %s: %w", path, err)
	}
	var cfg ProjectConfig
	if err := yaml.UnmarshalStrict(data, &cfg); err != nil {
		return ProjectConfig{}, false, fmt.Errorf("parse %s: %w", path, err)
	}
	if err := cfg.validate(); err != nil {
		return ProjectConfig{}, false, fmt.Errorf("parse %s: %w", path, err)
	}
	return cfg, true, nil
}

// VerifyPinned returns the synced config only when it matches the host pin.
func VerifyPinned(homeDir, projectHash string, synced ProjectConfig) (ProjectConfig, error) {
	var pinned ProjectConfig
	ok, err := pin.Load(homeDir, projectHash, Name, &pinned)
	if err != nil {
		return ProjectConfig{}, err
	}
	if !ok {
		return ProjectConfig{}, errors.New("directories are named in .isotty/dir.yaml but not pinned on this host; run `isotty host dir add` here for each to accept it")
	}
	// Field by field: a path is free text, and one that holds what the
	// summary puts between two directories would read as both.
	byName := func(dirs []Dir) []Dir {
		return slices.SortedFunc(slices.Values(dirs), func(a, b Dir) int { return strings.Compare(a.Name, b.Name) })
	}
	if !slices.Equal(byName(pinned.Dirs), byName(synced.Dirs)) {
		return ProjectConfig{}, fmt.Errorf(
			".isotty/dir.yaml (%s) differs from the directories pinned on this host (%s); the file is synced from the VM, so something in the VM may have edited it. Review it, then run `isotty host dir add` or `remove` to accept the change",
			synced.summary(), pinned.summary(),
		)
	}
	return synced, nil
}

// LoadPinned returns the synced project config once it has been checked
// against the pin, or nil when the project names no directory.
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

// Save writes the synced file and the pin together; an empty list is no
// config at all.
func Save(projectPath, projectHash, homeDir string, cfg ProjectConfig) error {
	if len(cfg.Dirs) == 0 {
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
		return fmt.Errorf("marshal dir config: %w", err)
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
