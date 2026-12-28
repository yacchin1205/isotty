package redmine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseProjectConfig(t *testing.T) {
	cfg, err := ParseProjectConfig([]byte("projects:\n  - infra\n  - help-desk\n"))
	if err != nil || !cfg.Pinned("infra") || cfg.Pinned("other") {
		t.Fatalf("ParseProjectConfig = %+v, %v", cfg, err)
	}
	for _, bad := range []string{"projects: []\n", "projects:\n  - Infra\n", "projects:\n  - infra\n  - infra\n", "repos:\n  - infra\n"} {
		if _, err := ParseProjectConfig([]byte(bad)); err == nil {
			t.Fatalf("parsed %q", bad)
		}
	}
}

func TestHostConfig(t *testing.T) {
	home := t.TempDir()
	if _, err := LoadHostConfig(home); err == nil || !strings.Contains(err.Error(), "login <url>") {
		t.Fatalf("missing file error = %v", err)
	}
	if err := SaveHostConfig(home, HostConfig{URL: "https://redmine.example.org/", APIKey: "k"}); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(HostConfigPath(home))
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", info.Mode())
	}
	cfg, err := LoadHostConfig(home)
	if err != nil || cfg.URL != "https://redmine.example.org" || cfg.APIKey != "k" {
		t.Fatalf("LoadHostConfig = %+v, %v", cfg, err)
	}
}

func TestPinnedProjects(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	if cfg, err := LoadPinned(project, "hash", home); err != nil || cfg != nil {
		t.Fatalf("LoadPinned without config = %+v, %v", cfg, err)
	}
	cfg := ProjectConfig{}
	cfg.Put("infra")
	cfg.Put("helpdesk")
	cfg.Put("infra")
	if err := Save(project, "hash", home, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadPinned(project, "hash", home)
	if err != nil || loaded == nil || strings.Join(loaded.Projects, ",") != "helpdesk,infra" {
		t.Fatalf("LoadPinned = %+v, %v", loaded, err)
	}
	// The synced file edited in the VM is refused until the host pins it.
	if err := os.WriteFile(ProjectConfigPath(project), []byte("projects:\n  - infra\n  - helpdesk\n  - secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPinned(project, "hash", home); err == nil || !strings.Contains(err.Error(), "differs from the projects pinned") {
		t.Fatalf("edited file error = %v", err)
	}
	// The VM cannot let itself read without review either.
	if err := os.WriteFile(ProjectConfigPath(project), []byte("projects:\n  - infra\n  - helpdesk\napproved:\n  - infra\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPinned(project, "hash", home); err == nil || !strings.Contains(err.Error(), "differs from the projects pinned") {
		t.Fatalf("approved set in the VM: %v", err)
	}
	// An approval is of one project, and goes with it when it is removed.
	cfg.SetApproved("infra", true)
	if err := Save(project, "hash", home, cfg); err != nil {
		t.Fatal(err)
	}
	if loaded, err := LoadPinned(project, "hash", home); err != nil || !loaded.Approves("infra") || loaded.Approves("helpdesk") {
		t.Fatalf("LoadPinned = %+v, %v", loaded, err)
	}
	if cfg.Delete("infra"); cfg.Approves("infra") {
		t.Fatal("a removed project is still approved")
	}
	cfg.Put("infra")
	// What an earlier isotty wrote for every project at once is read and
	// not heeded.
	for _, path := range []string{ProjectConfigPath(project), PinPath(home, "hash")} {
		if err := os.WriteFile(path, []byte("projects:\n  - infra\n  - helpdesk\napprove: true\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if loaded, err := LoadPinned(project, "hash", home); err != nil || len(loaded.Approved) != 0 {
		t.Fatalf("a file that approves every project: %+v, %v", loaded, err)
	}
	if !cfg.Delete("helpdesk") || cfg.Delete("helpdesk") {
		t.Fatal("Delete")
	}
	if err := Save(project, "hash", home, ProjectConfig{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ProjectConfigPath(project)); !os.IsNotExist(err) {
		t.Fatal("empty config left the file")
	}
	if _, err := os.Stat(filepath.Join(home, "projects")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
