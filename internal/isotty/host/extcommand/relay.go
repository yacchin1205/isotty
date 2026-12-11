package extcommand

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// The relay carries one run over the upgraded connection in frames: a
// kind byte, a big-endian uint32 length and that many bytes. The VM sends
// its standard input and its end; the host sends the command's standard
// output and error, and last how it ended.
const (
	FrameStdin    = 'i'
	FrameStdinEnd = 'e'
	FrameStdout   = 'o'
	FrameStderr   = 'r'
	// FrameExit carries the exit code in decimal, and ends the run.
	FrameExit = 'x'
	// FrameFailed carries why the command did not run or was cut, or why
	// its writes did not reach the VM, and ends the run in its place.
	FrameFailed = 'f'
)

// maxFrame bounds a frame the VM sends, so that a bad length does not make
// the host allocate it.
const maxFrame = 1 << 20

func writeFrame(w io.Writer, kind byte, data []byte) error {
	header := make([]byte, 5)
	header[0] = kind
	binary.BigEndian.PutUint32(header[1:], uint32(len(data)))
	if _, err := w.Write(append(header, data...)); err != nil {
		return err
	}
	return nil
}

func readFrame(r io.Reader) (byte, []byte, error) {
	header := make([]byte, 5)
	if _, err := io.ReadFull(r, header); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(header[1:])
	if n > maxFrame {
		return 0, nil, fmt.Errorf("frame of %d bytes is over %d", n, maxFrame)
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		return 0, nil, err
	}
	return header[0], data, nil
}

// frames serializes the frames the host writes, from the command's
// standard output and error at once.
type frames struct {
	mu sync.Mutex
	w  io.Writer
}

func (f *frames) write(kind byte, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return writeFrame(f.w, kind, data)
}

type stream struct {
	f    *frames
	kind byte
}

func (s stream) Write(p []byte) (int, error) {
	if err := s.f.write(s.kind, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Runner starts a command as the host runs it.
type Runner func(ctx context.Context, argv []string, dir string, stdin io.Reader, stdout, stderr io.Writer) error

// Host runs the command as the host user, in its own process group, and on
// a Mac with caffeinate -i bound to it: a run may take long, a sleep would
// cut it, and the human's own settings are back as soon as it ends. A
// closed lid still sleeps.
func Host(ctx context.Context, argv []string, dir string, stdin io.Reader, stdout, stderr io.Writer) error {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = stdout, stderr
	// Through a pipe of its own, and not cmd.Stdin, so that a command that
	// ends without reading its input does not wait for the VM to close it.
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	ownGroup(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		// Ends when the command closes its input or the caller closes stdin.
		if _, err := io.Copy(in, stdin); err == nil {
			in.Close()
		}
	}()
	if runtime.GOOS != "darwin" {
		return cmd.Wait()
	}
	awake := exec.Command("caffeinate", "-i", "-w", strconv.Itoa(cmd.Process.Pid))
	if err := awake.Start(); err != nil {
		return errors.Join(fmt.Errorf("keep the host awake: %w", err), cmd.Process.Kill(), cmd.Wait())
	}
	err = cmd.Wait()
	// caffeinate ends with the process it waits for.
	return errors.Join(err, awake.Wait())
}

// Relay runs a project's registered commands in the host's copy of it.
type Relay struct {
	cfg Config
	run Runner
	// workspace is the workspace as the VM names it, project the host's
	// copy of it.
	workspace, project string
	// flush waits for the sync to carry each side's writes to the other.
	flush func() error
}

func NewRelay(cfg Config, run Runner, workspace, project string, flush func() error) *Relay {
	return &Relay{cfg: cfg, run: run, workspace: workspace, project: project, flush: flush}
}

// Dir is where the command runs on the host: the host's copy of the
// directory the VM ran it in, or the project's top when the VM ran it
// outside the workspace.
func (r *Relay) Dir(vmDir string) string {
	rel, err := filepath.Rel(r.workspace, filepath.Clean(vmDir))
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") || filepath.IsAbs(rel) {
		return r.project
	}
	return filepath.Join(r.project, rel)
}

// Exec runs the named command with the VM's arguments after the
// registered ones, wiring its input and output to the connection, and
// returns its exit code. The sync is flushed before, so the command sees
// what the VM wrote, and after, so the VM sees what it wrote.
func (r *Relay) Exec(ctx context.Context, conn io.ReadWriter, name string, args []string, vmDir string) (int, error) {
	command, ok := r.cfg.Commands[name]
	if !ok {
		return 0, fmt.Errorf("%s is not a command registered for this project", name)
	}
	if err := r.flush(); err != nil {
		return 0, fmt.Errorf("waiting for the sync to carry the workspace to the host failed: %w", err)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stdin, feed := io.Pipe()
	go func() {
		// The VM's side ends the run when it goes away.
		defer cancel()
		for {
			kind, data, err := readFrame(conn)
			if err != nil {
				feed.CloseWithError(err)
				return
			}
			switch kind {
			case FrameStdin:
				if _, err := feed.Write(data); err != nil {
					// The command no longer reads; drain until the VM goes.
					continue
				}
			case FrameStdinEnd:
				feed.Close()
			default:
				feed.CloseWithError(fmt.Errorf("unexpected frame %q from the VM", kind))
				return
			}
		}
	}()
	out := &frames{w: conn}
	argv := append(append([]string{}, command.Argv...), args...)
	runErr := r.run(ctx, argv, r.Dir(vmDir), stdin, stream{out, FrameStdout}, stream{out, FrameStderr})
	stdin.Close()
	code := 0
	var exitErr *exec.ExitError
	switch {
	case errors.As(runErr, &exitErr) && exitErr.ExitCode() >= 0:
		code = exitErr.ExitCode()
	case runErr != nil && ctx.Err() != nil:
		return 0, errors.New("stopped, since the VM's side went away")
	case runErr != nil:
		return 0, runErr
	}
	if err := r.flush(); err != nil {
		return code, fmt.Errorf("the command ended with %d, and waiting for the sync to carry its writes to the VM failed: %w", code, err)
	}
	return code, nil
}
