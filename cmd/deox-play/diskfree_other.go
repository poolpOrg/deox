//go:build !linux

package main

// freeMiB is not known away from Linux, where the service is deployed:
// /api/health then says nothing of the disk.
func freeMiB(dir string) (int64, bool) { return 0, false }
