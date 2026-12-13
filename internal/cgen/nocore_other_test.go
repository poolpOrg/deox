//go:build !unix

package cgen

// noCoreDumps has nothing to do where no core files are written.
func noCoreDumps() {}
