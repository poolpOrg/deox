// Package wasmbuild compiles and links a WebAssembly module for
// wasi/wasm32: the program's unit and the freestanding runtime compiled
// freestanding, the host of runtime/deox_wasi.c against wasi-libc, and
// the three linked by clang (docs/freestanding.md). `deox build` and
// `deox test` both build through it.
package wasmbuild

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/framesplit"
	"github.com/poolpOrg/deox/internal/target"
)

// Options says what to build.
type Options struct {
	C       string   // the program's unit, from cgen
	LL      string   // the LLVM backend's IR unit beside C, or empty
	Out     string   // the module to write
	Clang   string   // the compiler, after $DEOX_WASM_CLANG; clang when both are empty
	Sysroot string   // wasi-libc's; Sysroot() when empty
	CFlags  []string // more flags for every unit ($DEOX_CFLAGS)
	Debug   bool     // -O0 -g rather than -O2
	Page    bool     // for a web page (deox web): a program that sleeps gets the scheduler
	JSPI    bool     // deox web -jspi: tasks park through the page's JSPI, with no Asyncify
	// StripNames cuts the name section from the finished module: a
	// page's, which keeps it under -g or -names (docs/web-page-size.md).
	StripNames bool
}

// Sysroot is where wasi-libc is found when nothing names it: named by
// $WASI_SYSROOT, or a system's package, or the wasi-sdk's. Empty when
// there is none.
func Sysroot() string {
	for _, dir := range []string{os.Getenv("WASI_SYSROOT"), "/usr/share/wasi-sysroot", "/opt/wasi-sdk/share/wasi-sysroot", "/usr/local/share/wasi-sysroot"} {
		if dir == "" {
			continue
		}
		if st, err := os.Stat(filepath.Join(dir, "include")); err == nil && st.IsDir() {
			return dir
		}
	}
	return ""
}

// Build writes the module.
func Build(o Options) error {
	if err := build(o); err != nil {
		return err
	}
	if !o.StripNames {
		return nil
	}
	data, err := os.ReadFile(o.Out)
	if err != nil {
		return err
	}
	cut, err := stripNames(data)
	if err != nil {
		return err
	}
	return os.WriteFile(o.Out, cut, 0o755)
}

// stripNames is the module without its name section, the custom
// section "name" that gives a trace its functions' names, and with
// every other section as it was: nothing is optimised again, so the
// code is the code that had the names (an optimisation without them
// inlines differently, and a module built so was larger on the LLVM
// backend, docs/web-page-size.md).
func stripNames(data []byte) ([]byte, error) {
	bad := fmt.Errorf("the module is not WebAssembly that can be read")
	if len(data) < 8 || string(data[:4]) != "\x00asm" {
		return nil, bad
	}
	out := append([]byte{}, data[:8]...)
	for p := 8; p < len(data); {
		start := p
		id := data[p]
		n, k := uvarint(data[p+1:])
		if k == 0 {
			return nil, bad
		}
		body := p + 1 + k
		end := body + int(n)
		if n > uint64(len(data)) || end > len(data) {
			return nil, bad
		}
		p = end
		if id == 0 {
			l, k := uvarint(data[body:end])
			if k == 0 || body+k+int(l) > end {
				return nil, bad
			}
			if string(data[body+k:body+k+int(l)]) == "name" {
				continue
			}
		}
		out = append(out, data[start:end]...)
	}
	return out, nil
}

// uvarint reads an unsigned LEB128 number of at most 32 bits, and the
// bytes it took; 0 bytes when there is none.
func uvarint(b []byte) (uint64, int) {
	var v uint64
	for i := 0; i < len(b) && i < 5; i++ {
		v |= uint64(b[i]&0x7f) << (7 * i)
		if b[i] < 0x80 {
			return v, i + 1
		}
	}
	return 0, 0
}

