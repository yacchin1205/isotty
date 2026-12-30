// Package pin keeps, on the host, a copy of a project setting that is also
// synced with the VM. Anything running in the VM can rewrite the synced
// file, so `up` and `attach` trust the file only when it matches the pin the
// human recorded with the corresponding `isotty host ... enable`.
package pin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"sigs.k8s.io/yaml"
)

func Path(homeDir, projectHash, kind string) string {
	return filepath.Join(homeDir, "projects", projectHash+"."+kind+".yaml")
}

func Save(homeDir, projectHash, kind string, cfg any) error {
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal %s pin: %w", kind, err)
	}
	path := Path(homeDir, projectHash, kind)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create %s pin directory: %w", kind, err)
	}
	return os.WriteFile(path, data, 0o644)
}

// Load fills cfg from the pin and reports whether one exists.
func Load(homeDir, projectHash, kind string, cfg any) (bool, error) {
	path := Path(homeDir, projectHash, kind)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("read %s: %w", path, err)
	}
	if err := yaml.UnmarshalStrict(data, cfg); err != nil {
		return false, fmt.Errorf("parse %s: %w", path, err)
	}
	return true, nil
}

// Kind names a kind of setting to the human in the errors of Verify.
type Kind struct {
	// Name is the name of the files: .isotty/<Name>.yaml and its pin.
	Name string
	// Title is what the setting is of, as a sentence begins: "Gmail".
	Title string
	// Accept is the command that pins the setting anew, as the human types
	// it: "`isotty host gmail add` or `remove`".
	Accept string
}

// Setting is what a kind keeps in the project and pins on the host.
type Setting[T any] interface {
	// Canonical is the setting with all that does not change its meaning
	// made the same: every list sorted, as the order of a list says
	// nothing in any setting, and a value left out spelled as the one it
	// stands for. A setting is written so, and handed on so once it is
	// verified, so that nothing done with it can depend on the order a
	// file happens to have.
	Canonical() T
	// Summary says the setting in a line, for the human to tell two apart.
	Summary() string
	// Empty tells a setting that names nothing, which is kept as no file.
	Empty() bool
}

// File is a kind's setting as it is kept: the file in the project, which
// the sync carries into the VM, and its pin on the host.
type File[T Setting[T]] struct {
	Kind
	// Check says what a setting must satisfy to be read or written.
	Check func(T) error
}

func (f File[T]) Path(projectPath string) string {
	return filepath.Join(projectPath, ".isotty", f.Name+".yaml")
}

func (f File[T]) PinPath(homeDir, projectHash string) string {
	return Path(homeDir, projectHash, f.Name)
}

func (f File[T]) Parse(data []byte) (T, error) {
	var none, cfg T
	if err := yaml.UnmarshalStrict(data, &cfg); err != nil {
		return none, err
	}
	if err := f.Check(cfg); err != nil {
		return none, err
	}
	return cfg, nil
}

// Load reads the file in the project, and reports whether there is one.
func (f File[T]) Load(projectPath string) (T, bool, error) {
	var none T
	path := f.Path(projectPath)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return none, false, nil
		}
		return none, false, fmt.Errorf("read %s: %w", path, err)
	}
	cfg, err := f.Parse(data)
	if err != nil {
		return none, false, fmt.Errorf("parse %s: %w", path, err)
	}
	return cfg, true, nil
}

func (f File[T]) Verify(homeDir, projectHash string, synced T) (T, error) {
	return Verify(homeDir, projectHash, f.Kind, synced)
}

// LoadPinned returns the setting of the project once it has been checked
// against the pin, or nil when the project has none.
func (f File[T]) LoadPinned(projectPath, projectHash, homeDir string) (*T, error) {
	synced, ok, err := f.Load(projectPath)
	if err != nil || !ok {
		return nil, err
	}
	cfg, err := f.Verify(homeDir, projectHash, synced)
	if err != nil {
		return nil, err
	}
	return &cfg, nil
}

// LoadPin returns what this host has accepted so far, which a change of
// the setting builds on: the file in the project may have been edited in
// the VM. With no pin it is the empty setting.
func (f File[T]) LoadPin(homeDir, projectHash string) (T, error) {
	var none, pinned T
	if _, err := Load(homeDir, projectHash, f.Name, &pinned); err != nil {
		return none, err
	}
	return pinned, nil
}

// Save writes the file and the pin together; an empty setting is neither.
func (f File[T]) Save(projectPath, projectHash, homeDir string, cfg T) error {
	if cfg.Empty() {
		return f.Remove(projectPath, projectHash, homeDir)
	}
	if err := f.Check(cfg); err != nil {
		return err
	}
	cfg = cfg.Canonical()
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal .isotty/%s.yaml: %w", f.Name, err)
	}
	path := f.Path(projectPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return err
	}
	return Save(homeDir, projectHash, f.Name, cfg)
}

// Disable removes the setting of a kind that is switched on and off as a
// whole, and says so when it was not on. A pin left without its file is
// removed too: the file is in the VM's reach, and one put back there
// would find the pin and be the setting again.
func (f File[T]) Disable(projectPath, projectHash, homeDir string) error {
	path := f.Path(projectPath)
	_, fileErr := os.Lstat(path)
	_, pinErr := os.Lstat(f.PinPath(homeDir, projectHash))
	if os.IsNotExist(fileErr) && os.IsNotExist(pinErr) {
		return fmt.Errorf("%s: not enabled for this project (%s does not exist)", f.Title, path)
	}
	return f.Remove(projectPath, projectHash, homeDir)
}

// Remove takes the file and the pin away, whichever of them there is.
func (f File[T]) Remove(projectPath, projectHash, homeDir string) error {
	path := f.Path(projectPath)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	return Remove(homeDir, projectHash, f.Name)
}

// Verify returns the synced setting only when it says what the pin says.
func Verify[T Setting[T]](homeDir, projectHash string, kind Kind, synced T) (T, error) {
	var none, pinned T
	ok, err := Load(homeDir, projectHash, kind.Name, &pinned)
	if err != nil {
		return none, err
	}
	if !ok {
		return none, fmt.Errorf("%s is configured in .isotty/%s.yaml but not pinned on this host; review it, then run %s here to accept it", kind.Title, kind.Name, kind.Accept)
	}
	// The whole of each is compared: a field a kind gains later takes part
	// without anyone remembering to compare it, which a comparison written
	// out field by field does not give. They are compared as JSON and not
	// as the YAML they are kept in, which writes some characters of a
	// string as others, a next-line as a space, and so would call two
	// strings the same that are not.
	was, err := json.Marshal(pinned.Canonical())
	if err != nil {
		return none, fmt.Errorf("marshal %s pin: %w", kind.Name, err)
	}
	synced = synced.Canonical()
	is, err := json.Marshal(synced)
	if err != nil {
		return none, fmt.Errorf("marshal .isotty/%s.yaml: %w", kind.Name, err)
	}
	if !bytes.Equal(was, is) {
		return none, fmt.Errorf(
			".isotty/%s.yaml (%s) differs from what is pinned on this host (%s); the file is synced from the VM, so something in the VM may have edited it. Review it, then run %s to accept the change",
			kind.Name, synced.Summary(), pinned.Summary(), kind.Accept,
		)
	}
	return synced, nil
}

func Remove(homeDir, projectHash, kind string) error {
	path := Path(homeDir, projectHash, kind)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	return nil
}

// Forgotten is a setting a file written by an earlier isotty may still
// hold, which is read and not kept: the file is not refused for it, and
// the next save leaves it out.
type Forgotten struct{}

func (*Forgotten) UnmarshalJSON([]byte) error { return nil }
