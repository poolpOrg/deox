//go:build !unix

package main

import (
	"os"
	"os/exec"
)

// signaledBy reads no signal off unix, where the exit status is read
// alone: syscall has no SIGABRT on js and no WaitStatus on plan9, and
// windows's WaitStatus never says signaled.
func signaledBy(ee *exec.ExitError) (signaled, aborted bool) { return false, false }

// sendUSR1 has no SIGUSR1 to send off unix, where TestDeadlock skips.
func sendUSR1(p *os.Process) {}

// readsSignals: no end by a signal is read off unix (signaledBy).
const readsSignals = false
