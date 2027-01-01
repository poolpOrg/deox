// Command deox is the deox compiler driver.
//
// Usage:
//
//	deox tokens FILE                 print the token stream
//	deox parse FILE                  print the syntax tree
//	deox check PATH                  type-check the package at PATH (a file or a directory); DIR/... for every package below DIR
//	deox emit PATH                   print the generated C
//	deox build PATH                  compile the package at PATH to an executable (-o NAME; -g for a debugger; -profile for exact profiles)
//	                                 check, emit and build take -target OS/ARCH to work for another platform
//	deox run PATH [ARG...]           build the package at PATH into the cache and run it with the arguments
//	deox repl [-json]                read declarations, statements and expressions one input at a time, run each and show its value and type
//	deox test DIR                    build the test binary of the package at DIR and run its @test functions; DIR/... for every package below DIR
//	                                 -cover reports the share of the package's statements the tests ran,
//	                                 -coverprofile=FILE writes the profile, -coverpkg=PATH,... instruments other packages
//	deox cover -func=FILE            print the coverage of each function in a profile, and the total
//	deox cover -html=FILE -o OUT     write a page of the sources with what ran and what did not
//	deox fmt PATH...                 rewrite the .dx files at PATH (files or directories) in the canonical style; -l lists instead,
//	                                 -d prints what would change as a diff, and - formats standard input to standard output
//	deox fix PATH...                 make the fixes the errors of the packages at PATH spell out; DIR/... for every package below DIR
//	deox explain PATH                list what the checker decided that the source does not write: copies, kept parameters, asked bounds, adapters, and why
//	deox bind HEADER                 print the deox declarations of a C header, read by clang: functions, structs, types, constants
//	deox expand PATH NAME[TYPE]      print a function that walks the fields of a type as it is for TYPE, unrolled, and check it
//	deox web PATH                    build the program for wasi/wasm32 into a directory with a page that runs it in a browser: app.wasm, deox_host.js, index.html
//	deox get DIR                     fetch the git dependencies of the module above DIR and write deox.lock and deox.sum
//	deox mod tidy DIR                drop the requirements nothing imports, then fetch; mod verify DIR checks deox.sum;
//	                                 mod download fetches what deox.lock pins, mod vendor copies it under vendor/, mod graph and mod why PKG explain it,
//	                                 mod allow writes an allow line for each dependency with what it uses
//	deox audit DIR                   list what each module built for DIR uses: files, network, environment, processes, clock, randomness, C, unsafe; -json
//	deox doc PATH                    print the documentation of the package at PATH, or of one NAME in it; -html -o DIR writes a site
//	deox prof FILE                   print a profile the program wrote (DEOX_CPUPROFILE, DEOX_MEMPROFILE): -tree, -collapsed, -html OUT
//	deox lsp                         serve the Language Server Protocol on standard input and output
//	deox gdb-script                  print the path of the script that makes gdb show a program as its source reads; lldb-script for lldb
//	deox lldb-script                 the same for lldb
//	deox version                     print the version, the commit and date it was built from, and the toolchain it will use
//	deox env [NAME]                  print the cache directory, the standard library, the target and the C compiler in use
//	deox cache ls|why PATH           list what the build cache holds, or say why a build of the program at PATH would take its objects or not
//	deox clean                       empty the build cache; -modcache also removes the fetched dependencies
//	deox completion SHELL            print a completion script for bash, zsh or fish
//	deox help [COMMAND]              print this list, or the flags of one command
//
// A directory is a package: every selected .dx file in it. A file is a
// one-file package. Either resolves imports through the module whose
// deox.mod is found walking up from it (SPEC §8).
// The standard library is embedded in the binary and unpacked into the
// cache directory on first use; $DEOX_STD overrides it.
//
// The target is this machine unless -target OS/ARCH says otherwise
// ($DEOX_OS and $DEOX_ARCH set the default): linux, darwin, openbsd,
// freebsd, netbsd or windows on amd64 or arm64, linux on riscv64, and
// linux-musl for Linux with musl. It selects the platform files and @build conditions (SPEC
// §8.5) and the C toolchain (SPEC §10): for another target, $CC when
// set, else the mingw-w64 gcc for Windows, else `zig cc` when zig is
// installed, else `clang --target=TRIPLE`, with -sysroot DIR or
// $DEOX_SYSROOT passed as --sysroot.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	stdlib "github.com/poolpOrg/deox"
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/cover"
	"github.com/poolpOrg/deox/internal/doc"
	"github.com/poolpOrg/deox/internal/framesplit"
	"github.com/poolpOrg/deox/internal/irharden"
	"github.com/poolpOrg/deox/internal/lexer"
	"github.com/poolpOrg/deox/internal/lsp"
	"github.com/poolpOrg/deox/internal/modget"
	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/prof"
	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/testrun"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

func usage() {
	fmt.Fprint(os.Stderr, usageText())
	quit(2)
}

// check type-checks the package at name and exits on errors.
func check(name string, src []byte) *checker.Info {
	var info *checker.Info
	var errs []*checker.Error
	if src == nil {
		// A package of a standard library source tree is checked
		// against that tree, whose @builtin declarations are its own.
		info, errs = checker.CheckDir(checker.Config{StdRoot: stdRootFor(name), Target: tgt, With: withNames, Command: cmdName, Library: library}, name)
	} else {
		info, errs = checker.Check(checker.Config{StdRoot: stdRoot(), Target: tgt, With: withNames, Library: library}, name, src)
	}
	printWarnings(info)
	if len(errs) == 1 && src == nil && strings.HasPrefix(errs[0].Msg, "no .dx files in ") {
		// Not an error of the source: there is none.
		// The words scripts/ci-cross-targets.sh looks for, after a colon.
		fmt.Fprintf(os.Stderr, "deox %s: no .dx files in %s for %s\n", cmdName, name, tgt)
		quit(1)
	}
	for _, e := range errs {
		fmt.Fprintln(os.Stderr, e)
	}
	if len(errs) > 0 {
		fmt.Fprintf(os.Stderr, "%d error(s)\n", len(errs))
		quit(1)
	}
	// The IR takes the pads' calls where $DEOX_CFLAGS asks the C for
	// them (llvm3.go, padSlotAsm). $DEOX_CFLAGS is the one source read:
	// a -DDX_PADS_CALLS among $CC's own words reaches the C alone,
	// which is sound, since both forms reach the same dx_pads.
	info.PadsCalls = cgen.PadsCallsIn(userCFlags())
	return info
}

// printWarnings prints what the checker warned of, which fails nothing
// (SPEC §10, Warnings).
func printWarnings(info *checker.Info) {
	if info == nil {
		return
	}
	for _, w := range info.Warnings {
		fmt.Fprintf(os.Stderr, "%s:%s: warning: %s\n", w.File, w.Pos, w.Msg)
	}
}

// generate checks the package at name and returns the whole program as
// one C translation unit, for `deox emit`, and the libraries to link.
func generate(name string, src []byte) (string, []string) {
	info := check(name, src)
	c, err := cgen.Generate(info)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		quit(1)
	}
	return c, cgen.Links(info)
}

// tgt is the platform to check and build for: the host unless -target,
// $DEOX_OS or $DEOX_ARCH says otherwise. sysroot is -sysroot or
// $DEOX_SYSROOT, the root of the target's headers and libraries.
var (
	tgt     = target.Host()
	sysroot string
	// withNames are the names of -with, sorted: the @build(with(...))
	// conditions they make true choose the files of every package.
	withNames []string
	// inPlace is set by deox run: build returns the cached executable
	// to run instead of writing a copy of it.
	inPlace bool
)

// backend is the code generator: "c" (one C unit per package) or
// "llvm" (user functions as LLVM IR over a bridging C unit, SPEC §10).
var backend = "c"

// trimPath is -trimpath: a debug build names its sources without the
// directories that differ from one machine to the next (trimpath.go).
var trimPath bool

// jobs is -j of build and run, 0 for the default (compileJobs).
var jobs int

// hardening is cleared by -hardening=off: a build without the default
// exploit mitigations of target.HardenFlags (docs/hardening.md).
var hardening = true

// gui is build -gui: a Windows program is linked for the GUI subsystem,
// and opens no console (docs/gui.md). Elsewhere it changes nothing.
var gui bool

// cpuLevel is build -cpu, an x86-64 level the program may assume: the
// C compiler's -march, the IR's target-cpu, and in every cache key;
// the runtime checks the CPU for it before main (docs/simd.md).
var cpuLevel string

// firmware is -buildmode=firmware: a chip's program linked with its
// board host and linker script into an ELF (cmd/deox/freecmd.go,
// linkFirmware; docs/microcontrollers.md, step 4).
var firmware bool

// libMode is -buildmode when it is c-archive or c-shared: build writes
// a static or shared library and its header instead of a program
// (docs/mobile.md). library is whether it is either, shared whether
// it is c-shared.
var (
	libMode         string
	library, shared bool
)

// debugFlags are what a debug build (-g) compiles with. -O0 rather than
// -Og: at -Og the compiler still keeps locals in registers it reuses and
// merges statements, so a debugger answers "optimized out" and skips
// lines; at -O0 every local has a home and every statement its own code.
// Frame pointers are what the panic trace walks, and DX_FRAME_POINTERS
// tells the runtime it may. DX_DEBUG has the runtime fill what an arena
// releases with a pattern, so that a value used after its release reads
// as garbage rather than as what it was (docs/arenas.md).
var debugFlags = []string{"-g", "-O0", "-fno-omit-frame-pointer", "-DDX_FRAME_POINTERS", "-DDX_DEBUG"}

// profileFlags are what a profile-capable build (-profile) adds to a
// release build: frame pointers in every function, leaves included, so
// that a sample or a task dump can walk a stack exactly, and
// DX_FRAME_POINTERS to tell the runtime it may. Without them a profile
// still names the function each sample was in, and nothing above it.
var profileFlags = []string{"-fno-omit-frame-pointer", "-mno-omit-leaf-frame-pointer", "-DDX_FRAME_POINTERS"}

// noShrinkWrap is what a -profile build gives the compiler of its C
// units, clang or not, and of its IR unit (clang), so that a function
// makes its frame record on entry, on every path through it. Left to
// shrink-wrapping, gcc and clang both move the record into the paths
// that call: a function whose loop calls nothing but a panic on
// overflow made its record on that path alone, the loop ran with the
// frame pointer its caller's, and every sample in it skipped the caller
// (#1953, gcc on arm64). gcc 16 and clang 23 do the same on x86-64,
// and clang on riscv64; a loop that needs a callee-saved register keeps
// the record ahead of it, which is why x86-64 passed. clang refuses
// gcc's flag and takes LLVM's option instead.
func noShrinkWrap(clang bool) []string {
	if clang {
		return []string{"-mllvm", "-enable-shrink-wrap=false"}
	}
	return []string{"-fno-shrink-wrap"}
}

// noFoldFlag keeps two functions whose code is the same apart. GCC
// folds them at -O2 (identical code folding, -fipa-icf): one body is
// kept and both names point at it, so a panic's trace, a task dump and
// a profile name one function for the other ("at main.left" where
// right panicked). An optimised build, -O and -profile, keeps them
// apart: on four examples that costs at most 64 bytes of code (#1242).
// clang folds no functions and refuses the flag, so it is given to a
// compiler that takes it (foldsFunctions).
const noFoldFlag = "-fno-ipa-icf"

var (
	foldsMu sync.Mutex
	folds   = map[string]bool{}
)

// foldsFunctions reports whether the compiler cc takes noFoldFlag,
// which is GCC's: asked once for each compiler and its arguments (a
// cross compiler is asked for itself), by having it read a unit with
// the flag and compile nothing, so that no object is made and nothing
// counts as a unit compiled.
func foldsFunctions(cc []string) bool {
	key := strings.Join(cc, "\x00")
	foldsMu.Lock()
	defer foldsMu.Unlock()
	if v, ok := folds[key]; ok {
		return v
	}
	args := append(append([]string{}, cc[1:]...), noFoldFlag, "-fsyntax-only", "-x", "c", "-")
	cmd := exec.Command(cc[0], args...)
	cmd.Stdin = strings.NewReader("int dx_folds;\n")
	v := cmd.Run() == nil
	folds[key] = v
	return v
}

