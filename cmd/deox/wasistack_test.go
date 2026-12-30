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

// wasiBig calls, in a task, a function whose local is larger than the
// task's stack, and uses it, so that the frame is made.
const wasiBig = `import "task"

fn big(k: int) -> int {
    let mut a = [307200]u8{}
    let mut i = 0
    while i < 307200 {
        a[i] = u8.truncate(i + k)
        i += 4096
    }
    let mut s = 0
    i = k
    while i < 307200 {
        s += a[i] as int
        i += 8192
    }
    return s
}

fn main() {
    println("start")
    let res = chan int(1)
    let g = task.group()
    g.start(fn() { res <- big(3) })
    println(f"{<-res or -1}")
    g.wait()
}
`

// TestWasiStackFrame: a frame larger than a task's stack ends in
// deox's "stack overflow" panic on WASI too (#2358): the build measures
// each frame of the program's C and IR and splits one over half the
// margin, so the wrapper checks the whole frame against the task
// stack's limit before it exists; a task's stack is linear memory
// beside the heap. Both backends. The main stack is the first thing in
// linear memory (--stack-first), with a limit of 0 that checks nothing:
// a frame past it wraps below address 0 and the engine traps on the
// access, before anything else is written.
func TestWasiStackFrame(t *testing.T) {
	if why := wasmMissing(); why != "" {
		t.Skip(why)
	}
	cache := sharedCache(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "big.dx")
	if err := os.WriteFile(src, []byte(wasiBig), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, backend := range []string{"c", "llvm"} {
		bin := filepath.Join(dir, "big-"+backend+".wasm")
		if out, err := deox(t, cache, nil, "build", "-backend="+backend, "-target", "wasi/wasm32", "-o", bin, src); err != nil {
			t.Fatalf("%s: build: %v\n%s", backend, err, out)
		}
		out, err := exec.Command("wasmtime", "run", bin).CombinedOutput()
		if err == nil || !strings.HasPrefix(string(out), "start\n") || !strings.Contains(string(out), "panic: stack overflow") {
			t.Errorf("%s: %v, want start and the overflow's panic:\n%s", backend, err, out)
		}
	}
}