func build(o Options) error {
	t := target.Target{OS: "wasi", Arch: "wasm32"}
	// $DEOX_WASM_CLANG names the compiler for this target alone: the
	// sysroot is built for one LLVM, whose wasm-ld it may need (a newer
	// wasi-libc links symbols only a newer wasm-ld defines), and that
	// need not be the clang the LLVM backend uses.
	clang := os.Getenv("DEOX_WASM_CLANG")
	if clang == "" {
		clang = o.Clang
	}
	if clang == "" {
		clang = "clang"
	}
	root := o.Sysroot
	if root == "" {
		root = Sysroot()
	}
	if root == "" {
		return fmt.Errorf("no wasi-libc for %s: name its sysroot with -sysroot or $WASI_SYSROOT (a wasi-libc package, or the wasi-sdk's share/wasi-sysroot)", t)
	}
	tmp, err := os.MkdirTemp("", "deox-wasm-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	h, rt := cgen.FreestandingRuntime()
	for name, content := range map[string]string{"deox.h": h, "deox_rt.c": rt, "prog.c": o.C, "host.c": cgen.WasiHost()} {
		if err := os.WriteFile(filepath.Join(tmp, name), []byte(content), 0o644); err != nil {
			return err
		}
	}
	level := "-O2"
	if o.Debug {
		level = "-O0"
	}
	base := []string{"--target=" + t.Triple(), "--sysroot=" + root, "-std=gnu11", level, "-I", tmp, "-Wno-unused", "-Wno-parentheses-equality"}
	if o.Debug {
		base = append(base, "-g")
	}
	base = append(base, t.CFlags()...)
	base = append(base, o.CFlags...)
	compile := func(src, obj string, free bool, extra ...string) error {
		args := append([]string{}, base...)
		if free {
			// The program and the runtime see no C library, as for none.
			args = append(args, "-ffreestanding", "-fno-builtin")
		}
		args = append(append(args, extra...), "-c", filepath.Join(tmp, src), "-o", filepath.Join(tmp, obj))
		if out, err := exec.Command(clang, args...).CombinedOutput(); err != nil {
			return fmt.Errorf("compiling %s for %s failed:\n%s", src, t, out)
		}
		return nil
	}
	// Every frame measured: a function whose frame is over half the
	// margin split, its check made before its frame exists, and the
	// runtime's frames within that half (#2358, internal/framesplit), as
	// for none: a task's stack is linear memory beside the heap.
	margin := framesplit.FreeMargin(base)
	// One value for every flag the compile passes, which the object's
	// name and the memo of splits are keyed by too: a flag added to the
	// command is in the key (#2418). The rest is where the files are.
	// -fstack-usage on base: the runtime's compile below reads its
	// report too (CheckObject).
	base = append(base, "-fstack-usage")
	cflags := append(append([]string{}, base...), "-ffreestanding", "-fno-builtin")
	measured, out, err := framesplit.Measure(func(text string) string {
		return framesplit.ObjectName(tmp, "prog", clang, cflags, text)
	}, framesplit.WriteTo(filepath.Join(tmp, "prog.c")), o.C, margin, framesplit.Compiler{CC: clang, Args: cflags, Target: t.String()}, func(obj, _ string) (string, error) {
		args := append(append([]string{}, cflags...), "-c", filepath.Join(tmp, "prog.c"), "-o", obj)
		b, err := exec.Command(clang, args...).CombinedOutput()
		return string(b), err
	}, framesplit.SplitC)
	if err != nil {
		return fmt.Errorf("compiling prog.c for %s failed:\n%s", t, out)
	}
	if err := compile("deox_rt.c", "deox_rt.o", true); err != nil {
		return err
	}
	if err := framesplit.CheckObject(filepath.Join(tmp, "deox_rt.o"), margin/2); err != nil {
		return fmt.Errorf("compiling deox_rt.c for %s: %v", t, err)
	}
	objs := []string{measured, filepath.Join(tmp, "deox_rt.o")}
	if o.LL != "" {
		// The IR unit, which names no target: clang's is wasm32's.
		args := append([]string{"--target=" + t.Triple(), level, "-Wno-override-module", "-fstack-usage"}, t.ArchFlags()...)
		if o.Debug {
			args = append(args, "-g")
		}
		src := filepath.Join(tmp, "prog.ll")
		irObj, out, err := framesplit.Measure(func(text string) string {
			return framesplit.ObjectName(tmp, "prog_ll", clang, args, text)
		}, framesplit.WriteTo(src), o.LL, margin, framesplit.Compiler{CC: clang, Args: args, Target: t.String()}, func(obj, _ string) (string, error) {
			b, err := exec.Command(clang, append(append([]string{}, args...), "-c", src, "-o", obj)...).CombinedOutput()
			return string(b), err
		}, func(text string, fns map[string]int64) (string, map[string]int64, error) {
			return framesplit.SplitIR(text, fns, "i32", margin, true)
		})
		if err != nil {
			return fmt.Errorf("compiling the IR unit for %s failed:\n%s", t, out)
		}
		objs = append(objs, irObj)
	}
	// The host twice: without tasks, for a program that has none, which
	// then needs no Asyncify and no binaryen; and with them, for one
	// that has tasks or waits on the page (a wait on a promise, std/web's
	// fetch among them, parks its task, and only the host with tasks
	// defines it).
	if err := compile("host.c", "host_plain.o", false, "-DDX_WASM_NO_TASKS=1"); err != nil {
		return err
	}
	var tasksFlags []string
	if o.JSPI {
		tasksFlags = append(tasksFlags, "-DDX_WASM_JSPI=1")
	}
	if err := compile("host.c", "host_tasks.o", false, tasksFlags...); err != nil {
		return err
	}
	// An 8 MiB stack, as the other systems give, at the bottom of
	// memory, below the data, where the prologue's check guards it.
	// clang would run binaryen's wasm-opt itself when it finds it, which
	// drops the names Asyncify is told about: it is run here instead.
	// clang runs it only for a link given -O, which this one is not, and
	// says so with --no-wasm-opt since clang 19; clang 18 refuses the
	// flag, and needs none.
	// strip drops the debug information at the link: in a build that is
	// not -g, the program and the runtime are compiled without it, so
	// the only DWARF is the C library's, where its package was built
	// with it (Arch's wasi-libc is), 178 KB of a page's 704
	// (bench/RESULTS.md, a std/ui page). The names stay, for traces. A
	// module that goes through binaryen keeps it until binaryen is done
	// (asyncify): with no DWARF binaryen inlines more, and a page's
	// trace then lost the program's main to the runtime's task, for 3
	// KB gzipped.
	link := func(host, out string, strip bool) ([]byte, error) {
		args := []string{"--target=" + t.Triple(), "--sysroot=" + root}
		if takesNoWasmOpt(clang) {
			args = append(args, "--no-wasm-opt")
		}
		args = append(args, "-o", out)
		args = append(append(args, objs...), filepath.Join(tmp, host),
			"-Wl,-z,stack-size=8388608", "-Wl,--stack-first", "-lwasi-emulated-getpid")
		if strip {
			args = append(args, "-Wl,--strip-debug")
		}
		return exec.Command(clang, args...).CombinedOutput()
	}
	// A page cannot block: a program for one that sleeps, even with no
	// tasks, is linked with the scheduler, whose idle is the page's
	// (docs/web-event-loop.md). One that waits on a promise already is,
	// since only the host with tasks defines the wait.
	plain := filepath.Join(tmp, "plain.wasm")
	if _, err := link("host_plain.o", plain, !o.Debug); err == nil {
		data, err := os.ReadFile(plain)
		if err != nil {
			return err
		}
		sleeps, err := importsFunc(data, "wasi_snapshot_preview1", "poll_oneoff")
		if err != nil {
			return err
		}
		if !o.Page || !sleeps {
			return os.WriteFile(o.Out, data, 0o755)
		}
	}
	linked := filepath.Join(tmp, "linked.wasm")
	if out, err := link("host_tasks.o", linked, false); err != nil {
		return fmt.Errorf("linking for %s failed:\n%s", t, out)
	}
	if o.JSPI {
		return optimise(linked, o.Out, o.Debug)
	}
	return asyncify(linked, o.Out, tmp, o.Debug)
}

// optimise is asyncify's last step alone, for a -jspi build, whose
// tasks the page's engine suspends (JSPI) where Asyncify would unwind
// them: the module keeps dx.park as an import, the page's, which is how
// a page knows the module is one (deox_host.js). Asyncify was 30 to 45
// percent of a page's module, gzipped (docs/web-page-size.md).
func optimise(in, out string, debug bool) error {
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		return fmt.Errorf("a -jspi build is optimised by binaryen's wasm-opt, and there is none")
	}
	return finish(in, out, debug)
}

