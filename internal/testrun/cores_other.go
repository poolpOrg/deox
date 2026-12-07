//go:build !unix

package testrun

// limitCores does nothing where there are no core files to limit.
func limitCores() {}
