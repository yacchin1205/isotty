//go:build !windows

package browser

import "syscall"

// kill ends the browser's process group: Chrome, if it still runs, and
// the helpers it started.
func (c *chrome) kill() {
	syscall.Kill(-c.process.Pid, syscall.SIGKILL)
}
