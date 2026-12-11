// Package extcommand lets the agent in the VM run commands the human
// registered on the host, without their contents entering the VM: the VM
// gets a command of the same name that runs the host's in the host's copy
// of the project, and a skill that says how to use it. See
// docs/EXTCOMMAND.md.
package extcommand

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"

	"sigs.k8s.io/yaml"
)

// Prefix names, in the VM, the command and the skill of each registered
// command, so that neither meets a command or skill of its own name there.
const Prefix = "isotty-extcommand-"

// Command is one registered command: what the host runs, the VM's
// arguments following, and the skill that tells the agent how to use it.
type Command struct {
	Argv  []string `json:"argv"`
	Skill string   `json:"skill"`
}

// Config is a project's registered commands. It lives on the host only: the
// commands are what the VM is not to see, and the VM learns only their
// names and skills.
type Config struct {
	Commands map[string]Command `json:"commands"`
}

func Path(homeDir, projectHash string) string {
	return filepath.Join(homeDir, "projects", projectHash+".extcommand.yaml")
}

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// ValidateName accepts a name that makes a command and a skill name.
func ValidateName(name string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("invalid name %q: lowercase letters, digits and '-', starting with a letter or digit, at most 40", name)
	}
	return nil
}

// Load returns the project's commands, or nil when it has none.
func Load(homeDir, projectHash string) (*Config, error) {
	path := Path(homeDir, projectHash)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var cfg Config
	if err := yaml.UnmarshalStrict(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if len(cfg.Commands) == 0 {
		return nil, nil
	}
	for name, c := range cfg.Commands {
		if err := ValidateName(name); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if len(c.Argv) == 0 || c.Skill == "" {
			return nil, fmt.Errorf("%s: %s needs argv and skill", path, name)
		}
	}
	return &cfg, nil
}

// Save writes the commands, or removes the file when there are none.
func Save(homeDir, projectHash string, cfg Config) error {
	path := Path(homeDir, projectHash)
	if len(cfg.Commands) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove %s: %w", path, err)
		}
		return nil
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	return os.WriteFile(path, data, 0o600)
}

// Names lists the commands in order.
func (c Config) Names() []string {
	names := make([]string, 0, len(c.Commands))
	for name := range c.Commands {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// ReadSkill reads a command's skill from the host, where the human keeps
// and edits it.
func (c Command) ReadSkill() (string, error) {
	data, err := os.ReadFile(c.Skill)
	if err != nil {
		return "", fmt.Errorf("read the skill %s: %w", c.Skill, err)
	}
	if len(data) == 0 {
		return "", errors.New("the skill " + c.Skill + " is empty")
	}
	return string(data), nil
}