// asyncify makes a module whose tasks park (it imports dx.park) one a
// WASI runtime runs: binaryen's Asyncify instruments what can reach the
// park, the scheduler excepted, then the park's module is merged in and
// the whole optimised. The names are kept, for wasmtime's traces; the
// DWARF only in a build with -g, as the link keeps it (Build).
func asyncify(in, out, tmp string, debug bool) error {
	for _, tool := range []string{"wasm-opt", "wasm-as", "wasm-merge"} {
		if _, err := exec.LookPath(tool); err != nil {
			return fmt.Errorf("the program has tasks, which WebAssembly runs through binaryen's Asyncify, and there is no %s (binaryen)", tool)
		}
	}
	async := filepath.Join(tmp, "async.wasm")
	if o, err := exec.Command("wasm-opt", "-g", "--asyncify", "--pass-arg=asyncify-imports@dx.park",
		"--pass-arg=asyncify-removelist@dx_wasm_schedule,dx_web_start,dx_web_resume,dx_web_settle,main,__main_argc_argv,__original_main,_start",
		in, "-o", async).CombinedOutput(); err != nil {
		return fmt.Errorf("asyncify failed:\n%s", o)
	}
	wat, park := filepath.Join(tmp, "park.wat"), filepath.Join(tmp, "park.wasm")
	if err := os.WriteFile(wat, []byte(cgen.WasmPark()), 0o644); err != nil {
		return err
	}
	if o, err := exec.Command("wasm-as", wat, "-o", park).CombinedOutput(); err != nil {
		return fmt.Errorf("assembling the park failed:\n%s", o)
	}
	merged := filepath.Join(tmp, "merged.wasm")
	if o, err := exec.Command("wasm-merge", "-g", async, "prog", park, "dx", "-o", merged).CombinedOutput(); err != nil {
		return fmt.Errorf("merging the park failed:\n%s", o)
	}
	return finish(merged, out, debug)
}

