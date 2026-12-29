//go:build !unix

package cgen

// faulted reads no signal off unix: syscall has no SIGSEGV on js and
// no WaitStatus on plan9, and windows's WaitStatus never says
// signaled, so no end there reads as a memory fault.
func faulted(err error) bool { return false }
