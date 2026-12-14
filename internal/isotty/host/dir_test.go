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
	project, home, notes := t.TempDir(), t.TempDir(), t.TempDir()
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
	// The flag reads the same before and after the arguments.
	if err := run("add", "notes", notes, "--approve"); err != nil || !strings.Contains(out.String(), "without your review") {
		t.Fatalf("add: %v\n%s", err, out.String())
	}
	cfg, err := dir.LoadPinned(project, "p", home)
	if err != nil || len(cfg.Dirs) != 1 || cfg.Dirs[0].Path != notes || !cfg.Approve {
		t.Fatalf("pinned = %+v, %v", cfg, err)
	}
	if err := run("remove", "--approve"); err != nil {
		t.Fatal(err)
	}
	if err := run("show"); err != nil || !strings.Contains(out.String(), "notes  "+notes) || !strings.Contains(out.String(), "waits for `isotty review`") || !strings.Contains(out.String(), "gitleaks.toml") {
		t.Fatalf("show: %v\n%s", err, out.String())
	}
	if err := run("remove", "other"); err == nil {
		t.Fatal("removed a name that is not there")
	}
	if err := run("remove", "notes"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir.ProjectConfigPath(project)); !os.IsNotExist(err) {
		t.Fatalf("the project file is still there: %v", err)
	}
	if err := run("show"); err != nil || !strings.Contains(out.String(), "No directory is named") {
		t.Fatalf("show after remove: %v\n%s", err, out.String())
	}
}
