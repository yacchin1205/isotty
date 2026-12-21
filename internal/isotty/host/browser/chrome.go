package browser

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"time"
)

// chrome is a Chrome the relay started, with a profile made for it, and
// the pipe its DevTools protocol is spoken over. A pipe and not a port: a
// port on the loopback would let any process of the host, and a page in a
// browser there, drive the window.
type chrome struct {
	process *os.Process
	in      io.WriteCloser
	out     *bufio.Reader
	outFile io.Closer
	profile string
}

// FindChrome returns the Chrome of this host.
func FindChrome() (string, error) {
	if runtime.GOOS == "darwin" {
		const app = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
		if _, err := os.Stat(app); err != nil {
			return "", errors.New("Google Chrome is not in /Applications; the agent drives a Chrome window, so install it")
		}
		return app, nil
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	return "", errors.New("no Chrome or Chromium is on PATH; the agent drives a Chrome window, so install one")
}

// launchChrome starts the browser at a URL, with a profile of its own.
func launchChrome(path string, extraArgs []string, at string) (*chrome, error) {
	profile, err := os.MkdirTemp("", "isotty-browser-")
	if err != nil {
		return nil, err
	}
	args := append([]string{"--remote-debugging-pipe", "--user-data-dir=" + profile, "--no-first-run", "--no-default-browser-check"}, extraArgs...)
	c := &chrome{profile: profile}
	if err := c.start(path, append(args, at)); err != nil {
		os.RemoveAll(profile)
		return nil, fmt.Errorf("start %s: %w", path, err)
	}
	return c, nil
}

// send writes one message; each ends with a zero byte on the pipe.
func (c *chrome) send(message []byte) error {
	_, err := c.in.Write(append(message, 0))
	return err
}

// receive reads the next message.
func (c *chrome) receive() ([]byte, error) {
	message, err := c.out.ReadBytes(0)
	if err != nil {
		return nil, err
	}
	return message[:len(message)-1], nil
}

// close ends the browser and removes its profile, the logins with it.
// Chrome is asked to close first: killed, its helpers outlive it for a
// moment and write into the profile while it is being removed, which
// leaves it there. What still runs after that is killed, the helpers with
// it.
func (c *chrome) close() error {
	c.send([]byte(`{"id":0,"method":"Browser.close"}`))
	exited := make(chan struct{})
	go func() {
		c.process.Wait()
		close(exited)
	}()
	select {
	case <-exited:
	case <-time.After(closeWait):
	}
	c.kill()
	<-exited
	c.in.Close()
	c.outFile.Close()
	if err := os.RemoveAll(c.profile); err != nil {
		return fmt.Errorf("remove the browser's profile %s: %w", c.profile, err)
	}
	return nil
}

// closeWait is how long Chrome has to close by itself.
const closeWait = 5 * time.Second
