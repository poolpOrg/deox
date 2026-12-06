package main

import (
	"runtime"
	"testing"
)

// TestDefaultJobs: with no -j and no $DEOX_JOBS, a build runs as many
// compilers as GOMAXPROCS, which a container's CPU quota lowers, not as
// many as the machine has processors; -j and $DEOX_JOBS still say
// otherwise, -j first.
func TestDefaultJobs(t *testing.T) {
	oldJobs := jobs
	defer func() { jobs = oldJobs }()
	jobs = 0
	t.Setenv("DEOX_JOBS", "")
	// Not the machine's count, whatever it is.
	n := runtime.NumCPU() + 3
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(n))
	if got := defaultJobs(); got != n {
		t.Errorf("defaultJobs() = %d with GOMAXPROCS %d", got, n)
	}
	if got := compileJobs(); got != n {
		t.Errorf("compileJobs() = %d with GOMAXPROCS %d, no -j and no $DEOX_JOBS", got, n)
	}
	t.Setenv("DEOX_JOBS", "2")
	if got := compileJobs(); got != 2 {
		t.Errorf("compileJobs() = %d with DEOX_JOBS=2", got)
	}
	jobs = 5
	if got := compileJobs(); got != 5 {
		t.Errorf("compileJobs() = %d with -j 5 and DEOX_JOBS=2", got)
	}
}
