//go:build !windows

package repl

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// passPipes gives the host the pipe it reads its commands from and the
// one it answers on, as descriptors 3 and 4.
func passPipes(cmd *exec.Cmd, cmds, replies *os.File) error {
	cmd.ExtraFiles = []*os.File{cmds, replies}
	return nil
}

// interruptProcess interrupts the host, which ends it.
func interruptProcess(p *os.Process) { p.Signal(os.Interrupt) }

// signalOf says how the host ended when a signal ended it, for the
// restart line (#2253), "" otherwise and for a panic's SIGABRT, whose
// own text the host has written; err is its wait's.
func signalOf(err error) string {
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		return ""
	}
	ws, ok := ee.Sys().(syscall.WaitStatus)
	if !ok || !ws.Signaled() {
		return ""
	}
	switch sig := ws.Signal(); sig {
	case syscall.SIGABRT:
		return ""
	case syscall.SIGINT:
		return "its process ended by an interrupt"
	default:
		return fmt.Sprintf("its process killed by a signal (%s)", sig)
	}
}
