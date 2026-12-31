package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// command describes one subcommand. The table below is the one place
// the commands are listed: usage(), `deox help`, the shell completions,
// the package comment of main.go and the command list of the README are
// all its text, and a test holds the last two to it.
type command struct {
	name string
	// args is the synopsis after the name; lines are what the summary
	// says, the first beside the synopsis and the rest under it.
	args  string
	lines []string
	// flags are the flags the command takes, for the completions; long
	// is the rest of `deox help NAME`.
	flags []string
	long  string
}

const (
	withHelp   = "-with NAME, or NAME,NAME, builds the files whose @build condition asks for with(\"NAME\") (SPEC §8.5), as\n-with blas builds std/linalg on BLAS and LAPACK (docs/numerics.md); a build without it is the portable one."
	targetHelp = "-target OS/ARCH works for another platform: linux, linux-musl, android, darwin, ios, iossimulator, openbsd, freebsd,\nnetbsd, windows, or none (no system: build writes an object for a host to link) on amd64 or arm64,\nriscv64 on linux, the BSDs and none, arm on linux (armv7) and none (a Cortex-M4, or a core: none-cortexm0p, none-cortexm33), 386 on linux, riscv32 on none (or a chip of it: none-esp32c3, none-esp32c6, none-esp32h2), and wasi/wasm32 (a .wasm module; test runs it under wasmtime) (default: this machine, or $DEOX_OS/$DEOX_ARCH). The C compiler\nfor another target is $CC, else the mingw-w64 gcc for windows, the NDK's clang ($ANDROID_NDK_HOME) for android\n(test runs it through adb), Xcode's through xcrun for ios and iossimulator (test runs the simulator's), else zig cc when zig is installed, else clang --target=TRIPLE; -sysroot DIR (default $DEOX_SYSROOT) is passed to it as --sysroot. -backend=llvm emits the user's functions\nas LLVM IR, compiled by clang."
	modeHelp   = "-fast compiles the C at -O0 with cc: tcc, which $DEOX_TCC names or PATH has with $CC unset,\nis left out until its frames can be measured (#2358), and the build says so; -O (or -release) at -O2. build is -O unless told\notherwise, run and test -fast; $DEOX_MODE=fast or release changes that default for all three. The\nLLVM backend builds and runs at -O2 in either mode, and tests at -O1, or -O2 with -release."
	jobsHelp   = "-j N (default: $DEOX_JOBS, else the processors deox may use, GOMAXPROCS) is how many C units are compiled at\nonce: the packages, the runtime and the IR unit of -backend=llvm."
	coverHelp  = "-cover counts the statements that run, in the package under test or, with -coverpkg, in the\npackages named (import paths, PATH/..., ./... for the module, ... for everything); -covermode=set\n(the default) records whether a block ran, count how many times. Either backend counts."
)

