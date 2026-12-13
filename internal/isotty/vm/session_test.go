package vmcfg

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sessionGcloud stands in for `gcloud compute ssh ... --command <c>` with a
// shell on this machine that runs the command.
func sessionGcloud(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\nwhile [ $# -gt 1 ]; do shift; done\nexec bash -c \"$1\"\n"
	if err := os.WriteFile(filepath.Join(dir, "gcloud"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestSessionRunsCommandsInTurnOverOneConnection(t *testing.T) {
	sessionGcloud(t)
	s, err := OpenGCPSession(GCPConnection{ProjectID: "p", Zone: "z", InstanceName: "i"})
	if err != nil {
		t.Fatal(err)
	}
	// The standard error is apart, as it is for a command of its own
	// connection: a check that complains still answers on its output.
	if out, stderr, err := s.RunBoth("echo one; echo two >&2", nil); err != nil || out != "one\n" || stderr != "two\n" {
		t.Fatalf("output = %q, stderr = %q, %v", out, stderr, err)
	}
	// A command is a shell of its own: what one sets, the next does not see.
	if _, err := s.Run("set -euo pipefail; export LEFT=1; cd /tmp", nil); err != nil {
		t.Fatal(err)
	}
	if out, err := s.Run(`echo "${LEFT:-none}"`, nil); err != nil || out != "none\n" {
		t.Fatalf("a later command sees %q, %v", out, err)
	}
	// Its input is its own, and it does not read the session's.
	if out, err := s.Run("cat", []byte("for the command\x00\n")); err != nil || out != "for the command\x00\n" {
		t.Fatalf("input = %q, %v", out, err)
	}
	if out, err := s.Run("cat; echo after", nil); err != nil || out != "after\n" {
		t.Fatalf("no input = %q, %v", out, err)
	}
	// A failure carries the status and the output, and the session goes on.
	_, err = s.Run("echo broke; echo why >&2; exit 3", nil)
	var failed *SessionError
	if !errors.As(err, &failed) || failed.Status != 3 || !strings.Contains(failed.Output, "broke") || !strings.Contains(err.Error(), "why") {
		t.Fatalf("failure = %v", err)
	}
	// Large commands and outputs pass, and output without a last newline.
	big := strings.Repeat("x", 300000)
	if out, err := s.Run("printf %s '"+big+"' | wc -c; printf tail", nil); err != nil || out != "300000\ntail" {
		t.Fatalf("large = %.40q, %v", out, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSessionSaysWhenTheConnectionIsLost(t *testing.T) {
	sessionGcloud(t)
	s, err := OpenGCPSession(GCPConnection{ProjectID: "p", Zone: "z", InstanceName: "i"})
	if err != nil {
		t.Fatal(err)
	}
	// The command ends the session's shell, as a dropped connection would.
	if _, err := s.Run("kill $PPID", nil); err == nil || !strings.Contains(err.Error(), "the session to the VM ended") {
		t.Fatalf("lost session = %v", err)
	}
}
