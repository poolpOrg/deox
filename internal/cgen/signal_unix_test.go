//go:build unix

package cgen

import (
	"errors"
	"os/exec"
	"syscall"
)

// faulted reports whether err is a program's end by a memory fault,
// SIGSEGV or SIGBUS: what a read past a PROT_NONE page must do, and not
// another failure (a missing library, an exit before the read).
func faulted(err error) bool {
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		return false
	}
	ws, ok := ee.Sys().(syscall.WaitStatus)
	return ok && ws.Signaled() && (ws.Signal() == syscall.SIGSEGV || ws.Signal() == syscall.SIGBUS)
}
