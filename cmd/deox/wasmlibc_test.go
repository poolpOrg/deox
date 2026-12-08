package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestWasmPageNoPrintf: a page's module links none of the C library's
// formatted I/O. One snprintf in the runtime's scheduler (#1141) linked
// printf_core, vfprintf and what they call into every page, 10 KB of
// the std/ui benchmark page's 128 KB gzipped (bench/RESULTS.md); the
// runtime writes its messages by hand where a page links them. The
// name section, which a build without -g keeps for traces
// (TestWasmTraceNames), says what was linked.
func TestWasmPageNoPrintf(t *testing.T) {
	wasmReady(t)
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	cache, dir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.dx"), []byte("fn main() {\n    println(\"hello\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ui, err := filepath.Abs("testdata/uipage")
	if err != nil {
		t.Fatal(err)
	}
	// What formatted I/O, in or out, brings in, and the scanner under
	// strtoull and its kin (3.7 KB, for seeds a page never has):
	// wasi-libc's names.
	banned := []string{"printf_core", "vfprintf", "vsnprintf", "snprintf", "fprintf", "vfscanf", "sscanf", "strtod", "pop_arg", "__intscan"}
	for _, backend := range wasmBackends {
		for name, src := range map[string]string{"hello": "hello.dx", "uipage": ui} {
			t.Run(backend+"/"+name, func(t *testing.T) {
				out := "web-" + backend + "-" + name
				if o, errs, code := cli(t, cache, dir, "", "web", "-backend="+backend, "-o", out, src); code != 0 {
					t.Fatalf("deox web: exit %d\n%s%s", code, o, errs)
				}
				data, err := os.ReadFile(filepath.Join(dir, out, "app.wasm"))
				if err != nil {
					t.Fatal(err)
				}
				names, ok := wasmFuncNames(data)
				if !ok {
					t.Fatal("the module has no name section: a build without -g keeps one (TestWasmTraceNames)")
				}
				if len(names) < 10 {
					t.Fatalf("the name section names %d functions: not read right", len(names))
				}
				var found []string
				for _, n := range names {
					for _, b := range banned {
						if n == b {
							found = append(found, n)
						}
					}
				}
				if len(found) > 0 {
					t.Errorf("the page's module links the C library's formatted I/O (%s): a printf-like call (snprintf, fprintf, sscanf, strtod, strtoull) is reachable from the runtime or a package a page links; write the message, or parse the number, by hand there",
						strings.Join(found, ", "))
				}
			})
		}
	}
}

// The most a page may weigh, gzipped as a server sends it: the std/ui
// benchmark's page whole (siteSize) and examples/todo's module. Each is
// what the page weighed in CI when the budget was set, plus about one
// percent (bench/RESULTS.md, "a page's budget"). CI's toolchain is
// clang 20.1.2 (Ubuntu's), wasi-sdk 26's sysroot and binaryen 130; a
// machine with another clang or wasi-libc builds pages about two
// percent larger or smaller, and the budget is CI's, where the test is
// held. A page that grows past one fails TestWebPageBudget; the change
// that grew it says why in bench/RESULTS.md and raises the number
// here, so that every growth is a decision someone wrote down.
const (
	uibenchPageBudget = 122300
	todoModuleBudget  = 144700
)

// TestWebPageBudget holds a page's size to its budget. A snprintf
// grew every page by 10 KB (#1141) and an overflow list by 3 KB (#1209)
// before anyone measured either.
func TestWebPageBudget(t *testing.T) {
	wasmReady(t)
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	cache, dir := t.TempDir(), t.TempDir()
	for _, c := range []struct {
		name, src string
		budget    int
		module    bool
	}{
		{"the std/ui benchmark's page", "testdata/uibench", uibenchPageBudget, false},
		{"examples/todo's module", "../../examples/todo", todoModuleBudget, true},
	} {
		src, err := filepath.Abs(c.src)
		if err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(dir, filepath.Base(c.src))
		if o, errs, code := cli(t, cache, dir, "", "web", "-o", out, src); code != 0 {
			t.Fatalf("deox web %s: exit %d\n%s%s", c.src, code, o, errs)
		}
		measured := out
		if c.module {
			measured = filepath.Join(dir, "module")
			if err := os.MkdirAll(measured, 0o755); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(filepath.Join(out, "app.wasm"))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(measured, "app.wasm"), b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		_, gz := siteSize(t, measured)
		t.Logf("%s: %d bytes gzipped, budget %d", c.name, gz, c.budget)
		if gz > c.budget {
			t.Errorf("%s is %d bytes gzipped, over its budget of %d: a page grew: say why in bench/RESULTS.md and raise the budget in the same PR (wasmlibc_test.go)", c.name, gz, c.budget)
		}
	}
}

// wasmFuncNames reads the function names of a module's name section
// (subsection 1), or false when it has none.
func wasmFuncNames(b []byte) ([]string, bool) {
	if len(b) < 8 || string(b[:4]) != "\x00asm" {
		return nil, false
	}
	uleb := func(i int) (int, int) {
		r, s := 0, 0
		for i < len(b) {
			x := b[i]
			i++
			r |= int(x&0x7f) << s
			s += 7
			if x < 0x80 {
				break
			}
		}
		return r, i
	}
	for i := 8; i < len(b); {
		id := b[i]
		size, at := uleb(i + 1)
		end := at + size
		if end > len(b) {
			return nil, false
		}
		if id == 0 {
			n, j := uleb(at)
			if j+n <= end && string(b[j:j+n]) == "name" {
				for k := j + n; k < end; {
					sub := b[k]
					sz, p := uleb(k + 1)
					if sub == 1 {
						count, q := uleb(p)
						var names []string
						for c := 0; c < count && q < p+sz; c++ {
							_, q = uleb(q)
							l, r := uleb(q)
							names = append(names, string(b[r:r+l]))
							q = r + l
						}
						return names, true
					}
					k = p + sz
				}
			}
		}
		i = end
	}
	return nil, false
}
