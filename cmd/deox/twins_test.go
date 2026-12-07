// The task dump is driven by the runtime's signal machinery, which
// Windows has not.

//go:build unix

package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestTwinsKeepTheirNames: two functions with the same code keep their
// own names in a -profile build's panic trace and task dump. GCC folds
// identical functions at -O2 (-fipa-icf), keeping one body under one
// name, and the trace said main.main or main.left where right
// panicked, the dump main.left for both tasks; a -profile build keeps
// them apart (noFoldFlag). The pieces GCC makes of a function
// (f.part.0) are named as the function.
func TestTwinsKeepTheirNames(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src, err := filepath.Abs("testdata/twins/twins.dx")
	if err != nil {
		t.Fatal(err)
	}
	backends := []string{"c"}
	if _, err := llvmClang(); err == nil {
		backends = append(backends, "llvm")
	}
	for _, backend := range backends {
		t.Run(backend, func(t *testing.T) {
			bin := filepath.Join(dir, "twins-"+backend)
			if o, errs, code := cli(t, cache, dir, "", "build", "-O", "-profile", "-backend="+backend, "-o", bin, src); code != 0 {
				t.Fatalf("deox build: exit %d\n%s%s", code, o, errs)
			}
			out, _ := exec.Command(bin, "panic").CombinedOutput()
			trace := string(out)
			if !strings.Contains(trace, "panic: boom") {
				t.Fatalf("the program did not panic:\n%s", trace)
			}
			if !strings.Contains(trace, "at main.right") || strings.Contains(trace, "at main.left") || strings.Contains(trace, ".part") {
				t.Errorf("right panicked, and the trace does not say so:\n%s", trace)
			}
			out, _ = exec.Command(bin, "dump").CombinedOutput()
			dump := string(out)
			if strings.Count(dump, "main.left") != 1 || strings.Count(dump, "main.right") != 1 {
				t.Errorf("a task waits in left and one in right, and the dump does not name each once:\n%s", dump)
			}
		})
	}
}
