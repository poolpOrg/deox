package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/poolpOrg/deox/internal/board"
	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/espimage"
	"github.com/poolpOrg/deox/internal/framesplit"
	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/wasmbuild"
)

// buildFreestanding is `deox build -target none/ARCH`: the program and
// the freestanding runtime (cgen.FreestandingRuntime) compiled with the
// target's flags and nothing of a C library, and joined into one
// relocatable object for the host to link (docs/freestanding.md). The
// object defines dx_start, which the host calls, and leaves undefined
// only the hooks: dx_host_alloc, dx_host_free, dx_host_realloc,
// dx_host_panic and dx_host_write.
func buildFreestanding(name, out string, src []byte, debug bool) {
	info := check(name, src)
	if libs := cgen.Links(info); len(libs) > 0 {
		fmt.Fprintf(os.Stderr, "deox build -target %s: the program links %s, and a freestanding build has no libraries but what its host links in\n", tgt, strings.Join(libs, ", "))
		quit(1)
	}
	var c, ll string
	var err error
	switch {
	case backend == "llvm" && debug:
		c, ll, _, err = cgen.GenerateLLVMDebug(info)
	case backend == "llvm":
		c, ll, err = cgen.GenerateLLVM(info)
	default:
		c, err = cgen.Generate(info)
	}
	if err != nil {
		fatal(err)
	}
	if debug && trimPath {
		// The sources by the names -trimpath gives them, as a hosted
		// build names them (trimMaps): the C's line directives and the
		// IR's files (#2508).
		maps := trimMaps(name)
		c = trimPaths(c, maps)
		if ll != "" {
			ll = trimPaths(ll, maps)
		}
	}
	// The host gives an exported @nopanic function its stack, as an
	// interrupt runs on the one it finds: nothing below it checks, so
	// the host is told how much (docs/effects.md, "Stacks").
	for _, b := range cgen.StackBounds(info) {
		fmt.Fprintf(os.Stderr, "deox: %s is @nopanic and checks no stack: it and its calls use at most %d bytes below its caller\n", b.Symbol, b.Bytes)
	}
	if out == "" {
		abs, _ := filepath.Abs(name)
		ext := ".o"
		if firmware {
			ext = ".elf"
		}
		out = strings.TrimSuffix(filepath.Base(abs), ".dx") + ext
	}
	cc := freestandingCC(tgt)
	tmp, err := os.MkdirTemp("", "deox-free-")
	if err != nil {
		fatal(err)
	}
	defer os.RemoveAll(tmp)
	// Firmware: the object is an intermediate, linked below into out.
	elfOut := ""
	if firmware {
		elfOut, out = out, filepath.Join(tmp, "prog.o")
	}
	h, rt := cgen.FreestandingRuntime()
	files := map[string]string{"deox.h": h, "deox_rt.c": rt, "prog.c": c}
	for fname, content := range files {
		if err := os.WriteFile(filepath.Join(tmp, fname), []byte(content), 0o644); err != nil {
			fatal(err)
		}
	}
	// Only the compiler's own headers: stddef.h and the rest.
	inc, err := exec.Command(cc[0], append(append([]string{}, cc[1:]...), "-print-file-name=include")...).Output()
	if err != nil {
		fatal(fmt.Errorf("%s has no include directory of its own: %v", cc[0], err))
	}
	level := "-O2"
	if debug {
		level = "-O0"
	}
	flags := append(append([]string{}, cc[1:]...), "-std=gnu11", level, "-nostdinc", "-isystem", strings.TrimSpace(string(inc)), "-I", tmp,
		"-Wno-unused", "-Wno-parentheses-equality")
	if debug {
		flags = append(flags, "-g")
	}
	flags = append(flags, tgt.CFlags()...)
	// A section for each function and datum: so that a firmware's link
	// keeps only what the program reaches, and so that every call,
	// a static function's too, has a relocation the interrupt stack's
	// check reads (checkIrqStack, #2447).
	flags = append(flags, "-ffunction-sections", "-fdata-sections")
	flags = append(flags, userCFlags()...)
	flags = append(flags, freeTrimFlags(tmp, debug)...)
	// Every frame measured: a function whose frame is over half the
	// margin split, its check made before its frame exists, and the
	// runtime's frames within that half (#2358, internal/framesplit).
	margin := framesplit.FreeMargin(flags)
	flags = append(flags, "-fstack-usage")
	if freeIsClang(cc) {
		// Each function's frame in the object too, which the interrupt
		// stack's check reads for a function the report leaves out:
		// clang 18 writes no report line for one with no frame (#2478's
		// dispatches). gcc has no such flag, and its report is whole.
		flags = append(flags, "-fstack-size-section")
	}
	var objs []string
	for _, unit := range []string{"prog", "deox_rt"} {
		obj := filepath.Join(tmp, unit+".o")
		args := append([]string{}, flags...)
		if unit == "prog" {
			// The dialect of its inline assembly (cgen.AsmFlags).
			args = append(args, cgen.AsmFlags(tgt, c)...)
			src := filepath.Join(tmp, "prog.c")
			measured, o, err := framesplit.Measure(func(text string) string {
				return framesplit.ObjectName(tmp, "prog", cc[0], args, text)
			}, framesplit.WriteTo(src), c, margin, framesplit.Compiler{CC: cc[0], Args: args, Target: tgt.String()}, func(out, _ string) (string, error) {
				b, err := exec.Command(cc[0], append(append([]string{}, args...), "-c", src, "-o", out)...).CombinedOutput()
				return string(b), err
			}, framesplit.SplitC)
			if err != nil {
				fmt.Fprintf(os.Stderr, "compiling %s for %s failed:\n%s%s", unit, tgt, o, freestandingCCHint([]byte(o)))
				quit(1)
			}
			objs = append(objs, measured)
			continue
		}
		args = append(args, "-c", filepath.Join(tmp, unit+".c"), "-o", obj)
		if o, err := exec.Command(cc[0], args...).CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "compiling %s for %s failed:\n%s%s", unit, tgt, o, freestandingCCHint(o))
			quit(1)
		}
		if err := framesplit.CheckObject(obj, margin/2); err != nil {
			fmt.Fprintf(os.Stderr, "compiling %s for %s: %v\n", unit, tgt, err)
			quit(1)
		}
		objs = append(objs, obj)
	}
	if ll != "" {
		objs = append(objs, freestandingIR(ll, tmp, level, debug, margin))
	}
	if err := checkIrqStack(objs); err != nil {
		fmt.Fprintf(os.Stderr, "deox build -target %s: %v\n", tgt, err)
		quit(1)
	}
	joiner := append(append([]string{cc[0]}, cc[1:]...), "-r", "-nostdlib", "-o", out)
	if len(cc) > 1 && strings.HasPrefix(cc[1], "--target=") {
		// clang for another architecture, which hands the link of an
		// unknown system to the gcc of this one: lld joins objects of
		// any architecture itself.
		joiner = []string{"ld.lld", "-r", "-o", out}
	}
	joiner = append(joiner, objs...)
	if o, err := exec.Command(joiner[0], joiner[1:]...).CombinedOutput(); err != nil {
		// The tool's error as well: one that is not there says nothing.
		fmt.Fprintf(os.Stderr, "joining the objects for %s failed: %v\n%s", tgt, err, o)
		quit(1)
	}
	if firmware {
		linkFirmware(out, elfOut, tmp, level)
		writeImage(elfOut)
	}
}

