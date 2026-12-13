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
// (deox web -names, for a program that sleeps), whose trace keeps the
// program's main where binaryen would inline it into the runtime's
// task were the DWARF gone before binaryen is done. A page built
// without -names or -g has no name section (wasmbuild's StripNames):
// its panic is said, and its trace gives the functions' indexes.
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
			"web":   {"web", "-backend=" + backend, "-names", "-o", "web-" + backend, "boom.dx"},
			// A page as deox web makes it by default: no name section.
			"bare": {"web", "-backend=" + backend, "-o", "bare-" + backend, "boom.dx"},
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
				if kind == "bare" {
					mod = filepath.Join(dir, "bare-"+backend, "app.wasm")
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
				if kind == "bare" {
					// The panic is said, and the trace gives indexes.
					if _, ok := wasmFuncNames(data); ok {
						t.Errorf("a page built without -names or -g has a name section")
					}
					if !strings.Contains(string(out), "panic: boom") || strings.Contains(string(out), "dxe_main_f_main") {
						t.Errorf("the panic of a page without names:\n%s", out)
					}
					return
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

// TestWasmTraceFolded holds what folding functions alike does to a
// trace (internal/wasmbuild's finish): a page built without -g keeps
// one of two functions whose code is the same, and a panic in either
// is traced under the kept one's name; with -g both are kept, and the
// trace names the one that ran. Nothing else of a program can tell two
// functions apart: a function value cannot be compared, hashed or
// formatted (the checker refuses each).
func TestWasmTraceFolded(t *testing.T) {
	wasmReady(t)
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	if _, err := exec.LookPath("wasmtime"); err != nil {
		t.Skip("no wasmtime")
	}
	cache, dir := t.TempDir(), t.TempDir()
	src := `import "os"
import "time"

// Two functions whose code is the same, kept out of line.
@noinline fn left(n: int, why: string) -> int {
    let mut s = 0
    for i in 0..n { s += i * i }
    if s > 1000 { panic(why) }
    return s
}

@noinline fn right(n: int, why: string) -> int {
    let mut s = 0
    for i in 0..n { s += i * i }
    if s > 1000 { panic(why) }
    return s
}

fn main() {
    time.sleep(time.millisecond)
    let k = os.args().len()
    println(f"{left(k, "a") + left(k + 1, "b") + right(k, "c")}")
    println(f"{right(100, "boom")}")
}
`
	if err := os.WriteFile(filepath.Join(dir, "folded.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, backend := range wasmBackends {
		for _, debug := range []bool{false, true} {
			name := backend
			args := []string{"web", "-backend=" + backend}
			if debug {
				// -g alone, which keeps the name section by itself
				// (wasmbuild's StripNames is off under -g).
				name += "/g"
				args = append(args, "-g")
			} else {
				args = append(args, "-names")
			}
			t.Run(name, func(t *testing.T) {
				site := "site-" + strings.ReplaceAll(name, "/", "-")
				if o, errs, code := cli(t, cache, dir, "", append(args, "-o", site, "folded.dx")...); code != 0 {
					t.Fatalf("deox web: exit %d\n%s%s", code, o, errs)
				}
				mod := filepath.Join(dir, site, "app.wasm")
				data, err := os.ReadFile(mod)
				if err != nil {
					t.Fatal(err)
				}
				sizes, ok := wasmFuncSizes(data)
				if !ok {
					t.Fatal("the module has no name section")
				}
				// The C backend names a function dxe_main_f_left, the LLVM
				// backend's IR ll_dxe_main_f_left or main.left.
				has := func(f string) bool {
					for name := range sizes {
						if strings.HasSuffix(name, "_f_"+f) || name == "main."+f {
							return true
						}
					}
					return false
				}
				kept := 0
				for _, f := range []string{"left", "right"} {
					if has(f) {
						kept++
					}
				}
				if want := map[bool]int{false: 1, true: 2}[debug]; kept != want {
					t.Fatalf("the module keeps %d of left and right, want %d", kept, want)
				}
				out, err := exec.Command("wasmtime", "run", mod).CombinedOutput()
				if err == nil {
					t.Fatalf("the program did not panic under wasmtime:\n%s", out)
				}
				if !strings.Contains(string(out), "panic: boom") {
					t.Errorf("no panic: boom in:\n%s", out)
				}
				traced := "right"
				if !debug && !has(traced) {
					// The kept one's name, whichever binaryen kept.
					traced = "left"
				}
				if !strings.Contains(string(out), "_f_"+traced) && !strings.Contains(string(out), "main."+traced) {
					t.Errorf("the trace does not name %s:\n%s", traced, out)
				}
			})
		}
	}
}
