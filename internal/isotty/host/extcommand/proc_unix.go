//go:build !windows

package extcommand

import (
	"os/exec"
	"syscall"
)

// ownGroup puts the command in a process group of its own and stops the
// whole group when the VM's side goes away, so that what the command
// started does not go on without it.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
