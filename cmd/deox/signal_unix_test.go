//go:build unix

package main

import (
	"os"
	"os/exec"
	"syscall"
)

// signaledBy reports whether a signal ended the program, and whether
// that signal was SIGABRT, as a panic's is (allocRun, siteRun).
func signaledBy(ee *exec.ExitError) (signaled, aborted bool) {
	ws, ok := ee.Sys().(syscall.WaitStatus)
	if !ok || !ws.Signaled() {
		return false, false
	}
	return true, ws.Signal() == syscall.SIGABRT
}

// sendUSR1 sends p SIGUSR1 (TestDeadlock's signal case).
func sendUSR1(p *os.Process) { _ = p.Signal(syscall.SIGUSR1) }

// readsSignals: an end by a signal is read here (signaledBy).
const readsSignals = true
