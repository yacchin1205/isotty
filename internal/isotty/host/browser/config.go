// Package browser lets the agent in the VM drive, with Playwright, a
// Chrome window on the host that the human logged in to, within the
// origins the human named. See docs/BROWSER.md.
package browser

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"sigs.k8s.io/yaml"

	"github.com/yazawa/isotty/internal/isotty/host/pin"
)

// Name is the file name under .isotty/ and the pin kind.
const Name = "browser"

// ProjectConfig names the origins the agent may operate.
type ProjectConfig struct {
	Origins []string `json:"origins"`
}

// ParseOrigin reads what the human gave as an origin: a scheme, a host
// and maybe a port, as a browser writes it. A path is refused, since
// naming one would read as a limit to it, which the relay does not hold.
func ParseOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid origin %q: %w", raw, err)
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("invalid origin %q: give a site as https://host or http://host:port, without a path", raw)
	}
	return originOf(u), nil
}

// originOf writes an origin as browsers do: lowercase, the scheme's own
// port left out.
func originOf(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port := u.Port(); port != "" && !(u.Scheme == "https" && port == "443") && !(u.Scheme == "http" && port == "80") {
		host += ":" + port
	}
	return u.Scheme + "://" + host
}

func (c ProjectConfig) validate() error {
	if len(c.Origins) == 0 {
		return errors.New("origins must name at least one site")
	}
	seen := map[string]bool{}
	for _, origin := range c.Origins {
		parsed, err := ParseOrigin(origin)
		if err != nil {
			return err
		}
		if parsed != origin {
			return fmt.Errorf("origin %s is written %s", origin, parsed)
		}
		if seen[origin] {
			return fmt.Errorf("origin %s is listed twice", origin)
		}
		seen[origin] = true
	}
	return nil
}

// Within reports whether a URL is of one of the origins.
func (c ProjectConfig) Within(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	return slices.Contains(c.Origins, originOf(u))
}

// Add names an origin, and reports whether it was not named yet.
func (c *ProjectConfig) Add(origin string) bool {
	if slices.Contains(c.Origins, origin) {
		return false
	}
	c.Origins = append(c.Origins, origin)
	slices.Sort(c.Origins)
	return true
}

// Remove reports whether the origin was named.
func (c *ProjectConfig) Remove(origin string) bool {
	before := len(c.Origins)
	c.Origins = slices.DeleteFunc(c.Origins, func(o string) bool { return o == origin })
	return len(c.Origins) != before
}

func (c ProjectConfig) summary() string {
	return strings.Join(c.Origins, ", ")
}

func ProjectConfigPath(projectPath string) string {
	return filepath.Join(projectPath, ".isotty", Name+".yaml")
}

// LoadProjectConfig reports enabled=false when the project names no origin.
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

// LoadPinned returns the synced project config once it has been checked
// against the pin, or nil when the project names no origin.
func LoadPinned(projectPath, projectHash, homeDir string) (*ProjectConfig, error) {
	synced, enabled, err := LoadProjectConfig(projectPath)
	if err != nil || !enabled {
		return nil, err
	}
	var pinned ProjectConfig
	ok, err := pin.Load(homeDir, projectHash, Name, &pinned)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("origins are named in .isotty/browser.yaml but not pinned on this host; run `isotty host browser add` here for each to accept it")
	}
	if pinned.summary() != synced.summary() {
		return nil, fmt.Errorf(
			".isotty/browser.yaml (%s) differs from the origins pinned on this host (%s); the file is synced from the VM, so something in the VM may have edited it. Review it, then run `isotty host browser add` or `remove` to accept the change",
			synced.summary(), pinned.summary(),
		)
	}
	return &synced, nil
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

// Save writes the synced file and the pin together; no origin is no
// config at all.
func Save(projectPath, projectHash, homeDir string, cfg ProjectConfig) error {
	if len(cfg.Origins) == 0 {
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
		return fmt.Errorf("marshal browser config: %w", err)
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