var commands = []command{
	{name: "tokens", args: "FILE", lines: []string{"print the token stream"}},
	{name: "parse", args: "FILE", lines: []string{"print the syntax tree"}},
	{name: "check", args: "PATH", lines: []string{"type-check the package at PATH (a file or a directory); DIR/... for every package below DIR"},
		flags: []string{"-target", "-sysroot", "-with", "-buildmode"}, long: "usage: deox check [-target OS/ARCH] [-sysroot DIR] [-with NAME] [-buildmode MODE] PATH\n       deox check [-target OS/ARCH] [-with NAME] [-buildmode MODE] DIR/...\n       deox check -why noblock|noalloc|nopanic|realtime PATH NAME\n\nDIR/... checks every package below DIR in one process, for one target: each package's errors as\nfor one directory, then a line per package, ok, FAIL, or skip for a package that has no file for\nthe target (std/os for none), which is not a failure; the exit status is 1 when a package failed.\n\n-buildmode=c-archive or c-shared checks the package as the library deox build would make (the\ndefault, exe, as a program): an export's parameters, result and exported value must then be\ntypes the library's C header can spell, a number, a bool, a raw pointer to one, an extern \"c\" fn\nor a @c struct of those, and an Option, an array by value, i128, a tuple or a struct that is not\n@c is refused. A program's exports are its own C's or assembly's, which read deox's types: std's\nfreestanding runtime exports an array of contexts its assembly reads, and an export may take a\nu128 or an array of secrets from C built into the same program (SPEC §9).\n\n-why prints why the function NAME of the package at PATH (fn, or Type.method) does not keep the\neffect (docs/effects.md): every operation in its reach that breaks it, under the calls that\nreach it, each at its file and line.\n\n" + targetHelp + "\n\n" + withHelp},
	{name: "emit", args: "PATH", lines: []string{"print the generated C"},
		flags: []string{"-backend=c", "-backend=llvm", "-target", "-sysroot", "-with"}, long: targetHelp + "\n\n" + withHelp},
	{name: "build", args: "PATH", lines: []string{
		"compile the package at PATH to an executable (-o NAME; -g for a debugger; -profile for exact profiles)",
		"check, emit and build take -target OS/ARCH to work for another platform"},
		flags: []string{"-o", "-g", "-trimpath", "-profile", "-fast", "-O", "-release", "-j", "-cover", "-covermode=set", "-covermode=count", "-coverpkg=", "-backend=c", "-backend=llvm", "-target", "-sysroot", "-with", "-buildmode=exe", "-buildmode=c-archive", "-buildmode=c-shared", "-buildmode=firmware", "-hardening=off", "-cpu", "-gui"},
		long:  "usage: deox build [-g [-trimpath]] [-profile] [-fast|-O] [-j N] [-cover] [-o OUT] [-backend=c|llvm] [-target OS/ARCH] [-sysroot DIR] [-with NAME] [-buildmode=exe|c-archive|c-shared|firmware] [-hardening=off] [-cpu LEVEL] [-gui] PATH\n\n" + modeHelp + "\n" + jobsHelp + "\n\n-g builds without optimisation and with what a debugger needs (docs/debugging.md; under\n-backend=llvm lines and names, not yet locals); -profile keeps\nframe pointers so that a profile or a task dump walks every stack. A program built with -cover\nwrites a profile into the directory $DEOX_COVERDIR each time it ends.\n\nThe same sources, compiler and flags give the same executable byte for byte, wherever and whenever\nit is built. A -g build names its sources where they are; -trimpath names them relative to the\nmodule's root instead, so that a debug build is the same on every machine too.\n\n-buildmode=c-archive writes a static library (-o libNAME.a, the default) and its header (libNAME.h)\ninstead of a program: the package has no main, and C calls its @export functions, from any thread;\nthe runtime starts on the first call (docs/mobile.md). A program links at most one deox c-archive,\neach carrying the runtime: build any other deox library in it with -buildmode=c-shared, which\nwrites a shared library\n(libNAME.so, libNAME.dylib on macOS) that shows its exports and nothing else. Its runtime's threads never\nstop: on ELF targets the library stays loaded once opened, whatever dlclose says; on macOS\nunloading a deox dylib is not supported yet, and crashes the host.\n\n-buildmode=firmware, for a chip (-target none-esp32c3/riscv32) or a core (none-cortexm0p/arm, on\nqemu's microbit, and none-cortexm33/arm, on qemu's mps2-an505), links the program with its board host\nand linker script into an ELF (-o NAME.elf, the default): for a chip, whose entry its bootloader jumps\nto, with beside it the app image the bootloader loads from flash (NAME.bin), as esptool's elf2image\nwould; for a core, whose vector table it resets through (docs/microcontrollers.md, step 4).\n\nA program is built with stack canaries and, on ELF systems, as a position-independent executable\nwith full RELRO and a stack that is not executable; -hardening=off leaves them out (docs/hardening.md).\n\n-cpu=x86-64-v2, x86-64-v3 or x86-64-v4 lets an amd64 program use what that level of CPU has,\nAVX2 and fused multiply-add from v3: the program checks before main that the CPU has them, and\npanics with what it lacks (docs/simd.md).\n\n-gui links a Windows program for the GUI subsystem: no console opens, and what it prints goes\nnowhere. Elsewhere it changes nothing (docs/gui.md).\n\n" + targetHelp + "\n\n" + withHelp + "\n\n" + coverHelp},
	{name: "run", args: "PATH [ARG...]", lines: []string{"build the package at PATH into the cache and run it with the arguments"},
		flags: []string{"-fast", "-O", "-release", "-j", "-backend=c", "-backend=llvm", "-with"},
		long:  "usage: deox run [-fast|-O] [-j N] [-backend=c|llvm] [-with NAME] PATH [ARG...]\n\n" + modeHelp + "\n" + jobsHelp + "\n\nThe program gets the arguments after PATH, this process's standard streams and environment, and\nits exit status is deox's. The executable is kept in the cache, so a second run of the same\nsources links nothing.\n\n" + withHelp},
	{name: "repl", args: "[-json]", lines: []string{"read declarations, statements and expressions one input at a time, run each and show its value and type"},
		flags: []string{"-json"},
		long:  "usage: deox repl [-json]\n\nA session is a script typed an input at a time (docs/repl.md): declarations join its package,\nstatements are the body of its main, and an expression is shown with its type and value. A let of\na later input hides the same name of an earlier one; a declaration replaces the earlier one of its\nname when the session still checks with it. An input with an error leaves the session as it was.\nInputs are run in a process that keeps the session's values, where this machine has a C compiler\nand loads shared objects, and checked only elsewhere. Imports resolve as those of a file of the\ncurrent directory.\n\n-json reads requests and writes replies as JSON, one object a line, for a notebook's kernel\n(editors/jupyter).\n\n:type EXPR, :list, :save FILE, :reset, :replay, :help and :quit are its commands."},
	{name: "test", args: "DIR", lines: []string{
		"build the test binary of the package at DIR and run its @test functions; DIR/... for every package below DIR",
		"-cover reports the share of the package's statements the tests ran,",
		"-coverprofile=FILE writes the profile, -coverpkg=PATH,... instruments other packages"},
		flags: []string{"-v", "-json", "-bench", "-fuzz=", "-fuzztime=", "-sched=", "-effects", "-ct", "-cttime=", "-ctrerun", "-fast", "-O", "-release", "-p", "-cover", "-covermode=set", "-covermode=count", "-coverpkg=", "-coverprofile=", "-backend=c", "-backend=llvm", "-with"},
		long:  "usage: deox test [-v] [-json] [-bench] [-fuzz=NAME [-fuzztime=D]] [-sched=seed:N|seeds:K[,strict]] [-effects] [-ct [-cttime=D] [-ctrerun]] [-fast|-O] [-cover] [-covermode=set|count] [-coverpkg=PATH,...] [-coverprofile=FILE] [-backend=c|llvm] [-with NAME] [-p N] DIR\n       deox test [flags] DIR/...\n\n-v prints each test as it runs; -json writes, in place of the report, a JSON object a line: one for\neach test when it has ended, {\"Action\": \"pass\" or \"fail\", \"Package\": DIR, \"Test\": NAME, \"Elapsed\":\nseconds, \"Output\": what it printed, when it failed}, then one for the package with no Test, whose\nOutput holds the compiler's errors when it did not build; the names are those of go test -json.\n-bench runs the @bench functions after the tests, and builds them\nwith -O whatever the mode; -backend=llvm builds the tests with the LLVM backend.\n\nA @fuzz function runs with the tests over its corpus, the files of testdata/fuzz/NAME and the\nempty input. -fuzz=NAME fuzzes it instead: the package is built with coverage counting and\nAddressSanitizer, and inputs are made from the corpus until one makes it fail, which is written\nto testdata/fuzz/NAME so that the tests run it from then on; -fuzztime=D (30s, 5m) stops after D.\nThe inputs that reach new code are kept in the cache and fuzzing starts from them next time.\n\nA @ct_test(N) function runs with the tests once on N zero bytes, once on a fixed pattern of N\nbytes and once on N random ones. -ct then times each, built with -O, on inputs of the three\nclasses chosen at random, by the cycle counter, and fails it when Welch's t of the zeros or of\nthe pattern against the random bytes exceeds 10 before -cttime=D (default 10s) runs out: its\ntime depends on its input, and the report names the class. DEOX_CT_STATS=1 in the environment\nadds each class's mean and spread, and its difference from the random bytes with a nominal\ninterval; DEOX_CT_FULL=1 runs the whole -cttime, without the stop at 10; DEOX_CT_CYCLES=1 adds core\ncycles and instructions as a diagnostic, Linux on x86-64 only. -ctrerun times again, for six\ntimes as long, each test that passed with a |t| of 3 or more, says for each class at 3 or more\nwhether its t grew as a real difference's would (by its square root), and fails the test if the\nrerun passes 10. -cttime and -ctrerun are refused without -ct.\nA pass is evidence on this machine, not proof.\n\n-sched=seed:N runs each test under the simulator (docs/simulation.md) with the seed N: every task\non one thread, in an order the seed draws, on a virtual clock; -sched=seeds:K runs it under the\nseeds 1 to K. A test written @test(seeds: K) is run so without the flag. The same seed gives the\nsame schedule, and the smallest seed that fails is reported with the command that reruns it.\nA run that called C code says which: what it did is outside the simulation. ,strict (or strict\nalone, each test under its own seeds or the seed 1) makes the first such call a failure.\nA failure is shrunk to the faults and switches it needs and kept in testdata/sched/NAME/SEED,\nwhich every later run replays first.\n\n-effects checks at run time what the checker trusts of a declared effect (docs/effects.md): each\nfunction and builtin declared @noalloc, @noblock, @nopanic or @realtime tells the runtime so while it\nruns, and the runtime aborts, naming it, when it allocates, frees, parks, panics, moves a shared\ncount or writes to a file against what it declared. A pass shows that no declaration\nlied on the paths the tests ran.\n\n" + modeHelp + "\n\n" + coverHelp + "\n-coverprofile=FILE keeps the profile, in the format of Go's, for deox cover. test runs what it\nbuilds, so it takes only this machine as its target.\n\nDIR/... (or ... for the current directory) tests every package below DIR: each directory that\nholds a .dx file, but for testdata, vendor and those whose name starts with a dot or an\nunderscore. The packages are built and run -p at a time (default: the number of processors)\nand reported a line each, in order, with the output of those that failed; the last line counts\nthem, and with -cover gives the coverage of the merged profile, which -coverprofile keeps. With\n-ct they are timed one at a time unless -p is given, since timings side by side measure each other.\n\nA test binary is run with its soft limit on core files at one byte, so that a test that panics, as\nmany do on purpose, leaves no core and starts no collector of them; DEOX_TEST_CORES=1 in the\nenvironment leaves the limit as it is, for whoever debugs a crash and wants the core.\n\nDEOX_TEST_BATCH=1 runs a package's tests in one process, one after another, where each is\notherwise a process of its own, as it is by default on android and iossimulator, where a launch\ncosts far more than most tests (DEOX_TEST_BATCH=0 turns it off there): each starts with the exit code cleared, in the directory the\nprocess started in, with the environment the process started with, and a CPU profile a test\nstarted and left running is stopped and written after it, as its own process's end would; a test that ends the process (a panic, a signal, an exit, its timeout)\nhas the verdict it has alone, the tests after it running in another. DEOX_TEST_BATCH=reverse\nruns them from the last to the first, to find a test that passes only after another. -cover, a\nsanitizer in the C flags, the simulated tests and a package whose own files declare a package-level\nbinding that can change (a let mut, or a let holding a channel, a closure, or a builtin handle to\nstate that changes: a mutex, an atomic, a file) keep a process per test, and so does such a binding\nof a package it imports, but for a let mut of a number, bool or rune or an array or struct of them, which\nthe batch sets back before each test to what the initialisers left in it (std/log's level and stamps).\n\n" + withHelp},
	{name: "cover", args: "-func=FILE", lines: []string{"print the coverage of each function in a profile, and the total"},
		flags: []string{"-func=", "-html=", "-o"},
		long:  "usage: deox cover -func=FILE\n       deox cover -html=FILE -o OUT.html\n\nFILE is a profile written by `deox test -coverprofile=FILE`, or a directory of the profiles\na program built with `deox build -cover` wrote into $DEOX_COVERDIR."},
	{name: "cover", args: "-html=FILE -o OUT", lines: []string{"write a page of the sources with what ran and what did not"}},
	{name: "fmt", args: "PATH...", lines: []string{
		"rewrite the .dx files at PATH (files or directories) in the canonical style; -l lists instead,",
		"-d prints what would change as a diff, and - formats standard input to standard output"},
		flags: []string{"-l", "-check", "-d"},
		long:  "usage: deox fmt [-l|-check|-d] PATH...\n       deox fmt -\n\n-l (or -check) lists the files that are not in the canonical style and changes nothing; -d prints\nthe change to each as a unified diff. Both exit with status 1 when any file would change, so\neither is the check of a commit hook or of CI. `deox fmt -` reads a file from standard input and\nwrites it formatted to standard output; a syntax error goes to standard error with status 1 and\nnothing is written."},
	{name: "fix", args: "PATH...", lines: []string{"make the fixes the errors of the packages at PATH spell out; DIR/... for every package below DIR"},
		flags: []string{"-n", "-d", "-effects"},
		long:  "usage: deox fix [-n|-d] [-target OS/ARCH|all] [-only TITLE] [-effects] PATH...\n       deox fix [-n|-d] [-target OS/ARCH|all] [-only TITLE] [-effects] DIR/...\n\n-effects writes instead, before each pub function, the checked effects the checker infers for it\n(docs/effects.md): @realtime, or @nopanic or @noalloc and @noblock, the strongest that hold. A\nfunction of another package keeps only what it declares, so this is what makes them its API.\n\nChecks each package and makes the changes its errors call for when there is one change to make:\nlet mut for var and for a bare mut, mut on a let that is changed, & on an argument to a mut\nparameter, .copy() on a borrow that must be owned, the import of the one package a name can\nmean, the removal of an import nothing uses, and others the messages spell out. Then it checks\nagain, until a round fixes nothing, and writes the files. A line is printed for each fix.\nA choice, such as the arms a match lacks, is left to an editor, which offers it as a quick fix.\nAn error the last round leaves with no fix is said on stderr, FILE:LINE:COL: no fix for: and its\nmessage, and the status is then 1, as the package still does not check; it is 0 when every error\nwas fixed or there was none.\n\n-n lists the fixes and -d prints them as a unified diff; neither writes, and both exit with\nstatus 1 when there is anything to fix. Only the files of the packages named are changed.\n\n-target checks for that system instead of this one, OS/ARCH or a comma-separated list, and all\nfor every system: a file built for some systems only is fixed when one of them is named. With\nseveral, a file is changed only where every system that builds it makes the same fix; one right\nfor some of them only is said on stderr and not made. Likewise, with several targets, a \"no fix\nfor\" line and status 1 come only for an error left on every target that checked the file; with\none target, all are reported. An import is removed only when no file of\nits package names it, whatever system the file is for. A directory of programs, two files or\nmore each with its own main as examples/ is, is fixed program by program. -only makes only the\nfixes whose title, as printed, starts with TITLE: -only \"Remove the unused import\"."},
	{name: "explain", args: "PATH", lines: []string{"list what the checker decided that the source does not write: copies, kept parameters, asked bounds, adapters, and why"},
		long: "usage: deox explain PATH\n\nA value is copied where it is taken, and nothing in the source says so (SPEC §2.2). deox explain\nlists, for the package at PATH (a file or a directory), each place where a copy is made and its\nsource stays in use, which takes a count on its buffer: the file, line and column, what is copied,\nits type and why. A copy that is the last use of its variable is a move, costs nothing and is not\nlisted, nor is a copy of what holds no buffer, a number or a struct of numbers.\nA copy that a change inside it forces within one loop, of a value that holds a List, a Map, a\nSet or a string, also says so: each turn of that loop copies whole the buffers the change writes\ninto.\n\nIt also lists what the checker read from bodies and the source does not write: each parameter a\nfunction keeps with no mode written, each bound a body asks of a type parameter with none\nwritten, each with the line of the body that decided it, and each function or value that lends\nwhere a type that keeps is wanted, which an adapter stands for and drops what it was given after\nthe call.\n\nThe language server shows the same as inlay hints: copy, own, : copyable, adapter."},
	{name: "bind", args: "HEADER", lines: []string{"print the deox declarations of a C header, read by clang: functions, structs, types, constants"},
		flags: []string{"-l", "-prefix", "-all", "-effects", "-I", "-D", "-o"},
		long:  "usage: deox bind [-l LIB] [-prefix NAME] [-all] [-effects] [-dir DIR] [-I DIR] [-D NAME[=VALUE]] [-o FILE] HEADER\n\nclang reads the header ($DEOX_CLANG, else clang on PATH) and what it declares, with the headers\nunder a directory named after it (foo/ for foo.h), is written as deox: extern \"c\" functions, @c structs, named types over the ffi\npackage's, enums as a type and constants, unions as their bytes, bit-fields as @bits structs, and\nthe macros whose value, as written or as expanded, is a number, a string or a constant expression\nof the others. What they use from other headers is written too. What deox cannot say, a long\ndouble, an inline function, is left out with a comment that says why.\n\n-l LIB adds link \"LIB\"; -prefix NAME binds only the names that start with NAME; -dir DIR binds\nthe headers under DIR as well, for an umbrella header such as SDL3/SDL.h; -all binds\nwhat every header declares, the system's too. -effects writes, commented above each function,\nthe checked effects it may be declared with (docs/effects.md), for its author to keep those the\nlibrary promises: a C function keeps none until it is declared with it. -I and -D go to clang. -o FILE writes the file\ninstead of printing it. The result is formatted and meant to be edited: a pointer that is a\nbuffer, an int that is a bool or a flag set, a struct that should be opaque are for its author\nto say."},
	{name: "expand", args: "PATH NAME[TYPE]", lines: []string{"print a function that walks the fields of a type as it is for TYPE, unrolled, and check it"},
		long: "usage: deox expand PATH NAME[TYPE, ...]\n\nNAME is a generic function of the package at PATH; TYPE is written as the package writes it:\nPoint, shape.Shape, Pair[int, string]. Each `for f in fields[T]` is unrolled, a block a field\nwith a `// field NAME` line above it, and f.name, f.index and f.get(v) are what they are in that\nround. The result is printed as source, then checked beside the package it came from: an error is\nreported at its line in what was printed, as expansion:LINE:COL (docs/reflection.md)."},
	{name: "web", args: "PATH", lines: []string{"build the program for wasi/wasm32 into a directory with a page that runs it in a browser: app.wasm, deox_host.js, index.html"},
		flags: []string{"-o", "-g", "-sysroot", "-jspi", "-asyncify", "-names"},
		long:  "usage: deox web [-g] [-test] [-jspi|-asyncify] [-names] [-backend=c|llvm] [-o DIR] [-sysroot DIR] PATH\n\nBuilds the program as deox build -target wasi/wasm32 does, with the backend -backend names, into DIR/app.wasm (default web/), and\nwrites beside it deox_host.js, which runs a module in a page or in node, and index.html, a page that\nruns the program and shows its output. Serve the directory: a page cannot load a module from a\nfile:// address. The page passes ?arg=X&arg=Y as the program's arguments.\n\nThe host gives a program WASI over the page: files in memory, under /, gone when it ends; the\nclocks; randomness; no environment and no standard input. A sleep or a fetch (std/web, the page's fetch) parks\nits task, and the scheduler returns to the page's event loop until a timer or the response wakes it,\nso the page goes on meanwhile, in any browser: nothing needs JavaScript Promise Integration. Other pages import deox_host.js and call run(wasm, options) (docs/freestanding.md).\n\nTwo modules are written: DIR/app.wasm, with Asyncify, and DIR/app.jspi.wasm, without it, 30 to 45% smaller gzipped,\nwhose tasks park through the browser's JavaScript Promise Integration. deox_host.js gives a browser with JSPI\n(Chromium 137, Firefox 153 and Safari 27 or later, WebKitGTK 2.54.4, node 26) app.jspi.wasm and any other\napp.wasm, and app.wasm too where app.jspi.wasm fails before the program starts; ?module=asyncify asks\nfor app.wasm (docs/chapters/web.md). -jspi builds app.jspi.wasm alone, as app.wasm, for those browsers only,\nand -asyncify app.wasm alone: one build, for a quicker loop.\n\nThe module has no name section: a trace of it, in a browser's developer tools or a profiler, names\nits functions by their index (wasm-function[42]). With -names, or with -g, it keeps their names.\n\nWith -test, PATH is a package directory, and its tests are built in place of a program, into\nDIR/tests.wasm, with deox_test.js and a page that runs each test in a fresh instance of the module\nand prints what deox test prints: a test that panics fails alone. Other pages import deox_test.js\nand call runTests(wasm, options) (docs/course.md).\n\nThe host, the test runner and the standard library's JavaScript are written without their\ncomments, and nothing else changed (internal/jsstrip); with -g, as the repository has them."},
	{name: "get", args: "DIR", lines: []string{"fetch the git dependencies of the module above DIR and write deox.lock and deox.sum"}},
	{name: "mod", args: "tidy DIR", lines: []string{
		"drop the requirements nothing imports, then fetch; mod verify DIR checks deox.sum;",
		"mod download fetches what deox.lock pins, mod vendor copies it under vendor/, mod graph and mod why PKG explain it,",
		"mod allow writes an allow line for each dependency with what it uses"},
		flags: []string{"tidy", "verify", "download", "vendor", "graph", "why", "allow"},
		long:  "usage: deox mod (tidy|verify|download|vendor|graph|allow) [DIR]\n       deox mod why PKG [DIR]\n\ntidy      drop the requirements nothing imports, then fetch (deox get)\nverify    hash the dependencies again, in vendor/ or in the module cache, and compare with deox.sum\ndownload  fetch into the module cache what deox.lock pins, check it against deox.sum, build nothing\nvendor    copy the dependencies under vendor/, from which the module is then built, offline\ngraph     print the requirement graph: MODULE REQUIRED WHERE, an edge a line\nwhy PKG   print the shortest chain of imports from the module to the package or module PKG\nallow     write into deox.mod an allow line for each dependency no line covers, granting what it\n          uses today on every hosted target, tests included (docs/capabilities.md)"},
	{name: "audit", args: "DIR", lines: []string{"list what each module built for DIR uses: files, network, environment, processes, clock, randomness, C, unsafe; -json"},
		flags: []string{"-json"},
		long:  "usage: deox audit [-json] DIR\n\nChecks the package at DIR for every hosted target and prints, for each module of its build, the\ncapabilities its code uses (fs, net, env, process, clock, random, ffi, unsafe) at each place it names something of\nanother module or of the standard library that uses them, its unsafe blocks with the function\nand the lines they span, its extern \"c\" declarations, link lines and header imports, and its\ncalls to them (docs/capabilities.md). A line that only some targets build is followed by them.\n-json writes one object a line instead, for a CI job to compare with the last release's. Each module\nis shown with its grant when deox.mod has allow lines, and a use beyond one is written to standard\nerror as deox build would refuse it, and makes the audit exit 1."},
	{name: "doc", args: "PATH", lines: []string{"print the documentation of the package at PATH, or of one NAME in it; -html -o DIR writes a site"},
		flags: []string{"-all", "-brief", "-html", "-o", "-target"},
		long:  "usage: deox doc [-all] [-target OS/ARCH] PATH [NAME]\n       deox doc [-all] [-target OS/ARCH] -brief PATH NAME...\n       deox doc [-all] [-target OS/ARCH] -html -o DIR PATH...\n\n-brief prints each NAME on one line, its signature and the first sentence of its doc, a type with\nits methods below it. -all includes what is not exported. A standard package is named by its\nimport path, and std is the whole standard library. -target documents the files another platform builds (default: this\nmachine, or $DEOX_OS/$DEOX_ARCH)."},
	{name: "prof", args: "FILE", lines: []string{"print a profile the program wrote (DEOX_CPUPROFILE, DEOX_MEMPROFILE): -tree, -collapsed, -html OUT"},
		flags: []string{"-top", "-tree", "-collapsed", "-html", "-sample"},
		long:  "usage: deox prof [-top N] [-tree] [-collapsed] [-html OUT] [-sample NAME] FILE"},
	{name: "lsp", lines: []string{"serve the Language Server Protocol on standard input and output"}},
	{name: "gdb-script", lines: []string{"print the path of the script that makes gdb show a program as its source reads; lldb-script for lldb"},
		flags: []string{"-print"},
		long:  "usage: deox gdb-script [-print]\n       deox lldb-script [-print]\n\nWrites the script into the cache and prints its path; -print writes the script itself to\nstandard output. A program built with -g carries gdb's script, which gdb loads when the program\nis under its auto-load safe-path; otherwise, or for any program:\n\n  gdb:   echo \"source $(deox gdb-script)\" >> ~/.gdbinit\n  lldb:  echo \"command script import $(deox lldb-script)\" >> ~/.lldbinit\n\ndocs/debugging.md says what the scripts add."},
	{name: "lldb-script", lines: []string{"the same for lldb"},
		flags: []string{"-print"},
		long:  "usage: deox lldb-script [-print]\n\nSee `deox help gdb-script`."},
	{name: "version", lines: []string{"print the version, the commit and date it was built from, and the toolchain it will use"},
		long: "usage: deox version\n\nAlso -version and --version. The first line is `deox VERSION`: the tag of a release, or the\ncommit of a build from a checkout."},
	{name: "env", args: "[NAME]", lines: []string{"print the cache directory, the standard library, the target and the C compiler in use"},
		long: "usage: deox env [NAME...]\n\nPrints NAME=value lines, each a setting as this run resolves it from the environment; with names,\nthe values alone, one a line.\n\nDEOX_CACHE is $DEOX_CACHE, else $XDG_CACHE_HOME/deox, else ~/.cache/deox (%LocalAppData%\\deox on\nWindows), else deox-cache-UID in the temporary directory; a relative $XDG_CACHE_HOME or $HOME is passed by, and a\nrelative $DEOX_CACHE is refused. Off Windows it is used when this user owns\nit and no one else, its group included, can write into it; deox makes it 0700. One that is\nrefused is said on the standard error, with what fixes it, and the run caches in a directory of its\nown, removed when it ends; DEOX_CACHE and DEOX_MODCACHE still name the refused one."},
	{name: "cache", args: "ls|why PATH", lines: []string{"list what the build cache holds, or say why a build of the program at PATH would take its objects or not"},
		flags: []string{"ls", "why", "-json", "-trimpath"},
		long:  "usage: deox cache ls [-json]\n       deox cache why [-json] [-trimpath] [build flags] PATH\n\nls prints each directory of the cache (`deox env DEOX_CACHE`) with the files it holds, their\nbytes, and the oldest and newest of them, and how many executables deox run's records point to.\n\nwhy looks up every key a build of PATH with the same flags would, and compiles nothing: the\nruntime's and each unit's object, and the executable when all of them are there, each a hit or\na miss with the reason the cache can tell. A file it read that appeared, went or changed since\nthe object was written is named; a key in no record says that the compiler, a flag or the text\ndiffers from every build kept; a link whose libraries were not all found is never kept, and the\nlibrary is named.\n\nwhy does not take, yet (#2506):\n  -g               a debug build writes its sources into the cache before it compiles\n  -fast            tcc's objects are not looked up\n  -cover           a coverage build's units are not looked up\n  -backend=llvm    the IR's objects are not looked up\n  -target of wasm or a freestanding system   only a hosted build's keys are looked up\n  -buildmode       only an executable's keys are looked up\nEach is refused with its reason, and the status is 2.\n\nBoth read the cache and write nothing to it; deox clean is what removes. The files a build read\nare named by their paths, which a -I in $DEOX_CFLAGS or $CPATH may have led to, and under\n-trimpath as a trimmed build names them; no other value of a flag or of the environment, nor\nanything derived from one, is printed."},
	{name: "clean", lines: []string{"empty the build cache; -modcache also removes the fetched dependencies"},
		flags: []string{"-modcache", "-n"},
		long:  "usage: deox clean [-n] [-modcache]\n\nRemoves the compiled objects, the executables, the test runner's compiled runtimes, the script keys, the debug sources, the unpacked standard\nlibrary and what a build learned of the C compiler (whether it is clang, and the clang macOS's xcrun shim runs) from the cache directory (`deox env DEOX_CACHE`); all of it is rebuilt on demand.\n-modcache also removes the dependencies `deox get` fetched, which need the network to come back.\n-n prints what would be removed and removes nothing.\n\nIt empties only a cache deox made: one holding the CACHEDIR.TAG deox writes in a cache directory it makes or trusts, or\nnothing but the names deox makes there, which it then tags. An untagged directory holding anything else, a project or a\nhome set as DEOX_CACHE, is named and left, and the status is 1. deox tags a directory it is first given empty, so files\nput there later are taken as the cache's, and a directory holding only a bin, a run or other names of deox's own cannot\nbe told from a cache: both are emptied by those names."},
	{name: "completion", args: "SHELL", lines: []string{"print a completion script for bash, zsh or fish"},
		flags: []string{"bash", "zsh", "fish"},
		long:  "usage: deox completion (bash|zsh|fish)\n\n  bash:  eval \"$(deox completion bash)\"            in ~/.bashrc\n  zsh:   deox completion zsh > ~/.zfunc/_deox      with ~/.zfunc in $fpath\n  fish:  deox completion fish > ~/.config/fish/completions/deox.fish"},
	{name: "help", args: "[COMMAND]", lines: []string{"print this list, or the flags of one command"}},
}

