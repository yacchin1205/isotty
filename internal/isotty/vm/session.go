package vmcfg

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// Session is one connection to the VM over which commands run in turn. A
// command of its own connection costs a start of gcloud and an SSH
// handshake each time, seconds that add up over the steps of an up; a
// session pays them once. It asks nothing of SSH but a remote shell that
// reads its standard input, so it works wherever `gcloud compute ssh` does.
type Session struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	stderr bytes.Buffer
	marker string
}

// OpenGCPSession starts a shell in the VM that reads what Run sends it.
func OpenGCPSession(conn GCPConnection) (*Session, error) {
	token := make([]byte, 16)
	if _, err := rand.Read(token); err != nil {
		return nil, err
	}
	s := &Session{marker: "isotty-" + hex.EncodeToString(token)}
	s.cmd = exec.Command("gcloud",
		"compute", "ssh", gcpSSHInstanceTarget(conn),
		"--project", conn.ProjectID,
		"--zone", conn.Zone,
		"--command", "exec bash",
	)
	s.cmd.Env = os.Environ()
	s.cmd.Stderr = &s.stderr
	stdin, err := s.cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := s.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	s.stdin, s.stdout = stdin, bufio.NewReader(stdout)
	if err := s.cmd.Start(); err != nil {
		return nil, fmt.Errorf("start gcloud compute ssh: %w", err)
	}
	// The first answer tells that the shell is there.
	if _, err := s.Run("true", nil); err != nil {
		s.Close()
		return nil, fmt.Errorf("open a session in the VM: %w", err)
	}
	return s, nil
}

// lines is the data as base64 in lines a here-document carries.
func lines(data []byte) string {
	encoded := base64.StdEncoding.EncodeToString(data)
	var b strings.Builder
	for len(encoded) > 76 {
		b.WriteString(encoded[:76] + "\n")
		encoded = encoded[76:]
	}
	return b.String() + encoded + "\n"
}

// Run runs the command in a shell of its own in the VM, with input on its
// standard input, and returns what it wrote to its standard output, as a
// command of its own connection would. What it wrote to its standard error
// is kept apart, and a command that fails is an error that carries both.
func (s *Session) Run(command string, input []byte) (string, error) {
	out, _, err := s.RunBoth(command, input)
	return out, err
}

// RunBoth is Run that also returns the command's standard error.
func (s *Session) RunBoth(command string, input []byte) (string, string, error) {
	// The command and its input go as files, so that neither is read by the
	// session's shell nor meets a limit of the command line. The marker
	// ends the answer: no command knows it.
	script := "d=$(mktemp -d) && base64 -d > \"$d/command\" <<'" + s.marker + "'\n" + lines([]byte(command)) + s.marker + "\n" +
		"base64 -d > \"$d/input\" <<'" + s.marker + "'\n" + lines(input) + s.marker + "\n" +
		// The standard error follows the status, in one line of base64.
		"bash \"$d/command\" < \"$d/input\" 2> \"$d/stderr\"; status=$?; printf '\\n%s %s %s\\n' " + s.marker +
		" \"$status\" \"$(base64 -w0 \"$d/stderr\")\"; rm -rf \"$d\"\n"
	if _, err := io.WriteString(s.stdin, script); err != nil {
		return "", "", s.lost(err)
	}
	var out strings.Builder
	for {
		line, err := s.stdout.ReadString('\n')
		if err != nil {
			return out.String(), "", s.lost(err)
		}
		rest, ok := strings.CutPrefix(line, s.marker+" ")
		if !ok {
			out.WriteString(line)
			continue
		}
		code, encoded, _ := strings.Cut(strings.TrimSpace(rest), " ")
		status, err := strconv.Atoi(code)
		if err != nil {
			return out.String(), "", fmt.Errorf("the session answered %q where a status was expected", line)
		}
		stderr, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return out.String(), "", fmt.Errorf("the session's account of the standard error does not decode: %w", err)
		}
		// printf put a newline before the marker.
		output := strings.TrimSuffix(out.String(), "\n")
		if status != 0 {
			return output, string(stderr), &SessionError{Status: status, Output: output, Stderr: string(stderr)}
		}
		return output, string(stderr), nil
	}
}

// SessionError is a command that ran in the session and failed.
type SessionError struct {
	Status         int
	Output, Stderr string
}

func (e *SessionError) Error() string {
	return fmt.Sprintf("command failed in the VM with status %d\nstdout:\n%s\nstderr:\n%s", e.Status,
		strings.TrimRight(e.Output, "\n"), strings.TrimRight(e.Stderr, "\n"))
}

// lost is the session ending under a command: gcloud says why.
func (s *Session) lost(err error) error {
	s.stdin.Close()
	wait := s.cmd.Wait()
	return fmt.Errorf("the session to the VM ended (%w): %w\n%s", err, errors.Join(wait), strings.TrimRight(s.stderr.String(), "\n"))
}

// Close ends the session's shell.
func (s *Session) Close() error {
	s.stdin.Close()
	if err := s.cmd.Wait(); err != nil {
		return fmt.Errorf("end the session to the VM: %w\n%s", err, strings.TrimRight(s.stderr.String(), "\n"))
	}
	return nil
}
