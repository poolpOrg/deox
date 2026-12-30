package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// wasiPanicOrder are programs whose panic runs a destructor: once
// quietly, and once with the destructor panicking too.
var wasiPanicOrder = map[string]string{
	"drop": `struct Res { name: string }
fn (r: own Res) drop() => eprintln(f"drop {r.name}")
fn main() {
    let r = Res{ name: "r" }
    println(r.name)
    panic("first")
}
`,
	"droppanics": `struct Res { name: string }
fn (r: own Res) drop() {
    eprintln(f"drop {r.name}")
    panic("second")
}
fn main() {
    let r = Res{ name: "r" }
    println(r.name)
    panic("first")
}
`,
}

// panicLines are what a run said of its panic and its drops, in order:
// the lines that start "panic: " or "drop ", which a trace, and the
// engine's report of the trap, do not.
func panicLines(out string) string {
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "panic: ") || strings.HasPrefix(l, "drop ") {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "\n")
}

// TestWasiPanicFirst: under wasmtime a panic's message is said before
// any destructor runs, as a native build says it, and one a destructor
// raises while it runs is said after it, not in its place (SPEC §7.6;
// #2254, box 1). Before, the freestanding runtime handed the message to
// the host after the cleanups, so it came after the drops' output, and
// a drop's panic took the first's place. Both backends, each held to
// the native C build's lines.
func TestWasiPanicFirst(t *testing.T) {
	if why := wasmMissing(); why != "" {
		t.Skip(why)
	}
	cache := sharedCache(t)
	dir := t.TempDir()
	for name, text := range wasiPanicOrder {
		src := filepath.Join(dir, name+".dx")
		if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		native := filepath.Join(dir, name)
		if out, err := deox(t, cache, nil, "build", "-o", native, src); err != nil {
			t.Fatalf("%s: native build: %v\n%s", name, err, out)
		}
		out, _ := exec.Command(native).CombinedOutput()
		want := panicLines(string(out))
		if !strings.HasPrefix(want, "panic: first\ndrop r") {
			t.Fatalf("%s: the native build said:\n%s", name, out)
		}
		for _, backend := range []string{"c", "llvm"} {
			bin := filepath.Join(dir, name+"-"+backend+".wasm")
			if out, err := deox(t, cache, nil, "build", "-backend="+backend, "-target", "wasi/wasm32", "-o", bin, src); err != nil {
				t.Fatalf("%s, %s: build: %v\n%s", name, backend, err, out)
			}
			out, err := exec.Command("wasmtime", "run", bin).CombinedOutput()
			if err == nil {
				t.Errorf("%s, %s: the run did not fail:\n%s", name, backend, out)
			}
			if got := panicLines(string(out)); got != want {
				t.Errorf("%s, %s: under wasmtime the panic and drop lines are\n%s\nwant, as natively,\n%s", name, backend, got, want)
			}
		}
	}
}