// fatal reports err and exits.
func fatal(err error) {
	if err.Error() == "no main function" && buildPath != "" {
		// A package with no main is a library, or its tests.
		fmt.Fprintf(os.Stderr, "deox %s: %s has no fn main: a program starts at fn main(); for a package of tests, deox test %s\n", cmdName, buildPath, buildPath)
		quit(1)
	}
	fmt.Fprintln(os.Stderr, err)
	quit(1)
}

// buildPath is the PATH build was given, for fatal's words.
var buildPath string

// cmdName is the command deox was given, as "run", for the messages
// that name it.
var cmdName = "check"

// buildMode is the mode a command builds in, "fast" or "release": what
// its flags say (flag, "" for nothing), else $DEOX_MODE, else the
// command's own. run and test build fast, for the loop of editing and
// trying; build makes the program that is kept, optimised (SPEC §10).
func buildMode(cmd, flag string) (string, error) {
	if flag != "" {
		return flag, nil
	}
	switch m := os.Getenv("DEOX_MODE"); m {
	case "fast", "release":
		return m, nil
	case "":
	default:
		return "", fmt.Errorf("$DEOX_MODE is %q; it is fast or release", m)
	}
	if cmd == "build" {
		return "release", nil
	}
	return "fast", nil
}

// build compiles the generated C with the system compiler. A debug build
// carries #line directives and debug information (SPEC §10). A fast
// build compiles the C units at target.FastLevel, with tcc when there
// is one that can (fastCompiler); the LLVM backend's are compiled as
// they always are.
//
// With inPlace set, as `deox run` sets it, out is only where the link
// writes: build returns the file to run, which is the cached executable
// itself, so that a program that did not change is the same file from
// one run to the next. Otherwise build writes out and returns it.
func build(name, out string, src []byte, debug, profile, fast bool, cov *coverFlags) string {
	buildPath = name
	if whyMode {
		if why := whyRefusal(debug, fast, cov != nil); why != "" {
			fmt.Fprintf(os.Stderr, "deox cache why: %s (#2506)\n", why)
			quit(2)
		}
	}
	// -profile itself, before a target that keeps frame pointers in every
	// release build sets profile below.
	profileAsked := profile
	if library {
		libraryRefusal(cov != nil || profile)
	}
	if tgt.IsWasm() {
		if cov != nil || profile {
			fmt.Fprintf(os.Stderr, "deox build -target %s: -cover and -profile need the hosted runtime\n", tgt)
			quit(2)
		}
		buildWasm(name, out, src, debug, false)
		return out
	}
	if tgt.IsFreestanding() {
		if cov != nil || profile {
			fmt.Fprintf(os.Stderr, "deox build -target %s: -cover and -profile need the hosted runtime\n", tgt)
			quit(2)
		}
		buildFreestanding(name, out, src, debug)
		return out
	}
	if backend == "llvm" && tgt.Resolve().OS == "windows" {
		fmt.Fprintln(os.Stderr, "the LLVM backend does not build for Windows: its IR passes arguments as the System V convention does; build with the C backend (drop -backend=llvm)")
		quit(2)
	}
	info := check(name, src)
	lastInfo = info
	if library {
		if err := libraryProgram(name, info); err != nil {
			fmt.Fprintln(os.Stderr, err)
			quit(1)
		}
		info.Library = true
	}
	var units []cgen.Unit
	ll := ""
	if cov != nil {
		var err error
		opts, m, err := cov.options(name)
		if err != nil {
			fatal(err)
		}
		if backend == "llvm" {
			var c, file string
			if debug {
				c, ll, file, err = cgen.GenerateLLVMDebugCover(info, opts)
			} else {
				c, ll, err = cgen.GenerateLLVMCover(info, opts)
			}
			if err == nil {
				units = []cgen.Unit{{Pkg: info.Packages[len(info.Packages)-1], C: c, File: file}}
			}
		} else {
			units, err = cgen.GeneratePackagesCover(info, opts, debug)
		}
		if err != nil {
			fatal(err)
		}
		if profile {
			ll = cgen.FramePointers(ll)
		}
		if m != nil {
			for _, p := range m.Unmatched() {
				fmt.Fprintf(os.Stderr, "warning: -coverpkg: no package of this program matches %s\n", p)
			}
		}
	} else if debug && backend == "llvm" {
		// The IR carries its own debug metadata (llvmdebug.go).
		c, ir, file, err := cgen.GenerateLLVMDebug(info)
		if err != nil {
			fatal(err)
		}
		units = []cgen.Unit{{Pkg: info.Packages[len(info.Packages)-1], C: c, File: file}}
		ll = ir
	} else if debug {
		var err error
		units, err = cgen.GenerateDebug(info)
		if err != nil {
			fatal(err)
		}
	} else if backend == "llvm" {
		c, ir, err := cgen.GenerateLLVM(info)
		if err != nil {
			fatal(err)
		}
		units = []cgen.Unit{{Pkg: info.Packages[len(info.Packages)-1], C: c}}
		ll = ir
		if profile {
			ll = cgen.FramePointers(ll)
		}
	} else {
		var err error
		if profile {
			units, err = cgen.GenerateProfile(info)
		} else {
			units, err = cgen.GeneratePackages(info, false)
		}
		if err != nil {
			fatal(err)
		}
	}
	if debug && trimPath {
		maps := trimMaps(name)
		for i := range units {
			units[i].C = trimPaths(units[i].C, maps)
		}
		ll = trimPaths(ll, maps)
	}
	libs := cgen.Links(info)
	dir, err := os.MkdirTemp("", "deox-build-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		quit(1)
	}
	defer os.RemoveAll(dir)
	h, rt := cgen.Runtime()
	for fname, content := range map[string]string{"deox.h": h, "deox.c": rt} {
		if err := os.WriteFile(filepath.Join(dir, fname), []byte(content), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			quit(1)
		}
	}
	if out == "" && library {
		abs, _ := filepath.Abs(name)
		out = "lib" + strings.TrimSuffix(filepath.Base(abs), ".dx") + libSuffix()
	} else if out == "" {
		abs, _ := filepath.Abs(name)
		out = strings.TrimSuffix(filepath.Base(abs), ".dx") + tgt.ExeSuffix()
	} else if !library && tgt.ExeSuffix() != "" && filepath.Ext(out) == "" {
		// The linker for Windows gives a name without an extension
		// one: the file is called here what it will be called, so
		// that what is cached, and what a cached copy is written to,
		// is the file the linker writes.
		out += tgt.ExeSuffix()
	}
	tc := selectToolchain(tgt, sysroot, hostEnv())
	if err := tc.preflight(dir); err != nil {
		fatal(err)
	}
	if ll != "" {
		tc = tc.withCCHeaders()
	}
	cc := tc.cc[0]
	if !debug && !profile && tc.needsFramePointers() {
		// Where a panic has nothing but the frame-pointer chain to find
		// its callers by (target.go), every release build keeps it, as
		// a -profile build does anywhere.
		profile = true
		if ll != "" {
			ll = cgen.FramePointers(ll)
		}
	}
	if ll != "" && tgt.Resolve().Arch == "arm64" {
		// A trace follows frame records there, which C has by default
		// and IR only when asked (cgen.FrameRecords).
		ll = cgen.FrameRecords(ll)
	}
	fast = fast && !debug && backend == "c"
	level := "-O2"
	if fast {
		// The level is in the flags, and so in every cache key below:
		// a fast object is never linked into a release build, nor the
		// reverse.
		level = target.FastLevel
	}
	cflags := append(append([]string{"-std=gnu11", level}, tc.target.ThreadFlags()...), "-Wno-unused", "-Wno-parentheses-equality")
	if fast {
		// A fast build's failed check names the values and the place
		// (deox_core.h, DX_SITES); a release build's does not.
		cflags = append(cflags, "-DDX_FAST")
	}
	cflags = append(cflags, tc.target.CFlags()...)
	if debug {
		// The flags are part of every object's cache key below, so a debug
		// object is never linked into a release build or the reverse.
		cflags = append([]string{"-std=gnu11"}, append(debugFlags, cflags[2:]...)...)
	} else if profile {
		for _, f := range profileFlags {
			// GCC for RISC-V does not know the leaf flag (12 does not), so
			// a leaf there keeps no record and a sample in it is
			// attributed to its caller's caller.
			if f != "-mno-omit-leaf-frame-pointer" || tc.target.Arch != "riscv64" {
				cflags = append(cflags, f)
			}
		}
		if profileAsked {
			cflags = append(cflags, noShrinkWrap(isClang(tc, cacheDir()))...)
		}
	}
	if !debug && !fast && len(tc.cc) > 0 && foldsFunctions(tc.cc) {
		cflags = append(cflags, noFoldFlag)
	}
	// A release build leaves out what the program does not reach: its
	// objects are cut in sections and the link drops the unused ones.
	var sectionFlags, gcFlags []string
	if !debug {
		sectionFlags, gcFlags = tc.target.SectionFlags(), tc.target.GCFlags()
		cflags = append(cflags, sectionFlags...)
	}
	if library {
		// The runtime of a library starts on the first call into it
		// (dx_lib_start), and its objects are never a program's.
		cflags = append(cflags, "-DDX_LIB=1")
	}
	if cov != nil {
		// Nothing reads the macro: it is in the flags, and so in every
		// cache key below, to keep the objects and the executable of a
		// coverage build apart from those of any other, including a unit
		// that holds no counter and has the same text either way.
		cflags = append(cflags, "-DDX_COVER="+cov.mode)
	}
	if cpuLevel != "" {
		// In the flags, and so in every cache key: the runtime's
		// object too, whose check reads the level from the compiler's
		// macros.
		cflags = append(cflags, "-march="+cpuLevel)
	}
	// Its relative paths resolved where the user stands (userCFlags).
	if flags := userCFlags(); len(flags) > 0 {
		cflags = append(flags, cflags...)
	}
	if trimPath {
		// A header those flags name, now by an absolute path, is named
		// so by __FILE__ too, which -fdebug-prefix-map does not touch:
		// the directory the user stands in is mapped to "." in macros as
		// well, in every build -trimpath, as it was relative before
		// (#2420, asm's review). tcc is handed no such flag (TCCFlags).
		if wd, err := os.Getwd(); err == nil {
			cflags = append(cflags, "-fmacro-prefix-map="+wd+"=.")
		}
	}
	var hardLD []string
	if hardening {
		// First, so that $DEOX_CFLAGS can take any of them back
		// (-fno-stack-protector).
		hf := tc.target.HardenFlags(!debug && !fast)
		if library {
			// A static library may be linked into a shared one.
			hf = slices.Clone(hf)
			if i := slices.Index(hf, "-fPIE"); i >= 0 {
				hf[i] = "-fPIC"
			}
		}
		cflags = append(hf, cflags...)
		hardLD = tc.target.HardenLDFlags()
	}
	if shared && !tc.target.IsOS("darwin") && !slices.Contains(cflags, "-fPIC") {
		// Every object of a shared library is position-independent,
		// the runtime's too, hardened or not; on Darwin all code is.
		cflags = append([]string{"-fPIC"}, cflags...)
	}
	// What makes the compiler build for the target leads its arguments;
	// for this machine there is nothing to add.
	ownFlags := cflags
	cflags = append(append([]string{}, tc.cc[1:]...), cflags...)
	cache := cacheDir()
	if !whyMode {
		os.MkdirAll(filepath.Join(cache, "obj"), 0o755)
	}
	// $DEOX_CFLAGS that name a file or a directory: an object is keyed by
	// what its compile read too (#2426), the build's own directory left
	// out of it.
	depCache = nil
	if cache != "" && depKeyed() {
		depCache = target.NewDepCache(cache, dir, cflagsNamedFiles(userCFlags())...).Dirs(searchDirs(userCFlags())...)
	}
	// Where the runtime's C is compiled from: the build's directory, or
	// a debug build's directory of the runtime's own.
	rtSrc := ""
	if debug {
		// The debug information names the generated C and the runtime
		// sources by path, so they are kept, in a directory of the cache
		// named by their content, instead of going with the build.
		d, err := debugDir(cache, h, rt, units)
		if err != nil {
			fatal(err)
		}
		dir = d
		// The runtime, whose object one key names for every program,
		// is compiled in a directory named by its own text alone: in
		// the program's, named by every unit, two programs put two
		// objects under its key (#2417, asm's review).
		if rtSrc, err = sourceDebugDir(cache, "rt-", [][2]string{{"deox.h", h}, {"deox.c", rt}}); err != nil {
			fatal(err)
		}
		if trimPath {
			// What is compiled from elsewhere records the directory the
			// compiler ran in, which is wherever the user stood.
			if wd, err := os.Getwd(); err == nil {
				cflags = append(cflags, "-fdebug-prefix-map="+wd+"=.")
			}
			// And the generated C and the runtime are compiled in those
			// directories, which the cache's place decides: the debug
			// information calls them by one name everywhere. After the
			// map of wd, since the last map that matches wins: a cache
			// under the directory the user stood in was named by its
			// path relative to it, ./CACHE/debug/rt-HASH (#2503). Each
			// unit's own map (unitMap) and the debugger script's come
			// after cflags too.
			cflags = append(cflags, "-fdebug-prefix-map="+dir+"="+trimmedDebugDir, "-fdebug-prefix-map="+rtSrc+"="+trimmedDebugDir)
		}
	} else if debugInfoAsked(cflags) {
		// Debug information a build that is not a debug one asks for,
		// through $DEOX_CFLAGS: the generated C is compiled in this
		// build's own directory, random and gone once the build ends,
		// from wherever the user stood. Neither names a place a
		// debugger finds a source in (the C is not kept, and has no
		// #line for the .dx), and each made the objects of one cache
		// key differ between two builds (#2417): both are mapped to a
		// fixed name. The build's directory last, the more specific,
		// which wins where both match (TMPDIR inside the directory).
		if wd, err := os.Getwd(); err == nil {
			cflags = append(cflags, "-fdebug-prefix-map="+wd+"=.")
			ownFlags = append(ownFlags, "-fdebug-prefix-map="+wd+"=.")
		}
		cflags = append(cflags, "-fdebug-prefix-map="+dir+"="+tempBuildDir)
		ownFlags = append(ownFlags, "-fdebug-prefix-map="+dir+"="+tempBuildDir)
	}
	// Separate compilation: each package's unit is compiled on its own
	// and cached by the hash of its text, the compiler, the flags and
	// the runtime header, so a change recompiles only the units it
	// reached; the rest are linked as they were.
	//
	// pkg-config's flags (SPEC §8.6): its include directories go to
	// each unit, and its libraries to the link.
	pkgCFlags, linkArgs, err := target.LinkFlags(libs)
	if err != nil {
		fatal(err)
	}
	// A fast build compiles them with tcc when it can: ucc and uflags
	// are the units' compiler and flags, tccRT the runtime it compiled.
	// The units are deox, whose accesses are checked: they get the
	// stack protector for arrays alone, the runtime the strong one
	// (docs/hardening.md, step 1).
	unitFlags, unitOwn := unitProtector(cflags), unitProtector(ownFlags)
	if needsLevel(unitFlags) && isClang(tc, cache) {
		unitFlags = clangProtector(unitFlags)
	}
	// The IR's compiler is clang: the IR unit's attributes, read from
	// its probe, and the C unit it links as bitcode.
	irOwn := clangProtector(unitOwn)
	unitFlags = append(unitFlags, pkgCFlags...)
	ucc, uflags := cc, unitFlags
	var tccLib, tccRT string
	var tccOnce sync.Once
	warnTCC := func(err error) { tccOnce.Do(func() { tccWarning(err) }) }
	// (profile is set by now where the target needs frame pointers.)
	// Not for a library: what tcc compiles needs its libtcc1.a, which
	// the host's link would not have.
	// tcc writes no dependency list: under flags that name a file
	// (depCache), what it would compile is cc's (#2426).
	if fast && !library && !profile && cov == nil && sysroot == "" && cpuLevel == "" && !tc.cross && depCache == nil && target.TCCTarget(tc.target) {
		if tcc := target.TCC(os.Getenv, target.OnPath); tcc != "" && !framesplit.TCCMeasured {
			warnTCC(errors.New(framesplit.TCCNotMeasured))
		} else if tcc != "" {
			tflags := target.TCCFlags(cflags)
			if obj, err := tccRuntime(tc, tcc, tflags, dir, h, rt); err != nil {
				warnTCC(err)
			} else {
				ucc, uflags, tccRT, tccLib = tcc, tflags, obj, target.TCCLibrary(tcc)
			}
		}
	}
	usedTCC := ucc != cc
	// The runtime, the units and the IR unit are compiled side by side,
	// compileJobs at a time: nothing one compile writes is read by
	// another, and each object is renamed into place once it is whole.
	// What a compiler says is kept and printed in the units' order
	// afterwards, and of the units that fail the first is reported, so
	// that a build says the same whichever finished first.
	sem := make(chan struct{}, compileJobs())
	var wg sync.WaitGroup
	spawn := func(f func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			f()
		}()
	}
	var rtObj, rtOut string
	var rtErr error
	if tccRT != "" {
		rtObj = tccRT
	} else {
		rflags := cflags
		if !tc.target.FreeRuntime() {
			// Every frame of the runtime measured (#2358): it is never
			// split, so each is within half the margin or the build stops.
			rflags = append(append([]string{}, cflags...), "-fstack-usage")
		}
		// A debug build compiles the runtime where its sources are kept
		// (sourceDebugDir): the directory the compiler runs in is in the
		// debug information, and the one the user stood in would make
		// the object of one key differ between two builds (#2417).
		spawn(func() { rtObj, rtOut, rtErr = runtimeObject(tc, rflags, dir, rtSrc, h, rt) })
	}
	unitObjs := make([]string, len(units))
	unitOuts := make([]string, len(units))
	unitErrs := make([]error, len(units))
	// A unit's compile, its command and where it ran, for a failure's
	// reading: the same compiler's preprocessor says which names its
	// headers define as macros (exportNameClash).
	unitArgs := make([][]string, len(units))
	unitDirs := make([]string, len(units))
	// whole: the LLVM backend's one C unit (the standard library, the
	// generic instantiations, the bridges the IR calls) is compiled by
	// the IR's clang to bitcode and linked into the IR's module before
	// it is optimised, so that a call from the IR into a bridge, a
	// map's get or a string's hash, can be inlined as it is within the
	// C backend's unit. Should clang not take the C so (flags of
	// another compiler in $DEOX_CFLAGS), or should it be older than
	// clang 17, which ignores the bitcode given an IR file, the unit is
	// an object of its own, as before. So it is under a sanitizer that
	// is a pass (thread, address, memory): the bitcode comes
	// instrumented, and the pass over the module it is linked into
	// would instrument the unit's functions a second time.
	whole := ll != "" && !debug && len(units) == 1 && linksBitcode(tc) && !passSanitizer(ownFlags)
	wholeBC := ""
	compileUnit := func(i int) {
		u := units[i]
		// A unit with inline assembly is cc's, with the dialect of its
		// templates (cgen.AsmFlags).
		cflags := unitFlags
		asm := strings.Contains(u.C, cgen.AsmMark)
		if asm {
			cflags = append(append([]string{}, cflags...), cgen.AsmFlags(tc.target, u.C)...)
		}
		{
			obj := filepath.Join(cache, "obj", objectKey(tc.target, ucc, uflags, h, u.C)+".o")
			if asm {
				obj = filepath.Join(cache, "obj", objectKey(tc.target, cc, cflags, h, u.C)+".o")
			}
			if _, err := os.Stat(obj); ucc != cc && !asm && err != nil {
				if err := tccCompile(ucc, uflags, dir, i, u.C, obj); err != nil {
					// What tcc cannot compile, the system's compiler
					// does, at the same level: the objects link
					// together.
					warnTCC(fmt.Errorf("package %s: %w", u.Pkg.Path, err))
					obj = filepath.Join(cache, "obj", objectKey(tc.target, cc, cflags, h, u.C)+".o")
				}
			}
			viaTCC := ucc != cc && !asm && obj == filepath.Join(cache, "obj", objectKey(tc.target, ucc, uflags, h, u.C)+".o")
			if !viaTCC && !tc.target.FreeRuntime() {
				// Every frame measured, and a function too large for the
				// prologue check split (#2358, internal/framesplit).
				mflags := append(append([]string{}, cflags...), "-fstack-usage")
				write := framesplit.WriteTo(filepath.Join(dir, fmt.Sprintf("u%d.c", i)))
				if debug {
					// Each text, the unit as generated and each the split
					// makes of it, in a directory of the cache named by
					// that text (sourceDebugDir), where its object's debug
					// information finds it and nothing writes another
					// text: a split text written over the unit's, in the
					// program's directory, was written back by the next
					// build, and the split object cached under its key
					// then named a file of the other text, or a build at
					// once compiled the other text under that key (#2396,
					// syntax's review).
					write = func(c string) (string, error) {
						udir, err := sourceDebugDir(cache, "u-", [][2]string{{"deox.h", h}, {u.File, c}})
						return filepath.Join(udir, u.File), err
					}
				}
				tool := framesplit.Compiler{CC: cc, Args: mflags, Target: tc.target.String()}
				if depCache != nil {
					// Under flags that name files, by what each compile
					// read too (#2426): a debug build's unit compiled in
					// its own directory, named relative to it.
					tool.Deps = depCache
					tool.CompiledIn = func(src string) string {
						if debug {
							return filepath.Dir(src)
						}
						return ""
					}
				}
				// The key Measure looked up last: under whyMode the one
				// whose compile it would run, the miss (#2506).
				var lastKey string
				unitObjs[i], unitOuts[i], unitErrs[i] = framesplit.Measure(func(c string) string {
					lastKey = filepath.Join(cache, "obj", objectKey(tc.target, cc, mflags, h, c)+".o")
					return lastKey
				}, write, u.C, framesplit.HostedMargin, tool, func(tmp, src string) (string, error) {
					if whyMode {
						return "", errWhy
					}
					// The command is mflags, which the object's name and the
					// memo of splits are keyed by (#2418), and what follows
					// from the key: the include directory and, under -g, the
					// text's own debug directory, named by deox.h and the
					// text (sourceDebugDir), with -trimpath's map of it,
					// whose flag is in cflags too; and under depCache the
					// flags that write what the compile read beside the
					// object, which change nothing in it (#2426).
					incDir, cmdDir, unitMap := dir, "", []string(nil)
					if debug {
						// Named as its #line directives name it, relative
						// to its directory, compiled in.
						incDir = filepath.Dir(src)
						src, cmdDir = u.File, incDir
						if trimPath {
							unitMap = []string{"-fdebug-prefix-map=" + incDir + "=" + trimmedDebugDir}
						}
					}
					args := append(append(append([]string{cc}, mflags...), unitMap...), "-c", "-I", incDir, "-o", tmp, src)
					if depCache != nil {
						args = append(args, target.DepFlags(framesplit.DepFile(tmp))...)
					}
					unitArgs[i], unitDirs[i] = args, cmdDir
					return tc.runBuffered("compile", cmdDir, args)
				}, framesplit.SplitC)
				if whyMode {
					what := fmt.Sprintf("unit %d, package %s", i, u.Pkg.Path)
					if unitErrs[i] != nil && !errors.Is(unitErrs[i], errWhy) {
						whyNote(whyEntry{What: what, Reasons: []string{unitErrs[i].Error()}})
					} else if !whyObject(what, lastKey) && lastKey != filepath.Join(cache, "obj", objectKey(tc.target, cc, mflags, h, u.C)+".o") {
						// The unit as generated is there, and splits: the
						// miss is a split text's (rename's review).
						whyAddReason(what, "the unit as generated is in the cache and splits (a frame over half the margin): the object of a text its split makes is not")
					}
				}
				return
			}
			// tcc's object (viaTCC): under flags that name files, tcc is
			// not used (depCache), and the Measure above takes every unit.
			unitObjs[i] = obj
			if _, err := os.Stat(obj); err == nil {
				return
			}
			src := filepath.Join(dir, fmt.Sprintf("u%d.c", i))
			incDir, cmdDir, unitMap := dir, "", []string(nil)
			if debug {
				// Named as its #line directives name it, relative to the
				// directory compiled in: a directory of the cache named
				// by the unit's own text, which a debugger reads it from.
				// In the program's, named by every unit, two programs put
				// two objects under the key of a unit they share (#2417).
				udir, err := sourceDebugDir(cache, "u-", [][2]string{{"deox.h", h}, {u.File, u.C}})
				if err != nil {
					unitErrs[i] = err
					unitOuts[i] = err.Error() + "\n"
					return
				}
				src, incDir, cmdDir = u.File, udir, udir
				if trimPath {
					unitMap = []string{"-fdebug-prefix-map=" + udir + "=" + trimmedDebugDir}
				}
			} else if err := os.WriteFile(src, []byte(u.C), 0o644); err != nil {
				unitErrs[i] = err
				unitOuts[i] = err.Error() + "\n"
				return
			}
			tmp := obj + fmt.Sprintf(".%d.%d", os.Getpid(), i)
			args := append(append(append([]string{cc}, cflags...), unitMap...), "-c", "-I", incDir, "-o", tmp, src)
			unitArgs[i], unitDirs[i] = args, cmdDir
			unitOuts[i], unitErrs[i] = tc.runBuffered("compile", cmdDir, args)
			if unitErrs[i] != nil {
				os.Remove(tmp)
				return
			}
			if target.PlaceCached(tmp, obj) != nil {
				os.Remove(tmp)
			}
		}
	}
	for i := range units {
		if whole {
			break
		}
		spawn(func() { compileUnit(i) })
	}
	var irObj, irOut string
	var irErr error
	if ll != "" {
		// The IR unit, compiled by clang; cached like the C units. A
		// debug build is not optimised, as its C is not.
		spawn(func() {
			irLevel := "-O2"
			if debug {
				irLevel = "-O0"
			}
			irFlags := append(append([]string{irLevel}, sectionFlags...), tc.target.ArchFlags()...)
			if profileAsked && !debug {
				irFlags = append(irFlags, noShrinkWrap(true)...)
			}
			if cpuLevel != "" {
				irFlags = append(irFlags, "-march="+cpuLevel)
			}
			for _, f := range ownFlags {
				// A sanitizer's flag runs its pass over the IR too, which
				// instruments the functions irHardening marked for it.
				if f == "-fPIE" || f == "-fPIC" || strings.HasPrefix(f, "-fsanitize=") || strings.HasPrefix(f, "-fno-sanitize=") || strings.HasPrefix(f, "-fdebug-prefix-map=") {
					irFlags = append(irFlags, f)
				}
			}
			var bcFlags []string
			if whole {
				bcFlags = append(append([]string{}, irOwn...), cgen.AsmFlags(tc.target, units[0].C)...)
				if wholeBC = unitBitcode(tc, bcFlags, dir, cache, h, units[0].C, !debug); wholeBC == "" {
					compileUnit(0)
				} else {
					// The C's unroll requests, which gcc takes as hints, are
					// clang's to refuse where they cannot be met.
					irFlags = append(irFlags, "-Wno-pass-failed", "-Xclang", "-mlink-bitcode-file", "-Xclang", wholeBC)
				}
			}
			attrs, modFlags := irHardening(tc, irOwn, cache)
			if irErr = irharden.Missing(tc.ir[0], irOwn, attrs); irErr != nil {
				irOut = irErr.Error() + "\n"
				return
			}
			if cpuLevel != "" {
				// What clang gives the C unit's functions, which the IR's
				// are inlined with.
				attrs = append(attrs, `"target-cpu"="`+cpuLevel+`"`)
			}
			if wholeBC != "" {
				attrs = append(attrs, builtinAttrs(irOwn)...)
			}
			text := cgen.ModuleFlags(cgen.FunctionAttrs(ll, attrs), modFlags)
			// Where a module's text is written for the compiler: the
			// build's own directory, or in a debug build the directory of
			// the cache named by that text (sourceDebugDir), so that a
			// module the split makes is never written over another in the
			// program's debug directory, which two builds of the program
			// at once share (#2396, syntax's review).
			irWrite := framesplit.WriteTo(filepath.Join(dir, "u.ll"))
			if debug {
				irWrite = func(c string) (string, error) {
					d, err := sourceDebugDir(cache, "ir-", [][2]string{{"u.ll", c}})
					return filepath.Join(d, "u.ll"), err
				}
			}
			if !tc.target.FreeRuntime() {
				// Every frame measured, the IR's and on the whole path the
				// C unit's linked in, and an IR function too large for the
				// prologue check split (#2358, internal/framesplit).
				mflags := append(append([]string{}, irFlags...), "-fstack-usage")
				ip := fmt.Sprintf("i%d", tc.target.PointerBits())
				// The C unit linked in as bitcode, where a @nopanic
				// body the module's report names may be defined.
				var linkedC []string
				if wholeBC != "" {
					linkedC = []string{units[0].C}
				}
				// One value for the flags the compile passes, after the
				// compiler (#2418): the object's name, the memo's key and
				// the command are made from it. The key and the memo take
				// it as the measure's input; the split below rewrites the
				// linked C's bitcode path in it, the measure's state, so
				// the next compile names the split bitcode.
				irArgs := append(append(append([]string{}, tc.ir[1:]...), mflags...), "-Wno-override-module")
				irObj, irOut, irErr = framesplit.Measure(func(c string) string {
					return filepath.Join(irObjDir(cache, dir, wholeBC), objectKey(tc.target, tc.ir[0], irArgs, "", c)+".o")
				}, irWrite, text, framesplit.HostedMargin, framesplit.Compiler{CC: tc.ir[0], Args: slices.Clone(irArgs), Target: tc.target.String()}, func(tmp, src string) (string, error) {
					args := append(append([]string{tc.ir[0]}, irArgs...), "-c", "-o", tmp, src)
					return tc.runBuffered("compile", "", args)
				}, func(c string, fns map[string]int64) (string, map[string]int64, error) {
					// A function of the C unit linked in as bitcode is split
					// in the C, whose bitcode is made again.
					irFns, cFns := map[string]int64{}, map[string]int64{}
					for name, need := range fns {
						if framesplit.DefinesIR(c, name) {
							irFns[name] = need
						} else {
							cFns[name] = need
						}
					}
					made := map[string]int64{}
					var linked map[string]bool
					if len(cFns) > 0 {
						if wholeBC == "" {
							return "", nil, fmt.Errorf("no definition of @%s in the module", slices.Sorted(maps.Keys(cFns))[0])
						}
						// From the unit as generated, as the IR is (Measure).
						newC, bodies, copies, err := framesplit.SplitCLinked(units[0].C, cFns)
						if err != nil {
							return "", nil, err
						}
						bc := unitBitcode(tc, bcFlags, dir, cache, h, newC, !debug)
						if bc == "" {
							return "", nil, fmt.Errorf("the C unit's bitcode, split, did not compile")
						}
						for i, f := range irArgs {
							if f == wholeBC {
								irArgs[i] = bc
							}
						}
						wholeBC = bc
						maps.Copy(made, bodies)
						linked = copies
					}
					c, bodies, err := framesplit.SplitIRWith(c, irFns, ip, framesplit.HostedMargin, false, linked)
					if err != nil {
						return "", nil, err
					}
					maps.Copy(made, bodies)
					return c, made, nil
				}, linkedC...)
				if irErr == nil && wholeBC != "" {
					// The C unit's copies the module inlined are
					// definitions of their own there: none may still be
					// called (framesplit.CopiesCalled).
					if name, err := framesplit.CopiesCalled(irObj); err != nil {
						irErr = fmt.Errorf("internal: frame estimate: %v", err)
						irOut += irErr.Error() + "\n"
					} else if name != "" {
						irErr = fmt.Errorf("internal: frame estimate: %s, a split function's inline copy, is called and not inlined", name)
						irOut += irErr.Error() + "\n"
					}
				}
				return
			}
			irObj = filepath.Join(cache, "obj", objectKey(tc.target, tc.ir[0], append(append([]string{}, tc.ir[1:]...), irFlags...), "", text)+".o")
			if _, err := os.Stat(irObj); err == nil {
				return
			}
			src, err := irWrite(text)
			if irErr = err; irErr != nil {
				irOut = irErr.Error() + "\n"
				return
			}
			tmp := irObj + fmt.Sprintf(".%d", os.Getpid())
			args := append(append(append([]string{}, tc.ir...), irFlags...), "-c", "-Wno-override-module", "-o", tmp, src)
			if irOut, irErr = tc.runBuffered("compile", "", args); irErr != nil {
				os.Remove(tmp)
				return
			}
			if target.PlaceCached(tmp, irObj) != nil {
				os.Remove(tmp)
			}
		})
	}
	wg.Wait()
	if whyMode {
		failed := rtErr != nil
		for _, e := range unitErrs {
			failed = failed || e != nil
		}
		if failed {
			whyReport(name, "not looked up: an object it links is not in the cache, so its key is not known until that object is compiled")
		}
	}
	os.Stderr.WriteString(rtOut)
	if rtErr != nil {
		fmt.Fprintln(os.Stderr, "compiling the runtime failed")
		quit(1)
	}
	failed := -1
	for i := range units {
		if unitErrs[i] == nil {
			os.Stderr.WriteString(unitOuts[i])
		} else if failed < 0 {
			failed = i
		}
	}
	if failed >= 0 {
		macros := func() map[string]bool { return ccMacros(unitArgs[failed], unitDirs[failed]) }
		if msg := exportNameClash(unitOuts[failed], units[failed].C, cgen.ExportSites(info), macros); msg != "" {
			// An export named after a function the C library's headers
			// declare, or a macro they define, which the generated C
			// includes: the export's C face cannot compile, and is said
			// in deox's words (#2277, #2331).
			os.Stderr.WriteString(msg)
			quit(1)
		}
		os.Stderr.WriteString(unitOuts[failed])
		keep := filepath.Join(os.TempDir(), "deox-last-build.c")
		os.WriteFile(keep, []byte(units[failed].C), 0o644)
		fmt.Fprintf(os.Stderr, "C compilation of package %s failed; generated code kept at %s\n", units[failed].Pkg.Path, keep)
		quit(1)
	}
	os.Stderr.WriteString(irOut)
	if irErr != nil {
		keep := filepath.Join(os.TempDir(), "deox-last-build.ll")
		os.WriteFile(keep, []byte(ll), 0o644)
		fmt.Fprintf(os.Stderr, "compiling the IR failed; generated code kept at %s\n", keep)
		quit(1)
	}
	if wholeBC != "" {
		// The unit is in the IR's object.
		unitObjs = nil
	}
	objects := append([]string{rtObj}, unitObjs...)
	if debug {
		// gdb's script goes with the program (dbgcmd.go).
		obj, err := debuggerObject(tc, cflags, cache, trimPath)
		if err != nil {
			fatal(err)
		}
		objects = append(objects, obj)
	}
	if irObj != "" {
		objects = append(objects, irObj)
	}
	var libFlags []string
	if !tc.cross || os.Getenv("DEOX_OPENSSL_DIR") != "" {
		// Where this machine keeps a library the default path does not
		// have (OpenSSL on macOS), or where the user says it is.
		libFlags = target.HostLibraryFlags(libs)
	}
	if shared {
		if err := writeShared(tc, info, out, append(append([]string{cc}, cflags...), tc.link...), objects, libFlags, libs, append(hardLD, gcFlags...)); err != nil {
			fatal(err)
		}
		return out
	}
	if library {
		if err := writeLibrary(tc, info, out, objects, libs); err != nil {
			fatal(err)
		}
		return out
	}
	// The executable itself is cached by its objects and libraries.
	// Named as the system runs a program by, since deox run runs it
	// where it lies: .exe on Windows.
	if usedTCC {
		// tcc's objects are not position-independent.
		hardLD = slices.DeleteFunc(slices.Clone(hardLD), func(f string) bool { return f == "-pie" })
	}
	var guiLD []string
	if gui && tc.target.Resolve().OS == "windows" {
		guiLD = []string{"-mwindows"}
	}
	// The libraries the link reads, as its linker finds them: an archive
	// by its size and times, so that one replaced in place, or put ahead
	// of the one linked before, links again (#2475).
	linkWith := append(append(append([]string{}, cflags...), tc.link...), libFlags...)
	for _, a := range linkArgs {
		if a != "-lm" {
			linkWith = append(linkWith, a)
		}
	}
	linkWith = append(append(append(append(append(linkWith, "-lm"), linkerFlags(tc, tc.target.LDFlags())...), hardLD...), guiLD...), gcFlags...)
	if usedTCC && tccLib != "" {
		linkWith = append(linkWith, tccLib)
	}
	// Relative paths as the link reads them, from where deox runs, so
	// that the key and deox run's record name the files wherever a lookup
	// runs from (rename's review of #2480).
	if wd, err := os.Getwd(); err == nil {
		linkWith = target.AbsLinkArgs(linkWith, wd)
	}
	linkSys, linkerSaid := linkSearchDirs(tc.cc, cflags, tc.target.Resolve().OS, cache)
	if !linkerSaid {
		linkerUnsaid.Do(func() {
			fmt.Fprintf(os.Stderr, "warning: %s -Wl,-v printed no \"Library search paths:\": the linker's own directories are unknown, so an executable linking a library from them, -lm among them, is linked every build and never kept in the cache (#2480)\n", tc.cc[0])
		})
	}
	inputs, linkComplete := target.LinkInputs(linkWith, linkSys, tc.target.Resolve().OS)
	lastLink = linkRecord{args: linkWith, sys: linkSys, goos: tc.target.Resolve().OS, inputs: inputs, complete: linkComplete}
	cached := filepath.Join(cache, "bin", objectKey(tc.target, cc, append(append(append(append([]string{}, cflags...), tc.link...), hardLD...), guiLD...), strings.Join(objects, " "), strings.Join(append(append(append([]string{}, libFlags...), pkgCFlags...), linkArgs...), " ")+"\x00"+inputs)+tc.target.ExeSuffix())
	if whyMode {
		// Every object a hit: the executable's key is the build's (#2506).
		whyLink(cached, linkComplete, inputs)
		whyReport(name, "")
	}
	os.MkdirAll(filepath.Join(cache, "bin"), 0o755)
	if !linkComplete {
		// A library the link takes that the search did not find (its
		// model of the linker's is short there): an executable keyed by
		// it would not see it replaced. Linked every time, not kept
		// (#2475, the leader's review of #2480).
		cached = ""
	}
	if depCache != nil && slices.ContainsFunc(objects, func(o string) bool { return strings.HasPrefix(o, dir+string(filepath.Separator)) }) {
		// An object left out of the cache, in the build's own directory
		// (#2426, DepCache.Uncached): an executable keyed by its path,
		// new each build, would never be found again. Linked, not kept.
		cached = ""
	}
	if cached != "" && inPlace {
		if _, err := os.Stat(cached); err == nil {
			return cached
		}
	} else if cached != "" {
		if data, err := os.ReadFile(cached); err == nil && writeOutput(out, data, 0o755) == nil {
			debugBundle(tc, out, cache, debug)
			return out
		}
	}
	// On macOS the link has a place and a form of its own (machlink.go).
	lk := newMachLink(tc, out, cache, debug && trimPath)
	args := append(append([]string{cc}, cflags...), tc.link...)
	args = append(args, "-o", lk.out)
	args = append(args, lk.objects(objects)...)
	if usedTCC && tccLib != "" {
		args = append(args, tccLib)
	}
	args = append(args, libFlags...)
	for _, a := range linkArgs {
		// The runtime's own, below: macOS's linker warns of a library
		// named twice.
		if a != "-lm" {
			args = append(args, a)
		}
	}
	// After the objects: a linker that reads its arguments once keeps
	// from a library only what it has already seen a need for.
	args = append(args, "-lm")
	args = append(args, linkerFlags(tc, tc.target.LDFlags())...)
	args = append(args, hardLD...)
	args = append(args, guiLD...)
	args = append(args, gcFlags...)
	args = append(args, lk.flags...)
	linkErr := tc.run("link", lk.dir, args)
	if err := lk.finish(linkErr == nil); err != nil {
		fatal(err)
	}
	if linkErr != nil {
		fmt.Fprintln(os.Stderr, "linking failed")
		quit(1)
	}
	debugBundle(tc, out, cache, debug)
	if cached == "" {
		return out
	}
	if inPlace {
		// out is in the cache's directory, so this is a link on one
		// file system. A program another build put there first stays,
		// and is the one run; where it cannot be placed (on Windows
		// while another run executes it, before), this one runs its own.
		// A macOS debug build's bundle is out's, named by out, which
		// the cached program's name never was, before as now.
		if target.PlaceCached(out, cached) == nil {
			return cached
		}
		return out
	}
	if data, err := os.ReadFile(out); err == nil {
		tmp := fmt.Sprintf("%s.%d", cached, os.Getpid())
		if os.WriteFile(tmp, data, 0o755) == nil {
			target.PlaceCached(tmp, cached)
		}
	}
	return out
}

