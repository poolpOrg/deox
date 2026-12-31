// Package testrun builds a package's test binary and runs each @test
// function in a process of its own, so a panic in one test cannot take
// the others with it (SPEC §8.5).
package testrun

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/cover"
	"github.com/poolpOrg/deox/internal/framesplit"
	"github.com/poolpOrg/deox/internal/irharden"
	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/types"
	"github.com/poolpOrg/deox/internal/wasmbuild"
)

// Options configures a run.
type Options struct {
	StdRoot string
	CC      string   // the C compiler; the system's (target.HostCC) when empty
	CFlags  []string // more flags for the C compiler, first in its line ($DEOX_CFLAGS, as build)
	// DepKeyed is a run whose CFlags name a file or a directory the
	// compiler reads: its cached runtime is keyed by what its compile
	// read too, and tcc, which writes no list of it, is not used (#2426).
	DepKeyed bool
	// DepNamed are the files CFlags name (-include x.h), whose bytes a
	// compile of the cached runtime is checked against before and after.
	DepNamed []string
	// DepDirs are the directories CFlags search for a header, in order:
	// a header put ahead of one the runtime read is a compile again.
	DepDirs []string
	Timeout time.Duration // per test; 60s when zero, ten times that for an instrumented build
	Verbose bool          // print each test's output even when it passes
	Bench   bool          // run the @bench functions after the tests

	// CT times each @ct_test function after the tests, in a process of
	// its own, for CTTime (10s when zero) or until it shows a leak
	// (docs/secrets.md). It builds for release, as Bench does.
	CT     bool
	CTTime time.Duration
	// CTRerun runs again, for six times CTTime, each timing test that
	// passes with a |t| of 3 or more, and says whether that class's t
	// grew as a real difference's would; a rerun past 10 fails the test
	// (-ctrerun, ctrerun.go).
	CTRerun bool

	// Mode is "fast", the default, or "release" (SPEC §10): a fast
	// test binary is compiled at target.FastLevel, with tcc when there is
	// one that can, a release one at -O2 as deox build compiles. Empty
	// is $DEOX_MODE, else fast. -bench always builds for release, so
	// that the figures are those of the code a program would run.
	Mode string

	// Backend is the code generator: "c" (or empty) or "llvm", which
	// emits the package's functions as LLVM IR over a bridging C unit
	// (SPEC §10). Clang compiles the IR; "clang" when empty.
	Backend string
	Clang   string

	// Matched is set when a pattern found the package, as each of
	// `deox test ./...`'s runs is (DEOX_TEST_MATCHED=1 in its
	// environment), and not when it was named: a package with no file
	// for the target is skipped then, and is a failure when named.
	Matched bool

	// With are the names of -with, which @build(with("NAME")) asks for
	// (SPEC §8.5).
	With []string

	// Cover instruments the package under test and reports the share of
	// its statements the tests ran (SPEC §10). CoverCount counts how often
	// each block ran instead of whether it did. CoverPkg, when not empty,
	// is the comma-separated list of package patterns to instrument
	// instead (cover.Matcher). CoverProfile, when not empty, is the file
	// the merged profile of the run is written to.
	Cover        bool
	CoverCount   bool
	CoverPkg     string
	CoverProfile string

	// Fuzz names the @fuzz function to fuzz instead of running the
	// tests: the binary is built with coverage counting and, when the
	// compiler has it, AddressSanitizer, and the engine of
	// runtime/deox_fuzz.c calls the function on the inputs it makes,
	// for FuzzTime (until it fails when zero). What it finds
	// interesting it keeps under FuzzCache; an input that fails is
	// written to the package's testdata/fuzz/NAME, the function's
	// corpus, which every run of the tests then goes through.
	// Target is the platform the tests are built for: the host when
	// zero, wasi/wasm32, whose module wasmtime runs ($DEOX_WASMTIME,
	// else wasmtime on PATH), against the wasi-libc of Sysroot, or an
	// android or iossimulator target, built with CC and CFlags and run
	// through adb or simctl (device.go).
	Target  target.Target
	Sysroot string

	// Sched runs every test under the simulator (docs/simulation.md),
	// once per seed of the list: the runtime is compiled with -DDX_SIM
	// and each run's DEOX_SCHED is the seed. When nil, only the tests
	// written @test(seeds: N) are simulated, under the seeds 1 to N.
	// The first seed that fails, the smallest, is reported with the
	// command that reruns it.
	Sched []uint64
	// SchedStrict makes a simulated run's first foreign call a failure
	// (-sched=strict); with Sched nil every test is simulated, under its
	// own seeds or the seed 1.
	SchedStrict bool

	// Exec, when not empty, is a command each test runs under: the
	// test binary and its arguments follow Exec's, as for valgrind
	// (TestCtValgrind). Only the tests: not the fuzz functions' corpora,
	// the simulated runs, the benchmarks or the @ct_test timings.
	Exec []string
	// ExecFuzz runs the fuzz functions' corpora under Exec as well: for an
	// emulator of instructions the machine lacks (TestSha512UnderSDE).
	ExecFuzz bool
	// Run, when not empty, runs only the tests whose name it matches.
	Run *regexp.Regexp
	// Lines generates the C with #line directives, so that what names
	// a place in the binary names the .dx file and line (TestCtValgrind).
	Lines bool

	// Effects builds for the sanitizer of the declared effects
	// (docs/effects.md, step 5): the program with an entry for every
	// function declared with one, which tells the runtime what it
	// declares, and the runtime with -DDX_EFFECTS, which aborts naming
	// the function when it breaks what it declared.
	Effects bool

	Fuzz       string
	FuzzTime   time.Duration
	FuzzCache  string
	FuzzMaxLen int    // the longest input made; 4096 when zero
	FuzzSeed   uint64 // the seed of the mutations; from the clock when zero
}

// Result summarises a run.
type Result struct {
	Passed, Failed int
	Names          []string
	Benches        []BenchResult
	// Coverage is the profile of a run with Options.Cover, merged over
	// the tests; nil otherwise.
	Coverage *cover.Profile
}

// BenchResult is one @bench function's measurement.
type BenchResult struct {
	Name    string
	Iters   int64
	NsPerOp int64
}

