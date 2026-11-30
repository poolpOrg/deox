//go:build unix

package main

import "syscall"

// noCoreDumps sets this process's soft limit on core files to zero,
// which the programs the tests run inherit. Some of them crash on
// purpose (a binary for a newer CPU than qemu-user is told it has, a
// test of a fault), and qemu-user writes a guest's core as
// qemu_<name>_<date>_<pid>.core in its working directory, which is
// this package's directory in the tree: two of them, with the
// environment of the session that ran the tests in them, were once
// committed. The hard limit stays, so a test that wants a core can
// raise it again.
func noCoreDumps() {
	var lim syscall.Rlimit
	if syscall.Getrlimit(syscall.RLIMIT_CORE, &lim) != nil {
		return
	}
	lim.Cur = 0
	_ = syscall.Setrlimit(syscall.RLIMIT_CORE, &lim)
}