// writeImage writes the app image of the firmware ELF elfOut beside it,
// as NAME.bin: what the chip's second-stage bootloader loads from flash
// (internal/espimage), as esptool's elf2image writes it.
func writeImage(elfOut string) {
	chip, ok := espimage.Lookup(tgt.Board)
	if !ok {
		return
	}
	img := strings.TrimSuffix(elfOut, filepath.Ext(elfOut)) + ".bin"
	if img == elfOut {
		fatal(fmt.Errorf("-o %s names the image: name the ELF, and the image is written beside it", elfOut))
	}
	data, err := os.ReadFile(elfOut)
	if err != nil {
		fatal(err)
	}
	b, err := espimage.Write(chip, data)
	if err != nil {
		fatal(fmt.Errorf("the app image of %s: %v", elfOut, err))
	}
	if err := writeOutput(img, b, 0o644); err != nil {
		fatal(err)
	}
}

// linkFirmware links obj, a chip's program object, with the chip's board
// host and linker script (internal/board) into the ELF out: firmware
// whose entry the second-stage bootloader jumps to (docs/microcontrollers.md,
// step 4). The compiler's helpers (64-bit division, soft floats) come
// from the bare-metal gcc's libgcc when it is installed; a program that
// needs none links without it.
func linkFirmware(obj, out, tmp, level string) {
	chip, err := board.Lookup(tgt.Board)
	if err != nil {
		fatal(err)
	}
	script, hostC, hostO := filepath.Join(tmp, chip.Name+".ld"), filepath.Join(tmp, "board.c"), filepath.Join(tmp, "board.o")
	if err := os.WriteFile(script, []byte(chip.Script()), 0o644); err != nil {
		fatal(err)
	}
	if err := os.WriteFile(hostC, []byte(chip.Host()), 0o644); err != nil {
		fatal(err)
	}
	cc := freestandingCC(tgt)
	args := append(append(append([]string{}, cc[1:]...), "-std=gnu11", level, "-ffunction-sections", "-fdata-sections"), target.FreestandingFlags(tgt)...)
	args = append(args, "-c", hostC, "-o", hostO)
	if o, err := exec.Command(cc[0], args...).CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "compiling the board host of %s failed:\n%s%s", chip.Name, o, freestandingCCHint(o))
		quit(1)
	}
	link := []string{"ld.lld", "-static", "--gc-sections", "-T", script, "-o", out, hostO, obj}
	libgcc := freestandingLibgcc(tgt)
	if libgcc != "" {
		link = append(link, libgcc)
	}
	if o, err := exec.Command(link[0], link[1:]...).CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "linking the firmware for %s failed: %v\n%s", tgt, err, o)
		if libgcc == "" && strings.Contains(string(o), "undefined symbol: __") {
			fmt.Fprintf(os.Stderr, "the program calls the compiler's helpers, which libgcc has: install the bare-metal gcc for %s (%s)\n", tgt.Arch, freestandingGCC(tgt))
		}
		quit(1)
	}
}