// notBuiltFor reports whether errs is the checker's one error for a
// package directory none of whose files is for the target: the package
// is not built there. An import of such a package from a file of dir is
// another error, and not this.
func notBuiltFor(dir string, errs []*checker.Error) bool {
	if len(errs) != 1 {
		return false
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	return errs[0].File == abs && strings.HasPrefix(errs[0].Msg, "no .dx files in "+abs+" for ")
}

// notBuilt is the end of a run of a package none of whose files is for
// the target. Under std's root, as std/runtime/switch is for
// freestanding targets alone (#1455), or reached through a pattern
// (opts.Matched, as `deox test ./...` runs each package), it is not
// built here and that is no failure: one line says so, and a tree of
// packages for several targets is tested on each. A package named on
// its own is a mistake, the wrong target or a condition that drops
// every file, and fails with a line for each file left out and why.
func notBuilt(opts Options, dir string, errs []*checker.Error, out io.Writer) (*Result, error) {
	if inStd(opts.StdRoot, dir) || opts.Matched {
		fmt.Fprintf(out, "no files for %s in %s\n", opts.Target, dir)
		return &Result{}, nil
	}
	fmt.Fprintln(out, errs[0])
	for _, why := range excluded(dir, opts.Target.Resolve()) {
		fmt.Fprintf(out, "\t%s\n", why)
	}
	return nil, fmt.Errorf("%d error(s)", len(errs))
}

// inStd reports whether dir is a package under the standard library's
// root std.
func inStd(std, dir string) bool {
	if std == "" {
		return false
	}
	root, err := filepath.Abs(std)
	if err != nil {
		return false
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	// Through links on either side: std reached by a symbolic link is
	// still std.
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	if a, err := filepath.EvalSymlinks(abs); err == nil {
		abs = a
	}
	rel, err := filepath.Rel(root, abs)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// excluded says, for each .dx file of dir, why a build for t leaves it
// out: "name.dx: @build(...)" for its build conditions, or
// "name.dx: its name ends in _none_arm" for its suffix. It is for a
// package none of whose files is for t, so each file is one or the
// other.
func excluded(dir string, t target.Target) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".dx") {
			continue
		}
		plain := strings.TrimSuffix(name, "_test.dx")
		if plain != name {
			plain += ".dx"
		}
		if !checker.FileSelectedFor(t, plain) {
			out = append(out, fmt.Sprintf("%s: its name ends in %s", name, nameSuffix(plain)))
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		var conds []string
		for line := range strings.Lines(string(src)) {
			if l := strings.TrimSpace(line); strings.HasPrefix(l, "@build(") {
				conds = append(conds, l)
			}
		}
		if len(conds) > 0 {
			out = append(out, fmt.Sprintf("%s: %s", name, strings.Join(conds, ", ")))
		}
	}
	return out
}

// nameSuffix is the system and architecture part of a file's name:
// "_none_arm" of "entry_none_arm.dx", "_linux" of "fs_linux.dx".
func nameSuffix(name string) string {
	parts := strings.Split(strings.TrimSuffix(name, ".dx"), "_")
	n := len(parts)
	if n >= 3 && target.KnownArch(parts[n-1]) && target.KnownOS(parts[n-2]) {
		return "_" + parts[n-2] + "_" + parts[n-1]
	}
	return "_" + parts[n-1]
}

// needsJSHost reports whether a module failed to start under wasmtime
// because it imports JavaScript's functions (the deox_js module of
// std/js), which only a page or node gives it.
func needsJSHost(err error) bool {
	var ee *exec.ExitError
	return errors.As(err, &ee) && bytes.Contains(ee.Stderr, []byte("unknown import: `deox_js::"))
}

// diedOf is the line that says how a test's process ended where a
// signal ended it, "the test's process died: signal: segmentation
// fault", and "" otherwise. A test killed by a signal often wrote
// nothing (a fault in C, an abort before the output was flushed), and
// its FAIL line then had nothing under it. A panic ends in abort()
// after its message: there the message says it, and the abort is not
// repeated, unless the test wrote nothing. The abort is known by the
// wait status's signal, SIGABRT, not by how the system spells it:
// Linux's Go says "aborted", darwin's "abort trap" (#2197).
func diedOf(err error, wrote []byte) string {
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ProcessState == nil || ee.Exited() {
		return ""
	}
	return diedHow(ee.Error(), abortedBy(ee), wrote)
}

// diedHow is diedOf's line for a process a signal ended, how the error
// says it ended and whether the signal was SIGABRT.
func diedHow(how string, aborted bool, wrote []byte) string {
	if aborted && len(bytes.TrimSpace(wrote)) > 0 {
		return ""
	}
	if strings.HasPrefix(how, "signal: killed") {
		// The runner kills a test only at its timeout, which says so on
		// its own: a SIGKILL from elsewhere is most often the kernel's
		// out-of-memory killer (as on 7 December, when one did).
		how += " (out of memory?)"
	}
	return "the test's process died: " + how
}

// listingError is the failure of a test binary asked for its tests'
// names: with what it wrote on its standard error, which says why (a
// panic before the first test, a trap of the module), and which an
// exit status alone does not.
func listingError(err error) error {
	var ee *exec.ExitError
	if errors.As(err, &ee) && len(bytes.TrimSpace(ee.Stderr)) > 0 {
		return fmt.Errorf("listing tests: %v\n%s", err, bytes.TrimSpace(ee.Stderr))
	}
	return fmt.Errorf("listing tests: %v", err)
}

// simulated reports whether -sched asked for every test to run under
// the simulator.
func (o Options) simulated() bool { return o.Sched != nil || o.SchedStrict }

// Run builds the test binary for the package at dir and runs its tests,
// reporting to out. It returns the summary and any build error.
func Run(opts Options, dir string, out io.Writer) (*Result, error) {
	limitCores()
	if opts.Target.FreeRuntime() {
		// A package with no file for this target is not built there:
		// notBuilt says whether that fails (named, outside std) or not
		// (std's, or matched by a pattern). Any other error is
		// one, its tests' as its own: a test that needs what the
		// target has not says so with a build condition on its file,
		// and an error that is not that is what a run is for to find.
		// Each of these used to be reported as "no tests run", which no
		// run counted.
		if _, errs := checker.CheckDir(checker.Config{StdRoot: opts.StdRoot, Target: opts.Target, With: opts.With}, dir); len(errs) > 0 {
			if notBuiltFor(dir, errs) {
				return notBuilt(opts, dir, errs, out)
			}
			for _, e := range errs {
				fmt.Fprintln(out, e)
			}
			return nil, fmt.Errorf("%d error(s)", len(errs))
		}
	}
	info, errs := checker.CheckDir(checker.Config{StdRoot: opts.StdRoot, Test: true, Target: opts.Target, With: opts.With}, dir)
	if notBuiltFor(dir, errs) {
		return notBuilt(opts, dir, errs, out)
	}
	if len(errs) > 0 {
		for _, e := range errs {
			fmt.Fprintln(out, e)
		}
		return nil, fmt.Errorf("%d error(s)", len(errs))
	}
	// The IR takes the pads' calls where the C does (llvm3.go, padSlotAsm).
	info.PadsCalls = cgen.PadsCallsIn(opts.CFlags)
	if opts.Effects && (opts.Cover || opts.Fuzz != "" || opts.Target.IsWasm() || opts.simulated()) {
		return nil, fmt.Errorf("-effects builds the tests for this machine on their own: it does not combine with -cover, -fuzz, -sched or another target")
	}
	if opts.Fuzz != "" {
		return fuzz(opts, dir, info, out)
	}
	if t := opts.Target.Resolve(); t.OS == "android" || t.IsOS("ios") {
		return runOnDevice(opts, dir, info, out)
	}
	if opts.Target.IsWasm() {
		if opts.SchedStrict {
			return nil, fmt.Errorf("-sched=strict watches a native run's foreign calls: under %s give seed:N or seeds:K alone", opts.Target)
		}
		return runWasm(opts, dir, info, out)
	}
	if len(info.Tests) == 0 && len(info.Fuzzes) == 0 && len(info.CtTests) == 0 && (!opts.Bench || len(info.Benches) == 0) {
		fmt.Fprintf(out, "no tests in %s\n", dir)
		return &Result{}, nil
	}
	if opts.Backend != "" && opts.Backend != "c" && opts.Backend != "llvm" {
		return nil, fmt.Errorf("unknown backend %q; use c or llvm", opts.Backend)
	}
	var c, ll string
	var err error
	switch {
	case opts.Cover:
		c, ll, err = generateCover(opts, dir, info, out)
	case opts.Effects && opts.Backend == "llvm":
		c, ll, err = cgen.GenerateLLVMTestsEffects(info)
	case opts.Effects:
		c, err = cgen.GenerateTestsEffects(info)
	case opts.Backend == "llvm":
		c, ll, err = cgen.GenerateLLVMTests(info)
	default:
		if opts.Lines {
			c, err = cgen.GenerateTestsLines(info)
		} else {
			c, err = cgen.GenerateTests(info)
		}
	}
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "deox-test-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	h, rt := cgen.Runtime()
	for name, content := range map[string]string{"deox.h": h, "deox.c": rt, "prog.c": c} {
		if err := os.WriteFile(filepath.Join(tmp, name), []byte(content), 0o644); err != nil {
			return nil, err
		}
	}
	// The IR unit, compiled by clang into an object the C compiler
	// links with the rest.
	irObj := ""
	if ll != "" {
		clang := opts.Clang
		if clang == "" {
			clang = "clang"
		}
		src := filepath.Join(tmp, "prog.ll")
		// The attributes and module flags clang writes on C compiled
		// with the test's flags, $DEOX_CFLAGS's, on the IR's functions
		// too, as deox build does (internal/irharden): a sanitizer's
		// pass instruments only the functions they mark for it, and
		// without them the IR's functions, the package's own code, were
		// left out of -fsanitize=address and thread.
		attrs, modFlags := irharden.Probe([]string{clang}, opts.CFlags, probeCacheFile(clang, opts.CFlags))
		if err := irharden.Missing(clang, opts.CFlags, attrs); err != nil {
			return nil, err
		}
		// Every IR frame measured and a function too large for the
		// prologue check split (#2358, internal/framesplit).
		irFlags := append(append([]string{optLevel(opts)}, irharden.IRFlags(opts.CFlags)...), "-fstack-usage")
		ip := fmt.Sprintf("i%d", target.Host().PointerBits())
		measured, irOut, err := framesplit.Measure(func(text string) string {
			return framesplit.ObjectName(tmp, "prog", clang, irFlags, text)
		}, framesplit.WriteTo(src), cgen.ModuleFlags(cgen.FunctionAttrs(ll, attrs), modFlags), framesplit.HostedMargin, framesplit.Compiler{CC: clang, Args: irFlags}, func(out, _ string) (string, error) {
			o, err := exec.Command(clang, append(append([]string{}, irFlags...), "-c", "-Wno-override-module", "-o", out, src)...).CombinedOutput()
			return string(o), err
		}, func(text string, fns map[string]int64) (string, map[string]int64, error) {
			return framesplit.SplitIR(text, fns, ip, framesplit.HostedMargin, false)
		})
		if err != nil {
			return nil, fmt.Errorf("compiling the IR failed:\n%s", irOut)
		}
		irObj = measured
	}
	host := target.Host()
	level := optLevel(opts)
	// link builds the test binary, with more C flags first: the
	// simulator's binary is the same program over a runtime compiled
	// with -DDX_SIM.
	link := func(name string, extra ...string) (string, error) {
		bin := filepath.Join(tmp, name+host.ExeSuffix())
		cc := opts.CC
		if cc == "" {
			cc = target.HostCC(target.OnPath)
		}
		// The libraries come after the sources: GNU ld resolves a library
		// only for the objects named before it.
		args := append(append(append([]string{}, opts.CFlags...), extra...), "-std=gnu11", level)
		if level == target.FastLevel {
			// A fast test binary's failed check names the values and
			// the place (deox_core.h, DX_SITES).
			args = append(args, "-DDX_FAST")
		}
		args = append(args, host.ThreadFlags()...)
		args = append(args, host.CFlags()...)
		args = append(args, "-Wno-unused", "-Wno-parentheses-equality")
		// The runtime, compiled once for every package that is tested
		// with these flags (rtcache.go); its source when that cannot be.
		// A fast build compiles both with tcc when it can.
		// A program with inline assembly is cc's, and compiled on its own
		// with the dialect of its templates, which the runtime is not in
		// (cgen.AsmFlags).
		var inputs []string
		asm := strings.Contains(c, cgen.AsmMark)
		if !asm {
			inputs = fastInputs(opts, level, args, tmp, name, h, rt, out)
		}
		if inputs == nil {
			runtime, rerr := runtimeObjectErr(cc, append(append([]string{}, args...), "-fstack-usage"), tmp, h, rt, opts.DepKeyed, opts.DepNamed, opts.DepDirs)
			if rerr != nil && strings.HasPrefix(rerr.Error(), "internal: frame estimate") {
				return "", rerr
			}
			if runtime == "" {
				runtime = filepath.Join(tmp, "deox.c")
			}
			// The program compiled on its own, every frame measured and a
			// function too large for the prologue check split (#2358,
			// internal/framesplit), with the flags it is linked with.
			mflags := append(append(append([]string{}, args...), cgen.AsmFlags(host, c)...), "-fstack-usage")
			prog, ccOut, err := framesplit.Measure(func(text string) string {
				return framesplit.ObjectName(tmp, name+"-prog", cc, mflags, text)
			}, framesplit.WriteTo(filepath.Join(tmp, name+"-prog.c")), c, framesplit.HostedMargin, framesplit.Compiler{CC: cc, Args: mflags}, func(obj, _ string) (string, error) {
				cargs := append(append([]string{}, mflags...), "-c", "-I", tmp, "-o", obj, filepath.Join(tmp, name+"-prog.c"))
				o, err := exec.Command(cc, cargs...).CombinedOutput()
				return string(o), err
			}, framesplit.SplitC)
			if err != nil {
				return "", fmt.Errorf("C compilation failed:\n%s", ccOut)
			}
			inputs = []string{prog, runtime}
		}
		args = append(append(args, "-o", bin), inputs...)
		if irObj != "" {
			args = append(args, irObj)
		}
		args = append(args, "-I", tmp, "-lm")
		libs := cgen.Links(info)
		args = append(args, target.HostLibraryFlags(libs)...)
		pkgCFlags, linkArgs, err := target.LinkFlags(libs)
		if err != nil {
			return "", err
		}
		args = append(args, pkgCFlags...)
		for _, a := range linkArgs {
			// Named already, for the runtime.
			if a != "-lm" {
				args = append(args, a)
			}
		}
		args = append(args, host.LDFlags()...)
		if ccOut, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
			return "", fmt.Errorf("C compilation failed:\n%s", ccOut)
		}
		return bin, nil
	}
	var fx []string
	if opts.Effects {
		fx = []string{"-DDX_EFFECTS"}
	}
	bin, err := link("test", fx...)
	if err != nil {
		return nil, err
	}
	list, err := exec.Command(bin, "--list").Output()
	if err != nil {
		return nil, listingError(err)
	}
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = defaultTimeout(append(append([]string{}, opts.CFlags...), level))
	}
	res := &Result{}
	// Each test is a process and writes a profile of its own name here.
	coverDir := filepath.Join(tmp, "cover")
	if opts.Cover {
		if err := os.Mkdir(coverDir, 0o755); err != nil {
			return nil, fmt.Errorf("coverage: %w", err)
		}
	}
	var env []string
	if opts.Cover {
		env = append(os.Environ(), "DEOX_COVERDIR="+coverDir)
	}
	var seeds map[string][]uint64
	if opts.simulated() || len(info.TestSeeds) > 0 {
		if seeds, err = testSeeds(bin, opts.Sched, opts.SchedStrict); err != nil {
			return nil, err
		}
	}
	// DEOX_TEST_BATCH: the plain tests in one process, a batch for each
	// run of them between the simulated ones (batch.go).
	batchOn, batchReverse, err := testBatch(false)
	if err != nil {
		return nil, err
	}
	batch := batchOn && batchRefusal(opts, info) == ""
	var pending []string
	flush := func() {
		if len(pending) == 0 {
			return
		}
		names := append([]string(nil), pending...)
		if batchReverse {
			for i, j := 0, len(names)-1; i < j; i, j = i+1, j-1 {
				names[i], names[j] = names[j], names[i]
			}
		}
		argv := append(append([]string{}, opts.Exec...), bin)
		reportBatch(runBatch(argv, dir, env, names, timeout), timeout, opts.Verbose, res, out)
		pending = pending[:0]
	}
	simBin := ""
	for _, name := range strings.Fields(string(list)) {
		if opts.Run != nil && !opts.Run.MatchString(name) {
			continue
		}
		res.Names = append(res.Names, name)
		kept := schedCorpus(dir, name)
		if len(seeds[name]) > 0 || len(kept) > 0 {
			flush()
		}
		if (len(seeds[name]) > 0 || len(kept) > 0) && simBin == "" {
			if simBin, err = link("test-sim", "-DDX_SIM"); err != nil {
				return nil, err
			}
		}
		// The shrunk runs kept for it first (docs/simulation.md, step 7).
		if len(kept) > 0 && !replayCorpus(simBin, dir, name, kept, opts.SchedStrict, env, timeout, res, out) {
			continue
		}
		if len(seeds[name]) > 0 {
			runSimulated(simBin, dir, name, seeds[name], opts.SchedStrict, env, timeout, opts.Verbose, nil, res, out)
			continue
		}
		if batch {
			pending = append(pending, name)
			continue
		}
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		argv := append(append(append([]string{}, opts.Exec...), bin), "--run", name)
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Dir = dir
		cmd.Env = env
		var output bytes.Buffer
		cmd.Stdout = &output
		cmd.Stderr = &output
		runErr := cmd.Run()
		cancel()
		elapsed := time.Since(start).Round(time.Millisecond)
		switch {
		case ctx.Err() == context.DeadlineExceeded:
			res.Failed++
			fmt.Fprintf(out, "FAIL %s (timed out after %s)\n", name, timeout)
		case runErr != nil:
			res.Failed++
			fmt.Fprintf(out, "FAIL %s (%s)\n", name, elapsed)
		default:
			res.Passed++
			fmt.Fprintf(out, "ok   %s (%s)\n", name, elapsed)
		}
		if runErr != nil || opts.Verbose {
			for _, line := range strings.Split(strings.TrimRight(output.String(), "\n"), "\n") {
				if line != "" {
					fmt.Fprintf(out, "     %s\n", line)
				}
			}
		}
		if d := diedOf(runErr, output.Bytes()); d != "" && ctx.Err() != context.DeadlineExceeded {
			fmt.Fprintf(out, "     %s\n", d)
		}
	}
	flush()
	// Each @fuzz function goes through its corpus, a process of its own.
	for _, f := range info.Fuzzes {
		name := f.Name()
		files := corpus(dir, name)
		res.Names = append(res.Names, name)
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		var fargv []string
		if opts.ExecFuzz {
			fargv = append(fargv, opts.Exec...)
		}
		fargv = append(append(fargv, bin, "--run-fuzz", name), files...)
		cmd := exec.CommandContext(ctx, fargv[0], fargv[1:]...)
		cmd.Dir = dir
		if opts.Cover {
			cmd.Env = append(os.Environ(), "DEOX_COVERDIR="+coverDir)
		}
		var output bytes.Buffer
		cmd.Stdout = &output
		cmd.Stderr = &output
		runErr := cmd.Run()
		cancel()
		elapsed := time.Since(start).Round(time.Millisecond)
		inputs := fmt.Sprintf("%d input", len(files)+1)
		if len(files) > 0 {
			inputs += "s"
		}
		switch {
		case ctx.Err() == context.DeadlineExceeded:
			res.Failed++
			fmt.Fprintf(out, "FAIL %s (timed out after %s)\n", name, timeout)
		case runErr != nil:
			res.Failed++
			fmt.Fprintf(out, "FAIL %s (%s, %s)\n", name, inputs, elapsed)
		default:
			res.Passed++
			fmt.Fprintf(out, "ok   %s (%s, %s)\n", name, inputs, elapsed)
		}
		if runErr != nil || opts.Verbose {
			// The line that names the input is kept only for the one
			// that failed: the last.
			lines := strings.Split(strings.TrimRight(output.String(), "\n"), "\n")
			last := -1
			for i, l := range lines {
				if strings.HasPrefix(l, "input ") {
					last = i
				}
			}
			for i, line := range lines {
				if line == "" || strings.HasPrefix(line, "input ") && (i != last || runErr == nil) {
					continue
				}
				fmt.Fprintf(out, "     %s\n", line)
			}
		}
		if d := diedOf(runErr, output.Bytes()); d != "" && ctx.Err() != context.DeadlineExceeded {
			fmt.Fprintf(out, "     %s\n", d)
		}
	}
	if opts.CT {
		if err := runCtTests(bin, dir, opts.CTTime, opts.CTRerun, timeout, res, out); err != nil {
			return res, err
		}
	}
	// The figure goes on the summary line, as Go puts it on a package's.
	figure := ""
	if opts.Cover && len(res.Names) > 0 {
		// No profile at all when every test was killed at its timeout.
		res.Coverage = &cover.Profile{Mode: "set"}
		if written, _ := os.ReadDir(coverDir); len(written) > 0 {
			if res.Coverage, err = cover.ReadPath(coverDir); err != nil {
				return res, err
			}
		}
		covered, total := res.Coverage.Statements()
		figure = fmt.Sprintf(", coverage: %.1f%% of statements", cover.Percent(covered, total))
		if total == 0 {
			// A package of builtins and declarations.
			figure = ", coverage: [no statements]"
		}
		if opts.CoverPkg != "" {
			figure += " in " + opts.CoverPkg
		}
		if opts.CoverProfile != "" {
			if err := writeProfile(opts.CoverProfile, res.Coverage); err != nil {
				return res, err
			}
		}
	}
	switch {
	case res.Failed > 0:
		fmt.Fprintf(out, "FAIL: %d passed, %d failed%s\n", res.Passed, res.Failed, figure)
	case res.Passed > 0 || !opts.Bench:
		fmt.Fprintf(out, "ok: %d passed%s\n", res.Passed, figure)
	}
	if opts.Bench {
		var env []string
		if opts.Cover {
			// The figure is of the tests; what the benches run is written
			// apart and left behind.
			benchDir := filepath.Join(tmp, "cover-bench")
			if err := os.Mkdir(benchDir, 0o755); err != nil {
				return res, fmt.Errorf("coverage: %w", err)
			}
			env = append(os.Environ(), "DEOX_COVERDIR="+benchDir)
		}
		if err := runBenches(bin, dir, env, res, out); err != nil {
			return res, err
		}
	}
	return res, nil
}