// commandList is the table as text: one line per command, the synopsis
// in a column and what it does beside it. It is the block of the
// package comment and of the README.
func commandList() string {
	const col = 32
	var b strings.Builder
	for _, c := range commands {
		head := "deox " + c.name
		if c.args != "" {
			head += " " + c.args
		}
		for i, l := range c.lines {
			if i > 0 {
				head = ""
			}
			fmt.Fprintf(&b, "%-*s %s\n", col, head, l)
		}
	}
	return b.String()
}

// usageText is what a mistaken command line is answered with.
func usageText() string {
	return "usage: deox COMMAND [FLAGS] [ARGUMENTS]\n\n" + commandList() + "\n`deox help COMMAND` or `deox COMMAND -h` prints the flags of a command.\n"
}

// usageLine is the line that says how to call the command name: the
// usage lines its long help begins with, or deox NAME ARGS, and where
// its flags are. "" for no such command.
func usageLine(name string) string {
	for _, c := range commands {
		if c.name != name {
			continue
		}
		var lines []string
		for _, l := range strings.Split(c.long, "\n") {
			if strings.HasPrefix(l, "usage: ") || strings.HasPrefix(l, "       deox ") {
				lines = append(lines, l)
			} else {
				break
			}
		}
		if len(lines) == 0 {
			lines = []string{"usage: deox " + strings.TrimSpace(c.name+" "+c.args)}
		}
		return strings.Join(lines, "\n") + "\n`deox help " + name + "` says what each flag does.\n"
	}
	return ""
}

