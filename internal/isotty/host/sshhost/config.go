// Package sshhost lets the VM log in over SSH to machines on the host's
// network that the human named: the host gateway relays a TCP stream to
// each, and the VM holds a key of the project's for each, made on the host.
package sshhost

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/yazawa/isotty/internal/isotty/host/pin"
)

// PinKind names the host pin of the project config; see package pin.
const PinKind = "ssh"

// Host is a machine the VM may log in to: where the host reaches it, the
// account, and the host keys the human accepted at `add`.
type Host struct {
	Host     string   `json:"host"`
	Port     int      `json:"port"`
	User     string   `json:"user"`
	HostKeys []string `json:"host_keys"`
}

type ProjectConfig struct {
	Hosts map[string]Host `json:"hosts"`
}

// Canonical puts the host keys of each machine in order.
func (c ProjectConfig) Canonical() ProjectConfig {
	hosts := make(map[string]Host, len(c.Hosts))
	for name, h := range c.Hosts {
		h.HostKeys = slices.Sorted(slices.Values(h.HostKeys))
		hosts[name] = h
	}
	return ProjectConfig{Hosts: hosts}
}

var (
	namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	userPattern = regexp.MustCompile(`^[a-z_][a-zA-Z0-9_.-]{0,63}$`)
	hostPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.:-]{0,252}$`)
)

// ValidateName checks a machine's name, which is the host name the agent
// gives `ssh` in the VM.
func ValidateName(name string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("name %q must be lowercase letters, digits and hyphens", name)
	}
	return nil
}

// ValidateAddress checks where the machine is and the account, which is
// all a machine has before its first login.
func (h Host) ValidateAddress() error {
	if !hostPattern.MatchString(h.Host) {
		return fmt.Errorf("host %q must be a host name or an address", h.Host)
	}
	if h.Port < 1 || h.Port > 65535 {
		return fmt.Errorf("port %d is out of range", h.Port)
	}
	if !userPattern.MatchString(h.User) {
		return fmt.Errorf("user %q is not an account name", h.User)
	}
	return nil
}

func (h Host) Validate() error {
	if err := h.ValidateAddress(); err != nil {
		return err
	}
	if len(h.HostKeys) == 0 {
		return errors.New("host_keys must hold the machine's host key")
	}
	for _, key := range h.HostKeys {
		if _, _, _, _, err := ssh.ParseAuthorizedKey([]byte(key)); err != nil {
			return fmt.Errorf("host key %q: %w", key, err)
		}
	}
	return nil
}

// File is the project's setting of this kind and its pin.
var File = pin.File[ProjectConfig]{
	Kind:  pin.Kind{Name: PinKind, Title: "SSH hosts", Accept: "`isotty host ssh add` or `remove`"},
	Check: ProjectConfig.Validate,
}

func (c ProjectConfig) Empty() bool { return len(c.Hosts) == 0 }

// Put names the machine, or says it anew.
func (c *ProjectConfig) Put(name string, h Host) {
	if c.Hosts == nil {
		c.Hosts = map[string]Host{}
	}
	c.Hosts[name] = h
}

func (c ProjectConfig) Validate() error {
	if len(c.Hosts) == 0 {
		return errors.New("hosts must name at least one machine")
	}
	for name, h := range c.Hosts {
		if err := ValidateName(name); err != nil {
			return err
		}
		if err := h.Validate(); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

// HostKeyAlgorithms are the algorithms ssh may verify the recorded host
// keys with: those of their types and no other, so that ssh asks the
// machine for one of them, an old machine's RSA key included.
func (h Host) HostKeyAlgorithms() string {
	var algorithms []string
	for _, key := range h.HostKeys {
		keyType := strings.Fields(key)[0]
		names := []string{keyType}
		if keyType == ssh.KeyAlgoRSA {
			names = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA}
		}
		for _, name := range names {
			if !slices.Contains(algorithms, name) {
				algorithms = append(algorithms, name)
			}
		}
	}
	return strings.Join(algorithms, ",")
}

// Names returns the machines in a stable order.
func (c ProjectConfig) Names() []string {
	names := make([]string, 0, len(c.Hosts))
	for name := range c.Hosts {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Summary names each machine with the account and the address.
func (c ProjectConfig) Summary() string {
	var parts []string
	for _, name := range c.Names() {
		parts = append(parts, name+"="+c.Hosts[name].Address())
	}
	return strings.Join(parts, ", ")
}

// Address is the account and the place, as user@host:port.
func (h Host) Address() string {
	return fmt.Sprintf("%s@%s:%d", h.User, h.Host, h.Port)
}

// KeyDir is where the host keeps the project's private keys, one file per
// machine, outside the synced project.
func KeyDir(homeDir, projectHash string) string {
	return filepath.Join(homeDir, "projects", projectHash+".ssh")
}

func KeyPath(homeDir, projectHash, name string) string {
	return filepath.Join(KeyDir(homeDir, projectHash), name)
}
