//go:build !unix

package testrun

import "os/exec"

// abortedBy: no SIGABRT ends a process off unix (diedOf, #2197).
func abortedBy(ee *exec.ExitError) bool { return false }

// limitCores does nothing where there are no core files to limit.
func limitCores() {}