// finish optimises the module whole, Asyncify's or -jspi's: -O2, and,
// except under -g, the folding of functions alike (binaryen's
// --duplicate-function-elimination). A generic function's instances
// whose types do not change its code are such functions, as are a
// tree's list helpers: folded, a page is about 1% smaller gzipped
// (bench/RESULTS.md, docs/web-page-size.md). A folded
// function keeps one of its names, which a trace then shows for the
// others; a build with -g keeps every function, for its traces. A
// wasm-opt without the pass builds the module unfolded.
func finish(in, out string, debug bool) error {
	opt := []string{"-g", "-O2"}
	if debug {
		return wasmOpt(opt, in, out)
	}
	opt = append(opt, "--strip-dwarf")
	// Folded after -O2, and not optimised again: a second -O2 inlines
	// the program's main into the runtime's task, and a trace loses the
	// program's names (TestWasmTraceNames).
	err := wasmOpt(append(opt, foldPass), in, out)
	// A wasm-opt that does not know the pass says so, naming it; any
	// other failure, a crash inside the pass among them, is the build's.
	if err != nil && strings.Contains(err.Error(), "Unknown option") && strings.Contains(err.Error(), foldPass) {
		return wasmOpt(opt, in, out)
	}
	return err
}

// foldPass is binaryen's pass that folds functions alike (finish).
const foldPass = "--duplicate-function-elimination"

func wasmOpt(opt []string, in, out string) error {
	if o, err := exec.Command("wasm-opt", append(append([]string{}, opt...), in, "-o", out)...).CombinedOutput(); err != nil {
		return fmt.Errorf("optimising failed:\n%s", o)
	}
	return nil
}

