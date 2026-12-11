package epweave

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"sigs.k8s.io/yaml"
)

// HostConfig holds the ep_weave credentials. It lives on the host only and is
// never synced into the VM; only the gateway uses it.
type HostConfig struct {
	URL          string `json:"url"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

// ProjectConfig enables ep_weave for a project. Pads whose title starts with
// "<prefix>/" for one of the prefixes are writable from the VM; every pad is
// readable. A prefix may be the project's own or one that several projects
// share, such as common/ for a list the human keeps across them.
type ProjectConfig struct {
	Prefixes []string `json:"prefixes"`
	// Author names the project's writes, from its directory; it is not
	// configured, and not synced.
	Author string `json:"-"`
}

// legacyProjectConfig is the file before a project could have several
// prefixes; it is read as the one prefix.
type legacyProjectConfig struct {
	Prefix   string   `json:"prefix"`
	Prefixes []string `json:"prefixes"`
}

func HostConfigPath(homeDir string) string {
	return filepath.Join(homeDir, "epweave.yaml")
}

func ProjectConfigPath(projectPath string) string {
	return filepath.Join(projectPath, ".isotty", "epweave.yaml")
}

func LoadHostConfig(homeDir string) (HostConfig, error) {
	path := HostConfigPath(homeDir)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return HostConfig{}, fmt.Errorf("%s does not exist; it must define url, client_id and client_secret for ep_weave", path)
		}
		return HostConfig{}, fmt.Errorf("read %s: %w", path, err)
	}
	var cfg HostConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return HostConfig{}, fmt.Errorf("parse %s: %w", path, err)
	}
	for key, value := range map[string]string{"url": cfg.URL, "client_id": cfg.ClientID, "client_secret": cfg.ClientSecret} {
		if strings.TrimSpace(value) == "" {
			return HostConfig{}, fmt.Errorf("%s does not define %s", path, key)
		}
	}
	cfg.URL = strings.TrimRight(cfg.URL, "/")
	return cfg, nil
}

// LoadProjectConfig reports enabled=false when the project has no ep_weave config.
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
	var file legacyProjectConfig
	if err := yaml.UnmarshalStrict(data, &file); err != nil {
		return ProjectConfig{}, err
	}
	cfg := ProjectConfig{Prefixes: file.Prefixes}
	if file.Prefix != "" {
		if len(file.Prefixes) > 0 {
			return ProjectConfig{}, errors.New("prefix and prefixes are both set; prefixes is the current form")
		}
		cfg.Prefixes = []string{file.Prefix}
	}
	if err := cfg.Validate(); err != nil {
		return ProjectConfig{}, err
	}
	return cfg, nil
}

// Validate requires at least one prefix, each valid and listed once.
func (c ProjectConfig) Validate() error {
	if len(c.Prefixes) == 0 {
		return errors.New("no prefix is set")
	}
	for i, prefix := range c.Prefixes {
		if err := ValidatePrefix(prefix); err != nil {
			return err
		}
		if slices.Contains(c.Prefixes[:i], prefix) {
			return fmt.Errorf("prefix %s is listed twice", prefix)
		}
	}
	return nil
}

func SaveProjectConfig(projectPath string, cfg ProjectConfig) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal epweave config: %w", err)
	}
	path := ProjectConfigPath(projectPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create epweave config directory: %w", err)
	}
	return os.WriteFile(path, data, 0o644)
}

func RemoveProjectConfig(projectPath string) error {
	path := ProjectConfigPath(projectPath)
	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("ep_weave is not enabled for this project (%s does not exist)", path)
		}
		return fmt.Errorf("remove %s: %w", path, err)
	}
	return nil
}

// TitlePrefixes are the prefixes a title written from the VM must carry one
// of.
func (c ProjectConfig) TitlePrefixes() []string {
	out := make([]string, len(c.Prefixes))
	for i, prefix := range c.Prefixes {
		out[i] = prefix + "/"
	}
	return out
}

// SamePrefixes tells whether two configs allow the same prefixes, in any
// order.
func (c ProjectConfig) SamePrefixes(other ProjectConfig) bool {
	a, b := slices.Clone(c.Prefixes), slices.Clone(other.Prefixes)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// AuthorName is the Etherpad name of a project's writes: its directory's
// name, which tells the human which project's agent wrote a line. The
// author itself is mapped from the project hash, so two directories of the
// same name stay two authors.
func AuthorName(projectPath string) string {
	return "isotty:" + filepath.Base(projectPath)
}

// ValidatePrefix rejects anything that would break the "<prefix>/<topic>"
// title convention or get indexed as a hashtag by ep_weave.
func ValidatePrefix(prefix string) error {
	if prefix == "" {
		return errors.New("prefix is required")
	}
	if strings.ContainsAny(prefix, "/#") || strings.ContainsFunc(prefix, func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' }) {
		return fmt.Errorf("invalid prefix %q: it must not contain '/', '#' or whitespace", prefix)
	}
	return nil
}
