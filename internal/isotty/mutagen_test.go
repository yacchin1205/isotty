package isotty

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/yazawa/isotty/internal/isotty/host/syncrule"
)

func TestBuildMutagenCreateArgs(t *testing.T) {
	state := State{
		ProjectPath:         filepath.Clean("/tmp/project"),
		ProjectHash:         "abc12345def0",
		Backend:             "gcp-vm",
		SyncMode:            defaultSyncMode,
		InstanceName:        "isotty-abc12345def0",
		GCPProjectID:        "demo-project",
		Zone:                "us-central1-f",
		RemoteWorkspacePath: "/workspace",
	}
	state.populateDerivedFields("/tmp/isotty-home")

	args := buildMutagenCreateArgs(state, syncrule.Rules{Allow: []string{"config/.env"}})

	if !slices.Contains(args, "--mode") {
		t.Fatal("expected --mode flag in mutagen create args")
	}
	if slices.Contains(args, "--sync-mode") {
		t.Fatal("did not expect legacy --sync-mode flag in mutagen create args")
	}
	if !slices.Contains(args, "--no-global-configuration") {
		t.Fatal("expected --no-global-configuration flag in mutagen create args")
	}
	// What the human let through follows what is kept by default, which it overrides.
	ignores := []string{}
	for i, arg := range args {
		if arg == "--ignore" {
			ignores = append(ignores, args[i+1])
		}
	}
	if !slices.Equal(ignores, append(slices.Clone(syncrule.Defaults), "!config/.env")) {
		t.Fatalf("ignores: %v", ignores)
	}
	if !slices.Contains(args, "--label") {
		t.Fatal("expected labels in mutagen create args")
	}
	if got := args[len(args)-1]; got != "isotty-abc12345def0.us-central1-f.demo-project:/workspace" {
		t.Fatalf("unexpected remote endpoint: %q", got)
	}
}

func TestMutagenLabelSelector(t *testing.T) {
	state := State{
		ProjectHash: "abc12345def0",
		Backend:     "gcp-vm",
		SyncMode:    defaultSyncMode,
	}

	got := state.MutagenLabelSelector()
	want := "app=isotty,project_hash=abc12345def0,backend=gcp-vm,sync_mode=two-way-safe"
	if got != want {
		t.Fatalf("MutagenLabelSelector() = %q, want %q", got, want)
	}
}