// optLevel is the optimisation level of the test binary: that of a
// release build (deox build), -O2, when release is asked for or
// benchmarks or constant time are measured, on both backends, so that
// a release test runs the code a release build ships; else that of a
// fast build, which is -O1 for the LLVM backend's IR.
func optLevel(opts Options) string {
	switch {
	case opts.Bench || opts.CT || mode(opts) == "release":
		return "-O2"
	case opts.Backend == "llvm":
		return "-O1"
	}
	return target.FastLevel
}

// mode is the mode of the run: opts.Mode, else $DEOX_MODE, else fast.
func mode(opts Options) string {
	if opts.Mode != "" {
		return opts.Mode
	}
	if m := os.Getenv("DEOX_MODE"); m == "release" {
		return m
	}
	return "fast"
}

// fastInputs compiles the test program and the runtime with tcc, for a
// fast build of the C backend's that has one, and returns the objects
// and tcc's support library for the system compiler to link; nil when
// the build is not one, or tcc cannot compile them, which it says in a
// line on out.
func fastInputs(opts Options, level string, cflags []string, tmp, name, h, rt string, out io.Writer) []string {
	if level != target.FastLevel || opts.Cover || (opts.Backend != "" && opts.Backend != "c") || !target.TCCTarget(target.Host()) {
		return nil
	}
	tcc := target.TCC(os.Getenv, target.OnPath)
	if tcc == "" || opts.DepKeyed {
		return nil
	}
	if !framesplit.TCCMeasured {
		fmt.Fprintf(out, "warning: tcc cannot compile %s; compiling with cc %s instead\n", framesplit.TCCNotMeasured, target.FastLevel)
		return nil
	}
	flags := target.TCCFlags(cflags)
	runtime, err := runtimeObjectErr(tcc, flags, tmp, h, rt, false, nil, nil)
	if err == nil {
		prog := filepath.Join(tmp, name+"-prog.o")
		var msg []byte
		if msg, err = exec.Command(tcc, append(append([]string{}, flags...), "-c", "-I", tmp, "-o", prog, filepath.Join(tmp, "prog.c"))...).CombinedOutput(); err == nil {
			inputs := []string{prog, runtime}
			if lib := target.TCCLibrary(tcc); lib != "" {
				inputs = append(inputs, lib)
			}
			return inputs
		}
		err = fmt.Errorf("the test program: %s", firstLine(msg, err))
	}
	fmt.Fprintf(out, "warning: tcc cannot compile %v; compiling with cc %s instead\n", err, target.FastLevel)
	return nil
}

