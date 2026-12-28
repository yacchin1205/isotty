package host

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yazawa/isotty/internal/isotty/host/dir"
)

func TestDirNamesDirectoriesOfTheHost(t *testing.T) {
	project, home, notes, logs := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	var out, errOut bytes.Buffer
	run := func(args ...string) error {
		out.Reset()
		return Run(project, "p", home, append([]string{"dir"}, args...), &out, &errOut)
	}
	if err := run("add", "notes", filepath.Join(notes, "nope")); err == nil {
		t.Fatal("named a directory that is not there")
	}
	if err := run("add", "Notes", notes); err == nil || !strings.Contains(err.Error(), "invalid name") {
		t.Fatalf("a bad name: %v", err)
	}
	if err := run("add", "--approve"); err == nil {
		t.Fatal("--approve with nothing named")
	}
	// The flag reads the same before and after the arguments, and is of
	// the directory it is given with: another named without it waits.
	if err := run("add", "notes", notes, "--approve"); err != nil || !strings.Contains(out.String(), "reads notes without your review") {
		t.Fatalf("add: %v\n%s", err, out.String())
	}
	if err := run("add", "logs", logs); err != nil {
		t.Fatal(err)
	}
	approved := func() string {
		t.Helper()
		cfg, err := dir.LoadPinned(project, "p", home)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, d := range cfg.Dirs {
			if d.Approve {
				names = append(names, d.Name)
			}
		}
		return strings.Join(names, ",")
	}
	if got := approved(); got != "notes" {
		t.Fatalf("approved: %s", got)
	}
	if err := run("show"); err != nil || !strings.Contains(out.String(), "notes  "+notes+"  (read without your review)") || !strings.Contains(out.String(), "logs  "+logs+"  (every read waits for `isotty review`)") || !strings.Contains(out.String(), "gitleaks.toml") {
		t.Fatalf("show: %v\n%s", err, out.String())
	}
	// What a command says is all that holds of the name: named again
	// without the flag, whether for the same place or another, a directory
	// is no longer approved, and the human is told.
	if err := run("add", "notes", "--approve"); err == nil {
		t.Fatal("a directory named without its place")
	}
	if err := run("add", "notes", notes); err != nil || approved() != "" || !strings.Contains(out.String(), "is named without --approve now: its reads wait for your review") {
		t.Fatalf("naming an approved directory again without the flag: %v, approved %s\n%s", err, approved(), out.String())
	}
	if err := run("add", "--approve", "notes", notes); err != nil || approved() != "notes" {
		t.Fatalf("the flag before the arguments: %v, approved %s", err, approved())
	}
	if err := run("add", "notes", logs); err != nil || approved() != "" {
		t.Fatalf("naming an approved directory for another place: %v, approved %s", err, approved())
	}
	if err := run("add", "notes", logs, "--approve"); err != nil || approved() != "notes" {
		t.Fatal(err)
	}
	// A remove removes, and takes no flag that would have it do another
	// thing. Several are removed all or none: one that is not there leaves
	// the others, and nothing is said done.
	if err := run("remove", "notes", "--approve"); err == nil || approved() != "notes" {
		t.Fatalf("a remove with --approve: %v, approved %s", err, approved())
	}
	if err := run("remove", "notes", "other"); err == nil || out.Len() != 0 || approved() != "notes" {
		t.Fatalf("two removed, one of which is not there: %v\n%s", err, out.String())
	}
	if err := run("remove", "notes"); err != nil || !strings.Contains(out.String(), "Run `isotty up` for the change to take effect.") {
		t.Fatalf("remove: %v\n%s", err, out.String())
	}
	if err := run("remove", "logs"); err != nil {
		t.Fatal(err)
	}
	if err := run("remove", "other"); err == nil {
		t.Fatal("removed a name that is not there")
	}
	if _, err := os.Stat(dir.ProjectConfigPath(project)); !os.IsNotExist(err) {
		t.Fatalf("the project file is still there: %v", err)
	}
	if err := run("show"); err != nil || !strings.Contains(out.String(), "No directory is named") {
		t.Fatalf("show after remove: %v\n%s", err, out.String())
	}
}

// A file of an earlier isotty, which approved every directory at once, is
// read, and its approval is not heeded.
func TestDirDoesNotHeedAnApprovalOfEveryDirectory(t *testing.T) {
	project, home, notes := t.TempDir(), t.TempDir(), t.TempDir()
	old := "approve: true\ndirs:\n- name: notes\n  path: " + notes + "\n"
	for _, path := range []string{dir.ProjectConfigPath(project), dir.PinPath(home, "p")} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := dir.LoadPinned(project, "p", home)
	if err != nil || len(cfg.Dirs) != 1 || cfg.Dirs[0].Approve {
		t.Fatalf("pinned = %+v, %v", cfg, err)
	}
	var out, errOut bytes.Buffer
	if err := Run(project, "p", home, []string{"dir", "add", "notes", notes, "--approve"}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(dir.ProjectConfigPath(project)); err != nil || string(data) != "dirs:\n- approve: true\n  name: notes\n  path: "+notes+"\n" {
		t.Fatalf("saved: %q, %v", data, err)
	}
}
