//go:build unix

package main

import "syscall"

// noCoreDumps sets this process's soft limit on core files to one
// byte, which the programs the tests run inherit: one, not zero, since
// where the kernel pipes cores to a program (core_pattern "|...", as
// systemd-coredump is set up on the local CI runners' host) it ignores
// the limit but for exactly 1, which tells it to write no core. With 0,
// every program that panics on purpose started systemd-coredump: about
// 4,000 a hour on 2026-12-07, two of the host's cores busy. Where cores
// go to a file, 1 byte is too small for one, as 0 was. Some of them crash on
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
	lim.Cur = 1
	_ = syscall.Setrlimit(syscall.RLIMIT_CORE, &lim)
}