// firstLine is the first line of what a compiler said, or err when it
// said nothing.
func firstLine(msg []byte, err error) string {
	if line, _, _ := strings.Cut(strings.TrimSpace(string(msg)), "\n"); line != "" {
		return line
	}
	return err.Error()
}

// runCtTests times each @ct_test function in a process of its own, for
// budget or until it shows a leak, and counts it passed or failed: a
// pass is |t| at most 10 when the budget runs out, for zeros and for
// the fixed pattern each against random bytes; a fail names the class
// that separated. With rerun, a pass at |t| ctRerunLevel or more is run
// again for longer and the rerun said under its line, or, past 10,
// fails it (ctrerun.go).
func runCtTests(bin, dir string, budget time.Duration, rerun bool, timeout time.Duration, res *Result, out io.Writer) error {
	if budget == 0 {
		budget = 10 * time.Second
	}
	list, err := exec.Command(bin, "--list-ct").Output()
	if err != nil {
		return fmt.Errorf("listing timing tests: %v", err)
	}
	// With rerun, every run prints its classes' figures, which are said
	// under the test only when DEOX_CT_STATS asked for them.
	quietStats := rerun && os.Getenv("DEOX_CT_STATS") != "1"
	for _, name := range strings.Fields(string(list)) {
		res.Names = append(res.Names, "ct "+name)
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), budget+timeout)
		cmd := exec.CommandContext(ctx, bin, "--ct", name, strconv.FormatFloat(budget.Seconds(), 'f', -1, 64))
		cmd.Dir = dir
		if quietStats {
			// A rerun's guard compares this run's fractions cut with
			// the rerun's; the binary prints them after the timing.
			cmd.Env = append(os.Environ(), "DEOX_CT_STATS=1")
		}
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		runErr := cmd.Run()
		cancel()
		elapsed := time.Since(start).Round(time.Millisecond)
		var got string
		var t, tz, tf float64
		var kept int64
		_, scanErr := fmt.Sscanf(stdout.String(), "%s %g %d", &got, &t, &kept)
		// The t of each fixed class against random bytes, after the three
		// fields every reading has.
		classes := ""
		if n, _ := fmt.Sscanf(stdout.String(), "%s %g %d %g %g", &got, &t, &kept, &tz, &tf); n == 5 {
			classes = fmt.Sprintf("; zeros %.1f, fixed %.1f", math.Abs(tz), math.Abs(tf))
		}
		var again []string      // a rerun's lines, a class's each, under the test's figures
		var againNotes []string // a failed rerun's standard error and death
		switch {
		case ctx.Err() == context.DeadlineExceeded:
			res.Failed++
			fmt.Fprintf(out, "FAIL ct %s (timed out after %s)\n", name, budget+timeout)
		case scanErr != nil || got != name:
			// The function failed, or returned an error, before a figure.
			res.Failed++
			fmt.Fprintf(out, "FAIL ct %s (%s)\n", name, elapsed)
		case runErr != nil:
			res.Failed++
			fmt.Fprintf(out, "FAIL ct %s (|t| = %.1f over %d calls, %s: the time depends on the input%s%s)\n", name, math.Abs(t), kept, elapsed, classes, ctSeparated(tz, tf))
		default:
			if crossed := ctRerunClasses(tz, tf, ctRerunLevel); rerun && len(crossed) > 0 {
				short, _ := readCt(stdout.String())
				lines, fail, notes := ctRerun(bin, dir, name, budget, timeout, short, crossed)
				againNotes = notes
				if fail != "" {
					res.Failed++
					fmt.Fprintf(out, "FAIL ct %s (|t| = %.1f over %d calls, %s%s%s)\n", name, math.Abs(t), kept, elapsed, classes, fail)
					break
				}
				again = lines
			}
			res.Passed++
			fmt.Fprintf(out, "ok   ct %s (|t| = %.1f over %d calls, %s%s)\n", name, math.Abs(t), kept, elapsed, classes)
		}
		for _, line := range ctStats(stdout.String()) {
			if !quietStats {
				fmt.Fprintf(out, "     %s\n", line)
			}
		}
		for _, line := range ctCycles(stdout.String()) {
			fmt.Fprintf(out, "     %s\n", line)
		}
		for _, line := range again {
			fmt.Fprintf(out, "     %s\n", line)
		}
		for _, line := range againNotes {
			fmt.Fprintf(out, "     %s\n", line)
		}
		if runErr != nil {
			for _, line := range strings.Split(strings.TrimRight(stderr.String(), "\n"), "\n") {
				if line != "" {
					fmt.Fprintf(out, "     %s\n", line)
				}
			}
		}
		if d := diedOf(runErr, stderr.Bytes()); d != "" && ctx.Err() != context.DeadlineExceeded {
			fmt.Fprintf(out, "     %s\n", d)
		}
	}
	return nil
}

