package extcommand

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfigRoundTrip(t *testing.T) {
	home := t.TempDir()
	if cfg, err := Load(home, "abc"); err != nil || cfg != nil {
		t.Fatalf("no file: %v, %v", cfg, err)
	}
	want := Config{Commands: map[string]Command{"tool": {Argv: []string{"/usr/bin/tool", "--x"}, Skill: "/s/SKILL.md"}}}
	if err := Save(home, "abc", want); err != nil {
		t.Fatal(err)
	}
	got, err := Load(home, "abc")
	if err != nil || got == nil || strings.Join(got.Commands["tool"].Argv, " ") != "/usr/bin/tool --x" {
		t.Fatalf("got %#v, %v", got, err)
	}
	if err := Save(home, "abc", Config{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(Path(home, "abc")); !os.IsNotExist(err) {
		t.Fatalf("empty config left a file: %v", err)
	}
	for _, name := range []string{"Tool", "-x", "a/b", "", strings.Repeat("a", 41)} {
		if ValidateName(name) == nil {
			t.Errorf("%q accepted", name)
		}
	}
}

func TestVMSkill(t *testing.T) {
	got, err := VMSkill("tool", "---\nname: mine\ndescription: Use for X.\n---\n# Tool\n")
	if err != nil || !strings.HasPrefix(got, "---\nname: isotty-extcommand-tool\ndescription: Use for X.\n---\n# Tool\n\n## Running it\n") {
		t.Fatalf("got %q, %v", got, err)
	}
	for _, bad := range []string{"# Tool\n", "---\ndescription: x\n", "---\nname: x\n---\n"} {
		if _, err := VMSkill("tool", bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestRelayDir(t *testing.T) {
	r := NewRelay(Config{}, nil, "/workspace", "/Users/h/p", nil)
	for vm, want := range map[string]string{
		"/workspace":        "/Users/h/p",
		"/workspace/a/b":    "/Users/h/p/a/b",
		"/home/agent":       "/Users/h/p",
		"/workspace-other":  "/Users/h/p",
		"/workspace/../etc": "/Users/h/p",
	} {
		if got := r.Dir(vm); got != want {
			t.Errorf("Dir(%q) = %q, want %q", vm, got, want)
		}
	}
}

// TestClientRunsTheHostCommand runs the VM's client against the gateway
// handler, with the host's command a shell script.
func TestClientRunsTheHostCommand(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	workspace := t.TempDir()
	if err := os.Mkdir(filepath.Join(workspace, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Commands: map[string]Command{"tool": {
		Argv:  []string{"/bin/sh", "-c", `read line; echo "in:$line"; echo "args:$*"; pwd; echo oops >&2; echo made > out.txt; exit 3`, "sh"},
		Skill: "unused",
	}}}
	flushes := 0
	relay := NewRelay(cfg, Host, workspace, workspace, func() error { flushes++; return nil })
	events := make(chan Event, 16)
	server := httptest.NewServer(http.StripPrefix("/extcommand", Handler(relay, func(e Event) { events <- e })))
	defer server.Close()
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}

	bin := t.TempDir()
	script := strings.ReplaceAll(clientScript, "__ISOTTY_GATEWAY_PORT__", u.Port())
	if err := os.WriteFile(filepath.Join(bin, "isotty-extcommand"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(bin, "isotty-extcommand-tool")
	if err := os.Symlink("isotty-extcommand", link); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(link, "a b", "c")
	cmd.Dir = filepath.Join(workspace, "sub")
	cmd.Stdin = strings.NewReader("hello\n")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 3 {
		t.Fatalf("exit: %v, stderr %q", err, stderr.String())
	}
	sub, err := filepath.EvalSymlinks(filepath.Join(workspace, "sub"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "in:hello\nargs:a b c\n" + sub + "\n"; stdout.String() != want {
		t.Fatalf("stdout = %q, want %q", stdout.String(), want)
	}
	if stderr.String() != "oops\n" {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(workspace, "sub", "out.txt")); err != nil {
		t.Fatalf("the command's write: %v", err)
	}
	start, end := <-events, <-events
	if start.Operation != "start" || strings.Join(start.Args, "|") != "a b|c" || start.Dir != filepath.Join(workspace, "sub") ||
		end.Operation != "end" || end.Result != "exit 3" {
		t.Fatalf("events = %+v, %+v", start, end)
	}
	if flushes != 2 {
		t.Fatalf("flushes = %d, want one before and one after", flushes)
	}

	// A command that never reads its input ends without waiting for it.
	cfg.Commands["quick"] = Command{Argv: []string{"/bin/true"}, Skill: "unused"}
	if err := os.Symlink("isotty-extcommand", filepath.Join(bin, "isotty-extcommand-quick")); err != nil {
		t.Fatal(err)
	}
	quick := exec.Command(filepath.Join(bin, "isotty-extcommand-quick"))
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	quick.Stdin = reader
	if out, err := quick.CombinedOutput(); err != nil {
		t.Fatalf("quick: %v: %s", err, out)
	}

	for len(events) > 0 {
		<-events
	}

	// A run the VM's side leaves is stopped on the host.
	cfg.Commands["long"] = Command{Argv: []string{"/bin/sleep", "30"}, Skill: "unused"}
	if err := os.Symlink("isotty-extcommand", filepath.Join(bin, "isotty-extcommand-long")); err != nil {
		t.Fatal(err)
	}
	long := exec.Command(filepath.Join(bin, "isotty-extcommand-long"))
	if err := long.Start(); err != nil {
		t.Fatal(err)
	}
	if e := <-events; e.Operation != "start" {
		t.Fatalf("long: %+v", e)
	}
	if err := long.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	long.Wait()
	select {
	case e := <-events:
		if e.Operation != "end" || !strings.Contains(e.Result, "went away") {
			t.Fatalf("long: %+v", e)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the host kept running the command the VM left")
	}

	if err := os.Symlink("isotty-extcommand", filepath.Join(bin, "isotty-extcommand-none")); err != nil {
		t.Fatal(err)
	}
	unknown := exec.Command(filepath.Join(bin, "isotty-extcommand-none"))
	out, err := unknown.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "not a command registered") {
		t.Fatalf("unknown: %v: %s", err, out)
	}
}
