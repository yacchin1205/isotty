package host

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yazawa/isotty/internal/isotty/host/child"
)

// The human adds the machine types a child VM may have, and the limits
// beside them; the first ones come with one child at a time, the disk of
// the project's own VM and the web ports. What is removed is gone, and
// the last machine type goes only with the whole setting.
func TestChildrenAreAddedAndRemoved(t *testing.T) {
	project, home := t.TempDir(), t.TempDir()
	var stdout, stderr bytes.Buffer
	run := func(args ...string) error {
		stdout.Reset()
		return runChildren(project, "abc", home, args, &stdout, &stderr)
	}
	vms := func() child.VMs {
		t.Helper()
		cfg, err := child.File.LoadPinned(project, "abc", home)
		if err != nil || cfg == nil || cfg.VMs == nil {
			t.Fatal(cfg, err)
		}
		return *cfg.VMs
	}
	if err := run("add"); err == nil || !strings.Contains(err.Error(), "name what the agent may create") {
		t.Fatalf("add of nothing: %v", err)
	}
	if err := run("add", "--machine-type", "e2-standard-8"); err != nil {
		t.Fatal(err)
	}
	if got := vms().Summary(); !strings.HasPrefix(got, "child VMs: max 1, machine types e2-standard-8, boot disk up to ") || !strings.HasSuffix(got, ", ports 80, 443") {
		t.Fatalf("after the first add: %s", got)
	}
	if err := run("add", "--machine-type", "n2-highmem-4", "--machine-type", "e2-standard-8", "--max", "2", "--boot-disk-size", "200GB", "--expose", "8080"); err != nil {
		t.Fatal(err)
	}
	if got := vms().Summary(); got != "child VMs: max 2, machine types e2-standard-8,n2-highmem-4, boot disk up to 200GB, ports 80, 443, 8080" {
		t.Fatalf("after the second add: %s", got)
	}
	if err := run("show"); err != nil || !strings.Contains(stdout.String(), "vms:\n  max: 2\n  machine_types: e2-standard-8, n2-highmem-4\n  max_boot_disk_size: 200GB\n  expose: 80,443,8080\n") {
		t.Fatalf("show: %v\n%s", err, stdout.String())
	}
	if err := run("remove", "--machine-type", "n2-highmem-4", "--expose", "8080"); err != nil {
		t.Fatal(err)
	}
	if got := vms().Summary(); got != "child VMs: max 2, machine types e2-standard-8, boot disk up to 200GB, ports 80, 443" {
		t.Fatalf("after the remove: %s", got)
	}
	if err := run("remove", "--machine-type", "n2-highmem-4"); err == nil || !strings.Contains(err.Error(), "is not one a child VM of this project may have") {
		t.Fatalf("remove of what is not there: %v", err)
	}
	if err := run("remove", "--machine-type", "e2-standard-8"); err == nil || !strings.Contains(err.Error(), "isotty host children clear") {
		t.Fatalf("remove of the last machine type: %v", err)
	}
	if err := run("clear"); err != nil {
		t.Fatal(err)
	}
	if cfg, err := child.File.LoadPinned(project, "abc", home); err != nil || cfg != nil {
		t.Fatal(cfg, err)
	}
	if err := run("show"); err != nil || !strings.Contains(stdout.String(), "may have no children") {
		t.Fatalf("show of nothing: %v\n%s", err, stdout.String())
	}
}

// A project whose setting is of the form before `add` goes on as it was,
// and is written in the current form when something is added.
func TestChildrenOfTheFormerFormGoOn(t *testing.T) {
	project, home := t.TempDir(), t.TempDir()
	former := "max: 2\nmachine_types: [e2-standard-8]\nmax_boot_disk_size: 200GB\nexpose: [80, 443]\n"
	for _, path := range []string{child.File.Path(project), child.File.PinPath(home, "abc")} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(former), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var stdout, stderr bytes.Buffer
	if err := runChildren(project, "abc", home, []string{"show"}, &stdout, &stderr); err != nil || !strings.Contains(stdout.String(), "vms:\n  max: 2\n  machine_types: e2-standard-8\n") {
		t.Fatalf("show: %v\n%s", err, stdout.String())
	}
	if err := runChildren(project, "abc", home, []string{"add", "--machine-type", "n2-highmem-4"}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(child.File.Path(project))
	if err != nil || !strings.HasPrefix(string(written), "vms:\n") || !strings.Contains(string(written), "n2-highmem-4") || !strings.Contains(string(written), "max: 2") {
		t.Fatalf("written %q %v", written, err)
	}
}
