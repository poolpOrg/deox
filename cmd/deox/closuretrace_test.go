package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// closureTraces are programs whose panic's trace runs through closures:
// one called once, and one in a shared cell that calls itself three
// deep.
var closureTraces = map[string]string{
	"plain": `fn main() {
    let f = fn(n: int) -> int {
        if n > 0 {
            panic("inside")
        }
        return n
    }
    println(f"{f(1)}")
}
`,
	"again": `struct Cell { f: Option[fn(int) -> int] }

fn main() {
    let c = shared Cell{ f: None }
    let k = c
    c.f = Some(fn(n: int) -> int {
        if n >= 3 {
            panic("deep")
        }
        match k.f {
            Some(g) => return g(n + 1)
            None    => return 0
        }
    })
    match c.f {
        Some(g) => println(f"{g(0)}")
        None    => println("none")
    }
}
`,
}

// traceLines are the frames of a panic's trace, its "  at" and "  ..."
// lines.
func traceLines(out string) []string {
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "  at ") || strings.HasPrefix(l, "  ... ") {
			lines = append(lines, l)
		}
	}
	return lines
}

// TestClosureTraceOnce: with -g a panic's trace names a closure once a
// call under the LLVM backend, as under the C one: the same frames. The
// LLVM backend's C entry of a closure, dxc_c<n>, stands above its body,
// dxc_fnll<n>, and was a second, bare `at <closure>` line; the trace
// folds it as the task dump does since #2192, and a closure that calls
// itself is still a line a call (#2230).
func TestClosureTraceOnce(t *testing.T) {
	if _, err := llvmClang(); err != nil {
		t.Skip("no clang for the LLVM backend")
	}
	cache := sharedCache(t)
	dir := t.TempDir()
	for name, text := range closureTraces {
		src := filepath.Join(dir, name+".dx")
		if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		traces := map[string][]string{}
		for _, backend := range []string{"c", "llvm"} {
			bin := filepath.Join(dir, name+"-"+backend)
			if out, err := deox(t, cache, nil, "build", "-g", "-backend="+backend, "-o", bin, src); err != nil {
				t.Fatalf("%s, %s: build: %v\n%s", name, backend, err, out)
			}
			out, err := exec.Command(bin).CombinedOutput()
			if err == nil || !strings.Contains(string(out), "panic: ") {
				t.Fatalf("%s, %s: want a panic, got %v:\n%s", name, backend, err, out)
			}
			traces[backend] = traceLines(string(out))
		}
		c, ll := strings.Join(traces["c"], "\n"), strings.Join(traces["llvm"], "\n")
		if c != ll {
			t.Errorf("%s: the LLVM backend's -g trace is not the C one's:\nC:\n%s\nLLVM:\n%s", name, c, ll)
		}
		if !strings.Contains(c, "  at <closure> (") {
			t.Errorf("%s: no closure with its line in the trace:\n%s", name, c)
		}
	}
}
