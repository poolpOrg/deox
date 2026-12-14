package testrun

import (
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// TestOptLevel reads the level each (backend, mode) pair builds the test
// binary at: a release test is -O2 on both backends, as a release build
// is, so that CI's release runs test the code a release build ships; a
// fast one is the C backend's fast level and -O1 on LLVM; -bench and -ct
// time or measure the program, at -O2 in either mode.
func TestOptLevel(t *testing.T) {
	t.Setenv("DEOX_MODE", "")
	for _, c := range []struct {
		backend, mode string
		bench, ct     bool
		want          string
	}{
		{"", "fast", false, false, target.FastLevel},
		{"c", "fast", false, false, target.FastLevel},
		{"c", "release", false, false, "-O2"},
		{"llvm", "fast", false, false, "-O1"},
		{"llvm", "release", false, false, "-O2"},
		{"c", "fast", true, false, "-O2"},
		{"llvm", "fast", true, false, "-O2"},
		{"c", "fast", false, true, "-O2"},
		{"llvm", "fast", false, true, "-O2"},
	} {
		got := optLevel(Options{Backend: c.backend, Mode: c.mode, Bench: c.bench, CT: c.ct})
		if got != c.want {
			t.Errorf("backend %q, mode %s, bench %v, ct %v: %s, want %s", c.backend, c.mode, c.bench, c.ct, got, c.want)
		}
	}
	// $DEOX_MODE=release is the release mode.
	t.Setenv("DEOX_MODE", "release")
	if got := optLevel(Options{Backend: "llvm"}); got != "-O2" {
		t.Errorf("DEOX_MODE=release on llvm: %s, want -O2", got)
	}
}
