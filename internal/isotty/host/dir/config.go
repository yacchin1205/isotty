// Package dir relays reads of the directories of the host that the human
// named for a project from the VM, read only, filtered of people, contact
// details and secrets before the answer leaves the host, and recorded. See
// docs/DIR.md.
package dir

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/pin"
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

func (c ProjectConfig) Summary() string {
	parts := make([]string, len(c.Dirs))
	for i, d := range c.Dirs {
		parts[i] = d.Name + "=" + d.Path
		if d.Approve {
			parts[i] += " (read without review)"
		}
	}
	return strings.Join(parts, ", ")
}

// File is the project's setting of this kind and its pin.
var File = pin.File[ProjectConfig]{
	Kind:  pin.Kind{Name: Name, Title: "directories of the host", Accept: "`isotty host dir add` or `remove`"},
	Check: ProjectConfig.validate,
}

// Canonical puts the directories in the order of their names.
func (c ProjectConfig) Canonical() ProjectConfig {
	return ProjectConfig{Dirs: slices.SortedFunc(slices.Values(c.Dirs), func(a, b Dir) int { return strings.Compare(a.Name, b.Name) })}
}

func (c ProjectConfig) Empty() bool { return len(c.Dirs) == 0 }
