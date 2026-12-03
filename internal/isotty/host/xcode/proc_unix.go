//go:build !windows

package xcode

import (
	"os/exec"
	"syscall"
)

// ownGroup puts the command in a process group of its own and stops the
// whole group when the request ends: xcodebuild leaves test runners,
// simulators' helpers and compilers behind it, which would go on without
// it.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