// ctStats is what a timing test's binary printed with DEOX_CT_STATS=1,
// one line per class: its calls kept, its mean and standard deviation
// in the cycle counter's ticks and in nanoseconds, and, for zeros and
// the fixed pattern, how far its mean is from the random bytes', in
// ticks and in percent, each with its nominal 95% interval. Nothing
// when the binary printed none.
func ctStats(stdout string) []string {
	perNs := 0.0
	for _, line := range strings.Split(stdout, "\n") {
		fmt.Sscanf(line, "ticks_per_ns %g", &perNs)
	}
	return ctClasses(stdout, "class", "", "ticks", perNs)
}

// ctClasses is ctStats's reading of one quantity's class lines, those
// that start with key: "class" for the ticks, "cycles_class" and
// "instructions_class" for DEOX_CT_CYCLES's. Each line is named by
// prefix, in unit, and in ns where perNs is known; the fraction cut is
// said where the line has it.
func ctClasses(stdout, key, prefix, unit string, perNs float64) []string {
	type class struct {
		name             string
		n, mean, sd, cut float64
		hasCut           bool
	}
	var classes []class
	for _, line := range strings.Split(stdout, "\n") {
		var c class
		f := strings.Fields(line)
		if len(f) == 0 || f[0] != key {
			continue
		}
		// The fifth field, the fraction cut, is newer than the four, and
		// instructions, never cut, have none.
		n, _ := fmt.Sscanf(line, key+" %s %g %g %g %g", &c.name, &c.n, &c.mean, &c.sd, &c.cut)
		if n >= 4 {
			c.hasCut = n == 5 || key == "class"
			classes = append(classes, c)
		}
	}
	random := -1.0
	var rnd class
	for _, c := range classes {
		if c.name == "random" && c.n > 0 {
			random, rnd = c.mean, c
		}
	}
	var lines []string
	for _, c := range classes {
		cut := ""
		if c.hasCut {
			cut = fmt.Sprintf(" (%.1f%% cut)", c.cut*100)
		}
		line := fmt.Sprintf("%s%-6s %.0f calls%s, mean %.1f %s, sd %.1f", prefix, c.name, c.n, cut, c.mean, unit, c.sd)
		if perNs > 0 {
			line += fmt.Sprintf(" (mean %.1f ns, sd %.1f ns)", c.mean/perNs, c.sd/perNs)
		}
		if c.name != "random" && random > 0 && c.n > 0 {
			// The effects worth sizing are thousandths of a percent:
			// the difference in ticks, and the percent to four places,
			// each with the half-width of its 95% interval, 1.96 times
			// Welch's standard error. Nominal: the calls of one run are
			// not independent, so the interval is narrower than the
			// spread of the difference from run to run.
			d := c.mean - random
			hw := 1.96 * math.Sqrt(c.sd*c.sd/c.n+rnd.sd*rnd.sd/rnd.n)
			line += fmt.Sprintf(", %+.1f ±%.1f %s (%+.4f%% ±%.4f%%) against random", d, hw, unit, d/random*100, hw/random*100)
		}
		lines = append(lines, line)
	}
	return lines
}

