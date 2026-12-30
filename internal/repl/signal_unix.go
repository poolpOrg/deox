//go:build unix

package repl

import (
	"errors"
	"fmt"
	"os/exec"
	"syscall"
)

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
