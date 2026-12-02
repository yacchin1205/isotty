// Package xcode builds, tests, archives and uploads the project's Apple
// platform apps with the host's Xcode, and installs them on the human's
// devices, within the operations, kinds of destination, devices and teams
// the human agreed to. See docs/XCODE.md.
package xcode

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"sigs.k8s.io/yaml"

	"github.com/yazawa/isotty/internal/isotty/host/pin"
)

// Operations the agreement can allow.
var Operations = []string{"build", "test", "install", "archive", "upload"}

// Kinds of destination the agreement can allow.
var Kinds = []string{"simulator", "macos", "device"}

var (
	// A device's UDID as xcodebuild and devicectl take it: 40 hex digits
	// for older devices, 8-16 for newer ones.
	udidPattern = regexp.MustCompile(`^([0-9A-Fa-f]{40}|[0-9A-Fa-f]{8}-[0-9A-Fa-f]{16})$`)
	teamPattern = regexp.MustCompile(`^[A-Z0-9]{10}$`)
)

// ProjectConfig is the agreement: what may happen on the host. What the
// project's targets hold is the agent's business.
type ProjectConfig struct {
	Allow        []string `json:"allow"`
	Destinations []string `json:"destinations"`
	Devices      []string `json:"devices,omitempty"`
	Teams        []string `json:"teams,omitempty"`
}

// PinKind names the host pin of the project config; see package pin.
const PinKind = "xcode"

func ProjectConfigPath(projectPath string) string {
	return filepath.Join(projectPath, ".isotty", "xcode.yaml")
}

// LoadProjectConfig reports enabled=false when the project has no Xcode relay.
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
	if err := cfg.Validate(); err != nil {
		return ProjectConfig{}, false, fmt.Errorf("parse %s: %w", path, err)
	}
	return cfg, true, nil
}

func SaveProjectConfig(projectPath string, cfg ProjectConfig) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal xcode config: %w", err)
	}
	path := ProjectConfigPath(projectPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create xcode config directory: %w", err)
	}
	return os.WriteFile(path, data, 0o644)
}

func RemoveProjectConfig(projectPath string) error {
	path := ProjectConfigPath(projectPath)
	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("the Xcode relay is not enabled for this project (%s does not exist)", path)
		}
		return fmt.Errorf("remove %s: %w", path, err)
	}
	return nil
}

func (c ProjectConfig) Validate() error {
	if len(c.Allow) == 0 {
		return errors.New("allow must name at least one operation: " + strings.Join(Operations, ", "))
	}
	if err := oneOf("operation", c.Allow, Operations); err != nil {
		return err
	}
	if len(c.Destinations) == 0 {
		return errors.New("destinations must name at least one kind: " + strings.Join(Kinds, ", "))
	}
	if err := oneOf("destination", c.Destinations, Kinds); err != nil {
		return err
	}
	for _, device := range c.Devices {
		if !udidPattern.MatchString(device) {
			return fmt.Errorf("invalid device %q: give its UDID, as `isotty host xcode show` lists it", device)
		}
	}
	for _, team := range c.Teams {
		if !teamPattern.MatchString(team) {
			return fmt.Errorf("invalid team %q: a team identifier is ten capital letters and digits", team)
		}
	}
	if c.allows("install") && (!slices.Contains(c.Destinations, "device") || len(c.Devices) == 0) {
		return errors.New("install needs the device destination and at least one device")
	}
	if (slices.Contains(c.Destinations, "device") || c.allows("archive")) && len(c.Teams) == 0 {
		return errors.New("the device destination, archive and upload sign for a team; name it with --team")
	}
	return nil
}

func oneOf(what string, values, allowed []string) error {
	seen := map[string]bool{}
	for _, v := range values {
		if !slices.Contains(allowed, v) {
			return fmt.Errorf("unknown %s %q: one of %s", what, v, strings.Join(allowed, ", "))
		}
		if seen[v] {
			return fmt.Errorf("%s %s is listed twice", what, v)
		}
		seen[v] = true
	}
	return nil
}

// allows reports whether an operation is served: test and install
// include build, upload includes archive, and archive includes validate.
func (c ProjectConfig) allows(operation string) bool {
	if slices.Contains(c.Allow, operation) {
		return true
	}
	switch operation {
	case "build":
		return c.allows("test") || c.allows("install")
	case "archive":
		return c.allows("upload")
	case "validate":
		return c.allows("archive")
	}
	return false
}

func (c ProjectConfig) sorted() ProjectConfig {
	return ProjectConfig{
		Allow:        slices.Sorted(slices.Values(c.Allow)),
		Destinations: slices.Sorted(slices.Values(c.Destinations)),
		Devices:      slices.Sorted(slices.Values(c.Devices)),
		Teams:        slices.Sorted(slices.Values(c.Teams)),
	}
}

func (c ProjectConfig) equal(other ProjectConfig) bool {
	a, b := c.sorted(), other.sorted()
	return slices.Equal(a.Allow, b.Allow) && slices.Equal(a.Destinations, b.Destinations) &&
		slices.Equal(a.Devices, b.Devices) && slices.Equal(a.Teams, b.Teams)
}

func list(values []string) string {
	if len(values) == 0 {
		return "none"
	}
	return strings.Join(values, ",")
}

// Summary is the agreement in one line, for `show` and the pin check.
func (c ProjectConfig) Summary() string {
	s := c.sorted()
	return fmt.Sprintf("allow %s, destinations %s, devices %s, teams %s", list(s.Allow), list(s.Destinations), list(s.Devices), list(s.Teams))
}

// VerifyPinned returns the synced config only when it matches the host pin.
func VerifyPinned(homeDir, projectHash string, synced ProjectConfig) (ProjectConfig, error) {
	var pinned ProjectConfig
	ok, err := pin.Load(homeDir, projectHash, PinKind, &pinned)
	if err != nil {
		return ProjectConfig{}, err
	}
	if !ok {
		return ProjectConfig{}, fmt.Errorf("the Xcode relay is configured in .isotty/xcode.yaml but not pinned on this host; run `isotty host xcode enable` here to accept it")
	}
	if !pinned.equal(synced) {
		return ProjectConfig{}, fmt.Errorf(
			".isotty/xcode.yaml (%s) differs from what is pinned on this host (%s); the file is synced from the VM, so something in the VM may have edited it. Review it, then run `isotty host xcode enable` again to accept the new value",
			synced.Summary(), pinned.Summary(),
		)
	}
	return synced, nil
}
