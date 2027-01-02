package host

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yazawa/isotty/internal/isotty/host/child"
	"github.com/yazawa/isotty/internal/isotty/host/dok"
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
	if got := vms().Summary(); got != "child VMs: max 2, machine types e2-standard-8, boot disk up to 200GB, ports 80, 443" {
		t.Fatalf("after the refused remove: %s", got)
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

// The plans a DOK task may use are added beside the machine types, each
// kind with its own limits, on a host that has the key and the bucket the
// tasks need; a kind whose last item is removed is gone, and the other
// stays.
func TestDokPlansAreAddedBesideTheChildVMs(t *testing.T) {
	project, home := t.TempDir(), t.TempDir()
	var stdout, stderr bytes.Buffer
	run := func(args ...string) error {
		stdout.Reset()
		return runChildren(project, "abc", home, args, &stdout, &stderr)
	}
	summary := func() string {
		t.Helper()
		cfg, err := child.File.LoadPinned(project, "abc", home)
		if err != nil || cfg == nil {
			t.Fatal(cfg, err)
		}
		return cfg.Summary()
	}
	if err := run("add", "--dok-plan", "h100-80gb"); err == nil || !strings.Contains(err.Error(), "run `isotty host children login") {
		t.Fatalf("add on a host that is not logged in: %v", err)
	}

	// The login asks for the four keys, tries them, and keeps them only
	// when they work.
	asked := []string{}
	secret := secretOf
	secretOf = func(prompt string, _ io.Writer) (string, error) {
		asked = append(asked, prompt)
		return fmt.Sprintf("key%d", len(asked)), nil
	}
	check := checkDok
	var tried dok.HostConfig
	works := errors.New("403 Forbidden")
	checkDok = func(cfg dok.HostConfig) error {
		tried = cfg
		return works
	}
	t.Cleanup(func() { secretOf, checkDok = secret, check })
	if err := run("login"); err == nil || !strings.Contains(err.Error(), "--dok-bucket") {
		t.Fatalf("login without a bucket: %v", err)
	}
	if err := run("login", "--dok-bucket", "b"); err == nil || !strings.Contains(err.Error(), "403 Forbidden") {
		t.Fatalf("login with keys that do not work: %v", err)
	}
	if _, err := os.Stat(dok.HostConfigPath(home)); !os.IsNotExist(err) {
		t.Fatalf("keys that do not work were kept: %v", err)
	}
	works = nil
	if err := run("login", "--dok-bucket", "b"); err != nil {
		t.Fatal(err)
	}
	want := dok.HostConfig{Zone: "is1a", AccessToken: "key5", AccessTokenSecret: "key6", Endpoint: "s3.isk01.sakurastorage.jp", Region: "jp-north-1", Bucket: "b", AccessKeyID: "key7", SecretAccessKey: "key8"}
	if kept, err := dok.LoadHostConfig(home); err != nil || kept != want || tried != want {
		t.Fatalf("kept %+v, tried %+v, %v", kept, tried, err)
	}
	if info, err := os.Stat(dok.HostConfigPath(home)); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the file of the keys: %v %v", info, err)
	}
	if strings.Contains(stdout.String(), "key6") || strings.Contains(stdout.String(), "key8") {
		t.Fatalf("the login showed a secret: %s", stdout.String())
	}
	if err := run("add", "--dok-plan", "h100-80gb"); err != nil {
		t.Fatal(err)
	}
	if got := summary(); got != "DOK tasks: max 1, plans h100-80gb, time limit up to 30m" {
		t.Fatalf("DOK tasks alone: %s", got)
	}
	for why, args := range map[string][]string{
		"add one kind at a time":             {"add", "--dok-plan", "v100-32gb", "--machine-type", "e2-standard-8"},
		"limits of child VMs":                {"add", "--dok-plan", "v100-32gb", "--expose", "80"},
		"a limit of DOK tasks":               {"add", "--machine-type", "e2-standard-8", "--time-limit", "1h"},
		"under the 10m0s DOK takes at least": {"add", "--dok-plan", "v100-32gb", "--time-limit", "5m"},
	} {
		if err := run(args...); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%v: %v", args, err)
		}
	}
	if err := run("add", "--dok-plan", "v100-32gb", "--max", "2", "--time-limit", "2h"); err != nil {
		t.Fatal(err)
	}
	if err := run("add", "--machine-type", "e2-standard-8", "--max", "3"); err != nil {
		t.Fatal(err)
	}
	if got := summary(); !strings.HasPrefix(got, "child VMs: max 3, machine types e2-standard-8,") || !strings.HasSuffix(got, "; DOK tasks: max 2, plans h100-80gb,v100-32gb, time limit up to 2h") {
		t.Fatalf("both kinds: %s", got)
	}
	if err := run("show"); err != nil || !strings.Contains(stdout.String(), "dok:\n  max: 2\n  plans: h100-80gb, v100-32gb\n  max_time_limit: 2h\n") || !strings.Contains(stdout.String(), "vms:\n  max: 3\n") {
		t.Fatalf("show: %v\n%s", err, stdout.String())
	}
	if err := run("remove", "--dok-plan", "h100-80gb", "--dok-plan", "v100-32gb"); err != nil {
		t.Fatal(err)
	}
	if got := summary(); !strings.HasPrefix(got, "child VMs: max 3,") || strings.Contains(got, "DOK") {
		t.Fatalf("after the plans were removed: %s", got)
	}
	if err := run("remove", "--dok-plan", "h100-80gb"); err == nil || !strings.Contains(err.Error(), "may run no DOK tasks") {
		t.Fatalf("remove of a plan where there is none: %v", err)
	}
	if err := run("remove", "--machine-type", "e2-standard-8"); err == nil || !strings.Contains(err.Error(), "isotty host children clear") {
		t.Fatalf("remove of the last there is: %v", err)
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