// debugBundle gives a debug build on macOS its .dSYM bundle. The linker
// there leaves the debug information in the object files and only
// notes in the executable where they are; dsymutil gathers it into
// OUT.dSYM, beside the executable, which is where lldb looks first and
// where a panic's trace reads files and lines from. Without dsymutil
// the program is as good as it was: lldb reads the objects in the
// cache, and the trace has names without lines. A -trimpath build's
// map names the objects from the cache's directory (machlink.go), so
// dsymutil is told where that is.
func debugBundle(tc toolchain, out, cache string, debug bool) {
	if !debug || tc.cross || !tc.target.IsOS("darwin") {
		return
	}
	if _, err := exec.LookPath("dsymutil"); err != nil {
		return
	}
	args := []string{out}
	if trimPath {
		if dir, err := filepath.Abs(cache); err == nil {
			args = []string{"--oso-prepend-path", dir, out}
		}
	}
	if msg, err := exec.Command("dsymutil", args...).CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "warning: dsymutil %s: %v: a panic will name its frames without file and line\n%s", out, err, msg)
	}
}

// coverFlags are the coverage flags of build and test: -cover,
// -covermode, -coverpkg and -coverprofile.
type coverFlags struct {
	mode    string // "set" or "count"
	pkgs    string // -coverpkg, "" for the entry package alone
	profile string // -coverprofile, test only
}