// ctCycles is what a timing test's binary printed with DEOX_CT_CYCLES
// (#1944), a diagnostic beside the verdict, which stays on the ticks:
// the t of zeros and of the fixed pattern against random bytes in core
// cycles and in instructions, and the classes whose instructions differ,
// a different path; or why there are none. With DEOX_CT_STATS, each
// class's cycles and instructions as ctStats says its ticks.
func ctCycles(stdout string) []string {
	var lines []string
	var cz, cf, iz, inf float64
	haveC, haveI := false, false
	for _, line := range strings.Split(stdout, "\n") {
		if why, ok := strings.CutPrefix(line, "cycles unavailable "); ok {
			lines = append(lines, "cycles: unavailable: "+why)
		}
		if n, _ := fmt.Sscanf(line, "cycles %g %g", &cz, &cf); n == 2 {
			haveC = true
		}
		if n, _ := fmt.Sscanf(line, "instructions %g %g", &iz, &inf); n == 2 {
			haveI = true
		}
	}
	if haveC && haveI {
		line := fmt.Sprintf("cycles: zeros %.1f, fixed %.1f; instructions: zeros %.1f, fixed %.1f (a diagnostic: the ticks are the verdict)", math.Abs(cz), math.Abs(cf), math.Abs(iz), math.Abs(inf))
		var differ []string
		if math.Abs(iz) > 10 {
			differ = append(differ, "zeros")
		}
		if math.Abs(inf) > 10 {
			differ = append(differ, "fixed")
		}
		if len(differ) > 0 {
			line += "; instructions differ, a different path: " + strings.Join(differ, " and ") + " against random"
		}
		lines = append(lines, line)
	}
	lines = append(lines, ctClasses(stdout, "cycles_class", "cycles ", "cycles", 0)...)
	return append(lines, ctClasses(stdout, "instructions_class", "instructions ", "instructions", 0)...)
}

// ctSeparated names the classes whose |t| against random bytes is over
// the bound, after a colon: ": zeros against random", ": fixed against
// random", or both joined by "and".
func ctSeparated(tz, tf float64) string {
	var which []string
	if math.Abs(tz) > 10 {
		which = append(which, "zeros")
	}
	if math.Abs(tf) > 10 {
		which = append(which, "fixed")
	}
	if len(which) == 0 {
		return ""
	}
	return ": " + strings.Join(which, " and ") + " against random"
}

// runBenches runs each @bench function in a process of its own and
// prints its nanoseconds per iteration. env is the environment of each,
// nil for this process's.
func runBenches(bin, dir string, env []string, res *Result, out io.Writer) error {
	list, err := exec.Command(bin, "--list-benches").Output()
	if err != nil {
		return fmt.Errorf("listing benches: %v", err)
	}
	for _, name := range strings.Fields(string(list)) {
		cmd := exec.Command(bin, "--bench", name)
		cmd.Dir = dir
		cmd.Env = env
		var output bytes.Buffer
		cmd.Stdout = &output
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			fmt.Fprintf(out, "FAIL bench %s (%v)\n", name, err)
			res.Failed++
			continue
		}
		var got string
		var iters, ns int64
		if _, err := fmt.Sscanf(output.String(), "%s %d %d", &got, &iters, &ns); err != nil || got != name {
			fmt.Fprintf(out, "FAIL bench %s (unreadable result %q)\n", name, output.String())
			res.Failed++
			continue
		}
		res.Benches = append(res.Benches, BenchResult{Name: name, Iters: iters, NsPerOp: ns})
		fmt.Fprintf(out, "bench %-30s %12d ns/op  (%d iterations)\n", name, ns, iters)
	}
	return nil
}

// generateCover generates the test binary's C, and its IR under the LLVM
// backend, with the counters of a coverage build: of the package under
// test, or of the packages Options.CoverPkg names.
func generateCover(opts Options, dir string, info *checker.Info, out io.Writer) (string, string, error) {
	instrument := func(p *types.Package) bool { return p.IsMain }
	var m *cover.Matcher
	if opts.CoverPkg != "" {
		var err error
		if m, err = cover.NewMatcher(opts.CoverPkg, dir, opts.StdRoot); err != nil {
			return "", "", err
		}
		instrument = func(p *types.Package) bool { return m.Match(p.Path, p.Dir) }
	}
	copts := cgen.CoverOptions{Count: opts.CoverCount, Package: instrument, FileName: cover.FileNamer(opts.StdRoot)}
	var c, ll string
	var err error
	if opts.Backend == "llvm" {
		c, ll, err = cgen.GenerateLLVMTestsCover(info, copts)
	} else {
		c, err = cgen.GenerateTestsCover(info, copts)
	}
	if err != nil {
		return "", "", err
	}
	if m != nil {
		for _, p := range m.Unmatched() {
			fmt.Fprintf(out, "warning: -coverpkg: no package of this test matches %s\n", p)
		}
	}
	return c, ll, nil
}