// commandNames are the names of the commands, once each.
func commandNames() []string {
	var names []string
	seen := map[string]bool{}
	for _, c := range commands {
		if !seen[c.name] {
			seen[c.name] = true
			names = append(names, c.name)
		}
	}
	return names
}

// didYouMean is the one of names closest to word, within two edits (a
// swapped pair counts one), or "" when none is that close or two are.
func didYouMean(word string, names []string) string {
	best, bestD, ties := "", 3, 0
	for _, n := range names {
		d := editDistance(word, n)
		switch {
		case d < bestD:
			best, bestD, ties = n, d, 0
		case d == bestD:
			ties++
		}
	}
	if best == "" || ties > 0 || bestD >= len(word) {
		return ""
	}
	return best
}

// editDistance is the optimal string alignment distance of a and b:
// insertions, deletions, substitutions and swaps of two neighbours.
func editDistance(a, b string) int {
	d := make([][]int, len(a)+1)
	for i := range d {
		d[i] = make([]int, len(b)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(a)][len(b)]
}

// noCommand says that cmd is no command, with the one it may have
// meant.
func noCommand(prefix, cmd string) string {
	if near := didYouMean(cmd, commandNames()); near != "" {
		return fmt.Sprintf("%s: there is no command %q; did you mean %s? `deox help` lists them\n", prefix, cmd, near)
	}
	return fmt.Sprintf("%s: there is no command %q; `deox help` lists them\n", prefix, cmd)
}

// missingPath says that the PATH a command was given is not there, with
// the file it may have meant: name.dx, or a .dx file or a directory
// beside it within two edits.
func missingPath(cmd, name string, err error) string {
	if !os.IsNotExist(err) {
		return fmt.Sprintf("deox %s: %v\n", cmd, err)
	}
	msg := fmt.Sprintf("deox %s: %s: no such file or directory", cmd, name)
	if _, e := os.Stat(name + ".dx"); e == nil {
		return msg + fmt.Sprintf("; did you mean %s.dx?\n", name)
	}
	dir, base := filepath.Split(name)
	if entries, e := os.ReadDir(filepath.Clean(dir + ".")); e == nil && base != "" {
		var names []string
		for _, ent := range entries {
			if ent.IsDir() || strings.HasSuffix(ent.Name(), ".dx") {
				names = append(names, ent.Name())
			}
		}
		if near := didYouMean(base, names); near != "" {
			return msg + fmt.Sprintf("; did you mean %s?\n", filepath.Join(dir, near))
		}
	}
	return msg + "\n"
}

// commandHelp is the text of `deox help name`, "" for no such command.
func commandHelp(name string) string {
	var b strings.Builder
	found := false
	long := ""
	for _, c := range commands {
		if c.name != name {
			continue
		}
		found = true
		head := "deox " + c.name
		if c.args != "" {
			head += " " + c.args
		}
		b.WriteString(head + "\n")
		for _, l := range c.lines {
			b.WriteString("    " + l + "\n")
		}
		if c.long != "" {
			long = c.long
		}
	}
	if !found {
		return ""
	}
	if long != "" {
		b.WriteString("\n" + long + "\n")
	}
	return b.String()
}

// helpCommand is `deox help [COMMAND]`.
func helpCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stdout, usageText())
		return 0
	}
	if len(args) > 1 {
		fmt.Fprintln(stderr, "usage: deox help [COMMAND]")
		return 2
	}
	text := commandHelp(args[0])
	if text == "" {
		fmt.Fprint(stderr, noCommand("deox help", args[0]))
		return 2
	}
	fmt.Fprint(stdout, text)
	return 0
}

