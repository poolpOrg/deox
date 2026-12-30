package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestBuildQuietOnInline builds a program with a default argument and an
// @inline function, which the checker and the source mark @inline, on
// both backends, at -g and in release: the build prints nothing on its
// standard error. The LLVM backend's C entry of such a function was
// written noinline and always_inline at once, and gcc warned of it into
// the build's output, with a note on a clang-only flag after it (#2234).
func TestBuildQuietOnInline(t *testing.T) {
	dir := t.TempDir()
	src := "@inline\nfn twice(n: int) -> int => n * 2\n\nfn run(n: int = 7) -> int => n\n\nfn main() {\n    println(f\"{twice(run())}\")\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "p.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	backends := [][]string{{"-backend=c"}}
	if _, err := llvmClang(); err == nil {
		backends = append(backends, []string{"-backend=llvm"})
	}
	for _, b := range backends {
		for _, mode := range [][]string{{"-g"}, {"-O"}} {
			args := append(append(append([]string{"build"}, b...), mode...), "-o", filepath.Join(dir, "p"), "p.dx")
			out, errs, code := cli(t, cache, dir, "", args...)
			if code != 0 || errs != "" {
				t.Errorf("deox %v: exit %d\n%s%s", args, code, out, errs)
			}
		}
	}
}
