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
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/yazawa/isotty/internal/isotty/host/googleuser"
	"github.com/yazawa/isotty/internal/isotty/host/pin"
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

// File is the project's setting of this kind and its pin.
var File = pin.File[ProjectConfig]{
	Kind:  pin.Kind{Name: Name, Title: "Gmail", Accept: "`isotty host gmail add` or `remove`"},
	Check: ProjectConfig.validate,
}

func (c ProjectConfig) Empty() bool { return len(c.Accounts) == 0 }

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

func (c ProjectConfig) Summary() string {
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

// Canonical puts the accounts in order, and the labels of each.
func (c ProjectConfig) Canonical() ProjectConfig {
	sorted := func(labels []string) []string { return slices.Sorted(slices.Values(labels)) }
	accounts := make([]AccountConfig, len(c.Accounts))
	for i, a := range c.Accounts {
		accounts[i] = AccountConfig{Account: a.Account, Labels: sorted(a.Labels), Approved: sorted(a.Approved), Drafts: sorted(a.Drafts)}
	}
	slices.SortFunc(accounts, func(a, b AccountConfig) int { return strings.Compare(a.Account, b.Account) })
	return ProjectConfig{Accounts: accounts}
}
