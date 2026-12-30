package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestDeepCollectWasi: a collection walks a chain of three hundred
// thousand nodes, linked through closures that capture the node
// before, through an interface value or through a generic instance,
// without recursing one level a node (#2264). Under wasmtime the walk exhausted
// the engine's call stack while the chain was being built, on both
// backends: what a program's stack in linear memory does not show. The
// native twins are testdata/cycledrop's deepfield.dx and deepenv.dx.
func TestDeepCollectWasi(t *testing.T) {
	if testing.Short() {
		t.Skip("builds for wasi")
	}
	wasmReady(t)
	std, _ := filepath.Abs("../../std")
	progs := []struct{ file, out string }{
		{"deepcollect.dx", "head 299999\ndropped\n"},
		// syntax's probes: through an interface value, and a generic
		// instance.
		{"deepcollect_iface.dx", "built\ndropped\n"},
		{"deepcollect_generic.dx", "built\ndropped\n"},
		// gpu's: six garbage rings, which the threshold's collections
		// walk whole through collect_white and the members' drops; one
		// thread and a fixed threshold, so the order is the same each run.
		{"deepcollect_ring.dx", strings.Repeat("drop 0\n", 5) + "done\ndrop 0\n"},
	}
	for _, backend := range wasmBackends {
		for _, p := range progs {
			t.Run(backend+"/"+p.file, func(t *testing.T) {
				src, _ := filepath.Abs(filepath.Join("testdata", p.file))
				mod := filepath.Join(t.TempDir(), "prog.wasm")
				build := exec.Command(driver(t), "build", "-backend="+backend, "-target", "wasi/wasm32", "-o", mod, src)
				build.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std)
				if out, err := build.CombinedOutput(); err != nil {
					t.Fatalf("build: %v\n%s", err, out)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, "wasmtime", "run", mod)
				var stdout, stderr strings.Builder
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				err := cmd.Run()
				if err != nil || stdout.String() != p.out {
					t.Errorf("wasmtime: %v, stdout %q, want %q\n%s", err, stdout.String(), p.out, lastLines(stderr.String(), 12))
				}
			})
		}
	}
}

// lastLines is the end of s, n lines at most: a trap's backtrace is
// as long as the recursion was.
func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
