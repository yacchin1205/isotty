//go:build darwin || linux

package interactive

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"

	pty "github.com/aymanbagabas/go-pty"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

func Run(proc Process) error {
	rows, cols := terminalSize()
	terminal, err := pty.New()
	if err != nil {
		return fmt.Errorf("create pty: %w", err)
	}
	defer terminal.Close()
	if err := terminal.Resize(cols, rows); err != nil {
		return fmt.Errorf("resize pty: %w", err)
	}

	cmd := terminal.Command(proc.Program, proc.Args...)
	cmd.Env = proc.Env
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start interactive process: %w", err)
	}

	oldState, err := term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		return fmt.Errorf("set raw terminal mode: %w", err)
	}
	defer term.Restore(int(os.Stdin.Fd()), oldState)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGWINCH)
	defer signal.Stop(sigCh)
	go func() {
		for range sigCh {
			rows, cols := terminalSize()
			_ = terminal.Resize(cols, rows)
		}
	}()

	stopped, stop, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("create pipe: %w", err)
	}
	defer stopped.Close()
	forwarded := make(chan struct{})
	go func() {
		defer close(forwarded)
		forwardStdin(os.Stdin, terminal, stopped)
	}()
	go func() {
		_, _ = io.Copy(os.Stdout, terminal)
	}()

	err = cmd.Wait()
	// The forwarder is done with stdin before Run returns, so that no key
	// typed after it is read here.
	stop.Close()
	<-forwarded
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			// Interactive sessions may return 130 after delivering Ctrl+C to the remote process.
			if exitErr.ExitCode() == 130 {
				return nil
			}
			return fmt.Errorf("interactive process failed with exit code %d: %w", exitErr.ExitCode(), err)
		}
		return err
	}
	return nil
}

// pendingKeys is what was read for a Run whose process had just ended,
// kept for the next one: an attach again after a dropped connection.
var (
	pendingMu   sync.Mutex
	pendingKeys []byte
)

// forwardStdin writes the human's keys to the terminal until stop can be
// read, which is when the process has ended. It reads stdin only when a
// key is there and the process still runs, and never waits in a read: what
// the human types once the process has ended stays in the terminal's
// queue, for the next Run or, when isotty exits, for their shell. A read
// left waiting would take those keys from either.
func forwardStdin(stdin *os.File, terminal io.Writer, stop *os.File) {
	pendingMu.Lock()
	kept := pendingKeys
	pendingKeys = nil
	pendingMu.Unlock()
	if len(kept) > 0 {
		if _, err := terminal.Write(kept); err != nil {
			return
		}
	}
	in, end := int(stdin.Fd()), int(stop.Fd())
	buf := make([]byte, 32*1024)
	for {
		var ready unix.FdSet
		ready.Zero()
		ready.Set(in)
		ready.Set(end)
		if _, err := unix.Select(max(in, end)+1, &ready, nil, nil, nil); err != nil {
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			return
		}
		if ready.IsSet(end) {
			return
		}
		n, err := stdin.Read(buf)
		if n > 0 {
			var ended unix.FdSet
			ended.Zero()
			ended.Set(end)
			if m, _ := unix.Select(end+1, &ended, nil, nil, &unix.Timeval{}); m > 0 {
				pendingMu.Lock()
				pendingKeys = append(pendingKeys, buf[:n]...)
				pendingMu.Unlock()
				return
			}
			if _, err := terminal.Write(buf[:n]); err != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func terminalSize() (height, width int) {
	width, height, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil {
		return 24, 80
	}
	return height, width
}
