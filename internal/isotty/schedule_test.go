package isotty

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/wake"
)

// `isotty schedule show` says whether the project it is run in allows
// wakes, and lists that project's wakes and no other's.
func TestScheduleShowTellsWhetherTheProjectAllowsWakes(t *testing.T) {
	project := t.TempDir()
	t.Chdir(project)
	home := t.TempDir()
	t.Setenv("ISOTTY_HOME", home)
	t.Setenv("CLOUDSDK_CONFIG", t.TempDir())
	show := func() string {
		t.Helper()
		var out bytes.Buffer
		if err := (&App{stdout: &out, stderr: &out}).Run([]string{"schedule", "show"}); err != nil {
			t.Fatalf("schedule show: %v\n%s", err, out.String())
		}
		return out.String()
	}
	if got := show(); !strings.Contains(got, "may not have their VM started by a wake; `isotty schedule enable` allows it.") {
		t.Fatalf("before enable: %s", got)
	}

	var out bytes.Buffer
	if err := (&App{stdout: &out, stderr: &out}).Run([]string{"schedule", "enable"}); err != nil {
		t.Fatal(err)
	}
	if got := show(); !strings.Contains(got, "may have their VM started by a wake; `isotty schedule disable` withdraws it.") || !strings.Contains(got, "  no wakes") {
		t.Fatalf("after enable: %s", got)
	}

	if err := wake.Enable(home, "other", "/work/other"); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(time.Hour)
	for hash, prompt := range map[string]string{hashProjectPath(project): "look at the board", "other": "another project's"} {
		if _, err := wake.Add(home, hash, wake.Request{Agent: "claude", Session: "s1", At: at, Prompt: prompt}); err != nil {
			t.Fatal(err)
		}
	}
	if got := show(); !strings.Contains(got, "look at the board") || strings.Contains(got, "another project's") {
		t.Fatalf("with wakes: %s", got)
	}
}