// parse reads a coverage flag at the head of args into *c, allocating
// it, and reports how many arguments it took: none when the head is not
// one. Any of the flags asks for coverage, as in Go.
func (c *coverFlags) parse(args []string) (*coverFlags, int, error) {
	if c == nil {
		c = &coverFlags{mode: "set"}
	}
	switch {
	case args[0] == "-cover":
		return c, 1, nil
	case strings.HasPrefix(args[0], "-covermode="):
		switch m := strings.TrimPrefix(args[0], "-covermode="); m {
		case "set":
			c.mode = "set"
		case "count", "atomic":
			// The tasks of a program run on several threads, so a count
			// is always an atomic one.
			c.mode = "count"
		default:
			return nil, 0, fmt.Errorf("unknown -covermode %q; use set (whether a block ran) or count (how many times)", m)
		}
		return c, 1, nil
	case strings.HasPrefix(args[0], "-coverpkg="):
		c.pkgs = strings.TrimPrefix(args[0], "-coverpkg=")
		return c, 1, nil
	case strings.HasPrefix(args[0], "-coverprofile="):
		c.profile = strings.TrimPrefix(args[0], "-coverprofile=")
		if c.profile == "" {
			return nil, 0, fmt.Errorf("-coverprofile= needs a file name")
		}
		return c, 1, nil
	}
	return nil, 0, nil
}

