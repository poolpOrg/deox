//go:build unix

package main

import (
	"os/exec"
	"syscall"
)

// setProcessGroup puts the command in a process group of its own and
// has the context's cancellation kill the group, so the compiler's
// children (clang, wasm-ld, binaryen) die with it on a timeout rather
// than outliving the request.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
