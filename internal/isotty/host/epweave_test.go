package host

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/yazawa/isotty/internal/isotty/host/epweave"
	"github.com/yazawa/isotty/internal/isotty/host/pin"
)

func TestEpweaveAddRemoveClear(t *testing.T) {
	project, home := t.TempDir(), t.TempDir()
	var stdout, stderr bytes.Buffer
	run := func(args ...string) error { return runEpweave(project, "abc", home, args, &stdout, &stderr) }

	// A pin of the one prefix a project could have before.
	if err := pin.Save(home, "abc", epweave.PinKind, map[string]string{"prefix": "isotty"}); err != nil {
		t.Fatal(err)
	}
	if err := run("add", "--prefix", "common", "--prefix", "isotty"); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := epweave.File.Load(project)
	if err != nil || strings.Join(cfg.Prefixes, ",") != "common,isotty" {
		t.Fatalf("config = %#v, %v", cfg, err)
	}
	if _, err := epweave.File.Verify(home, "abc", cfg); err != nil {
		t.Fatalf("pin: %v", err)
	}
	if err := run("remove", "--prefix", "other"); err == nil || !strings.Contains(err.Error(), "not writable") {
		t.Fatalf("remove other: %v", err)
	}
	if err := run("remove", "--prefix", "common"); err != nil {
		t.Fatal(err)
	}
	if err := run("remove", "--prefix", "isotty"); err == nil || !strings.Contains(err.Error(), "clear") {
		t.Fatalf("remove the last: %v", err)
	}
	if err := run("add", "--prefix", "a/b"); err == nil {
		t.Fatal("add a/b should fail")
	}
	if err := run("clear"); err != nil {
		t.Fatal(err)
	}
	if _, enabled, _ := epweave.File.Load(project); enabled {
		t.Fatal("cleared config still there")
	}
	if _, err := os.Stat(epweave.File.PinPath(home, "abc")); !os.IsNotExist(err) {
		t.Fatalf("cleared pin still there: %v", err)
	}
}
