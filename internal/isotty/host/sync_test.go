package host

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yazawa/isotty/internal/isotty/host/syncrule"
)

func TestHostSyncLetsThroughWhatTheHumanNames(t *testing.T) {
	project, home := t.TempDir(), t.TempDir()
	for _, file := range []string{".env", "config/.env.production", "node_modules/pkg/index.js", "README.md"} {
		path := filepath.Join(project, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := Run(project, "abc123", home, append([]string{"sync"}, args...), &out, io.Discard)
		return out.String(), err
	}

	out, err := run("show")
	if err != nil || !strings.Contains(out, "kept on the host by default:\n  /.isotty/audit/  .env  .env.*") ||
		!strings.Contains(out, "let through for this project:\n  nothing\n") ||
		!strings.Contains(out, "not synced, of what the project holds now:\n  .env\n  config/.env.production\n  node_modules/\n") {
		t.Fatalf("show: %v\n%s", err, out)
	}

	out, err = run("add", ".env.*", "/node_modules/")
	if err != nil || !strings.Contains(out, "let through for this project:\n  .env.*\n  /node_modules/\n") ||
		!strings.Contains(out, "not synced, of what the project holds now:\n  .env\n") || strings.Contains(out, "config/.env.production") ||
		!strings.Contains(out, "Run `isotty up`") {
		t.Fatalf("add: %v\n%s", err, out)
	}
	if rules, err := syncrule.Load(home, "abc123"); err != nil || len(rules.Allow) != 2 {
		t.Fatalf("kept on the host: %v, %v", rules, err)
	}
	// Nothing of it is written into the project, where the VM could change it.
	if _, err := os.Stat(filepath.Join(project, ".isotty")); !os.IsNotExist(err) {
		t.Fatalf("the project got a file: %v", err)
	}

	if _, err := run("add", ".aws/config"); err == nil || !strings.Contains(err.Error(), "let .aws/ through instead") {
		t.Fatalf("a pattern that lets nothing through: %v", err)
	}
	if _, err := run("remove", ".env"); err == nil || !strings.Contains(err.Error(), "is not let through") {
		t.Fatalf("removing what was not added: %v", err)
	}
	if out, err := run("remove", ".env.*"); err != nil || !strings.Contains(out, "  config/.env.production\n") {
		t.Fatalf("remove: %v\n%s", err, out)
	}
	if out, err := run("clear"); err != nil || !strings.Contains(out, "let through for this project:\n  nothing\n") || !strings.Contains(out, "  node_modules/\n") {
		t.Fatalf("clear: %v\n%s", err, out)
	}
	if _, err := os.Stat(syncrule.Path(home, "abc123")); !os.IsNotExist(err) {
		t.Fatalf("nothing let through is no file: %v", err)
	}
	if out, err := run("add", "--help"); err != nil || !strings.Contains(out, "usage: isotty host sync add <pattern>...") {
		t.Fatalf("help: %v\n%s", err, out)
	}
}
