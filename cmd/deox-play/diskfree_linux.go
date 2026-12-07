package main

import "syscall"

// freeMiB is what an unprivileged user may still write on the
// filesystem that holds dir, in MiB.
func freeMiB(dir string) (int64, bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, false
	}
	return int64(st.Bavail) * st.Bsize / (1 << 20), true
}
