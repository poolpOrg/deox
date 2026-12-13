package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestWasmSelectWide runs a select far wider than any the tree writes
// (the largest has five arms) under WebAssembly's runtime, whose select
// sorts its channels by insertion (deox_tasks.c, dx_sort_chans): 64
// receives, and a 65th on the channel of the sixth, which the sort puts
// beside it to be taken once. Each round fills one channel; the select
// must take that channel's arm, either of the two for the shared one.
func TestWasmSelectWide(t *testing.T) {
	wasmReady(t)
	if _, err := exec.LookPath("wasmtime"); err != nil {
		t.Skip("no wasmtime")
	}
	const n = 64
	var b strings.Builder
	b.WriteString("fn main() {\n    let mut cs = [chan int][]\n")
	fmt.Fprintf(&b, "    for _ in 0..%d { cs.push(chan int(1)) }\n", n)
	fmt.Fprintf(&b, "    let mut wrong = 0\n    for k in 0..%d {\n        cs[k] <- k\n        let mut got = -1\n        select {\n", n)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "            x = <-cs[%d] => { if x == Some(k) { got = %d } }\n", i, i)
	}
	b.WriteString("            y = <-cs[5] => { if y == Some(k) { got = 5 } }\n")
	b.WriteString("        }\n        if got != k { wrong += 1 }\n    }\n")
	fmt.Fprintf(&b, "    println(f\"%d rounds, wrong {wrong}\")\n}\n", n)
	cache, dir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "wide.dx"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("%d rounds, wrong 0\n", n)
	for _, backend := range wasmBackends {
		t.Run(backend, func(t *testing.T) {
			mod := "wide-" + backend + ".wasm"
			if o, errs, code := cli(t, cache, dir, "", "build", "-backend="+backend, "-target", "wasi/wasm32", "-o", mod, "wide.dx"); code != 0 {
				t.Fatalf("deox build: exit %d\n%s%s", code, o, errs)
			}
			out, err := exec.Command("wasmtime", "run", filepath.Join(dir, mod)).CombinedOutput()
			if err != nil || string(out) != want {
				t.Errorf("wasmtime: %v\n%s\nwant %q", err, out, want)
			}
		})
	}
}