func writeProfile(path string, p *cover.Profile) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("coverage profile: %w", err)
	}
	if err := p.Write(f); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("coverage profile: %w", err)
	}
	return nil
}

// defaultTimeout is how long one test may run when the caller names no
// limit: a minute, and ten for a build the C flags instrument or leave
// unoptimised, where the same test takes several times as long. The
// limit is there to stop a test that hangs, not to time one.
func defaultTimeout(cflags []string) time.Duration {
	timeout := 60 * time.Second
	for _, f := range cflags {
		if strings.HasPrefix(f, "-fsanitize") || f == "-O0" || strings.HasPrefix(f, "--coverage") || strings.HasPrefix(f, "-fprofile") {
			return 10 * timeout
		}
	}
	return timeout
}

// corpus lists the files of a @fuzz function's corpus, the package's
// testdata/fuzz/NAME, in name order.
func corpus(dir, name string) []string {
	entries, err := os.ReadDir(filepath.Join(dir, "testdata", "fuzz", name))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, filepath.Join("testdata", "fuzz", name, e.Name()))
		}
	}
	return out
}

// fuzz builds the package's test binary for fuzzing and runs its
// @fuzz function opts.Fuzz under the engine (Options.Fuzz).
func fuzz(opts Options, dir string, info *checker.Info, out io.Writer) (*Result, error) {
	found := false
	var names []string
	for _, f := range info.Fuzzes {
		names = append(names, f.Name())
		found = found || f.Name() == opts.Fuzz
	}
	if !found {
		if len(names) == 0 {
			return nil, fmt.Errorf("%s has no @fuzz function", dir)
		}
		return nil, fmt.Errorf("%s has no @fuzz function %s; it has %s", dir, opts.Fuzz, strings.Join(names, ", "))
	}
	if opts.Backend == "llvm" || opts.Cover {
		return nil, fmt.Errorf("-fuzz builds with the C backend and without -cover")
	}
	if target.Host().OS == "windows" {
		return nil, fmt.Errorf("-fuzz is not supported on Windows yet; the corpus still runs with the tests")
	}
	c, err := cgen.GenerateTests(info)
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "deox-fuzz-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	h, rt := cgen.Runtime()
	for name, content := range map[string]string{"deox.h": h, "deox.c": rt, "prog.c": c, "fuzz.c": cgen.FuzzEngine()} {
		if err := os.WriteFile(filepath.Join(tmp, name), []byte(content), 0o644); err != nil {
			return nil, err
		}
	}
	host := target.Host()
	cc := opts.CC
	if cc == "" {
		cc = target.HostCC(target.OnPath)
	}
	base := append(append([]string{}, opts.CFlags...), "-std=gnu11", "-O1", "-g", "-DDX_FUZZ", "-fno-omit-frame-pointer", "-I", tmp)
	base = append(base, host.ThreadFlags()...)
	base = append(base, host.CFlags()...)
	base = append(base, "-Wno-unused", "-Wno-parentheses-equality")
	// AddressSanitizer when the compiler has it: a fault in memory the
	// runtime or C code touches is then a failure the input is kept for.
	sanitize := []string{"-fsanitize=address"}
	probe := exec.Command(cc, append(append([]string{}, sanitize...), "-x", "c", "-o", filepath.Join(tmp, "probe"), "-")...)
	probe.Stdin = strings.NewReader("int main(void) { return 0; }\n")
	if probe.Run() != nil {
		sanitize = nil
		fmt.Fprintf(out, "fuzzing without AddressSanitizer: %s does not have it\n", cc)
	}
	// Only the program's unit counts its edges: the engine and the
	// runtime are what it measures with, not what it explores.
	units := []struct {
		src   string
		flags []string
	}{
		{"prog.c", append([]string{"-fsanitize-coverage=trace-pc"}, cgen.AsmFlags(host, c)...)},
		{"deox.c", nil},
		{"fuzz.c", nil},
	}
	var objs []string
	for _, u := range units {
		obj := filepath.Join(tmp, strings.TrimSuffix(u.src, ".c")+".o")
		args := append(append(append(append([]string{}, base...), sanitize...), u.flags...), "-c", "-o", obj, filepath.Join(tmp, u.src))
		if u.src == "prog.c" {
			// Measured, as in Run (#2358, internal/framesplit).
			flags := append(append(append(append([]string{}, base...), sanitize...), u.flags...), "-fstack-usage")
			measured, ccOut, err := framesplit.Measure(func(text string) string {
				return framesplit.ObjectName(tmp, "prog", cc, flags, text)
			}, framesplit.WriteTo(filepath.Join(tmp, u.src)), c, framesplit.HostedMargin, framesplit.Compiler{CC: cc, Args: flags}, func(o, _ string) (string, error) {
				b, err := exec.Command(cc, append(append([]string{}, flags...), "-c", "-o", o, filepath.Join(tmp, u.src))...).CombinedOutput()
				return string(b), err
			}, framesplit.SplitC)
			if err != nil {
				return nil, fmt.Errorf("compiling %s for fuzzing failed:\n%s", u.src, ccOut)
			}
			objs = append(objs, measured)
			continue
		}
		if ccOut, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
			return nil, fmt.Errorf("compiling %s for fuzzing failed:\n%s", u.src, ccOut)
		}
		objs = append(objs, obj)
	}
	bin := filepath.Join(tmp, "fuzz"+host.ExeSuffix())
	args := append(append(append([]string{}, sanitize...), host.ThreadFlags()...), "-o", bin)
	args = append(append(args, objs...), "-lm")
	libs := cgen.Links(info)
	args = append(args, target.HostLibraryFlags(libs)...)
	_, linkArgs, err := target.LinkFlags(libs)
	if err != nil {
		return nil, err
	}
	for _, a := range linkArgs {
		if a != "-lm" {
			args = append(args, a)
		}
	}
	args = append(args, host.LDFlags()...)
	if ccOut, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("linking for fuzzing failed:\n%s", ccOut)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	// The binary runs in the package's directory: what it is told is
	// absolute.
	seeds := filepath.Join(abs, "testdata", "fuzz", opts.Fuzz)
	if err := os.MkdirAll(seeds, 0o755); err != nil {
		return nil, err
	}
	work := opts.FuzzCache
	if work == "" {
		work = filepath.Join(tmp, "corpus")
	}
	if work, err = filepath.Abs(work); err != nil {
		return nil, err
	}
	work = filepath.Join(work, fmt.Sprintf("%x", sha256.Sum256([]byte(abs)))[:16], opts.Fuzz)
	if err := os.MkdirAll(work, 0o755); err != nil {
		return nil, err
	}
	before := map[string]bool{}
	for _, f := range corpus(dir, opts.Fuzz) {
		before[filepath.Base(f)] = true
	}
	secs := int64(0)
	if opts.FuzzTime > 0 {
		secs = int64((opts.FuzzTime + time.Second - 1) / time.Second)
	}
	maxLen := opts.FuzzMaxLen
	if maxLen <= 0 {
		maxLen = 4096
	}
	fmt.Fprintf(out, "fuzzing %s; the inputs it keeps are in %s\n", opts.Fuzz, work)
	cmd := exec.Command(bin, "--fuzz", opts.Fuzz, work, seeds, seeds, fmt.Sprint(secs), fmt.Sprint(maxLen), fmt.Sprint(opts.FuzzSeed))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "ASAN_OPTIONS=abort_on_error=1:detect_leaks=0:symbolize=1")
	cmd.Stdout = out
	cmd.Stderr = out
	runErr := cmd.Run()
	var crashers []string
	for _, f := range corpus(dir, opts.Fuzz) {
		if !before[filepath.Base(f)] {
			crashers = append(crashers, f)
		}
	}
	res := &Result{Names: []string{opts.Fuzz}}
	switch {
	case len(crashers) > 0:
		res.Failed = 1
		for i, c := range crashers {
			crashers[i] = filepath.Join(dir, c)
		}
		fmt.Fprintf(out, "FAIL %s: an input makes it fail, kept in %s; deox test %s now runs it\n", opts.Fuzz, strings.Join(crashers, ", "), dir)
	case runErr != nil:
		res.Failed = 1
		fmt.Fprintf(out, "FAIL %s: %v\n", opts.Fuzz, runErr)
	default:
		res.Passed = 1
		fmt.Fprintf(out, "ok   %s: no input made it fail\n", opts.Fuzz)
	}
	return res, nil
}

