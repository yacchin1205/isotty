//go:build mutagen

package syncrule

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// Mutagen and Kept decide the same for every file: run with
// ISOTTY_TEST_MUTAGEN naming a mutagen binary.
func TestMutagenSyncsWhatTheRulesDoNotKeep(t *testing.T) {
	mutagen := os.Getenv("ISOTTY_TEST_MUTAGEN")
	if mutagen == "" {
		t.Fatal("ISOTTY_TEST_MUTAGEN names no mutagen binary")
	}
	// A daemon's socket path has to be short.
	data, err := os.MkdirTemp("/tmp", "isotty-mutagen")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(data)
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command(mutagen, args...)
		cmd.Env = append(os.Environ(), "MUTAGEN_DATA_DIRECTORY="+data)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("mutagen %v: %v\n%s", args, err, out)
		}
	}
	run("daemon", "start")
	defer run("daemon", "stop")

	files := []string{
		".env", "config/.env", "sub/config/.env", "deep/down/.env.production", ".env.local", "plain.txt",
		"certs/server.pem", "other/server.pem", "node_modules/x/index.js", "node_modules/x/.env",
		"sub/node_modules/x/index.js", "packages/app/.env", "packages/app/deep/.env", "packages/app/src/main.go",
		".aws/config", "home/.aws/credentials", ".venv/bin/python", "tools/.venv/bin/python", ".isotty/audit/1.tar.gz",
		".isotty/github.yaml", "src/.isotty/audit/x", "keys/id.key", ".npmrc", "a/.venv",
	}
	for name, allow := range map[string][]string{
		"bydefault": nil,
		"allowed":   {"config/.env", ".env.production", "certs/*.pem", "/node_modules/", "packages/*/.env", ".venv/", "/.isotty/audit/", "*.key"},
	} {
		t.Run(name, func(t *testing.T) {
			var rules Rules
			for _, pattern := range allow {
				if err := rules.Add(pattern); err != nil {
					t.Fatal(err)
				}
			}
			alpha, beta := t.TempDir(), t.TempDir()
			var want []string
			for _, file := range files {
				path := filepath.Join(alpha, file)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(file), 0o644); err != nil {
					t.Fatal(err)
				}
				if !rules.KeptFile(file) {
					want = append(want, file)
				}
			}
			slices.Sort(want)
			args := []string{"sync", "create", "--name", name, "--no-global-configuration", "--mode", "two-way-safe"}
			for _, ignore := range rules.Ignores() {
				args = append(args, "--ignore", ignore)
			}
			run(append(args, alpha, beta)...)
			defer run("sync", "terminate", name)
			run("sync", "flush", name)
			var got []string
			err := filepath.WalkDir(beta, func(p string, entry fs.DirEntry, err error) error {
				if err == nil && !entry.IsDir() {
					rel, _ := filepath.Rel(beta, p)
					got = append(got, filepath.ToSlash(rel))
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Fatalf("Mutagen synced\n%v\nthe rules let through\n%v", got, want)
			}
			if len(want) == 0 || len(want) == len(files) {
				t.Fatalf("the case tells nothing: %d of %d files are let through", len(want), len(files))
			}
		})
	}
}
