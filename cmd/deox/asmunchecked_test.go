package main

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestAsmUnchecked builds testdata/asmunchecked.dx under both backends
// and runs it twice (#2447). sym(f.unchecked) names the entry of an
// @export @nopanic function that calls its body without checking that
// its bound is there: in a task with about 2 KiB of room left, less than
// the function's bound but more than its frame, a function written in
// assembly calls it through that entry and gets its result. Through
// its usual entry, sym(f), the same call is a stack overflow.
func TestAsmUnchecked(t *testing.T) {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skipf("a function written in assembly is compiled for amd64 and arm64, not %s", runtime.GOARCH)
	}
	if runtime.GOOS == "windows" {
		t.Skip("the program's assembly reads its arguments where the System V convention puts them")
	}
	t.Parallel()
	cache, dir := sharedCache(t), t.TempDir()
	for _, backend := range []string{"c", "llvm"} {
		bin := filepath.Join(dir, "unchecked-"+backend)
		if out, err := deox(t, cache, nil, "build", "-backend="+backend, "-o", bin, "testdata/asmunchecked.dx"); err != nil {
			t.Fatalf("build (%s backend): %v\n%s", backend, err, out)
		}
		cmd := exec.Command(bin)
		cmd.Dir = dir // a core, if one is written, not in the package
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "\nresult 41\n") {
			t.Errorf("%s backend, through sym(bounded.unchecked): %v\n%s\nwant the result, 41", backend, err, out)
		}
		cmd = exec.Command(bin, "checked")
		cmd.Dir = dir
		out, err = cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "panic: stack overflow") {
			t.Errorf("%s backend, through sym(bounded): %v\n%s\nwant a stack overflow: the usual entry checks the bound", backend, err, out)
		}
	}
}
