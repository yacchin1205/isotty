package xcode

import "os/exec"

// ownGroup has nothing to do on Windows, where there is no Xcode to run.
func ownGroup(*exec.Cmd) {}
