package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestWasmTraceNames: a module built without -g carries no debug
// information, which is the C library's where its package has it
// (bench/RESULTS.md, a std/ui page), and a panic's trace under
// wasmtime still names the program's functions: the name section is
// kept. Both kinds of module: one linked with no scheduler (deox build
// for wasi/wasm32) and one a page's scheduler and Asyncify go through
// (deox web, for a program that sleeps), whose trace keeps the
// program's main where binaryen would inline it into the runtime's
// task were the DWARF gone before binaryen is done.
func TestWasmTraceNames(t *testing.T) {
	wasmReady(t)
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	if _, err := exec.LookPath("wasmtime"); err != nil {
		t.Skip("no wasmtime")
	}
	cache, dir := t.TempDir(), t.TempDir()
	src := `import "time"

fn deepest(n: int) -> int {
    if n > 2 { panic("boom") }
    return n
}

fn middle(n: int) -> int => deepest(n + 1) + 1

fn main() {
    time.sleep(time.millisecond)
    println(f"{middle(2)}")
}
`
	if err := os.WriteFile(filepath.Join(dir, "boom.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, backend := range wasmBackends {
		builds := map[string][]string{
			"build": {"build", "-backend=" + backend, "-target", "wasi/wasm32", "-o", "boom-" + backend + ".wasm", "boom.dx"},
			"web":   {"web", "-backend=" + backend, "-o", "web-" + backend, "boom.dx"},
		}
		for kind, args := range builds {
			t.Run(backend+"/"+kind, func(t *testing.T) {
				if o, errs, code := cli(t, cache, dir, "", args...); code != 0 {
					t.Fatalf("deox %s: exit %d\n%s%s", strings.Join(args, " "), code, o, errs)
				}
				mod := filepath.Join(dir, "boom-"+backend+".wasm")
				if kind == "web" {
					mod = filepath.Join(dir, "web-"+backend, "app.wasm")
				}
				data, err := os.ReadFile(mod)
				if err != nil {
					t.Fatal(err)
				}
				if bytes.Contains(data, []byte(".debug_info")) || bytes.Contains(data, []byte(".debug_line")) {
					t.Errorf("%s carries DWARF, built without -g", mod)
				}
				out, err := exec.Command("wasmtime", "run", mod).CombinedOutput()
				if err == nil {
					t.Fatalf("the program did not panic under wasmtime:\n%s", out)
				}
				for _, name := range []string{"panic: boom", "dx_panic", "dxe_main_f_main"} {
					if !strings.Contains(string(out), name) {
						t.Errorf("the panic's trace has no %s:\n%s", name, out)
					}
				}
			})
		}
	}
}
