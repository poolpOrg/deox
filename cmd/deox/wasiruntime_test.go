package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// wasiCycles makes a cycle of two nodes, lets it go, and collects it,
// counting the live boxes as it goes.
const wasiCycles = `import "runtime"

struct Node { next: Option[shared Node] }

fn make() {
    let a = shared Node{ next: None }
    let b = shared Node{ next: None }
    a.next = Some(b)
    b.next = Some(a)
}

fn main() {
    let before = runtime.live_boxes()
    make()
    println(f"after the cycle: {runtime.live_boxes() - before}")
    runtime.collect_cycles()
    println(f"after collect_cycles: {runtime.live_boxes() - before}")
}
`

// TestWasiRuntime: a wasi program imports "runtime" for collect_cycles
// and live_boxes, which SPEC §2.4 tells it to call, and under wasmtime
// they do what they do natively: the cycle is two boxes, and none once
// collected (#2254, box 3). Before, the package had no file for wasi
// and the import was refused. Both backends.
func TestWasiRuntime(t *testing.T) {
	if why := wasmMissing(); why != "" {
		t.Skip(why)
	}
	cache := sharedCache(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "cycles.dx")
	if err := os.WriteFile(src, []byte(wasiCycles), 0o644); err != nil {
		t.Fatal(err)
	}
	native := filepath.Join(dir, "cycles")
	if out, err := deox(t, cache, nil, "build", "-o", native, src); err != nil {
		t.Fatalf("native build: %v\n%s", err, out)
	}
	want, err := exec.Command(native).CombinedOutput()
	if err != nil || !strings.Contains(string(want), "after the cycle: 2\nafter collect_cycles: 0\n") {
		t.Fatalf("the native build: %v\n%s", err, want)
	}
	for _, backend := range []string{"c", "llvm"} {
		bin := filepath.Join(dir, "cycles-"+backend+".wasm")
		if out, err := deox(t, cache, nil, "build", "-backend="+backend, "-target", "wasi/wasm32", "-o", bin, src); err != nil {
			t.Errorf("%s: build for wasi/wasm32: %v\n%s", backend, err, out)
			continue
		}
		got, err := exec.Command("wasmtime", "run", bin).CombinedOutput()
		if err != nil || string(got) != string(want) {
			t.Errorf("%s: under wasmtime: %v\n%s\nwant, as natively:\n%s", backend, err, got, want)
		}
	}
}
