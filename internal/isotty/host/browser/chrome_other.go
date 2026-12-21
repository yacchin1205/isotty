//go:build !windows && !darwin

package browser

import (
	"bufio"
	"os"
	"os/exec"
	"syscall"
)

// start runs the browser with the pipe on the descriptors Chrome reads
// its commands from and writes its answers to, 3 and 4.
func (c *chrome) start(path string, args []string) error {
	commandsRead, commandsWrite, err := os.Pipe()
	if err != nil {
		return err
	}
	answersRead, answersWrite, err := os.Pipe()
	if err != nil {
		commandsRead.Close()
		commandsWrite.Close()
		return err
	}
	cmd := exec.Command(path, args...)
	cmd.ExtraFiles = []*os.File{commandsRead, answersWrite}
	// A group of its own, by which close kills what is left of it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = cmd.Start()
	commandsRead.Close()
	answersWrite.Close()
	if err != nil {
		commandsWrite.Close()
		answersRead.Close()
		return err
	}
	c.process, c.in, c.out, c.outFile = cmd.Process, commandsWrite, bufio.NewReaderSize(answersRead, 1<<16), answersRead
	return nil
}
