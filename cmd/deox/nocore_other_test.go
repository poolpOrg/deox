//go:build !unix

package main

// noCoreDumps has nothing to do where no core files are written.
func noCoreDumps() {}
