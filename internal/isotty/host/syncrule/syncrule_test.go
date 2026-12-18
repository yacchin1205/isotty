package syncrule

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDefaultsKeepSecretsAndPackagesOnTheHost(t *testing.T) {
	for rel, want := range map[string]bool{
		"figs/plot.png":             false,
		".env":                      true,
		".env/inner.txt":            true,
		".ENV":                      false,
		"app/.env.local":            true,
		"environment.md":            false,
		"certs/server.pem":          true,
		"keys/id.key":               true,
		".ssh/id_ed25519":           true,
		"home/.aws/credentials":     true,
		".isotty/audit/2026.tar.gz": true,
		"src/.isotty/audit/x":       false,
		".isotty/claude.tar.gz.enc": false,
		"node_modules/x/index.js":   true,
		"docs/node_modules.md":      false,
		".venv/bin/python":          true,
		"a/.venv":                   false,
		"":                          false,
	} {
		if got := (Rules{}).KeptFile(rel); got != want {
			t.Errorf("KeptFile(%q) = %v, want %v", rel, got, want)
		}
	}
	if !(Rules{}).Kept("a/.venv", true) {
		t.Error("a directory named .venv is kept")
	}
}

// What the human lets through is synced, and nothing else of what the
// defaults keep: a name at any depth, a path, a pattern or a directory.
func TestRulesLetThroughWhatTheHumanNamed(t *testing.T) {
	var rules Rules
	for _, pattern := range []string{"config/.env", ".env.production", "certs/*.pem", "/node_modules/", "packages/*/.env"} {
		if err := rules.Add(pattern); err != nil {
			t.Fatal(err)
		}
	}
	for rel, want := range map[string]bool{
		"config/.env":                 false,
		".env":                        true,
		"sub/config/.env":             true,
		"deep/down/.env.production":   false,
		".env.local":                  true,
		"certs/server.pem":            false,
		"other/server.pem":            true,
		"node_modules/x/index.js":     false,
		"node_modules/x/.env":         true,
		"sub/node_modules/x/index.js": true,
		"packages/app/.env":           false,
		"packages/app/deep/.env":      true,
	} {
		if got := rules.KeptFile(rel); got != want {
			t.Errorf("KeptFile(%q) = %v, want %v", rel, got, want)
		}
	}
	ignores := rules.Ignores()
	if !slices.Equal(ignores[:len(Defaults)], Defaults) || !slices.Equal(ignores[len(Defaults):], []string{"!config/.env", "!.env.production", "!certs/*.pem", "!/node_modules/", "!packages/*/.env"}) {
		t.Fatalf("Mutagen is told %v", ignores)
	}
	if read, err := FromIgnores(ignores); err != nil || !slices.Equal(read.Allow, rules.Allow) {
		t.Fatalf("read back %v, %v", read, err)
	}
	// A session another isotty made is read by its own defaults.
	older, err := FromIgnores([]string{".env", "node_modules/", "!config/.env"})
	if err != nil || older.KeptFile("a.pem") || !older.KeptFile("sub/.env") || older.KeptFile("config/.env") || !older.KeptFile("node_modules/x.js") {
		t.Fatalf("a session of other defaults: %+v, %v", older, err)
	}
	if _, err := FromIgnores([]string{".env", "!config/.env", "*.pem"}); err == nil || !strings.Contains(err.Error(), "run `isotty up` to make the session again") {
		t.Fatalf("a session isotty did not write: %v", err)
	}
	if !rules.Remove("config/.env") || rules.Remove("config/.env") || !rules.KeptFile("config/.env") {
		t.Fatal("a removed pattern lets nothing through, and is removed once")
	}
}

func TestRulesRefuseAPatternThatWouldLetNothingThrough(t *testing.T) {
	var rules Rules
	for pattern, want := range map[string]string{
		"":                  "names a file or a directory",
		"!.env":             "without a leading !",
		"**/.env":           "are not taken",
		"a/{b,c}":           "are not taken",
		"../.env":           "within the project",
		"a//b":              "within the project",
		"[a":                "syntax error",
		".aws/config":       "let .aws/ through instead",
		"node_modules/keep": "let node_modules/ through instead",
	} {
		if err := rules.Add(pattern); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Add(%q): %v, want %q", pattern, err, want)
		}
	}
	if len(rules.Allow) != 0 {
		t.Fatalf("a refused pattern is not kept: %v", rules.Allow)
	}
	// Inside a directory that is let through, a pattern has something to match.
	for _, pattern := range []string{"node_modules/", "node_modules/pkg/.env", "node_modules/"} {
		if err := rules.Add(pattern); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(rules.Allow, []string{"node_modules/", "node_modules/pkg/.env"}) {
		t.Fatalf("let through: %v", rules.Allow)
	}
}

func TestScanListsWhatTheProjectHoldsThatIsKept(t *testing.T) {
	project := t.TempDir()
	for _, file := range []string{".env", "config/.env", "README.md", "node_modules/pkg/index.js", "node_modules/pkg/.env", "sub/node_modules/x.js", "certs/a.pem", ".isotty/audit/1.tar.gz", ".isotty/github.yaml"} {
		path := filepath.Join(project, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	kept, err := Rules{}.Scan(project)
	if want := []string{".env", ".isotty/audit/", "certs/a.pem", "config/.env", "node_modules/", "sub/node_modules/"}; err != nil || !slices.Equal(kept, want) {
		t.Fatalf("kept %v, %v; want %v", kept, err, want)
	}
	kept, err = Rules{Allow: []string{"config/.env", "/node_modules/"}}.Scan(project)
	if want := []string{".env", ".isotty/audit/", "certs/a.pem", "node_modules/pkg/.env", "sub/node_modules/"}; err != nil || !slices.Equal(kept, want) {
		t.Fatalf("kept %v, %v; want %v", kept, err, want)
	}
}

func TestRulesAreKeptOnTheHostAlone(t *testing.T) {
	home := t.TempDir()
	if rules, err := Load(home, "abc"); err != nil || len(rules.Allow) != 0 {
		t.Fatalf("no rules yet: %v, %v", rules, err)
	}
	if err := Save(home, "abc", Rules{Allow: []string{".env.*"}}); err != nil {
		t.Fatal(err)
	}
	if rules, err := Load(home, "abc"); err != nil || !slices.Equal(rules.Allow, []string{".env.*"}) {
		t.Fatalf("loaded %v, %v", rules, err)
	}
	if err := Save(home, "abc", Rules{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(Path(home, "abc")); !os.IsNotExist(err) {
		t.Fatalf("no rules is no file: %v", err)
	}
}
