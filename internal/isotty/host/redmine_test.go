package host

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/yazawa/isotty/internal/isotty/host/redmine"
)

// An approval is of the projects the add names, and what an add says is
// all that holds of them: pinned again without --approve, a project that
// was approved is not, and one the add does not name stays as it was.
func TestRedmineAddSaysAllThatHoldsOfAProject(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identifier := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/projects/"), ".json")
		fmt.Fprintf(w, `{"project":{"id":1,"identifier":%q,"name":%q}}`, identifier, identifier)
	}))
	defer server.Close()
	project, home := t.TempDir(), t.TempDir()
	if err := os.WriteFile(redmine.HostConfigPath(home), []byte("url: "+server.URL+"\napi_key: key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	run := func(args ...string) error {
		out.Reset()
		return Run(project, "p", home, append([]string{"redmine"}, args...), &out, &errOut)
	}
	approved := func() string {
		t.Helper()
		cfg, err := redmine.File.LoadPinned(project, "p", home)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(cfg.Approved, ",")
	}
	if err := run("add", "--approve"); err == nil {
		t.Fatal("--approve with no project named")
	}
	if err := run("add", "--project", "infra", "--project", "ops", "--approve"); err != nil || approved() != "infra,ops" {
		t.Fatalf("add: %v, approved %s", err, approved())
	}
	if err := run("add", "--project", "wiki"); err != nil || approved() != "infra,ops" {
		t.Fatalf("another project pinned without the flag: %v, approved %s", err, approved())
	}
	if err := run("add", "--project", "ops"); err != nil || approved() != "infra" || !strings.Contains(out.String(), "ops was read without your review, and is pinned without --approve now") {
		t.Fatalf("an approved project pinned again without the flag: %v, approved %s\n%s", err, approved(), out.String())
	}
	if err := run("remove", "--project", "infra", "--approve"); err == nil || approved() != "infra" {
		t.Fatalf("a remove with --approve: %v, approved %s", err, approved())
	}
	if err := run("remove", "--project", "infra"); err != nil || approved() != "" {
		t.Fatalf("remove: %v, approved %s", err, approved())
	}
}
