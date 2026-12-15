//go:build darwin || linux

package interactive

import (
	"bytes"
	"io"
	"os"
	"sync"
	"testing"
	"time"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// What is typed while the process runs goes to it; what is typed once it
// has ended is left unread, for whoever reads the terminal next: the
// human's shell, when isotty exits.
func TestForwardStdinLeavesWhatIsTypedAfterTheProcessEnded(t *testing.T) {
	stdin, keys, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	defer keys.Close()
	stopped, stop, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stopped.Close()

	var terminal lockedBuffer
	forwarded := make(chan struct{})
	go func() {
		defer close(forwarded)
		forwardStdin(stdin, &terminal, stopped)
	}()
	if _, err := keys.Write([]byte("during")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for terminal.String() != "during" {
		if time.Now().After(deadline) {
			t.Fatalf("the terminal got %q", terminal.String())
		}
		time.Sleep(10 * time.Millisecond)
	}

	stop.Close()
	select {
	case <-forwarded:
	case <-time.After(5 * time.Second):
		t.Fatal("the forwarder went on after the process ended")
	}
	if _, err := keys.Write([]byte("isotty down\n")); err != nil {
		t.Fatal(err)
	}
	keys.Close()
	left, err := io.ReadAll(stdin)
	if err != nil {
		t.Fatal(err)
	}
	if string(left) != "isotty down\n" || terminal.String() != "during" {
		t.Fatalf("left on stdin: %q, sent to the terminal: %q", left, terminal.String())
	}
}
