package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestWasmReadsLetWritersRun: on wasi/wasm32 the tasks share one thread,
// and a call that would block in a hosted build, a file's read or
// write, lets the other tasks run first, so a task that loops on reads
// does not starve the one that writes (docs/freestanding.md, #2374).
// testdata/wasireadwrite.dx starts the reader first: it reads a file
// that says "wait" until it says "go", which the writer, started second,
// writes. Its line says the reader read more than once, so it ran
// before the writer and the writer ran between its reads. A read that
// did not hand the thread on would loop for ever, which the timeout
// ends. Under both backends, as the scheduler's park differs.
func TestWasmReadsLetWritersRun(t *testing.T) {
	wasmReady(t)
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	src, _ := filepath.Abs("testdata/wasireadwrite.dx")
	const want = "the writer wrote go\nthe reader saw the writer's go: true\n"
	for _, backend := range wasmBackends {
		t.Run(backend, func(t *testing.T) {
			cache, dir := t.TempDir(), t.TempDir()
			mod := filepath.Join(dir, "readwrite.wasm")
			if out, errs, code := cli(t, cache, dir, "", "build", "-backend="+backend, "-target", "wasi/wasm32", "-o", mod, src); code != 0 {
				t.Fatalf("deox build -target wasi/wasm32: exit %d\n%s%s", code, out, errs)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			got, err := exec.CommandContext(ctx, "wasmtime", "run", "--dir="+dir+"::.", mod).CombinedOutput()
			if ctx.Err() != nil {
				t.Fatalf("under wasmtime the reader still looped after a minute: it starved the writer\n%s", got)
			}
			if err != nil || string(got) != want {
				t.Errorf("under wasmtime: %v\n%s\nwant:\n%s", err, got, want)
			}
		})
	}
}
