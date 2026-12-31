package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestDebugBuildKeepsRelativePaths: a relative path in $DEOX_CFLAGS is
// the user's, read from the directory deox is run from, in a debug
// build too (#2420). A debug build compiles its units, and since #2419
// its runtime and gdb's script, in directories of the cache, so the C
// compiler read the path from there: -include rel.h, and a header found
// only through -I inc, beside the user and not in the cache. Each row
// is a build from that directory, with -g and without, the build
// without it the control: its compiles run where the user stands. On
// main the -g builds failed, "compiling the runtime failed" at
// "fatal error: rel.h: No such file or directory", which names no
// directory. On the LLVM backend the C unit's bitcode must be built
// too, as a bitcode compile that fails leaves the unit to cc with no
// word (TestDebugFlagsKeepRelativePaths).
func TestDebugBuildKeepsRelativePaths(t *testing.T) {
	t.Parallel()
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	prog, err := filepath.Abs("testdata/debug.dx")
	if err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		name, cflags string
	}{
		{"include", "-include rel.h"},
		{"I", "-I inc -include only.h"},
	}
	for _, backend := range []string{"c", "llvm"} {
		for _, r := range rows {
			for _, g := range []bool{true, false} {
				mode := "g"
				if !g {
					mode = "plain"
				}
				t.Run(backend+"/"+r.name+"/"+mode, func(t *testing.T) {
					t.Parallel()
					if backend == "llvm" {
						if _, err := llvmClang(); err != nil {
							t.Skipf("no clang for the LLVM backend: %v", err)
						}
					}
					root := t.TempDir()
					if err := os.MkdirAll(filepath.Join(root, "inc"), 0o755); err != nil {
						t.Fatal(err)
					}
					for name, text := range map[string]string{"rel.h": "#define DX_TEST_REL 1\n", "inc/only.h": "#define DX_TEST_ONLY 1\n"} {
						if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
							t.Fatal(err)
						}
					}
					args := []string{"build", "-backend=" + backend, "-o", filepath.Join(root, "prog"), prog}
					if g {
						args = append([]string{"build", "-g"}, args[1:]...)
					}
					cmd := exec.Command(driver(t), args...)
					cmd.Dir = root
					cmd.Env = append(os.Environ(), "DEOX_CACHE="+filepath.Join(root, "cache"), "DEOX_STD="+std, "DEOX_CFLAGS="+r.cflags)
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("deox %v with DEOX_CFLAGS=%q, run from %s: %v\n%s", args[:len(args)-3], r.cflags, root, err, out)
					}
					if bc, _ := filepath.Glob(filepath.Join(root, "cache", "obj", "*.bc")); backend == "llvm" && len(bc) == 0 {
						t.Errorf("DEOX_CFLAGS=%q: the C unit's bitcode was not built, so its compile did not find the header the flags name, relative to %s", r.cflags, root)
					}
					if out, err := exec.Command(filepath.Join(root, "prog")).CombinedOutput(); err != nil {
						t.Errorf("the program built: %v\n%s", err, out)
					}
				})
			}
		}
	}
}
