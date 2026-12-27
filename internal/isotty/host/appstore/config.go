// Package appstore relays reads of App Store Connect from the VM: the
// versions and builds of the apps the human named for a project, read
// only, with the API key kept on the host. See docs/APPSTORE.md.
package appstore

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/pem"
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
const Name = "appstore"

// DefaultProfile is the profile a command names when it names none.
const DefaultProfile = "default"

// ProjectConfig names the profile of the host whose key the project reads
// with, and lists the apps the VM may read, by bundle id.
type ProjectConfig struct {
	Profile string   `json:"profile"`
	Apps    []string `json:"apps,omitempty"`
	// Approved are the apps of which the VM is handed what was told App
	// Review without the human's review. The other reads hold no one's
	// words and wait for none.
	Approved []string `json:"approved,omitempty"`
	// An earlier isotty approved every app at once, named or yet to be:
	// what it wrote is not heeded, so each waits for the human until they
	// approve it.
	ApprovedAll pin.Forgotten `json:"approve,omitzero"`
}

var profilePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// ValidateProfile accepts a profile's name: it names the key's file on
// the host.
func ValidateProfile(profile string) error {
	if !profilePattern.MatchString(profile) {
		return fmt.Errorf("invalid profile %q: expected lowercase letters, digits, - and _, such as default or client-a", profile)
	}
	return nil
}

var bundlePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`)

// ValidateBundle accepts a bundle id: it is part of the relay's paths and
// of the requests to App Store Connect.
func ValidateBundle(bundle string) error {
	if !bundlePattern.MatchString(bundle) {
		return fmt.Errorf("invalid bundle id %q: expected letters, digits, . and -, such as com.example.app", bundle)
	}
	return nil
}

func (c ProjectConfig) validate() error {
	if err := ValidateProfile(c.Profile); err != nil {
		return err
	}
	if len(c.Apps) == 0 {
		return errors.New("apps must name at least one bundle id")
	}
	seen := map[string]bool{}
	for _, bundle := range c.Apps {
		if err := ValidateBundle(bundle); err != nil {
			return err
		}
		if seen[bundle] {
			return fmt.Errorf("the bundle id %s is listed twice", bundle)
		}
		seen[bundle] = true
	}
	for _, bundle := range c.Approved {
		if !seen[bundle] {
			return fmt.Errorf("%s is approved and not among the apps", bundle)
		}
	}
	return nil
}

// Has reports whether the bundle id is named.
func (c ProjectConfig) Has(bundle string) bool {
	return slices.Contains(c.Apps, bundle)
}

// Put names the app.
func (c *ProjectConfig) Put(bundle string) {
	if !c.Has(bundle) {
		c.Apps = append(c.Apps, bundle)
		slices.Sort(c.Apps)
	}
}

// Delete reports whether the bundle id was named; its approval goes with
// it.
func (c *ProjectConfig) Delete(bundle string) bool {
	before := len(c.Apps)
	c.Apps = slices.DeleteFunc(c.Apps, func(b string) bool { return b == bundle })
	c.SetApproved(bundle, false)
	return len(c.Apps) != before
}

// Approves reports whether the app's review notes go to the VM without
// the human's review.
func (c ProjectConfig) Approves(bundle string) bool {
	return slices.Contains(c.Approved, bundle)
}

// SetApproved approves a named app, or takes its approval off.
func (c *ProjectConfig) SetApproved(bundle string, approved bool) {
	c.Approved = slices.DeleteFunc(c.Approved, func(b string) bool { return b == bundle })
	if approved {
		c.Approved = append(c.Approved, bundle)
		slices.Sort(c.Approved)
	}
}

func (c ProjectConfig) summary() string {
	apps := make([]string, len(c.Apps))
	for i, bundle := range c.Apps {
		apps[i] = bundle
		if c.Approves(bundle) {
			apps[i] += " (review notes read without review)"
		}
	}
	return "profile " + c.Profile + ": " + strings.Join(apps, ", ")
}

func ProjectConfigPath(projectPath string) string {
	return filepath.Join(projectPath, ".isotty", Name+".yaml")
}

// LoadProjectConfig reports enabled=false when the project names no app.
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
		return ProjectConfig{}, errors.New("apps are named in .isotty/appstore.yaml but not pinned on this host; run `isotty host appstore add` here for each to accept it")
	}
	if pinned.summary() != synced.summary() {
		return ProjectConfig{}, fmt.Errorf(
			".isotty/appstore.yaml (%s) differs from what is pinned on this host (%s); the file is synced from the VM, so something in the VM may have edited it. Review it, then run `isotty host appstore add` or `remove` to accept the change",
			synced.summary(), pinned.summary(),
		)
	}
	return synced, nil
}

// LoadPinned returns the synced project config once it has been checked
// against the pin, or nil when the project names no app.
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
	if len(cfg.Apps) == 0 {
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
		return fmt.Errorf("marshal appstore config: %w", err)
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

// HostConfig is an App Store Connect API key of the host, taken by
// `isotty host appstore enable` into a profile, for every project that
// names the profile. It lives on the host only and is never synced into
// the VM; only the relay uses it. It is an individual key, which reads
// what its user may: a team key reads every app of the team whatever its
// role, and nothing the relay reads needs one.
type HostConfig struct {
	KeyID string `json:"key_id"`
	// Key is what the .p8 file App Store Connect gave for the key holds.
	Key string `json:"key"`
}

// Key is the API key, ready to sign.
type Key struct {
	ID      string
	Private *ecdsa.PrivateKey
}

func profileDir(homeDir string) string {
	return filepath.Join(homeDir, Name)
}

func HostConfigPath(homeDir, profile string) string {
	return filepath.Join(profileDir(homeDir), profile+".yaml")
}

// ReadKeyFile reads the .p8 file App Store Connect gave for the key. It
// must not be inside the project, which is synced into the VM.
func ReadKeyFile(projectPath, path string) (string, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", path, err)
	}
	if rel, err := filepath.Rel(projectPath, absPath); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s is inside the project, which is synced into the VM; move the key file out of the project first", path)
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	return string(data), nil
}

// NewKey reads the key from what its .p8 file holds.
func (c HostConfig) NewKey() (Key, error) {
	if strings.TrimSpace(c.KeyID) == "" {
		return Key{}, errors.New("the key id is empty")
	}
	block, _ := pem.Decode([]byte(c.Key))
	if block == nil {
		return Key{}, errors.New("not a PEM file; expected the .p8 file App Store Connect gave for the key")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return Key{}, fmt.Errorf("parse the private key: %w", err)
	}
	private, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || private.Curve != elliptic.P256() {
		return Key{}, errors.New("not a P-256 key, which App Store Connect signs with")
	}
	return Key{ID: strings.TrimSpace(c.KeyID), Private: private}, nil
}

// ErrNotEnabled is the host having no key in the profile.
var ErrNotEnabled = errors.New("App Store Connect is not enabled on this host")

func notEnabled(profile string) error {
	if profile == DefaultProfile {
		return fmt.Errorf("%w; run `isotty host appstore enable` here", ErrNotEnabled)
	}
	return fmt.Errorf("%w for the profile %s; run `isotty host appstore enable --profile %s` here", ErrNotEnabled, profile, profile)
}

// LoadKey reads the key of the profile.
func LoadKey(homeDir, profile string) (Key, error) {
	if err := ValidateProfile(profile); err != nil {
		return Key{}, err
	}
	path := HostConfigPath(homeDir, profile)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Key{}, notEnabled(profile)
		}
		return Key{}, fmt.Errorf("read %s: %w", path, err)
	}
	var cfg HostConfig
	if err := yaml.UnmarshalStrict(data, &cfg); err != nil {
		return Key{}, fmt.Errorf("parse %s: %w", path, err)
	}
	key, err := cfg.NewKey()
	if err != nil {
		return Key{}, fmt.Errorf("%s: %w; run `isotty host appstore enable` again for the profile", path, err)
	}
	return key, nil
}

// SaveHostConfig keeps the key in the profile, readable by the host's
// user only.
func SaveHostConfig(homeDir, profile string, cfg HostConfig) error {
	if err := ValidateProfile(profile); err != nil {
		return err
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal appstore key: %w", err)
	}
	if err := os.MkdirAll(profileDir(homeDir), 0o700); err != nil {
		return fmt.Errorf("create %s: %w", profileDir(homeDir), err)
	}
	return os.WriteFile(HostConfigPath(homeDir, profile), data, 0o600)
}

// RemoveKey takes the profile's key off the host.
func RemoveKey(homeDir, profile string) error {
	if err := ValidateProfile(profile); err != nil {
		return err
	}
	if err := os.Remove(HostConfigPath(homeDir, profile)); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w for the profile %s", ErrNotEnabled, profile)
		}
		return err
	}
	return nil
}

// Profiles names the profiles the host has a key in.
func Profiles(homeDir string) ([]string, error) {
	entries, err := os.ReadDir(profileDir(homeDir))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var profiles []string
	for _, entry := range entries {
		if name, ok := strings.CutSuffix(entry.Name(), ".yaml"); ok {
			profiles = append(profiles, name)
		}
	}
	slices.Sort(profiles)
	return profiles, nil
}
