package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestForgedTagTraps: a value no arm of an exhaustive match matches, a
// tag forged by unsafe code, stops the program on both backends. The
// C backend ends the arms with __builtin_trap; the LLVM backend's
// unreachable let the program run an arm (it printed "code 3"), and now
// calls llvm.trap first.
func TestForgedTagTraps(t *testing.T) {
	src, err := filepath.Abs("testdata/forgedtag.dx")
	if err != nil {
		t.Fatal(err)
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	backends := []string{"c"}
	if _, err := llvmClang(); err == nil {
		backends = append(backends, "llvm")
	}
	for _, backend := range backends {
		bin := filepath.Join(t.TempDir(), "prog")
		build := exec.Command(driver(t), "build", "-backend="+backend, "-o", bin, src)
		build.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std)
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("%s: build: %v\n%s", backend, err, out)
		}
		out, err := exec.Command(bin).CombinedOutput()
		if err == nil || strings.Contains(string(out), "code ") {
			t.Errorf("%s: the forged tag did not stop the program (exit %v):\n%s", backend, err, out)
		}
	}
}
