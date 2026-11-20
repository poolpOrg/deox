package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// buildFile runs `aljuna build` on a file of testdata with the given
// flags and environment and returns the executable.
func buildFile(t *testing.T, cache, name string, env []string, flags ...string) string {
	t.Helper()
	src, err := filepath.Abs(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), strings.TrimSuffix(name, ".aj"))
	args := append([]string{"build"}, flags...)
	args = append(args, "-o", bin, src)
	cmd := exec.Command(driver(t), args...)
	cmd.Env = append(append(os.Environ(), "ALJUNA_CACHE="+cache, "ALJUNA_STD="+std), env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("aljuna %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return bin
}

// TestErrnoSurvivesFree: the runtime frees its copy of a path after the
// system call that took it, and free may change errno. A free that
// always does is preloaded, and every call on a path that is not there
// must still report that, not what free left behind.
func TestErrnoSurvivesFree(t *testing.T) {
	if runtime.GOOS != "linux" || isMusl(t) {
		t.Skip("the preloaded free is written against glibc")
	}
	bin := buildFile(t, sharedCache(t), "errno.aj", nil)
	dir := t.TempDir()
	shim := filepath.Join(dir, "clobber.c")
	// ENOSPC is what no call below can fail with.
	const src = "#include <errno.h>\n#include <stdlib.h>\nextern void __libc_free(void *);\nvoid free(void *p) { __libc_free(p); errno = ENOSPC; }\n"
	if err := os.WriteFile(shim, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(dir, "clobber.so")
	if out, err := exec.Command("cc", "-shared", "-fPIC", "-o", lib, shim).CombinedOutput(); err != nil {
		t.Skipf("cannot build the preloaded library: %v\n%s", err, out)
	}
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(), "LD_PRELOAD="+lib)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 9 {
		t.Fatalf("got %d lines, want 9:\n%s", len(lines), out)
	}
	for _, l := range lines {
		if !strings.HasSuffix(l, ": not found") {
			t.Errorf("%q: want \"not found\"", l)
		}
	}
}
