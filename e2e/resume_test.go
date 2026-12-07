//go:build e2e

package e2e

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestResumeBringsTheLastConversationToTheFront guards what `up --resume`
// does in the VM before the terminal attaches: with no conversation of the
// agent running, the agent takes up its most recent one in a new window;
// with one running, the window of the conversation that ran last is put in
// front and no second agent is started on it.
func TestResumeBringsTheLastConversationToTheFront(t *testing.T) {
	h := newHarness(t)
	upWithAnAgent(t, h)

	if out := h.mustVM("isotty-wake resume claude"); !strings.Contains(out, "started claude --continue in a new window") {
		t.Fatalf("resume with nothing running:\n%s", out)
	}
	h.waitFor("the agent to take up its last conversation", time.Minute, func() bool {
		out, err := h.vm("cat /tmp/agent-started")
		return err == nil && strings.TrimSpace(out) == "--continue"
	})

	// Two conversations running in windows of the session, as the idle
	// hooks record them; the second ran last.
	record := func(session, window string, at int) {
		pid := strings.TrimSpace(h.mustVM("tmux list-panes -t isotty:" + window + " -F '#{pane_pid}'"))
		start := strings.Fields(h.mustVM("cat /proc/" + pid + "/stat | sed 's/.*) //'"))[19]
		h.mustVM(fmt.Sprintf(`printf '{"agent":"claude","session":"%s","state":"idle","pid":%s,"pid_start":"%s","at":%d}' > /var/lib/isotty/idle/claude-%s.json`,
			session, pid, start, at, session))
	}
	h.mustVM("tmux new-window -d -t isotty -n earlier 'exec sleep 3600' && tmux new-window -d -t isotty -n later 'exec sleep 3600' && tmux new-window -t isotty -n other 'exec sleep 3600'")
	record("conv-earlier", "earlier", 100)
	record("conv-later", "later", 200)
	// Another terminal's grouped session, at another window; tmux would
	// take a pane's window to be in it.
	h.mustVM("tmux new-session -d -t isotty -s other-terminal && tmux select-window -t other-terminal:other")
	before := h.mustVM("tmux list-windows -t isotty | wc -l")

	if out := h.mustVM("isotty-wake resume claude"); !strings.Contains(out, "conv-later runs; its window is in front") {
		t.Fatalf("resume with conversations running:\n%s", out)
	}
	if front := strings.TrimSpace(h.mustVM("tmux display-message -p -t isotty '#{window_name}'")); front != "later" {
		t.Fatalf("the window in front is %q, not the conversation that ran last", front)
	}
	if after := h.mustVM("tmux list-windows -t isotty | wc -l"); after != before {
		t.Fatalf("resume opened a window while the conversation runs: %s windows, then %s", strings.TrimSpace(before), strings.TrimSpace(after))
	}
	if out := h.mustVM("cat /tmp/agent-started"); strings.Count(out, "\n") != 1 {
		t.Fatalf("a second agent was started:\n%s", out)
	}
}
