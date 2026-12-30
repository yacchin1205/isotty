package pin

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

// setting stands for a kind's project config: a list whose order says
// nothing, and a value beside it.
type setting struct {
	Names []string `json:"names"`
	Level string   `json:"level,omitempty"`
}

func (s setting) Canonical() setting {
	s.Names = slices.Sorted(slices.Values(s.Names))
	return s
}

func (s setting) Summary() string { return strings.Join(s.Names, ",") + " " + s.Level }

func (s setting) Empty() bool { return len(s.Names) == 0 }

var kind = Kind{Name: "thing", Title: "The thing", Accept: "`isotty host thing add`"}

var file = File[setting]{Kind: kind, Check: func(s setting) error {
	if s.Level == "all" {
		return errors.New("no such level")
	}
	return nil
}}

func TestFileKeepsASettingAndItsPinTogether(t *testing.T) {
	project, home := t.TempDir(), t.TempDir()
	// A project with no file has no setting, and the pin of none is empty.
	if got, err := file.LoadPinned(project, "abc", home); err != nil || got != nil {
		t.Fatalf("with no file = %+v, %v", got, err)
	}
	if got, err := file.LoadPin(home, "abc"); err != nil || !got.Empty() {
		t.Fatalf("the pin of none = %+v, %v", got, err)
	}
	saved := setting{Names: []string{"a"}, Level: "read"}
	if err := file.Save(project, "abc", home, saved); err != nil {
		t.Fatal(err)
	}
	if got, err := file.LoadPinned(project, "abc", home); err != nil || got == nil || got.Summary() != saved.Summary() {
		t.Fatalf("what was saved = %+v, %v", got, err)
	}
	if got, err := file.LoadPin(home, "abc"); err != nil || got.Summary() != saved.Summary() {
		t.Fatalf("its pin = %+v, %v", got, err)
	}
	// What the VM writes into the file is not the setting.
	if err := os.WriteFile(file.Path(project), []byte("names: [a, b]\nlevel: read\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := file.LoadPinned(project, "abc", home); err == nil || !strings.Contains(err.Error(), "differs from what is pinned") {
		t.Fatalf("a file edited in the VM = %v", err)
	}
	// A file that says what no setting may, or what no setting has, is
	// refused, and so is saving one.
	for _, bad := range []string{"names: [a]\nlevel: all\n", "names: [a]\nlevels: read\n"} {
		if err := os.WriteFile(file.Path(project), []byte(bad), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := file.Load(project); err == nil || !strings.Contains(err.Error(), file.Path(project)) {
			t.Errorf("Load(%q) = %v", bad, err)
		}
	}
	if err := file.Save(project, "abc", home, setting{Names: []string{"a"}, Level: "all"}); err == nil {
		t.Fatal("a setting that fails its check was saved")
	}
	// An empty setting is no file and no pin.
	if err := file.Save(project, "abc", home, setting{}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file.Path(project), file.PinPath(home, "abc")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s is left: %v", path, err)
		}
	}
	if err := file.Save(project, "abc", home, setting{}); err != nil {
		t.Fatalf("emptying what is empty = %v", err)
	}
	// Disabling what is not on says so. Disabling takes the pin away even
	// when the file is gone from the project, so that the file put back
	// is not the setting again.
	if err := file.Disable(project, "abc", home); err == nil || !strings.Contains(err.Error(), "not enabled") {
		t.Fatalf("disabling what is not on = %v", err)
	}
	if err := file.Save(project, "abc", home, saved); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file.Path(project)); err != nil {
		t.Fatal(err)
	}
	if err := file.Disable(project, "abc", home); err != nil {
		t.Fatalf("disabling with the file gone = %v", err)
	}
	if err := os.WriteFile(file.Path(project), []byte("names: [a]\nlevel: read\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := file.LoadPinned(project, "abc", home); err == nil || !strings.Contains(err.Error(), "not pinned") {
		t.Fatalf("the file put back after disabling = %v", err)
	}
}

func TestVerifyTrustsASettingOnlyAsPinned(t *testing.T) {
	home := t.TempDir()
	pinned := setting{Names: []string{"a", "b"}, Level: "read"}

	// A setting with no pin is one this host never accepted.
	if _, err := Verify(home, "abc", kind, pinned); err == nil || !strings.Contains(err.Error(), "not pinned") || !strings.Contains(err.Error(), "`isotty host thing add`") {
		t.Fatalf("without a pin = %v", err)
	}
	if err := Save(home, "abc", kind.Name, pinned); err != nil {
		t.Fatal(err)
	}
	if got, err := Verify(home, "abc", kind, pinned); err != nil || !slices.Equal(got.Names, pinned.Names) {
		t.Fatalf("as pinned = %+v, %v", got, err)
	}
	// What says the same another way is the same, and comes in the one
	// order whatever the synced file's, so that nothing depends on that.
	if got, err := Verify(home, "abc", kind, setting{Names: []string{"b", "a"}, Level: "read"}); err != nil || !slices.Equal(got.Names, pinned.Names) {
		t.Fatalf("in another order = %+v, %v", got, err)
	}
	// Any field that differs is a difference, and the error shows both.
	for name, changed := range map[string]setting{
		"a name more":   {Names: []string{"a", "b", "c"}, Level: "read"},
		"a name less":   {Names: []string{"a"}, Level: "read"},
		"another level": {Names: []string{"a", "b"}, Level: "write"},
		"no level":      {Names: []string{"a", "b"}},
	} {
		_, err := Verify(home, "abc", kind, changed)
		if err == nil || !strings.Contains(err.Error(), "differs from what is pinned") || !strings.Contains(err.Error(), changed.Summary()) || !strings.Contains(err.Error(), pinned.Summary()) {
			t.Errorf("%s = %v", name, err)
		}
	}
	// Two strings are the same only when every character of them is: no
	// character stands for another, as a next-line does for a space where
	// a setting is written as YAML.
	spaced := setting{Names: []string{"my notes"}, Level: "read"}
	if err := Save(home, "spaced", kind.Name, spaced); err != nil {
		t.Fatal(err)
	}
	for _, other := range []string{"my\u0085notes", "my \u0085 notes", "my\u00a0notes", "my\tnotes", "my  notes", "my\nnotes"} {
		if _, err := Verify(home, "spaced", kind, setting{Names: []string{other}, Level: "read"}); err == nil || !strings.Contains(err.Error(), "differs from what is pinned") {
			t.Errorf("%q beside %q = %v", other, spaced.Names[0], err)
		}
	}
	if _, err := Verify(home, "spaced", kind, spaced); err != nil {
		t.Errorf("the same string = %v", err)
	}
	// A pin is of its project alone.
	if _, err := Verify(home, "other", kind, pinned); err == nil || !strings.Contains(err.Error(), "not pinned") {
		t.Fatalf("under another project's hash = %v", err)
	}
}
