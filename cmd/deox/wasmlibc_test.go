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
// name section, which deox web -names keeps (TestWasmTraceNames), says
// what was linked.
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
	// What the C library's stdio streams bring in, which deox's own
	// output never goes through (dx_host_write), and qsort, which a
	// select's channels were sorted with: about 5 KB gzipped of every
	// page (bench/RESULTS.md, "a page without stdio").
	stdio := []string{"fwrite", "fflush", "fputs", "__stdio_write", "__stdout_write", "__towrite", "__stdio_exit", "__fwritex", "qsort", "__qsort_r"}
	for _, backend := range wasmBackends {
		for name, src := range map[string]string{"hello": "hello.dx", "uipage": ui} {
			t.Run(backend+"/"+name, func(t *testing.T) {
				out := "web-" + backend + "-" + name
				if o, errs, code := cli(t, cache, dir, "", "web", "-backend="+backend, "-names", "-o", out, src); code != 0 {
					t.Fatalf("deox web: exit %d\n%s%s", code, o, errs)
				}
				data, err := os.ReadFile(filepath.Join(dir, out, "app.wasm"))
				if err != nil {
					t.Fatal(err)
				}
				names, ok := wasmFuncNames(data)
				if !ok {
					t.Fatal("the module has no name section: a build with -names keeps one (TestWasmTraceNames)")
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
				var streams []string
				for _, n := range names {
					for _, b := range stdio {
						if n == b {
							streams = append(streams, n)
						}
					}
				}
				if len(streams) > 0 {
					t.Errorf("the page's module links the C library's stdio streams or qsort (%s): a call of fwrite, fflush, fputs or qsort is reachable from the runtime or a package a page links; write through dx_host_write, flush through the weak fflush, and sort by hand (deox_tasks.c, dx_sort_chans)",
						strings.Join(streams, ", "))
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
//
// Set with a page's name section gone (deox web keeps it under -names,
// docs/web-page-size.md), from CI's figures on main's full run
// 49765295416 (4816e79e2) times 1.01, rounded up to the hundred, as a
// browser downloads the two-module site of #1810: the uibench page
// 109,712 (110,900), todo's module 131,947 (133,300), and the same for a
// browser with JSPI, with app.jspi.wasm in place of app.wasm, 71,352
// (72,100) and 76,696 (77,500). The uibench pages' again from #1932's
// run 50734444808, its host with only the WASI functions the modules
// import: 107,630 (108,800) and 69,295 (70,000); the modules alone did
// not change. And from #2121's ready run 52276077015, the collection's
// pad that drains a panicked collection's members: 108,749 (109,900)
// and 70,059 (70,800) (bench/RESULTS.md, 2026-12-28). All four from
// #2270's ready run 52668044167, the collection's walks through a list
// where the stack is low (#2264): 109,878 (111,000), 133,624 (135,000),
// 70,864 (71,600) and 77,755 (78,600) (bench/RESULTS.md, 2026-12-30).
// All four from #2396's ready run 52826740119, a page's large frames
// measured and split (#2358): 110,459 (111,600), 134,777 (136,200),
// 71,378 (72,100) and 78,695 (79,500) (bench/RESULTS.md, 2026-12-30).
const (
	uibenchPageBudget     = 111600
	todoModuleBudget      = 136200
	uibenchJSPIPageBudget = 72100
	todoJSPIModuleBudget  = 79500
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
	// Each page is built as deox web builds it, with both modules, and
	// measured as a browser downloads it: the site without the module
	// the host does not pick, or that module alone (deox_host.js,
	// runPicked).
	built := map[string]string{}
	for _, c := range []struct {
		name, src string
		budget    int
		module    bool
		skip      string // the module a browser of this kind does not load
	}{
		{"the std/ui benchmark's page", "testdata/uibench", uibenchPageBudget, false, "app.jspi.wasm"},
		{"examples/todo's module", "../../examples/todo", todoModuleBudget, true, "app.jspi.wasm"},
		{"the std/ui benchmark's page with JSPI", "testdata/uibench", uibenchJSPIPageBudget, false, "app.wasm"},
		{"examples/todo's module with JSPI", "../../examples/todo", todoJSPIModuleBudget, true, "app.wasm"},
	} {
		src, err := filepath.Abs(c.src)
		if err != nil {
			t.Fatal(err)
		}
		out, ok := built[c.src]
		if !ok {
			out = filepath.Join(dir, filepath.Base(c.src))
			if o, errs, code := cli(t, cache, dir, "", "web", "-o", out, src); code != 0 {
				t.Fatalf("deox web %s: exit %d\n%s%s", c.src, code, o, errs)
			}
			built[c.src] = out
		}
		// What the browser downloads, copied apart: the site, or the
		// module, without the other module.
		measured := filepath.Join(dir, "measured-"+strings.ReplaceAll(c.name, " ", "-"))
		keep := func(rel string) bool {
			if rel == c.skip {
				return false
			}
			return !c.module || rel == "app.wasm" || rel == "app.jspi.wasm"
		}
		err = filepath.WalkDir(out, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(out, p)
			if !keep(filepath.ToSlash(rel)) {
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			to := filepath.Join(measured, rel)
			if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
				return err
			}
			return os.WriteFile(to, b, 0o644)
		})
		if err != nil {
			t.Fatal(err)
		}
		_, gz := siteSize(t, measured)
		t.Logf("%s: %d bytes gzipped, budget %d", c.name, gz, c.budget)
		if gz > c.budget {
			t.Errorf("%s is %d bytes gzipped, over its budget of %d: a page grew: say why in bench/RESULTS.md and raise the budget in the same PR (wasmlibc_test.go)", c.name, gz, c.budget)
		}
	}
}

// The most code, in bytes of the module's code section, that the
// instances made for one child component's message type may come to
// on testdata/uinested's page: every function whose name carries the
// type, std/ui's element functions, el, map's walk from the child's
// messages to its parent's, and List's clone, drop and iteration of
// its nodes and attributes. Each is what that type cost in CI when the
// budget was set, plus about one percent (docs/web-page-size.md,
// "a child component's message type"); CI's toolchain builds these
// about three percent larger than a recent clang, as for
// TestWebPageBudget, and the budget is CI's. A page pays it once per
// component type it has; the run loop and the diff are not in it,
// since they are made once, for the page's own messages.
//
// What a name cannot show: a closure is named by its number
// (dxc_fn12), not by the instance it was written in, so one made in a
// generic function instantiated for a child type, as map's lift of an
// input's handler is, and its environment's drop (dxc_env12_drop),
// count for no type here. uinestedCodeBudget, on the module's whole
// code, is what holds them: a change that moves a type's code into
// closures lowers its figure here and not the module's.
//
// Set from CI's figures on #1481 (functions alike folded): CounterMsg
// 29,685 (30,000) and TeamMsg 42,463 (42,900).
var childTypeBudget = map[string]int{
	"CounterMsg": 30000,
	"TeamMsg":    42900,
}

// The most code the uinested module may have, closures and code shared
// by every type included: CI's figure when the budget was set, 355,032
// bytes on #1538 (the C library's stdio and qsort gone), plus about
// one percent; and 360,267 bytes on #2396's ready run 52826740119, a
// page's large frames measured and split (#2358): 363,900.
const uinestedCodeBudget = 363900

// TestUIChildTypeBudget holds the code a child component's message
// type costs a page to its budget, so that a component is not paid for
// twice without anyone deciding it.
func TestUIChildTypeBudget(t *testing.T) {
	wasmReady(t)
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	cache, dir := t.TempDir(), t.TempDir()
	src, err := filepath.Abs(filepath.Join("testdata", "uinested"))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "uinested")
	if o, errs, code := cli(t, cache, dir, "", "web", "-names", "-o", out, src); code != 0 {
		t.Fatalf("deox web: exit %d\n%s%s", code, o, errs)
	}
	data, err := os.ReadFile(filepath.Join(out, "app.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	sizes, ok := wasmFuncSizes(data)
	if !ok {
		t.Fatal("the module has no name section: a build with -names keeps one (TestWasmTraceNames)")
	}
	total := 0
	for _, n := range sizes {
		total += n
	}
	t.Logf("the module's code: %d bytes in %d functions, budget %d", total, len(sizes), uinestedCodeBudget)
	if total > uinestedCodeBudget {
		t.Errorf("the uinested module has %d bytes of code, over its budget of %d: a page with child components grew, perhaps in closures, which no type's figure counts; say why in docs/web-page-size.md and raise the budget in the same PR (wasmlibc_test.go)", total, uinestedCodeBudget)
	}
	for _, ty := range []string{"CounterMsg", "TeamMsg", "Msg"} {
		sum, count := 0, 0
		for name, n := range sizes {
			if carriesType(name, ty) {
				sum += n
				count++
			}
		}
		budget, child := childTypeBudget[ty]
		if !child {
			t.Logf("the page's own messages, %s: %d bytes in %d functions", ty, sum, count)
			continue
		}
		t.Logf("child type %s: %d bytes in %d functions, budget %d", ty, sum, count, budget)
		if count == 0 {
			t.Errorf("no function is named for %s: the instances' names changed, and the test no longer measures", ty)
		}
		if sum > budget {
			t.Errorf("the instances made for %s are %d bytes of code, over its budget of %d: a child component's message type costs a page more; say why in docs/web-page-size.md and raise the budget in the same PR (wasmlibc_test.go)", ty, sum, budget)
		}
	}
}

// carriesType reports whether an instance's symbol names the type ty
// among its type arguments: dxf_ui_el__CounterMsg,
// dxf_ui_map_node__CounterMsg_TeamMsg, dxh_drop_ui_Node_CounterMsg.
// The arguments follow the name, joined by '_', so ty must be a whole
// part of it.
func carriesType(name, ty string) bool {
	for _, part := range strings.Split(name, "_") {
		if part == ty {
			return true
		}
	}
	return false
}

// wasmFuncSizes reads the size of every named function's body in the
// code section, by the names of the name section, or false when the
// module has none. Imported functions have no body and are left out.
func wasmFuncSizes(b []byte) (map[string]int, bool) {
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
	imported := 0
	bodies := map[int]int{}
	var names map[int]string
	for i := 8; i < len(b); {
		id := b[i]
		size, at := uleb(i + 1)
		end := at + size
		if end > len(b) {
			return nil, false
		}
		switch id {
		case 2: // imports: a function's index comes before every body's
			n, k := uleb(at)
			for c := 0; c < n && k < end; c++ {
				l, k2 := uleb(k)
				k = k2 + l
				l, k2 = uleb(k)
				k = k2 + l
				kind := b[k]
				k++
				switch kind {
				case 0: // a function: its type
					_, k = uleb(k)
					imported++
				case 1: // a table: its element type and limits
					k++
					flags, k2 := uleb(k)
					_, k = uleb(k2)
					if flags&1 != 0 {
						_, k = uleb(k)
					}
				case 2: // a memory: its limits
					flags, k2 := uleb(k)
					_, k = uleb(k2)
					if flags&1 != 0 {
						_, k = uleb(k)
					}
				case 3: // a global: its type and mutability
					k += 2
				default:
					return nil, false
				}
			}
		case 10: // code
			n, k := uleb(at)
			for c := 0; c < n && k < end; c++ {
				s, k2 := uleb(k)
				bodies[imported+c] = s
				k = k2 + s
			}
		case 0:
			n, j := uleb(at)
			if j+n <= end && string(b[j:j+n]) == "name" {
				for k := j + n; k < end; {
					sub := b[k]
					sz, p := uleb(k + 1)
					if sub == 1 {
						names = map[int]string{}
						count, q := uleb(p)
						for c := 0; c < count && q < p+sz; c++ {
							var idx, l int
							idx, q = uleb(q)
							l, q = uleb(q)
							names[idx] = string(b[q : q+l])
							q += l
						}
					}
					k = p + sz
				}
			}
		}
		i = end
	}
	if names == nil {
		return nil, false
	}
	sizes := map[string]int{}
	for idx, n := range bodies {
		if name, ok := names[idx]; ok {
			sizes[name] += n
		}
	}
	return sizes, true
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