// freestandingGCC is the bare-metal gcc of a freestanding target's
// architecture, whose libgcc has the compiler's helpers, or "".
func freestandingGCC(t target.Target) string {
	return map[string]string{"riscv32": "riscv64-unknown-elf-gcc", "riscv64": "riscv64-unknown-elf-gcc", "arm": "arm-none-eabi-gcc"}[t.Resolve().Arch]
}

// freestandingLibgcc is the bare-metal gcc's libgcc for a freestanding
// target's ISA and ABI, or "" when there is none.
func freestandingLibgcc(t target.Target) string {
	gcc := freestandingGCC(t)
	if gcc == "" {
		return ""
	}
	o, err := exec.Command(gcc, append(target.FreeArchFlags(t), "-print-libgcc-file-name")...).Output()
	if p := strings.TrimSpace(string(o)); err == nil && filepath.IsAbs(p) {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// freeTrimFlags are -trimpath's maps for a freestanding build's
// compiles, which run in tmp, a directory of its own made for the
// build, from the directory deox runs in (#2508): __FILE__ under either
// is named from ".", and so, in a debug build, is the debug
// information's compile directory and file. The directory deox runs in
// first, since the last map that matches wins and tmp may lie under
// it (#2503). None without -trimpath.
func freeTrimFlags(tmp string, debug bool) []string {
	if !trimPath {
		return nil
	}
	var maps []string
	if wd, err := os.Getwd(); err == nil {
		maps = append(maps, wd)
	}
	maps = append(maps, tmp)
	var flags []string
	for _, m := range maps {
		flags = append(flags, "-fmacro-prefix-map="+m+"="+trimmedDebugDir)
		if debug {
			flags = append(flags, "-fdebug-prefix-map="+m+"="+trimmedDebugDir)
		}
	}
	return flags
}

// freestandingIR compiles the LLVM backend's IR unit of a freestanding
// build into tmp and returns its object: by clang for the target's
// triple ($DEOX_CLANG, else clang), whatever compiles the C units, with
// the machine's flags the C units have (target.ArchFlags) and those of
// $DEOX_CFLAGS (a kernel's -mgeneral-regs-only), and a frame pointer in
// every function, as -fno-omit-frame-pointer gives the C units.
func freestandingIR(ll, tmp, level string, debug bool, margin int64) string {
	clang := os.Getenv("DEOX_CLANG")
	if clang == "" {
		clang = "clang"
	}
	args := append([]string{"--target=" + tgt.Triple(), level, "-Wno-override-module"}, tgt.ArchFlags()...)
	for _, f := range userCFlags() {
		if strings.HasPrefix(f, "-m") {
			args = append(args, f)
		}
	}
	if debug {
		args = append(args, "-g")
	}
	args = append(args, freeTrimFlags(tmp, debug)...)
	// As the C units' (checkIrqStack).
	args = append(args, "-ffunction-sections", "-fdata-sections", "-fstack-size-section")
	src := filepath.Join(tmp, "prog.ll")
	// nounwind, as the C units' functions are without exceptions: a
	// panic unwinds by the pad stack, never by tables, and arm's EHABI
	// would otherwise name a personality routine no host links.
	attrs := []string{"nounwind"}
	if tgt.Resolve().Arch == "amd64" {
		// And no red zone, as -mno-red-zone gives the C units: an
		// interrupt's frame is pushed below the stack pointer, where a
		// leaf function would keep its locals. A flag of clang's does not
		// reach IR, whose functions carry it as an attribute (#2479,
		// TestFreeIRNoRedZone).
		attrs = append(attrs, "noredzone")
	}
	text := cgen.FunctionAttrs(cgen.FramePointers(ll), attrs)
	// Measured and split as the C is (#2358).
	args = append(args, "-fstack-usage")
	ip := fmt.Sprintf("i%d", tgt.PointerBits())
	measured, o, err := framesplit.Measure(func(t string) string {
		return framesplit.ObjectName(tmp, "prog_ll", clang, args, t)
	}, framesplit.WriteTo(src), text, margin, framesplit.Compiler{CC: clang, Args: args, Target: tgt.String()}, func(out, _ string) (string, error) {
		b, err := exec.Command(clang, append(append([]string{}, args...), "-c", src, "-o", out)...).CombinedOutput()
		return string(b), err
	}, func(t string, fns map[string]int64) (string, map[string]int64, error) {
		return framesplit.SplitIR(t, fns, ip, margin, true)
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "compiling the IR unit for %s failed:\n%s", tgt, o)
		quit(1)
	}
	return measured
}

// freestandingCCHint is what a freestanding build adds when the C
// compiler refused a flag of target.FreestandingFlags it is too old to
// know: -mno-outline-atomics, an arm64 build's, which gcc has taken since
// 10 and clang since 12 (#1930). Such a compiler stops with an error, not
// a build with the helpers in it, and this says why.
func freestandingCCHint(out []byte) string {
	if bytes.Contains(out, []byte("outline-atomics")) {
		return "deox builds arm64 freestanding code with -mno-outline-atomics, which gcc 10 and clang 12 were the first to take: use a newer compiler, through $CC or $DEOX_CLANG (docs/freestanding.md)\n"
	}
	return ""
}

// freeIsClang says whether cc, a freestanding build's compiler, is
// clang, which takes -fstack-size-section: from its --version, once a
// process.
func freeIsClang(cc []string) bool {
	key := strings.Join(cc, "\x00")
	if v, ok := freeClang[key]; ok {
		return v
	}
	out, _ := exec.Command(cc[0], append(append([]string{}, cc[1:]...), "--version")...).Output()
	v := bytes.Contains(out, []byte("clang"))
	freeClang[key] = v
	return v
}

var freeClang = map[string]bool{}

// freestandingCC is the compiler of a freestanding build: $CC when it is
// set, the system's when the target is this machine's architecture,
// which gcc and clang both build freestanding code for, else clang for
// the target's triple ($DEOX_CLANG, else clang).
func freestandingCC(t target.Target) []string {
	if cc := os.Getenv("CC"); cc != "" {
		return []string{cc}
	}
	if t.Resolve().Arch == target.Host().Arch {
		return []string{target.HostCC(target.OnPath)}
	}
	clang := os.Getenv("DEOX_CLANG")
	if clang == "" {
		clang = "clang"
	}
	return []string{clang, "--target=" + t.Triple()}
}

// buildWasm is `deox build -target wasi/wasm32`: a WebAssembly module
// a WASI runtime runs (internal/wasmbuild).
// webJSPI is deox web's -jspi: a page's tasks park through the
// browser's JSPI rather than through Asyncify (wasmbuild.Options.JSPI).
var webJSPI bool

// webNames is deox web's -names: the page's module keeps its name
// section, which a page otherwise goes without (docs/web-page-size.md).
// A build with -g keeps it too, and a page of tests always does.
var webNames bool

func buildWasm(name, out string, src []byte, debug, page bool) map[string]string {
	return buildWasmInfo(check(name, src), name, out, debug, page, false)
}

// buildWasmInfo builds a checked package as buildWasm does; with tests,
// the package is checked with its tests, and the module is its tests,
// which `--list` lists and `--run NAME` runs one of, as under wasmtime.
func buildWasmInfo(info *checker.Info, name, out string, debug, page, tests bool) map[string]string {
	if libs := cgen.Links(info); len(libs) > 0 {
		fmt.Fprintf(os.Stderr, "deox build -target %s: the program links %s, which WebAssembly does not have\n", tgt, strings.Join(libs, ", "))
		quit(1)
	}
	var c, ll string
	var err error
	if tests && backend == "llvm" {
		c, ll, err = cgen.GenerateLLVMTests(info)
	} else if tests {
		c, err = cgen.GenerateTests(info)
	} else if backend == "llvm" && debug {
		// The IR carries its own debug metadata (llvmdebug.go).
		c, ll, _, err = cgen.GenerateLLVMDebug(info)
	} else if backend == "llvm" {
		c, ll, err = cgen.GenerateLLVM(info)
	} else {
		c, err = cgen.Generate(info)
	}
	if err != nil {
		fatal(err)
	}
	// The host gives an exported @nopanic function its stack, as an
	// interrupt runs on the one it finds: nothing below it checks, so
	// the host is told how much (docs/effects.md, "Stacks").
	for _, b := range cgen.StackBounds(info) {
		fmt.Fprintf(os.Stderr, "deox: %s is @nopanic and checks no stack: it and its calls use at most %d bytes below its caller\n", b.Symbol, b.Bytes)
	}
	if out == "" {
		abs, _ := filepath.Abs(name)
		out = strings.TrimSuffix(filepath.Base(abs), ".dx") + ".wasm"
	}
	cflags := userCFlags()
	if tests {
		// A page of tests reports what deox test does: a failed check
		// with its values and place (deox_core.h, DX_SITES).
		cflags = append(cflags, "-DDX_FAST")
	}
	if err := wasmbuild.Build(wasmbuild.Options{C: c, LL: ll, Out: out, Clang: os.Getenv("DEOX_CLANG"), Sysroot: sysroot,
		CFlags: cflags, Debug: debug, Page: page, JSPI: page && webJSPI,
		StripNames: page && !tests && !debug && !webNames}); err != nil {
		fmt.Fprintf(os.Stderr, "deox build -target %s: %v\n", tgt, err)
		quit(1)
	}
	return cgen.JSFiles(info)
}

// switchIrqOwn is the share of std/runtime/switch's interrupt stack
// (interrupt_stack_bytes, 2 KiB) the package keeps for what it runs
// there itself; the other 1 KiB is for a host's handlers and their
// nesting (docs/freestanding.md, "The interrupt's stack").
const switchIrqOwn = 2048 - 1024

// checkIrqStack refuses a build that uses std/runtime/switch whose
// interrupt does more than the interrupt stack holds (#2447): the
// deepest of the chains the entries run there, pick's unchecked
// entry, the runtime's switch for an interrupt and the interrupt's
// panic (dx_context_switch_irq, dx_panic_interrupt), measured from the
// frames the compiler reported and the calls the objects make, must be
// within switchIrqOwn. A flag that grows frames, -O0 or a sanitizer,
// or an edit of the package or the runtime, can take it past. A build
// whose objects do not define pick's unchecked entry does not use the
// switch, and is not read.
func checkIrqStack(objs []string) error {
	g, err := framesplit.ObjectGraph(objs...)
	if err != nil {
		return fmt.Errorf("the interrupt stack's chains: %v", err)
	}
	if _, ok := g.Calls["runtime_switch_pick_unchecked"]; !ok {
		return nil
	}
	var deepest int64
	var through []string
	for _, root := range []string{"runtime_switch_pick_unchecked", "dx_context_switch_irq", "dx_panic_interrupt"} {
		if _, ok := g.Calls[root]; !ok {
			return fmt.Errorf("runtime/switch's interrupt stack: the objects define runtime_switch_pick_unchecked and not %s, which its entries call", root)
		}
		d, path, err := g.Deepest(root)
		if err != nil {
			return fmt.Errorf("runtime/switch's interrupt stack: %v", err)
		}
		if root == "runtime_switch_pick_unchecked" && !g.Reaches(root, "dxe_runtime_switch_f_pick") {
			// The face calls pick's body: a reading that does not see
			// it would bound the stack by the face alone (#2478's
			// dispatch).
			return fmt.Errorf("runtime/switch's interrupt stack: the objects' relocations show no call from runtime_switch_pick_unchecked to pick's body, which it calls: the chain cannot be read")
		}
		if d > deepest {
			deepest, through = d, path
		}
	}
	if deepest > switchIrqOwn {
		return fmt.Errorf("runtime/switch's interrupt runs %d bytes deep on its stack, over the %d the package keeps of its 2 KiB for itself, by %d, through %s (each function's frame in bytes, from the compiler's -fstack-usage): the frames of the package's interrupt or of the runtime grew past its share, through $DEOX_CFLAGS (a sanitizer, -O0) or an edit of std/runtime/switch or the runtime; a larger switch.interrupt_stack does not change the share, which is the package's own (docs/freestanding.md, \"The interrupt's stack\")", deepest, switchIrqOwn, deepest-switchIrqOwn, strings.Join(through, " > "))
	}
	// As the build says a @nopanic export's bound: what the host, and
	// cmd/deox's TestSwitchIrqSum, read.
	fmt.Fprintf(os.Stderr, "deox: runtime/switch's interrupt runs at most %d bytes deep on its interrupt stack, of the %d it keeps for itself, room %d: %s\n", deepest, switchIrqOwn, switchIrqOwn-deepest, strings.Join(through, " > "))
	return nil
}
