// Package syncrule says what of a project the sync leaves on the host: the
// names isotty keeps back by default, and those of them the human lets
// through for a project with `isotty host sync add`.
package syncrule

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/pin"
)

// Defaults are kept on the host unless the human lets them through. A
// pattern with a slash before its end is anchored at the project, one that
// ends in a slash names a directory with everything under it, and one
// without a slash matches a name at any depth.
var Defaults = []string{
	// Audit archives are large and for the host; `up` hands the VM what it
	// needs from them.
	"/.isotty/audit/",
	".env",
	".env.*",
	".npmrc",
	".pypirc",
	"*.pem",
	"*.key",
	".ssh/",
	".aws/",
	".gcloud/",
	".azure/",
	".kube/",
	".docker/",
	"node_modules/",
	".venv/",
}

const pinKind = "sync"

// Rules are a project's own: the patterns the human let through. They are
// kept on the host alone, so that nothing in the VM widens them.
type Rules struct {
	Allow []string `json:"allow"`
	// kept stands for Defaults in rules read back from a sync session,
	// which another isotty, with other defaults, may have made.
	kept []string
}

func (r Rules) defaults() []string {
	if r.kept != nil {
		return r.kept
	}
	return Defaults
}

func Path(homeDir, projectHash string) string {
	return pin.Path(homeDir, projectHash, pinKind)
}

func Load(homeDir, projectHash string) (Rules, error) {
	var rules Rules
	if _, err := pin.Load(homeDir, projectHash, pinKind, &rules); err != nil {
		return Rules{}, err
	}
	for _, pattern := range rules.Allow {
		if err := Validate(pattern); err != nil {
			return Rules{}, fmt.Errorf("%s: %w", Path(homeDir, projectHash), err)
		}
	}
	return rules, nil
}

// Save keeps the rules; none is no file at all.
func Save(homeDir, projectHash string, rules Rules) error {
	if len(rules.Allow) == 0 {
		return pin.Remove(homeDir, projectHash, pinKind)
	}
	return pin.Save(homeDir, projectHash, pinKind, rules)
}

// Validate refuses a pattern whose meaning here could differ from the one
// Mutagen gives it, since both decide what is synced.
func Validate(pattern string) error {
	core := strings.Trim(pattern, "/")
	switch {
	case core == "":
		return errors.New("a pattern names a file or a directory")
	case strings.HasPrefix(pattern, "!"):
		return fmt.Errorf("%q: a pattern names what is let through, without a leading !", pattern)
	case strings.Contains(pattern, "**") || strings.ContainsAny(pattern, `{}\`):
		return fmt.Errorf("%q: **, braces and backslashes are not taken; * and ? match within one name", pattern)
	}
	for _, part := range strings.Split(core, "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("%q: a pattern is a path within the project, without empty, . or .. parts", pattern)
		}
	}
	if _, err := path.Match(core, ""); err != nil {
		return fmt.Errorf("%q: %w", pattern, err)
	}
	return nil
}

// Add lets a pattern through. One that names something inside a directory
// that stays kept is refused: the sync does not look into such a
// directory, so the pattern would let nothing through.
func (r *Rules) Add(pattern string) error {
	if err := Validate(pattern); err != nil {
		return err
	}
	if slices.Contains(r.Allow, pattern) {
		return nil
	}
	next := Rules{Allow: append(slices.Clone(r.Allow), pattern), kept: r.kept}
	parts := strings.Split(strings.Trim(pattern, "/"), "/")
	for i := 1; i < len(parts); i++ {
		parent := strings.Join(parts[:i], "/")
		if strings.ContainsAny(parent, "*?[") {
			break
		}
		if next.keeps(parts[:i], true) {
			return fmt.Errorf("%q is inside %s/, which the sync keeps on the host whole; let %s/ through instead", pattern, parent, parent)
		}
	}
	*r = next
	return nil
}

// Remove reports whether the pattern was let through.
func (r *Rules) Remove(pattern string) bool {
	i := slices.Index(r.Allow, pattern)
	if i < 0 {
		return false
	}
	r.Allow = slices.Delete(r.Allow, i, i+1)
	return true
}

// Ignores are the rules as Mutagen takes them, where a later pattern
// overrides an earlier one and ! lets through.
func (r Rules) Ignores() []string {
	ignores := slices.Clone(r.defaults())
	for _, pattern := range r.Allow {
		ignores = append(ignores, "!"+pattern)
	}
	return ignores
}

// FromIgnores reads the rules back from what a sync session was made
// with, as Ignores wrote it.
func FromIgnores(ignores []string) (Rules, error) {
	rules := Rules{kept: []string{}}
	for _, ignore := range ignores {
		pattern, through := strings.CutPrefix(ignore, "!")
		switch {
		case !through && len(rules.Allow) > 0:
			return Rules{}, fmt.Errorf("the sync session ignores %s after it lets %s through, which isotty does not write; run `isotty up` to make the session again", ignore, rules.Allow[0])
		case !through:
			rules.kept = append(rules.kept, ignore)
		default:
			if err := Validate(pattern); err != nil {
				return Rules{}, err
			}
			rules.Allow = append(rules.Allow, pattern)
		}
	}
	return rules, nil
}

// Kept reports whether the sync leaves a project-relative path on the
// host: the path itself, or a directory above it, is kept by default and
// not let through.
func (r Rules) Kept(rel string, dir bool) bool {
	cleaned := strings.Trim(path.Clean("/"+rel), "/")
	if cleaned == "" {
		return false
	}
	parts := strings.Split(cleaned, "/")
	for i := 1; i <= len(parts); i++ {
		if r.keeps(parts[:i], i < len(parts) || dir) {
			return true
		}
	}
	return false
}

// KeptFile is Kept for a path that is not a directory.
func (r Rules) KeptFile(rel string) bool {
	return r.Kept(rel, false)
}

// keeps decides for one entry alone, whatever is above it.
func (r Rules) keeps(parts []string, dir bool) bool {
	return matchesAny(r.defaults(), parts, dir) && !matchesAny(r.Allow, parts, dir)
}

func matchesAny(patterns []string, parts []string, dir bool) bool {
	for _, pattern := range patterns {
		if strings.HasSuffix(pattern, "/") && !dir {
			continue
		}
		core := strings.Trim(pattern, "/")
		name := parts[len(parts)-1]
		if strings.HasPrefix(pattern, "/") || strings.Contains(core, "/") {
			name = strings.Join(parts, "/")
		}
		// Validate and the defaults leave no malformed pattern.
		if ok, _ := path.Match(core, name); ok {
			return true
		}
	}
	return false
}

// Scan lists what the project holds now that the sync keeps on the host,
// each by its path within the project, a directory once and with a
// trailing slash.
func (r Rules) Scan(projectPath string) ([]string, error) {
	kept := []string{}
	err := filepath.WalkDir(projectPath, func(p string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(projectPath, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if !r.keeps(strings.Split(rel, "/"), entry.IsDir()) {
			return nil
		}
		if entry.IsDir() {
			kept = append(kept, rel+"/")
			return filepath.SkipDir
		}
		kept = append(kept, rel)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list what the sync keeps on the host: %w", err)
	}
	return kept, nil
}