// isHelpFlag reports whether a is a request for help.
func isHelpFlag(a string) bool {
	return a == "-h" || a == "-help" || a == "--help"
}

// wantsHelp reports whether the arguments of a command ask for its help.
// Only the arguments of the command count: after the program of `run`,
// they are the program's.
func wantsHelp(cmd string, args []string) bool {
	for _, a := range args {
		if isHelpFlag(a) {
			return true
		}
		if cmd == "run" && !strings.HasPrefix(a, "-") {
			return false
		}
	}
	return false
}

// isScript reports whether a command line's first word is a file to
// run rather than a command: a .dx file, or a file that is not named as
// a command is and whose first line is #!, so that a script installed
// as /usr/local/bin/backup runs.
func isScript(word string) bool {
	st, err := os.Stat(word)
	if err != nil || st.IsDir() {
		return false
	}
	if strings.HasSuffix(word, ".dx") {
		return true
	}
	if commandHelp(word) != "" && !strings.ContainsAny(word, `/\`) {
		return false
	}
	f, err := os.Open(word)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 2)
	n, _ := io.ReadFull(f, head)
	return n == 2 && string(head) == "#!"
}

// dispatch runs the commands that need neither a target nor a PATH, and
// answers the requests for help of all of them. It reports whether the
// command line was one of those, and the exit status.
func dispatch(args []string) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}
	cmd, rest := args[0], args[1:]
	if isHelpFlag(cmd) {
		return helpCommand(nil, os.Stdout, os.Stderr), true
	}
	if isScript(cmd) {
		// `deox FILE.dx ARG...` is `deox run FILE.dx ARG...`, so that a
		// file whose first line is #!/usr/bin/env deox is a program.
		return runCommand(args), true
	}
	text := commandHelp(cmd)
	if text == "" && cmd != "-version" && cmd != "--version" {
		// Before anything is read: a mistyped command is not a PATH
		// that does not exist.
		fmt.Fprint(os.Stderr, noCommand("deox", cmd))
		return 2, true
	}
	if text != "" && wantsHelp(cmd, rest) {
		fmt.Fprint(os.Stdout, text)
		return 0, true
	}
	switch cmd {
	case "help":
		return helpCommand(rest, os.Stdout, os.Stderr), true
	case "version", "-version", "--version":
		return versionCommand(rest, os.Stdout, os.Stderr), true
	}
	switch cmd {
	case "fmt":
		return formatCommand(rest, os.Stdin, os.Stdout, os.Stderr), true
	case "fix":
		return fixCommand(rest, os.Stdout, os.Stderr), true
	case "explain":
		return explainCommand(rest, os.Stdout, os.Stderr), true
	case "check":
		if len(rest) > 0 && rest[0] == "-why" {
			return whyCommand(rest[1:], os.Stdout, os.Stderr), true
		}
	case "bind":
		return bindCommand(rest, os.Stdout, os.Stderr), true
	case "web":
		return webCommand(rest, os.Stdout, os.Stderr), true
	case "expand":
		return expandCommand(rest, os.Stdout, os.Stderr), true
	case "env":
		return envCommand(rest, os.Stdout, os.Stderr), true
	case "audit":
		return auditCommand(rest, os.Stdout, os.Stderr), true
	case "clean":
		return cleanCommand(rest, os.Stdout, os.Stderr), true
	case "completion":
		return completionCommand(rest, os.Stdout, os.Stderr), true
	case "run":
		return runCommand(rest), true
	case "repl":
		return replCommand(rest, os.Stdin, os.Stdout, os.Stderr), true
	case "gdb-script", "lldb-script":
		return scriptCommand(cmd, rest, os.Stdout, os.Stderr), true
	}
	return 0, false
}