// runWasm builds the package's tests as a WebAssembly module and runs
// each in a wasmtime of its own, as the hosted tests each run in a
// process of their own.
func runWasm(opts Options, dir string, info *checker.Info, out io.Writer) (*Result, error) {
	if len(info.Tests) == 0 {
		fmt.Fprintf(out, "no tests in %s\n", dir)
		return &Result{}, nil
	}
	if opts.Cover || opts.Bench {
		return nil, fmt.Errorf("tests for %s are built without -cover or -bench", opts.Target)
	}
	wasmtime := os.Getenv("DEOX_WASMTIME")
	if wasmtime == "" {
		wasmtime = "wasmtime"
	}
	if _, err := exec.LookPath(wasmtime); err != nil {
		return nil, fmt.Errorf("the tests for %s run under wasmtime, and there is none: %v", opts.Target, err)
	}
	var c, ll string
	var err error
	if opts.Backend == "llvm" {
		c, ll, err = cgen.GenerateLLVMTests(info)
	} else {
		c, err = cgen.GenerateTests(info)
	}
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "deox-wasmtest-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	bin := filepath.Join(tmp, "test.wasm")
	if err := wasmbuild.Build(wasmbuild.Options{C: c, LL: ll, Out: bin, Clang: opts.Clang, Sysroot: opts.Sysroot, CFlags: opts.CFlags}); err != nil {
		return nil, err
	}
	list, err := exec.Command(wasmtime, "run", bin, "--list").Output()
	if err != nil {
		if needsJSHost(err) {
			// Its tests call JavaScript (std/js), which a page gives the
			// module and wasmtime does not: they run under deox web -test.
			// That alone is not a failure; any other is.
			fmt.Fprintf(out, "needs a JavaScript host for %s in %s: run deox web -test\n", opts.Target, dir)
			return &Result{}, nil
		}
		return nil, listingError(err)
	}
	// Three minutes, not defaultTimeout's one: under wasmtime a test
	// takes about twice its native time (std/math/poly's
	// hard_real_roots, 12 s natively and 22 to 28 s under wasmtime on
	// one machine), and on GitHub's four-core runners, four packages at
	// once, it passed the minute and failed two pull requests (7
	// December). The limit stops a test that hangs; it does not time one.
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = 3 * time.Minute
	}
	abs, _ := filepath.Abs(dir)
	// The simulator (docs/simulation.md, step 8): the same tests over
	// the runtime compiled with -DDX_SIM, each seed a run of wasmtime
	// with DEOX_SCHED set.
	var seeds map[string][]uint64
	simBin := ""
	if opts.simulated() || len(info.TestSeeds) > 0 {
		simBin = filepath.Join(tmp, "test-sim.wasm")
		cflags := append(append([]string{}, opts.CFlags...), "-DDX_SIM")
		if err := wasmbuild.Build(wasmbuild.Options{C: c, LL: ll, Out: simBin, Clang: opts.Clang, Sysroot: opts.Sysroot, CFlags: cflags}); err != nil {
			return nil, err
		}
		listed, err := exec.Command(wasmtime, "run", simBin, "--list-seeds").Output()
		if err != nil {
			return nil, fmt.Errorf("listing the tests' seeds: %v", err)
		}
		if seeds, err = seedsOf(listed, opts.Sched, false); err != nil {
			return nil, err
		}
	}
	res := &Result{}
	for _, name := range strings.Fields(string(list)) {
		res.Names = append(res.Names, name)
		if len(seeds[name]) > 0 {
			name := name
			runOne := func(seed uint64) simRun {
				ctx, cancel := context.WithTimeout(context.Background(), timeout)
				defer cancel()
				scratch, err := os.MkdirTemp(tmp, "tmp-")
				if err != nil {
					return simRun{seed: seed, output: err.Error(), failed: true}
				}
				cmd := exec.CommandContext(ctx, wasmtime, "run", "--env", "DEOX_SCHED="+strconv.FormatUint(seed, 10), "--dir="+abs+"::.", "--dir="+scratch+"::/tmp", simBin, "--run", name)
				cmd.Dir = dir
				var output bytes.Buffer
				cmd.Stdout = &output
				cmd.Stderr = &output
				err = cmd.Run()
				return simRun{seed: seed, output: output.String(), failed: err != nil, timedOut: ctx.Err() == context.DeadlineExceeded}
			}
			// Its rerun names the target.
			runSimulated(simBin, fmt.Sprintf("-target %s %s", opts.Target, dir), name, seeds[name], false, nil, timeout, opts.Verbose, runOne, res, out)
			continue
		}
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		// The package's directory is the test's, as a hosted test runs
		// in it, and a fresh one is its /tmp.
		scratch, err := os.MkdirTemp(tmp, "tmp-")
		if err != nil {
			cancel()
			return nil, err
		}
		cmd := exec.CommandContext(ctx, wasmtime, "run", "--dir="+abs+"::.", "--dir="+scratch+"::/tmp", bin, "--run", name)
		cmd.Dir = dir
		var output bytes.Buffer
		cmd.Stdout = &output
		cmd.Stderr = &output
		runErr := cmd.Run()
		cancel()
		elapsed := time.Since(start).Round(time.Millisecond)
		switch {
		case ctx.Err() == context.DeadlineExceeded:
			res.Failed++
			fmt.Fprintf(out, "FAIL %s (timed out after %s)\n", name, timeout)
		case runErr != nil:
			res.Failed++
			fmt.Fprintf(out, "FAIL %s (%s)\n", name, elapsed)
		default:
			res.Passed++
			fmt.Fprintf(out, "ok   %s (%s)\n", name, elapsed)
		}
		if runErr != nil || opts.Verbose {
			for _, line := range strings.Split(strings.TrimRight(output.String(), "\n"), "\n") {
				// wasmtime's own account of the trap a panic ends in
				// follows the panic's message: the message is the part
				// that matters, and the backtrace is kept short.
				if line != "" {
					fmt.Fprintf(out, "     %s\n", line)
				}
			}
		}
	}
	if res.Failed > 0 {
		fmt.Fprintf(out, "FAIL: %d passed, %d failed\n", res.Passed, res.Failed)
	} else {
		fmt.Fprintf(out, "ok: %d passed\n", res.Passed)
	}
	return res, nil
}
