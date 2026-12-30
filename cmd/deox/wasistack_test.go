package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// wasiDeep recurses without bound through a closure in a shared cell.
const wasiDeep = `struct Cell { f: Option[fn(int) -> int] }

fn main() {
    let c = shared Cell{ f: None }
    let k = c
    c.f = Some(fn(n: int) -> int {
        match k.f {
            Some(g) => return g(n + 1) + 1
            None    => return 0
        }
    })
    match c.f {
        Some(g) => println(f"{g(0)}")
        None    => println("none")
    }
}
`

// TestWasiStackEngine pins what SPEC §6.1 states of WASI (#2254, box
// 2): a recursion without bound exhausts the engine's own call stack
// before the program's check of its stack in linear memory fires, and
// the run ends in the engine's trap, not in deox's "stack overflow"
// panic. Both backends, under wasmtime's default stack. A change that
// makes the check fire first fails here, so that the SPEC's sentence
// and docs/freestanding.md are changed with it. The trap's text is
// wasmtime's and is matched loosely.
func TestWasiStackEngine(t *testing.T) {
	if why := wasmMissing(); why != "" {
		t.Skip(why)
	}
	cache := sharedCache(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "deep.dx")
	if err := os.WriteFile(src, []byte(wasiDeep), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, backend := range []string{"c", "llvm"} {
		bin := filepath.Join(dir, "deep-"+backend+".wasm")
		if out, err := deox(t, cache, nil, "build", "-backend="+backend, "-target", "wasi/wasm32", "-o", bin, src); err != nil {
			t.Fatalf("%s: build: %v\n%s", backend, err, out)
		}
		out, err := exec.Command("wasmtime", "run", bin).CombinedOutput()
		got := strings.ToLower(string(out))
		switch {
		case err == nil:
			t.Errorf("%s: the recursion ended:\n%s", backend, out)
		case strings.Contains(got, "panic: stack overflow"):
			t.Errorf("%s: the program's own check fired before the engine's stack ran out: SPEC §6.1 and docs/freestanding.md say otherwise of WASI; change them with this test:\n%s", backend, out)
		case !strings.Contains(got, "stack") || !(strings.Contains(got, "exhausted") || strings.Contains(got, "overflow")):
			t.Errorf("%s: want the engine's trap for its call stack:\n%s", backend, out)
		}
	}
}