// options turns the flags into what the generator needs for the program
// at name, and the matcher of -coverpkg when there is one.
func (c *coverFlags) options(name string) (cgen.CoverOptions, *cover.Matcher, error) {
	std := stdRoot()
	opts := cgen.CoverOptions{Count: c.mode == "count", FileName: cover.FileNamer(std),
		Package: func(p *types.Package) bool { return p.IsMain }}
	if c.pkgs == "" {
		return opts, nil, nil
	}
	dir := name
	if st, err := os.Stat(name); err == nil && !st.IsDir() {
		dir = filepath.Dir(name)
	}
	m, err := cover.NewMatcher(c.pkgs, dir, std)
	if err != nil {
		return opts, nil, err
	}
	opts.Package = func(p *types.Package) bool { return m.Match(p.Path, p.Dir) }
	return opts, m, nil
}

// coverCommand is `deox cover -func=FILE` and `deox cover -html=FILE
// -o OUT`. FILE is a profile, or a directory of them to merge. The
// sources a profile names by a relative path are looked for in the
// module of the current directory.
func coverCommand(args []string) int {
	var funcOf, htmlOf, out string
	for len(args) > 0 {
		if v, n, ok := flagValue(args, "-func"); ok {
			funcOf, args = v, args[n:]
		} else if v, n, ok := flagValue(args, "-html"); ok {
			htmlOf, args = v, args[n:]
		} else if v, n, ok := flagValue(args, "-o"); ok {
			out, args = v, args[n:]
		} else {
			usage()
		}
	}
	if (funcOf == "") == (htmlOf == "") || (htmlOf != "" && out == "") || (funcOf != "" && out != "") {
		fmt.Fprintln(os.Stderr, "usage: deox cover -func=FILE\n       deox cover -html=FILE -o OUT.html\n\nFILE is a profile written by `deox test -coverprofile=FILE`, or a directory of the profiles\na program built with `deox build -cover` wrote into $DEOX_COVERDIR.")
		return 2
	}
	root := "."
	if m, err := checker.FindModule("."); err == nil && m != nil {
		root = m.Root
	}
	src := cover.DirSource(root)
	p, err := cover.ReadPath(funcOf + htmlOf)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if funcOf != "" {
		if err := cover.WriteFuncs(os.Stdout, p, src); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	var page strings.Builder
	if err := cover.WriteHTML(&page, p, src); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := os.WriteFile(out, []byte(page.String()), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// objectKey names a cached object: the hash of the target, the
// compiler, its flags, the runtime header and the text compiled. The
// compiler is which program it is, not its name (target.CCIdentity,
// the file the name resolves to, with its size and time): cc is gcc
// one day and clang the next once PATH or an alternative changes, and
// a link through -fuse-ld=lld adds which ld.lld runs (#1633). The
// target is in it by name, not only through the flags, because a
// compiler chosen with $CC may carry its target in nothing the driver
// can see, and an object of one target must never be linked into a
// program for another.
//
// A path map (-fdebug-prefix-map=FROM=TO, or -fmacro-prefix-map=FROM=TO,
// which -trimpath adds) enters as its TO alone: FROM is the cache's
// place or the directory the build ran in, and the map is there so that
// the object does not depend on them. Its name must not either, since on
// macOS a debug program keeps its objects' names (machlink.go).
func objectKey(t target.Target, cc string, cflags []string, h, text string) string {
	flags := make([]string, len(cflags))
	for i, f := range cflags {
		flags[i] = f
		for _, m := range []string{"-fdebug-prefix-map=", "-fmacro-prefix-map="} {
			if rest, ok := strings.CutPrefix(f, m); ok {
				if eq := strings.LastIndex(rest, "="); eq >= 0 {
					flags[i] = m + rest[eq+1:]
				}
			}
		}
	}
	// Which compiler cc is, not its name alone (target.CCIdentity), and
	// which lld a link through -fuse-ld=lld runs.
	tools := target.CCIdentity(cc)
	for _, f := range flags {
		if f == "-fuse-ld=lld" {
			tools += "\x00" + target.CCIdentity("ld.lld")
		}
	}
	sum := sha256.Sum256([]byte(t.Resolve().String() + "\x00" + tools + "\x00" + strings.Join(flags, " ") + "\x00" + h + "\x00" + text))
	return hex.EncodeToString(sum[:16])
}

// debugDir writes the sources of a debug build where they stay: the
// runtime and each unit under the name its line directives use, in a
// directory of the cache named by the hash of them all. Objects cached
// from an earlier build point into that build's directory, which is
// still there with the same text.
func debugDir(cache, h, rt string, units []cgen.Unit) (string, error) {
	sum := sha256.New()
	files := map[string]string{"deox.h": h, "deox.c": rt}
	for _, u := range units {
		if _, dup := files[u.File]; dup {
			return "", fmt.Errorf("two packages generate %s; a debug build cannot tell them apart", u.File)
		}
		files[u.File] = u.C
	}
	for _, name := range []string{"deox.h", "deox.c"} {
		fmt.Fprintf(sum, "%s\x00%d\x00%s", name, len(files[name]), files[name])
	}
	for _, u := range units {
		fmt.Fprintf(sum, "%s\x00%d\x00%s", u.File, len(u.C), u.C)
	}
	dir, err := filepath.Abs(filepath.Join(cache, "debug", hex.EncodeToString(sum.Sum(nil)[:16])))
	if err != nil {
		return "", fmt.Errorf("debug sources: %w", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("debug sources: %w", err)
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if old, err := os.ReadFile(path); err == nil && string(old) == content {
			continue
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return "", fmt.Errorf("debug sources: %w", err)
		}
	}
	return dir, nil
}

// sourceDebugDir is a directory of the cache a debug build compiles C
// in, holding files (name and text), and named by them alone, after
// prefix: the runtime's ("rt-"), a unit's ("u-"), gdb's script's
// ("dbg-"). Its debug information names that directory, and an object
// is cached under a key of its text, the same for every program that
// compiles it: in the program's directory, named by every unit, two
// programs put two objects under one key (#2417, asm's review). Its
// files are written whole, beside them and renamed in, since builds of
// other programs read them at once.
func sourceDebugDir(cache, prefix string, files [][2]string) (string, error) {
	sum := sha256.New()
	for _, f := range files {
		fmt.Fprintf(sum, "%s\x00%d\x00%s", f[0], len(f[1]), f[1])
	}
	dir, err := filepath.Abs(filepath.Join(cache, "debug", prefix+hex.EncodeToString(sum.Sum(nil)[:16])))
	if err != nil {
		return "", fmt.Errorf("debug sources: %w", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("debug sources: %w", err)
	}
	for _, f := range files {
		path := filepath.Join(dir, f[0])
		if old, err := os.ReadFile(path); err == nil && string(old) == f[1] {
			continue
		}
		if err := writeOutput(path, []byte(f[1]), 0o644); err != nil {
			return "", fmt.Errorf("debug sources: %w", err)
		}
	}
	return dir, nil
}

// depCache keys this build's objects by what their compiles read as
// well, where $DEOX_CFLAGS names a file or a directory (#2426); nil for
// any other build, which keys them as before.
var depCache *target.DepCache

// runtimeObject returns a compiled runtime, deox.o, from the user's cache,
// compiling it once per runtime text, compiler and flags, and what the
// compiler said. The runtime is the larger half of every build and
// never changes between two builds with the same toolchain. The cache
// dir is $DEOX_CACHE, else $XDG_CACHE_HOME/deox, else
// ~/.cache/deox; with none writable the runtime is compiled in the
// build directory.
//
// srcDir, when not "", is where the runtime's C is read from and
// compiled in, a debug build's sourceDebugDir; else it is dir's.
func runtimeObject(tc toolchain, cflags []string, dir, srcDir, h, rt string) (string, string, error) {
	cc := tc.cc[0]
	key := objectKey(tc.target, cc, cflags, h, rt)
	cache := cacheDir()
	obj := filepath.Join(dir, "deox.o")
	cached := ""
	rtDir := filepath.Join(cache, "rt")
	if whyMode {
		// Looked up, never compiled (#2506).
		if p := filepath.Join(rtDir, key+".o"); whyObject("the runtime", p) {
			if depCache != nil {
				return depCache.Object(rtDir, key, ".o"), "", nil
			}
			return p, "", nil
		}
		return "", "", errWhy
	}
	if cache != "" {
		if err := os.MkdirAll(rtDir, 0o755); err == nil {
			cached = filepath.Join(rtDir, key+".o")
			if depCache != nil {
				// Under flags that name files, the object of the files
				// as they are now (#2426).
				if hit := depCache.Object(rtDir, key, ".o"); hit != "" {
					return hit, "", nil
				}
			} else if _, err := os.Stat(cached); err == nil {
				return cached, "", nil
			}
		}
	}
	src, cmdDir := filepath.Join(dir, "deox.c"), ""
	if srcDir != "" {
		src, cmdDir = filepath.Join(srcDir, "deox.c"), srcDir
	}
	args := append(append([]string{cc}, cflags...), "-c", "-o", obj, src)
	depfile := ""
	var compile target.Compile
	if depCache != nil {
		// The list of what this compile reads, from this compile.
		depfile = obj + ".d"
		args = append(args, target.DepFlags(depfile)...)
		compile = depCache.Begin()
	}
	out, err := tc.runBuffered("compile", cmdDir, args)
	if err != nil {
		return "", out, err
	}
	measured := slices.Contains(cflags, "-fstack-usage")
	if measured {
		if err := framesplit.CheckObject(obj, framesplit.HostedMargin/2); err != nil {
			return "", out + err.Error() + "\n", err
		}
		// Kept in the cache, without the build's directory (#2453).
		if err := framesplit.Portable(framesplit.SU(obj)); err != nil {
			return "", out + err.Error() + "\n", err
		}
	}
	if cached != "" && depCache != nil {
		tmp := cached + fmt.Sprintf(".%d", os.Getpid())
		if data, err := os.ReadFile(obj); err == nil && os.WriteFile(tmp, data, 0o644) == nil {
			if placed, err := depCache.Place(rtDir, key, ".o", tmp, depfile, cmdDir, compile); err == nil && placed != tmp {
				if measured {
					// The report beside the object, as below; its name
					// is known once the object is placed.
					su := framesplit.SU(placed) + fmt.Sprintf(".%d", os.Getpid())
					if data, err := os.ReadFile(framesplit.SU(obj)); err == nil && os.WriteFile(su, data, 0o644) == nil {
						if target.PlaceCached(su, framesplit.SU(placed)) != nil {
							os.Remove(su)
						}
					}
				}
				return placed, out, nil
			}
			os.Remove(tmp)
		}
		return obj, out, nil
	}
	if cached != "" {
		// Put into place whole, and never over another build's entry,
		// so that a concurrent build never sees a partial or a changed
		// file (target.PlaceCached).
		tmp := cached + fmt.Sprintf(".%d", os.Getpid())
		if data, err := os.ReadFile(obj); err == nil && os.WriteFile(tmp, data, 0o644) == nil {
			if measured {
				// The report first, then the object: a build that finds
				// the object reads the report beside it.
				if su, err := os.ReadFile(framesplit.SU(obj)); err == nil && os.WriteFile(framesplit.SU(tmp), su, 0o644) == nil {
					target.PlaceCached(framesplit.SU(tmp), framesplit.SU(cached))
				}
			}
			if target.PlaceCached(tmp, cached) == nil {
				return cached, out, nil
			}
		}
	}
	return obj, out, nil
}

// builtinAttrs are the function attributes clang gives C compiled with
// flags: -fno-builtin-NAME (target.MathFlags) is "no-builtin-NAME",
// -fno-builtin "no-builtins".
func builtinAttrs(flags []string) []string {
	var attrs []string
	for _, f := range flags {
		switch {
		case f == "-fno-builtin":
			attrs = append(attrs, `"no-builtins"`)
		case strings.HasPrefix(f, "-fno-builtin-"):
			attrs = append(attrs, `"no-builtin-`+strings.TrimPrefix(f, "-fno-builtin-")+`"`)
		}
	}
	return attrs
}

// unitProtector is flags with the strong stack protector of
// HardenFlags made the one for arrays alone. The strong one also
// guards every function that takes a local's address, which generated
// C does for nearly every call it passes an aggregate to; measured on
// Linux arm64 it made bench/binarytrees 13% slower, where the one for
// arrays costs nothing measurable. A program's own code cannot overrun
// a local, its accesses being checked (SPEC §2.6): what is left to
// catch is C writing past an array of the runtime or of a binding.
func unitProtector(flags []string) []string {
	i := slices.Index(flags, "-fstack-protector-strong")
	if i < 0 {
		return flags
	}
	out := slices.Clone(flags)
	out[i] = "-fstack-protector"
	return out
}

// clangProtector is flags with the level of the stack protector for
// arrays alone given to clang's compiler as well, when that is the
// protector the flags ask for: the last of -fstack-protector, its
// -strong and -all forms and -fno-stack-protector is -fstack-protector.
// clang's driver takes -fstack-protector as the larger of it and its
// own default, and a clang configured with the strong one as default
// (clang 23 on Arch Linux) gave the IR and the units sspstrong, a
// canary in every function that takes a local's address, where
// unitProtector meant the one for arrays (#1658). -Xclang names the
// level to clang's compiler, after the driver's, and the last wins.
// Not for gcc, which has no -Xclang and keeps -fstack-protector as
// asked.
func clangProtector(flags []string) []string {
	if !needsLevel(flags) {
		return flags
	}
	return append(slices.Clone(flags), "-Xclang", "-stack-protector", "-Xclang", "1")
}

// needsLevel reports whether the last of the stack protector's flags
// is -fstack-protector, the protector for arrays alone.
func needsLevel(flags []string) bool {
	last := ""
	for _, f := range flags {
		switch f {
		case "-fstack-protector", "-fstack-protector-strong", "-fstack-protector-all", "-fno-stack-protector":
			last = f
		}
	}
	return last == "-fstack-protector"
}

// isClang reports whether the units' compiler, tc.cc, is clang. The
// NDK's, Xcode's and the clang chosen for a target are; any other's
// --version says, asked once per compiler: the answer is kept in the
// cache under the compiler's identity (target.CCIdentity: its path,
// size and time), so that a warm build pays a stat, not a run of the
// compiler, and a compiler changed or upgraded is asked again (#1670).
func isClang(tc toolchain, cache string) bool {
	switch tc.kind {
	case "clang", "ndk", "xcode":
		return true
	}
	return ccIsClang(tc.cc, cache)
}

// ccIsClang is isClang's question put to cc, the compiler and its
// leading arguments, its answer kept in cache's cc directory: a
// directory of its own, so that obj holds what was compiled and no
// more, as the tests that count it expect.
func ccIsClang(cc []string, cache string) bool {
	key := sha256.Sum256([]byte(target.CCIdentity(cc[0]) + "\x00" + strings.Join(cc[1:], "\x00")))
	dir := filepath.Join(cache, "cc")
	saved := filepath.Join(dir, hex.EncodeToString(key[:16])+".isclang")
	if b, err := os.ReadFile(saved); err == nil && (string(b) == "1" || string(b) == "0") {
		return string(b) == "1"
	}
	out, err := exec.Command(cc[0], append(append([]string{}, cc[1:]...), "--version")...).Output()
	if err != nil {
		// Not kept: a compiler that does not answer now may later.
		return false
	}
	yes := strings.Contains(string(out), "clang version")
	answer := "0"
	if yes {
		answer = "1"
	}
	if whyMode {
		return yes // nothing written into the cache (#2506)
	}
	os.MkdirAll(dir, 0o755)
	tmp := fmt.Sprintf("%s.%d", saved, os.Getpid())
	if os.WriteFile(tmp, []byte(answer), 0o644) == nil {
		os.Rename(tmp, saved)
	}
	return yes
}

// linkRecord is what the last build's link read (target.LinkInputs):
// its arguments, the compiler's library directories and the target's
// system, and the libraries as found, for deox run's record to check
// again before it runs the program it recorded (#2475).
type linkRecord struct {
	args, sys    []string
	goos, inputs string
	complete     bool // every library found (target.LinkInputs)
}

var lastLink linkRecord

// linkerUnsaid says once a command that the linker did not list its own
// directories (linkSearchDirs).
var linkerUnsaid sync.Once

// linkSearchDirs are the directories after the -L ones that a link by
// cc, the compiler and its leading arguments, searches under flags
// (target.LinkSearchDirs: the compiler's and the linker's own), kept in
// cache's cc directory by the compiler's identity and the flags, as
// ccIsClang keeps its answer: two processes the first time, none after.
// None when neither says, and then not kept; nor when the linker did
// not list its own (linkerSaid false, target.LinkSearchDirs), which
// the link reports once a command (linkerUnsaid).
func linkSearchDirs(cc, flags []string, goos, cache string) (dirs []string, linkerSaid bool) {
	key := sha256.Sum256([]byte(target.CCIdentity(cc[0]) + "\x00" + strings.Join(cc[1:], "\x00") + "\x00\x00" + strings.Join(flags, "\x00") + "\x00\x00" + goos))
	dir := filepath.Join(cache, "cc")
	saved := filepath.Join(dir, hex.EncodeToString(key[:16])+".linkdirs")
	if b, err := os.ReadFile(saved); err == nil {
		return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n"), true
	}
	dirs, linkerSaid = target.LinkSearchDirs(cc, flags, goos)
	if len(dirs) == 0 || !linkerSaid {
		// Not kept: a compiler that does not answer now may later, and
		// a linker that did not say is asked again, and reported, on
		// every build rather than once (the leader's review of #2480).
		return dirs, linkerSaid
	}
	if whyMode {
		return dirs, true // nothing written into the cache (#2506)
	}
	os.MkdirAll(dir, 0o755)
	tmp := fmt.Sprintf("%s.%d", saved, os.Getpid())
	if os.WriteFile(tmp, []byte(strings.Join(dirs, "\n")+"\n"), 0o644) == nil {
		os.Rename(tmp, saved)
	}
	return dirs, true
}

// unitBitcode returns the LLVM backend's C unit compiled to bitcode by
// the IR's clang, from the cache or compiled into it, or "" when clang
// does not take it; flags are the build's own, without those that pick
// the C compiler's target, which the IR's clang has in tc.ir.
func unitBitcode(tc toolchain, flags []string, dir, cache, h, c string, temp bool) string {
	// GCC's flag that keeps functions apart is not clang's, which folds
	// none (noFoldFlag); and gcc's that keeps a frame record on every
	// path is LLVM's option for clang (noShrinkWrap), which refuses
	// gcc's: left in, the unit's bitcode failed to build, and the
	// program was quietly built without it.
	gccNoShrink := noShrinkWrap(false)[0]
	shrink := slices.Contains(flags, gccNoShrink)
	flags = slices.DeleteFunc(slices.Clone(flags), func(f string) bool { return f == noFoldFlag || f == gccNoShrink })
	if shrink {
		flags = append(flags, noShrinkWrap(true)...)
	}
	args := append(append(append([]string{}, tc.ir[1:]...), flags...), "-emit-llvm")
	bc := filepath.Join(cache, "obj", objectKey(tc.target, tc.ir[0], args, h, c)+".bc")
	key1 := strings.TrimSuffix(filepath.Base(bc), ".bc")
	if depCache != nil {
		// The bitcode of the files as they are now (#2426); its name,
		// with their digest, is in the IR module's flags and so in the
		// module object's key.
		if hit := depCache.Object(filepath.Dir(bc), key1, ".bc"); hit != "" {
			return hit
		}
	} else if _, err := os.Stat(bc); err == nil {
		return bc
	}
	src := filepath.Join(dir, "u0.bc.c")
	if os.WriteFile(src, []byte(c), 0o644) != nil {
		return ""
	}
	tmp := bc + fmt.Sprintf(".%d", os.Getpid())
	// Bitcode keeps the name of the file it was compiled from
	// (source_filename), which no -fdebug-prefix-map changes. In a build
	// that is not a debug one (temp: dir is the build's own, random) the
	// unit is read from standard input, named "-", so that the directory
	// is not in the object of the key: with its flags asking for debug
	// information (#2417), and without, where source_filename alone
	// named it and each build wrote other bytes under the key (#2453).
	// The compile still runs where the user stands, which a relative
	// path in $DEOX_CFLAGS is read from (rename's review). A debug
	// build's unit is named in the cache's directory of its sources,
	// which a debugger reads.
	argv := append(append([]string{tc.ir[0]}, args...), "-c", "-I", dir, "-o", tmp, src)
	var in io.Reader
	if temp {
		text, err := os.Open(src)
		if err != nil {
			return ""
		}
		defer text.Close()
		argv = append(argv[:len(argv)-1], "-x", "c", "-")
		in = text
	}
	var begun target.Compile
	if depCache != nil {
		// Before the source: clang reads "-" to the end of its
		// arguments' files, and lists no file for it.
		argv = append(argv[:len(argv)-1], append(target.DepFlags(tmp+".d"), argv[len(argv)-1])...)
		begun = depCache.Begin()
	}
	if _, err := tc.runBufferedIn("compile", "", argv, in); err != nil {
		os.Remove(tmp)
		os.Remove(tmp + ".d")
		return ""
	}
	if depCache != nil {
		placed, err := depCache.Place(filepath.Dir(bc), key1, ".bc", tmp, tmp+".d", "", begun)
		if err != nil {
			return ""
		}
		if placed == tmp {
			return depCache.Uncached(tmp)
		}
		return placed
	}
	if target.PlaceCached(tmp, bc) != nil {
		return ""
	}
	return bc
}

// irObjDir is where the IR module's object is kept: the cache's
// objects, or the build's own directory dir when the C unit's bitcode
// linked into it (wholeBC) was left out of the cache (#2426,
// DepCache.Uncached), whose path, a directory of this build's, would
// name a module object no build finds again.
func irObjDir(cache, dir, wholeBC string) string {
	if wholeBC != "" && filepath.Dir(wholeBC) != filepath.Join(cache, "obj") {
		return dir
	}
	return filepath.Join(cache, "obj")
}

// linksBitcode reports whether the IR's clang links -mlink-bitcode-file
// into a module it reads from an IR file: clang 17 does, 16 and earlier
// ignore it and leave the unit's functions undefined. A version it does
// not recognise is taken to.
func linksBitcode(tc toolchain) bool {
	out, err := exec.Command(tc.ir[0], append(append([]string{}, tc.ir[1:]...), "--version")...).Output()
	if err != nil {
		return true
	}
	return clangLinksBitcode(string(out))
}

// clangLinksBitcode reads clang's --version: LLVM 17, or Apple clang 16,
// which is LLVM 17, or later.
func clangLinksBitcode(version string) bool {
	m := clangVersion.FindStringSubmatch(version)
	if m == nil {
		return true
	}
	major, _ := strconv.Atoi(m[2])
	if m[1] != "" {
		return major >= 16
	}
	return major >= 17
}

var clangVersion = regexp.MustCompile(`(Apple )?clang version (\d+)\.`)

// compileJobs is how many compilers a build runs at once: -j, else
// $DEOX_JOBS, else the processors this process may use.
func compileJobs() int {
	if jobs > 0 {
		return jobs
	}
	if n, err := strconv.Atoi(os.Getenv("DEOX_JOBS")); err == nil && n > 0 {
		return n
	}
	return defaultJobs()
}

// defaultJobs is how many processes deox runs side by side when nothing
// says: the processors this process may use, GOMAXPROCS. It is not
// runtime.NumCPU, the machine's count: in a container held to 8 CPUs of
// a host's 32 by a quota, NumCPU is 32, and 32 compilers on 8 CPUs are
// throttled and slower than 8. GOMAXPROCS counts the quota, and is what
// the user sets to hold deox to fewer.
func defaultJobs() int { return runtime.GOMAXPROCS(0) }

// tccRuntime returns the runtime compiled by tcc, from the cache as
// runtimeObject's is, or why tcc cannot compile it. A failure is kept
// in the cache beside the object it would have been, so that a build
// that falls back to cc does not first wait for tcc to fail again.
func tccRuntime(tc toolchain, tcc string, flags []string, dir, h, rt string) (string, error) {
	key := objectKey(tc.target, tcc, flags, h, rt)
	rtDir := filepath.Join(cacheDir(), "rt")
	if err := os.MkdirAll(rtDir, 0o755); err != nil {
		return "", err
	}
	cached := filepath.Join(rtDir, key+".o")
	if _, err := os.Stat(cached); err == nil {
		return cached, nil
	}
	failed := filepath.Join(rtDir, key+".tcc-failed")
	if why, err := os.ReadFile(failed); err == nil {
		return "", fmt.Errorf("the runtime: %s", why)
	}
	tmp := cached + fmt.Sprintf(".%d", os.Getpid())
	args := append(append([]string{tcc}, flags...), "-c", "-I", dir, "-o", tmp, filepath.Join(dir, "deox.c"))
	if err := runQuiet(args); err != nil {
		os.Remove(tmp)
		if _, notRun := err.(*exec.Error); !notRun {
			os.WriteFile(failed, []byte(err.Error()), 0o644)
		}
		return "", fmt.Errorf("the runtime: %w", err)
	}
	if err := target.PlaceCached(tmp, cached); err != nil {
		return "", err
	}
	return cached, nil
}

// tccCompile compiles the C text of unit i with tcc into obj, renamed
// into place as every object is.
func tccCompile(tcc string, flags []string, dir string, i int, text, obj string) error {
	src := filepath.Join(dir, fmt.Sprintf("u%d.c", i))
	if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
		return err
	}
	tmp := obj + fmt.Sprintf(".%d", os.Getpid())
	if err := runQuiet(append(append([]string{tcc}, flags...), "-c", "-I", dir, "-o", tmp, src)); err != nil {
		os.Remove(tmp)
		return err
	}
	return target.PlaceCached(tmp, obj)
}

// runQuiet runs a compiler and returns its first line of complaint as
// the error when it fails.
func runQuiet(argv []string) error {
	out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput()
	if err == nil {
		return nil
	}
	if line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n"); line != "" {
		return errors.New(line)
	}
	return err
}

// tccWarning is the one line a fast build prints when tcc cannot build
// it and cc does instead.
func tccWarning(err error) {
	fmt.Fprintf(os.Stderr, "warning: tcc cannot compile %v; compiling with cc %s instead\n", err, target.FastLevel)
}

// stdRoot locates the standard library: $DEOX_STD when set, for work
// on the library itself, else the copy embedded in this binary, unpacked
// once per version into the cache directory.
func stdRoot() string {
	if s := os.Getenv("DEOX_STD"); s != "" {
		return s
	}
	root, err := stdlib.StdRoot(cacheDir())
	if err != nil {
		fmt.Fprintf(os.Stderr, "cannot unpack the standard library: %v\n", err)
		quit(1)
	}
	return root
}

// stdRootFor is stdRoot, except for a package inside a standard library
// source tree, which tests against that tree: its sibling packages must
// be the same packages, not the embedded copies.
func stdRootFor(dir string) string {
	if os.Getenv("DEOX_STD") == "" {
		// The parent of the directory itself, however it was named:
		// "std/io/" and "." have no useful parent as written.
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
		if root, ok := stdTreeOf(dir); ok {
			return root
		}
	}
	return stdRoot()
}

// cacheDir is deox's cache directory, target.CacheDir: the user's own
// ($DEOX_CACHE, else $XDG_CACHE_HOME/deox, else ~/.cache/deox, or
// %LocalAppData%\deox on Windows, else deox-cache-UID in the temporary
// directory), when it can be trusted, else one made for this process
// alone and removed when it quits (#2215).
func cacheDir() string {
	d := target.CacheDir()
	if d == "" {
		fatal(fmt.Errorf("no cache directory: set DEOX_CACHE to a directory of your own"))
	}
	return d
}

// quit ends the process with code, after removing the cache a build
// made for this process alone when no cache of the user's own could be
// trusted (target.RemoveProcessCache, #2215). Every end of the driver
// goes through it.
func quit(code int) {
	target.RemoveProcessCache()
	os.Exit(code)
}

// modCommand is `deox mod SUBCOMMAND [DIR]`, and `deox mod why PKG
// [DIR]`.
func modCommand(args []string) int {
	dir := "."
	if len(args) >= 1 && args[0] == "why" {
		// why PKG [DIR]
		if len(args) < 2 || len(args) > 3 {
			usage()
		}
		if len(args) == 3 {
			dir = args[2]
		}
		if err := modget.Why(dir, args[1], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	if len(args) == 2 {
		dir = args[1]
	}
	if len(args) < 1 || len(args) > 2 {
		usage()
	}
	var err error
	switch args[0] {
	case "tidy":
		err = modget.Tidy(dir, os.Stdout)
	case "verify":
		err = modget.Verify(dir, os.Stdout)
	case "graph":
		err = modget.Graph(dir, os.Stdout)
	case "download":
		err = modget.Download(dir, os.Stdout)
	case "vendor":
		err = modget.Vendor(dir, os.Stdout)
	case "allow":
		err = modget.Allow(dir, stdRoot(), os.Stdout)
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// serveLSP runs the language server on standard input and output until
// the client says exit. Standard output carries protocol frames and
// nothing else; everything the server has to say goes to standard error.
func serveLSP() int {
	// $DEOX_OS and $DEOX_ARCH choose the platform packages are
	// checked for, as they do for a build; the editor's target setting
	// replaces it.
	t, err := targetFromEnv(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "deox lsp:", err)
		return 2
	}
	err = lsp.New(lsp.Options{StdRoot: stdRoot(), Log: os.Stderr, Target: t}).Run(os.Stdin, os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "deox lsp:", err)
		return 1
	}
	return 0
}

// flagValue reads `-name VALUE` or `-name=VALUE` at the head of args and
// returns the value and how many arguments it took.
func flagValue(args []string, name string) (string, int, bool) {
	if v, ok := strings.CutPrefix(args[0], name+"="); ok {
		return v, 1, true
	}
	if args[0] == name && len(args) >= 2 {
		return args[1], 2, true
	}
	return "", 0, false
}

func main() {
	// A path that returns from main, rather than quit, removes the
	// process's own cache too (#2215).
	defer target.RemoveProcessCache()
	if len(os.Args) > 1 {
		cmdName = os.Args[1]
	}
	if code, ok := dispatch(os.Args[1:]); ok {
		quit(code)
	}
	if len(os.Args) == 2 && os.Args[1] == "lsp" {
		quit(serveLSP())
	}
	if len(os.Args) < 3 {
		if len(os.Args) == 2 {
			if line := usageLine(os.Args[1]); line != "" {
				// A command without its PATH: its own usage, not all.
				fmt.Fprint(os.Stderr, line)
				quit(2)
			}
		}
		usage()
	}
	cmd := os.Args[1]
	rest := os.Args[2:]
	if cmd == "cache" {
		// ls is answered there; why is a build that compiles nothing
		// (cachecmd.go, #2506).
		args, code, done := cacheCommand(rest)
		if done {
			quit(code)
		}
		cmd, rest = "build", args
	}
	if cmd == "mod" {
		quit(modCommand(rest))
	}
	if cmd == "cover" {
		quit(coverCommand(rest))
	}
	if cmd == "doc" {
		quit(doc.Main(rest, stdRoot, os.Stdout, os.Stderr))
	}
	if cmd == "prof" {
		quit(prof.Main(rest, os.Stdout, os.Stderr))
	}
	var err error
	if tgt, err = targetFromEnv(os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, err)
		quit(2)
	}
	// The command's flags, in any order, before PATH (flags.go).
	flags := buildFlags{
		backend:   backend,
		target:    tgt,
		targetSet: os.Getenv("DEOX_OS") != "" || os.Getenv("DEOX_ARCH") != "",
		sysroot:   os.Getenv("DEOX_SYSROOT"),
	}
	if rest, err = parseBuildFlags(cmd, rest, &flags); err != nil {
		fmt.Fprintf(os.Stderr, "deox %s: %v\n", cmd, err)
		quit(2)
	}
	backend, tgt, sysroot, trimPath, jobs = flags.backend, flags.target, flags.sysroot, flags.trimPath, flags.cjobs
	withNames = flags.with
	hardening = !flags.noHarden
	gui = flags.gui
	if cpuLevel = flags.cpu; cpuLevel != "" {
		if r := tgt.Resolve(); r.Arch != "amd64" || tgt.IsFreestanding() || tgt.IsWasm() {
			fmt.Fprintf(os.Stderr, "-cpu=%s names an x86-64 level, and the target is %s; build for linux/amd64, darwin/amd64 or windows/amd64, or leave -cpu out\n", cpuLevel, tgt)
			quit(2)
		}
	}
	if flags.buildmode == "firmware" {
		if !tgt.IsFreestanding() || tgt.Board == "" {
			fmt.Fprintf(os.Stderr, "-buildmode=firmware links a chip's program, and the target is %s; build for a chip or a core, as -target none-esp32c3/riscv32 or none-cortexm33/arm (docs/targets.md, \"Chips\")\n", tgt)
			quit(2)
		}
		firmware = true
	}
	if flags.buildmode == "c-archive" || flags.buildmode == "c-shared" {
		libMode, library, shared = flags.buildmode, true, flags.buildmode == "c-shared"
		if gui {
			fmt.Fprintf(os.Stderr, "-gui links a program, and -buildmode=%s builds a library, whose host's link says whether it has a console; drop -gui\n", libMode)
			quit(2)
		}
	}
	out, debug, profile, cov := flags.out, flags.debug, flags.profile, flags.cov
	verbose, bench, pkgJobs, targetSet := flags.verbose, flags.bench, flags.jobs, flags.targetSet
	mode, err := buildMode(cmd, flags.mode)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		quit(2)
	}
	if targetSet {
		switch cmd {
		case "check", "emit", "build":
		case "test":
			// A test is run, not only built, and this machine runs only
			// its own programs.
			if !tgt.IsHost() && !tgt.IsWasm() && tgt.Resolve().OS != "android" && tgt.Resolve().OS != "iossimulator" {
				fmt.Fprintf(os.Stderr, "deox test builds the tests and runs them, so its target can only be this machine (%s), wasi/wasm32, under wasmtime, android, through adb, or iossimulator, through simctl, not %s; run the tests on the target, or check that they compile with `deox check -target %s`\n", target.Host(), tgt, tgt)
				quit(2)
			}
		default:
			if !tgt.IsHost() {
				fmt.Fprintf(os.Stderr, "deox %s does not take a target; check, emit and build do\n", cmd)
				quit(2)
			}
		}
	}
	if len(rest) > 0 && len(rest[0]) > 1 && strings.HasPrefix(rest[0], "-") {
		// Not one of the command's flags: say which, before the list.
		fmt.Fprintf(os.Stderr, "deox %s: unknown flag %s; `deox help %s` lists its flags\n", cmd, rest[0], cmd)
		quit(2)
	}
	if len(rest) != 1 {
		if line := usageLine(cmd); line != "" {
			fmt.Fprint(os.Stderr, line)
			quit(2)
		}
		usage()
	}
	name := rest[0]
	if flags.sched != "" && flags.fuzz != "" {
		fmt.Fprintln(os.Stderr, "deox test: -fuzz and -sched do not go together: -sched runs the tests under the simulator, -fuzz runs one @fuzz function under the fuzzer; give one")
		quit(2)
	}
	if root, tree := treePattern(name); cmd == "check" && tree {
		quit(checkTree(root, os.Stdout, os.Stderr))
	}
	if root, tree := treePattern(name); cmd == "test" && tree {
		if flags.fuzz != "" {
			fmt.Fprintln(os.Stderr, "deox test: -fuzz fuzzes one function of one package; name its directory, not a tree")
			quit(2)
		}
		quit(testTree(root, pkgJobs, verbose, bench, flags.json, timing{on: flags.ct, time: flags.ctTime, rerun: flags.ctRerun}, mode, flags.sched, cov, os.Stdout, os.Stderr))
	}
	var st os.FileInfo
	st, err = os.Stat(name)
	if err != nil {
		fmt.Fprint(os.Stderr, missingPath(cmd, name, err))
		quit(1)
	}
	var src []byte // nil for a directory
	if !st.IsDir() {
		src, err = os.ReadFile(name)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			quit(1)
		}
	} else if cmd == "tokens" || cmd == "parse" {
		fmt.Fprintln(os.Stderr, cmd, "takes a file")
		quit(2)
	}
	if cmd == "get" {
		if err := modget.Get(name, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			quit(1)
		}
		return
	}
	if cmd == "test" {
		if !st.IsDir() {
			dir := filepath.Dir(name)
			fmt.Fprintf(os.Stderr, "deox test: %s is a file; deox test DIR runs the tests of the package in DIR: deox test %s\n", name, dir)
			quit(2)
		}
		opts := testrun.Options{StdRoot: stdRootFor(name), CC: os.Getenv("CC"), CFlags: userCFlags(), DepKeyed: depKeyed(), DepNamed: cflagsNamedFiles(userCFlags()), DepDirs: searchDirs(userCFlags()), Verbose: verbose, Bench: bench,
			Backend: backend, Clang: os.Getenv("DEOX_CLANG"), Mode: mode, With: withNames,
			Fuzz: flags.fuzz, FuzzTime: flags.fuzzTime, CT: flags.ct, CTTime: flags.ctTime, CTRerun: flags.ctRerun, FuzzCache: filepath.Join(cacheDir(), "fuzz"), Sched: flags.schedSeeds, SchedStrict: flags.schedStrict, Effects: flags.effects,
			Matched: os.Getenv("DEOX_TEST_MATCHED") == "1"}
		// testTree's word for this run alone: the tests it runs, and a
		// deox test one of them runs, do not inherit it.
		os.Unsetenv("DEOX_TEST_MATCHED")
		if tgt.IsWasm() {
			opts.Target, opts.Sysroot = tgt, sysroot
		}
		if o := tgt.Resolve().OS; o == "android" || o == "iossimulator" {
			tc := selectToolchain(tgt, sysroot, hostEnv())
			dir, err := os.MkdirTemp("", "deox-probe-")
			if err != nil {
				fatal(err)
			}
			err = tc.preflight(dir)
			os.RemoveAll(dir)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				quit(1)
			}
			opts.Target, opts.CC, opts.CFlags = tgt, tc.cc[0], append(append([]string{}, tc.cc[1:]...), opts.CFlags...)
		}
		if cov != nil {
			opts.Cover, opts.CoverCount, opts.CoverPkg, opts.CoverProfile = true, cov.mode == "count", cov.pkgs, cov.profile
		}
		var report io.Writer = os.Stdout
		var events *testrun.JSONWriter
		if flags.json {
			// One event a test and one for the package, in place of the
			// report they are read from.
			events = testrun.NewJSONWriter(os.Stdout, name)
			report = events
		}
		res, err := testrun.Run(opts, name, report)
		if events != nil {
			events.Close(err)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			quit(1)
		}
		if res.Failed > 0 {
			quit(1)
		}
		return
	}
	switch cmd {
	case "tokens":
		toks, errs := lexer.All(src)
		for _, t := range toks {
			fmt.Printf("%s\t%s\n", t.Pos, t)
			if t.Kind == token.EOF {
				break
			}
		}
		for _, e := range errs {
			fmt.Fprintf(os.Stderr, "%s:%v\n", name, e)
		}
		if len(errs) > 0 {
			quit(1)
		}
	case "parse":
		f, err := parser.ParseFile(name, src)
		if f != nil {
			ast.Fprint(os.Stdout, f)
		}
		if err != nil {
			for _, e := range err.(parser.ErrorList) {
				fmt.Fprintln(os.Stderr, e)
			}
			quit(1)
		}
	case "check":
		check(name, src)
		fmt.Println("ok")
	case "emit":
		if backend == "llvm" {
			info := check(name, src)
			c, ir, err := cgen.GenerateLLVM(info)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				quit(1)
			}
			fmt.Print(ir)
			fmt.Print("\n; ---- the bridging C unit ----\n")
			for _, line := range strings.Split(c, "\n") {
				fmt.Println("; " + line)
			}
			return
		}
		c, _ := generate(name, src)
		fmt.Print(c)
	case "build":
		if cov != nil && cov.profile != "" {
			fmt.Fprintln(os.Stderr, "-coverprofile is for deox test; a program built with -cover writes its profile into the directory $DEOX_COVERDIR names when it runs")
			quit(2)
		}
		build(name, out, src, debug, profile, mode == "fast", cov)
	default:
		usage()
	}
}

// stdTreeOf returns the standard library source tree dir is inside: the
// nearest ancestor that holds prelude/prelude.dx, as crypto/sha256 is two
// levels below it.
func stdTreeOf(dir string) (string, bool) {
	for d := filepath.Dir(dir); ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "prelude", "prelude.dx")); err == nil {
			return d, true
		}
		if filepath.Dir(d) == d {
			return "", false
		}
	}
}
