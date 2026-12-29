//go:build unix

package testrun

import (
	"os"
	"os/exec"
	"syscall"
)

// abortedBy reports whether SIGABRT ended the process, by its wait
// status: a panic's abort, whatever the system calls the signal (Linux's
// Go "aborted", darwin's "abort trap"; diedOf, #2197).
func abortedBy(ee *exec.ExitError) bool {
	ws, ok := ee.Sys().(syscall.WaitStatus)
	return ok && ws.Signaled() && ws.Signal() == syscall.SIGABRT
}

// limitCores sets this process's soft limit on core files to one byte,
// which the test binaries it runs inherit, unless $DEOX_TEST_CORES is
// 1. A test binary aborts on every panic, and many tests panic on
// purpose: a suite's run is thousands of aborts. No core is wanted
// from them, but where the kernel's core_pattern is a pipe (systemd's
// collector, on most distributions) the kernel starts the collector
// for each one whatever it then keeps, which was measured at two
// processors' worth of load on a machine running the tests. A limit of
// zero does not stop that: the kernel ignores it for a piped pattern.
// One byte does, and under a pattern that names a file it writes
// nothing either. The hard limit stays, so whoever debugs a crash
// keeps the cores by setting the variable.
func limitCores() {
	if os.Getenv("DEOX_TEST_CORES") == "1" {
		return
	}
	var lim syscall.Rlimit
	if syscall.Getrlimit(syscall.RLIMIT_CORE, &lim) != nil || lim.Max < 1 {
		return
	}
	lim.Cur = 1
	_ = syscall.Setrlimit(syscall.RLIMIT_CORE, &lim)
}
