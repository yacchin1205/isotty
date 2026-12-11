package runtimecfg

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestListAddRemoveClear(t *testing.T) {
	project := t.TempDir()
	if err := AptList.Add(project, []string{"ripgrep", "jq"}); err != nil {
		t.Fatal(err)
	}
	if err := AptList.Add(project, []string{"jq", "fd-find"}); err != nil {
		t.Fatal(err)
	}
	got, err := AptList.Load(project)
	if err != nil || strings.Join(got, " ") != "ripgrep jq fd-find" {
		t.Fatalf("got %v, %v", got, err)
	}
	if err := AptList.Remove(project, []string{"missing"}); err == nil {
		t.Fatal("removed an entry that is not there")
	}
	if err := AptList.Remove(project, []string{"jq"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := AptList.Load(project); strings.Join(got, " ") != "ripgrep fd-find" {
		t.Fatalf("after remove: %v", got)
	}
	if err := AptList.Clear(project); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(AptList.Path(project)); !os.IsNotExist(err) {
		t.Fatalf("clear left %s: %v", AptList.Path(project), err)
	}
}

func TestListRefusesWhatAnInstallerReadsAsAnOption(t *testing.T) {
	project := t.TempDir()
	for _, bad := range []string{"-y", "--index-url=x", "a b", "a\tb", ""} {
		if err := PipList.Add(project, []string{bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if err := ContainerList.Add(project, []string{"podman"}); err == nil {
		t.Error("podman accepted")
	}
	if err := os.MkdirAll(filepath.Join(project, ".isotty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(NpmList.Path(project), []byte("ok\n--global-style\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := NpmList.Load(project); err == nil {
		t.Error("a file with an option in it was read")
	}
}

func TestNpmNeedsEnableAndDisableForgets(t *testing.T) {
	project := t.TempDir()
	var out bytes.Buffer
	if err := RunNpm(project, []string{"add", "firebase-tools"}, &out, &out); err == nil || !strings.Contains(err.Error(), "npm enable") {
		t.Fatalf("add before enable: %v", err)
	}
	if err := RunNpm(project, []string{"enable"}, &out, &out); err == nil {
		t.Fatal("enable without --node")
	}
	if err := RunNpm(project, []string{"enable", "--node", "22;x"}, &out, &out); err == nil {
		t.Fatal("enable with a bad version")
	}
	if err := RunNpm(project, []string{"enable", "--node", "22"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if err := RunNpm(project, []string{"add", "firebase-tools@15", "@scope/pkg@1"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(project)
	if err != nil || cfg.NodeVersion != "22" || strings.Join(cfg.NpmPackages, " ") != "firebase-tools@15 @scope/pkg@1" {
		t.Fatalf("cfg = %+v, %v", cfg, err)
	}
	if check := NpmCheck(cfg); !strings.Contains(check, "'firebase-tools' '@scope/pkg' ") {
		t.Fatalf("check = %s", check)
	}
	out.Reset()
	if err := RunNpm(project, []string{"show"}, &out, &out); err != nil || out.String() != "Node.js 22\nfirebase-tools@15\n@scope/pkg@1\n" {
		t.Fatalf("show = %q, %v", out.String(), err)
	}
	if err := RunNpm(project, []string{"disable"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if cfg, err := Load(project); err != nil || cfg.NodeVersion != "" || len(cfg.NpmPackages) != 0 {
		t.Fatalf("after disable: %+v, %v", cfg, err)
	}
}

func TestPipNeedsEnable(t *testing.T) {
	project := t.TempDir()
	var out bytes.Buffer
	if err := RunPip(project, []string{"add", "pypdf"}, &out, &out); err == nil {
		t.Fatal("add before enable")
	}
	if err := RunPip(project, []string{"enable", "--python", "2.7"}, &out, &out); err == nil {
		t.Fatal("enable with Python 2")
	}
	if err := RunPip(project, []string{"enable", "--python", "3.12"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if err := RunPip(project, []string{"add", "pypdf==4.*", "pdfplumber"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(project)
	if err != nil || cfg.PythonVersion != "3.12" {
		t.Fatalf("cfg = %+v, %v", cfg, err)
	}
	if check := PipCheck(cfg); !strings.HasSuffix(check, " 'pypdf' 'pdfplumber'") {
		t.Fatalf("check = %s", check)
	}
	// A list left without its enable is refused, not ignored.
	if err := os.Remove(PythonVersionPath(project)); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(project); err == nil || !strings.Contains(err.Error(), "pip enable") {
		t.Fatalf("load: %v", err)
	}
}

// The VM's client reads the lists the host writes.
func TestRuntimeClientShowsTheLists(t *testing.T) {
	project := t.TempDir()
	var out bytes.Buffer
	if err := AptList.Add(project, []string{"jq"}); err != nil {
		t.Fatal(err)
	}
	if err := RunNpm(project, []string{"enable", "--node", "22"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if err := RunNpm(project, []string{"add", "firebase-tools@15"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	client := filepath.Join(t.TempDir(), "isotty-runtime")
	if err := os.WriteFile(client, []byte(renderRuntimeClient(project)), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := exec.Command("python3", client, "show").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, got)
	}
	want := "apt: jq\nnpm: Node.js 22; firebase-tools@15\npip: not enabled\ncontainer: -\n"
	if string(got) != want {
		t.Fatalf("show = %q, want %q", got, want)
	}
	if got, err := exec.Command("python3", client, "pip", "add", "--index-url=x").CombinedOutput(); err == nil {
		t.Fatalf("an option was taken as an entry: %s", got)
	}
}
