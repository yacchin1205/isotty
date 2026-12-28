// Package gmail relays reads of the threads under the pinned Gmail labels,
// and reply drafts there, between the VM and Gmail with the consent of the
// human's Google account kept on the host (see package googleuser),
// filtered of people, contact details and secrets before the answer leaves
// the host, and recorded. See docs/GMAIL.md.
package gmail

import (
	"bytes"
	"encoding/json"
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

// ProjectConfig lists the accounts the VM reads.
type ProjectConfig struct {
	Accounts []AccountConfig `json:"accounts"`
}

// AccountConfig names an account the VM reads and the labels whose threads
// it may read there.
type AccountConfig struct {
	Account string   `json:"account"`
	Labels  []string `json:"labels"`
	// Approved are the labels whose threads the VM is handed without the
	// human's review, and Drafts those in whose threads it may write reply
	// drafts.
	Approved LabelSet `json:"approved,omitempty"`
	Drafts   LabelSet `json:"drafts,omitempty"`
	// An earlier isotty approved every label of the account at once, and
	// allowed drafts under them all, pinned or yet to be: what it wrote is
	// not heeded, so each label has neither until the human names it with
	// one.
	ApprovedAll pin.Forgotten `json:"approve,omitzero"`
	DraftsAll   pin.Forgotten `json:"draft,omitzero"`
}

// LabelSet are the pinned labels of an account that the human gave
// something by name.
type LabelSet []string

func (s LabelSet) Has(label string) bool {
	return slices.Contains(s, label)
}

// Set puts the label in the set, or takes it out.
func (s *LabelSet) Set(label string, in bool) {
	*s = slices.DeleteFunc(*s, func(l string) bool { return l == label })
	if in {
		*s = append(*s, label)
		sort.Strings(*s)
	}
}

// UnmarshalJSON also reads the config of when a project had one account,
// which stood where the list is now: the pins made then are in use.
func (c *ProjectConfig) UnmarshalJSON(data []byte) error {
	var file struct {
		Accounts []AccountConfig `json:"accounts"`
		AccountConfig
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return err
	}
	if file.Accounts == nil {
		file.Accounts = []AccountConfig{file.AccountConfig}
	} else if file.Account != "" || file.Labels != nil || file.Drafts != nil || file.Approved != nil {
		return errors.New("account, labels, drafts and approved belong to an entry of accounts")
	}
	c.Accounts = file.Accounts
	return nil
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
	if len(c.Accounts) == 0 {
		return errors.New("accounts must name at least one account")
	}
	seen := map[string]bool{}
	for _, account := range c.Accounts {
		if err := account.validate(); err != nil {
			return err
		}
		if seen[account.Account] {
			return fmt.Errorf("account %s is listed twice", account.Account)
		}
		seen[account.Account] = true
	}
	return nil
}

func (c AccountConfig) validate() error {
	if err := googleuser.ValidateAddress(c.Account); err != nil {
		return err
	}
	if len(c.Labels) == 0 {
		return fmt.Errorf("labels of %s must name at least one label", c.Account)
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
	for _, label := range slices.Concat(c.Approved, c.Drafts) {
		if !seen[label] {
			return fmt.Errorf("label %s of %s is approved or takes drafts, and is not among its labels", label, c.Account)
		}
	}
	return nil
}

// Find returns the entry of the account, or the zero one.
func (c ProjectConfig) Find(address string) (AccountConfig, bool) {
	for _, account := range c.Accounts {
		if account.Account == address {
			return account, true
		}
	}
	return AccountConfig{}, false
}

// Put sets the entry of the account, and drops it when no label is left.
func (c *ProjectConfig) Put(entry AccountConfig) {
	c.Accounts = slices.DeleteFunc(c.Accounts, func(a AccountConfig) bool { return a.Account == entry.Account })
	if len(entry.Labels) > 0 {
		c.Accounts = append(c.Accounts, entry)
		slices.SortFunc(c.Accounts, func(a, b AccountConfig) int { return strings.Compare(a.Account, b.Account) })
	}
}

// Addresses are the accounts' addresses.
func (c ProjectConfig) Addresses() []string {
	addresses := make([]string, len(c.Accounts))
	for i, account := range c.Accounts {
		addresses[i] = account.Account
	}
	return addresses
}

// Put adds the label unless it is listed already.
func (c *AccountConfig) Put(label string) {
	if !slices.Contains(c.Labels, label) {
		c.Labels = append(c.Labels, label)
		sort.Strings(c.Labels)
	}
}

// Delete reports whether the label was listed; what the human gave it
// goes with it.
func (c *AccountConfig) Delete(label string) bool {
	c.Approved.Set(label, false)
	c.Drafts.Set(label, false)
	i := slices.Index(c.Labels, label)
	if i < 0 {
		return false
	}
	c.Labels = slices.Delete(c.Labels, i, i+1)
	return true
}

func (c ProjectConfig) summary() string {
	var parts []string
	for _, account := range c.Accounts {
		labels := slices.Clone(account.Labels)
		for i, label := range labels {
			if account.Approved.Has(label) {
				labels[i] += " (read without review)"
			}
			if account.Drafts.Has(label) {
				labels[i] += " (with drafts)"
			}
		}
		parts = append(parts, account.Account+": "+strings.Join(labels, ", "))
	}
	return strings.Join(parts, "; ")
}

func (c ProjectConfig) same(other ProjectConfig) bool {
	equal := func(a, b AccountConfig) bool {
		sorted := func(labels []string) []string { return slices.Sorted(slices.Values(labels)) }
		return a.Account == b.Account && slices.Equal(sorted(a.Labels), sorted(b.Labels)) &&
			slices.Equal(sorted(a.Approved), sorted(b.Approved)) && slices.Equal(sorted(a.Drafts), sorted(b.Drafts))
	}
	byAddress := func(accounts []AccountConfig) []AccountConfig {
		return slices.SortedFunc(slices.Values(accounts), func(a, b AccountConfig) int { return strings.Compare(a.Account, b.Account) })
	}
	return slices.EqualFunc(byAddress(c.Accounts), byAddress(other.Accounts), equal)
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

// Save writes the synced file and the pin together; no account is no
// config at all.
func Save(projectPath, projectHash, homeDir string, cfg ProjectConfig) error {
	if len(cfg.Accounts) == 0 {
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