var (
	noWasmOptMu sync.Mutex
	noWasmOpt   = map[string]bool{}
)

// takesNoWasmOpt reports whether a clang knows --no-wasm-opt, asked
// once per compiler.
func takesNoWasmOpt(clang string) bool {
	noWasmOptMu.Lock()
	defer noWasmOptMu.Unlock()
	if v, ok := noWasmOpt[clang]; ok {
		return v
	}
	v := exec.Command(clang, "--no-wasm-opt", "--version").Run() == nil
	noWasmOpt[clang] = v
	return v
}

// importsFunc reports whether a module imports the function mod.name,
// from its import section.
func importsFunc(data []byte, mod, name string) (bool, error) {
	found := false
	err := funcImports(data, func(m, f string) bool {
		found = m == mod && f == name
		return !found
	})
	return found, err
}

// ImportedModules is the set of modules a module imports a function
// of: deox web copies a page the JavaScript modules it loads, and the
// host loads one when the program imports a function of it.
func ImportedModules(data []byte) (map[string]bool, error) {
	mods := map[string]bool{}
	err := funcImports(data, func(m, _ string) bool {
		mods[m] = true
		return true
	})
	return mods, err
}

// ImportedFuncs is the set of functions a module imports of mod: deox
// web writes a page's host with only the WASI functions its modules
// import (cgen.WebHostOnly).
func ImportedFuncs(data []byte, mod string) (map[string]bool, error) {
	names := map[string]bool{}
	err := funcImports(data, func(m, f string) bool {
		if m == mod {
			names[f] = true
		}
		return true
	})
	return names, err
}

// funcImports calls visit with the module and the name of each function
// a module imports, from its import section, until visit says false.
func funcImports(data []byte, visit func(mod, name string) bool) error {
	bad := fmt.Errorf("the linked module is not WebAssembly that can be read")
	if len(data) < 8 || string(data[:4]) != "\x00asm" {
		return bad
	}
	p := data[8:]
	uleb := func() (uint32, bool) {
		var v uint32
		for shift := 0; shift < 35 && len(p) > 0; shift += 7 {
			b := p[0]
			p = p[1:]
			v |= uint32(b&0x7f) << shift
			if b < 0x80 {
				return v, true
			}
		}
		return 0, false
	}
	str := func() (string, bool) {
		n, ok := uleb()
		if !ok || int(n) > len(p) {
			return "", false
		}
		s := string(p[:n])
		p = p[n:]
		return s, true
	}
	limits := func() bool {
		if len(p) == 0 {
			return false
		}
		flags := p[0]
		p = p[1:]
		if _, ok := uleb(); !ok {
			return false
		}
		if flags&1 != 0 {
			_, ok := uleb()
			return ok
		}
		return true
	}
	for len(p) > 0 {
		id := p[0]
		p = p[1:]
		size, ok := uleb()
		if !ok || int(size) > len(p) {
			return bad
		}
		if id != 2 {
			p = p[size:]
			continue
		}
		p = p[:size]
		count, ok := uleb()
		if !ok {
			return bad
		}
		for i := uint32(0); i < count; i++ {
			m, ok1 := str()
			f, ok2 := str()
			if !ok1 || !ok2 || len(p) == 0 {
				return bad
			}
			kind := p[0]
			p = p[1:]
			if kind == 0 && !visit(m, f) {
				return nil
			}
			// What follows the kind: a function's type index, a table's
			// element type and limits, a memory's limits, a global's
			// type and mutability, a tag's attribute and type.
			switch kind {
			case 0:
				_, ok = uleb()
			case 1:
				if len(p) == 0 {
					return bad
				}
				p = p[1:]
				ok = limits()
			case 2:
				ok = limits()
			case 3:
				if len(p) < 2 {
					return bad
				}
				p = p[2:]
			case 4:
				if len(p) == 0 {
					return bad
				}
				p = p[1:]
				_, ok = uleb()
			default:
				return bad
			}
			if !ok {
				return bad
			}
		}
		return nil
	}
	return nil
}
