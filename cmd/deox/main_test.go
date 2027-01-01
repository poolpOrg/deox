package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// The lines of testdata/debug.dx the tests name.
const (
	linePanic     = "21" // inner: panic(...)
	lineCallInner = "31" // outer: let r = inner(s, names)
	lineWorker    = "36" // worker: let v = outer(n)
	lineMainCall  = "49" // main: let m = outer(5)
	lineTaskCall  = "53" // main: tasks.start(fn() { worker(...) })
	lineClosure   = "56" // the task's closure: let w = outer(9)
	lineApplyBody = "61" // the closure f: return outer(n)
	lineApply     = "63" // main: let m = f(4)
)

var (
	driverOnce sync.Once
	driverPath string
	driverErr  error
	driverDir  string

	cacheOnce  sync.Once
	cachePath  string
	cacheOwned bool
	cacheErr   error
)

// TestMain keeps the programs the tests run from writing core files
// (noCoreDumps), stops the browsers' WebDrivers the run started
// (stopWebDrivers), and removes the directory the driver was built
// into and the cache the tests shared.
func TestMain(m *testing.M) {
	if log := os.Getenv("DEOX_FAKE_WEBDRIVER"); log != "" {
		fakeWebDriver(log)
	}
	noCoreDumps()
	code := m.Run()
	stopWebDrivers()
	if unsplitPath != "" {
		// TestStackUse's second driver (stackwrap_test.go).
		os.RemoveAll(filepath.Dir(unsplitPath))
	}
	if driverDir != "" {
		os.RemoveAll(driverDir)
	}
	if cacheOwned {
		os.RemoveAll(cachePath)
	}
	os.Exit(code)
}

// sharedCache is the driver's cache directory for every test that only
// wants a program built. With a cache per test the runtime was compiled
// 74 times in a run of this package, a quarter of its time, and a
// program three tests build was compiled three times; in one cache it
// is once per compiler and flags. The cache is addressed by content and
// its files are renamed into place, so tests may build in it at the
// same time. It is $DEOX_CACHE when that is set, which is how a run
// starts warm, else a directory of this run, removed when it ends.
//
// A test that looks at the cache itself (what a build leaves there,
// what `deox clean` removes, whether two builds share an object, how
// many units a second build compiles) keeps a t.TempDir() of its own.
func sharedCache(t testing.TB) string {
	t.Helper()
	cacheOnce.Do(func() {
		if dir := os.Getenv("DEOX_CACHE"); dir != "" {
			if cachePath, cacheErr = filepath.Abs(dir); cacheErr == nil {
				cacheErr = os.MkdirAll(cachePath, 0o755)
			}
			return
		}
		cachePath, cacheErr = os.MkdirTemp("", "deox-test-cache-")
		cacheOwned = cacheErr == nil
	})
	if cacheErr != nil {
		t.Fatalf("the cache the tests share: %v", cacheErr)
	}
	return cachePath
}

// Which tests run side by side. A test that only builds and compares
// (the cross objects, what is linked for Windows, reproducible builds)
// calls t.Parallel(): go test holds those back until every test that
// does not call it has run, then runs them together. So a test that
// measures time or shares of the processor, sends signals, or runs
// under valgrind, gdb or qemu has the machine to itself, as far as this
// package can give it: do not make such a test parallel.

// slow skips a test under `go test -short`, saying what it is: the
// groups that a quick run on a desk leaves to the full run. CI never
// passes -short.
func slow(t *testing.T, what string) {
	t.Helper()
	if testing.Short() {
		t.Skipf("skipped with -short: %s", what)
	}
}

// driver builds the deox command once for the tests of this package.
func driver(t testing.TB) string {
	t.Helper()
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no C compiler")
	}
	driverOnce.Do(func() {
		driverDir, driverErr = os.MkdirTemp("", "deox-driver-")
		if driverErr != nil {
			return
		}
		// Windows runs a program only under a name that says it is one.
		driverPath = filepath.Join(driverDir, "deox"+target.Host().ExeSuffix())
		out, err := exec.Command("go", "build", "-o", driverPath, ".").CombinedOutput()
		if err != nil {
			driverErr = &buildError{string(out), err}
		}
	})
	if driverErr != nil {
		t.Fatalf("building the driver: %v", driverErr)
	}
	return driverPath
}

type buildError struct {
	out string
	err error
}

func (e *buildError) Error() string { return e.err.Error() + "\n" + e.out }

// buildProgram runs `deox build` on testdata/debug.dx with the given
// flags, in a cache of its own, and returns the executable and the
// absolute path of the source.
func buildProgram(t *testing.T, cache string, flags ...string) (bin, src string) {
	t.Helper()
	src, err := filepath.Abs("testdata/debug.dx")
	if err != nil {
		t.Fatal(err)
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	bin = filepath.Join(t.TempDir(), "prog")
	args := append([]string{"build"}, flags...)
	args = append(args, "-o", bin, src)
	cmd := exec.Command(driver(t), args...)
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("deox %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return bin, src
}

// runPanic runs a program that is expected to abort and returns its
// stderr.
func runPanic(t *testing.T, bin string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err == nil {
		t.Fatalf("%v: expected the process to abort\nstderr: %s", args, stderr.String())
	}
	return stderr.String()
}

// TestPanicTrace checks the stack trace of a panic (SPEC §7.6): the
// frames of the panicking task, innermost first, with file and line in a
// debug build and names alone in a release build, in the main task, in a
// function a group's task calls and in a group's task's closure.
func TestPanicTrace(t *testing.T) {
	cache := sharedCache(t)
	debug, src := buildProgram(t, cache, "-g")
	release, _ := buildProgram(t, cache)
	at := func(name, line string) string { return "  at " + name + " (" + src + ":" + line + ")\n" }
	cases := []struct {
		mode, msg string
		frames    []string
	}{
		{"main", "panic: boom n=6\n", []string{
			at("main.inner", linePanic), at("main.outer", lineCallInner), at("main.main", lineMainCall)}},
		{"task", "panic: boom n=8\n", []string{
			at("main.inner", linePanic), at("main.outer", lineCallInner), at("main.worker", lineWorker), at("<closure>", lineTaskCall)}},
		{"closure", "panic: boom n=10\n", []string{
			at("main.inner", linePanic), at("main.outer", lineCallInner), at("<closure>", lineClosure)}},
		{"apply", "panic: boom n=5\n", []string{
			at("main.inner", linePanic), at("main.outer", lineCallInner), at("<closure>", lineApplyBody), at("main.main", lineApply)}},
	}
	for _, tc := range cases {
		t.Run("debug/"+tc.mode, func(t *testing.T) {
			got := runPanic(t, debug, nil, tc.mode)
			if want := tc.msg + strings.Join(tc.frames, ""); got != want {
				t.Errorf("stderr:\n%s\nwant:\n%s", got, want)
			}
		})
		t.Run("release/"+tc.mode, func(t *testing.T) {
			// An optimising compiler may inline a frame away, so a release
			// trace is held to less: the message first, then at least one
			// frame of the program, names only.
			got := runPanic(t, release, nil, tc.mode)
			if !strings.HasPrefix(got, tc.msg+"  at ") {
				t.Fatalf("stderr does not open with the message and a frame:\n%s", got)
			}
			frame := regexp.MustCompile(`^  at [A-Za-z_<][^ ]*$`)
			for _, line := range strings.Split(strings.TrimSuffix(got[len(tc.msg):], "\n"), "\n") {
				if !frame.MatchString(line) {
					t.Errorf("not a frame of a release trace: %q", line)
				}
			}
			if !strings.Contains(got, "  at main.") {
				t.Errorf("no function of the program in the trace:\n%s", got)
			}
		})
		t.Run("off/"+tc.mode, func(t *testing.T) {
			for _, bin := range []string{debug, release} {
				if got := runPanic(t, bin, []string{"DEOX_BACKTRACE=0"}, tc.mode); got != tc.msg {
					t.Errorf("with DEOX_BACKTRACE=0, stderr:\n%s\nwant only:\n%s", got, tc.msg)
				}
			}
		})
	}
}

// TestStdPackageInPlace checks that `deox test` on a package of a
// standard library source tree tests against that tree however the
// directory is named. std/io is the witness: its tests import os, which
// imports io back, and against the embedded copy that is a second io
// whose types are not the tested package's.
func TestStdPackageInPlace(t *testing.T) {
	t.Parallel()
	bin := driver(t)
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "DEOX_STD=") && !strings.HasPrefix(kv, "DEOX_CACHE=") {
			env = append(env, kv)
		}
	}
	env = append(env, "DEOX_CACHE="+t.TempDir())
	for _, tc := range []struct{ dir, arg string }{
		{std, "io"},
		{std, "io/"},
		{filepath.Join(std, "io"), "."},
	} {
		cmd := exec.Command(bin, "test", tc.arg)
		cmd.Dir = tc.dir
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "ok: ") {
			t.Errorf("deox test %s in %s: %v\n%s", tc.arg, tc.dir, err, out)
		}
	}
}

// TestDebugCache checks that a debug build and a release build of the
// same program share no object: neither the units nor the runtime.
func TestDebugCache(t *testing.T) {
	t.Parallel()
	cache := t.TempDir()
	count := func() int {
		n := 0
		for _, sub := range []string{"obj", "rt"} {
			entries, _ := os.ReadDir(filepath.Join(cache, sub))
			n += len(entries)
		}
		return n
	}
	buildProgram(t, cache)
	release := count()
	if release == 0 {
		t.Fatal("the release build cached no object")
	}
	// A debug build has one object more: the one that carries gdb's
	// script (dbgcmd.go).
	buildProgram(t, cache, "-g")
	if got := count(); got != 2*release+1 {
		t.Errorf("%d objects after the debug build, want %d: every unit and the runtime compiled again, and gdb's script", got, 2*release+1)
	}
	buildProgram(t, cache)
	buildProgram(t, cache, "-g")
	if got := count(); got != 2*release+1 {
		t.Errorf("%d objects after rebuilding both, want %d: nothing new", got, 2*release+1)
	}
}

// TestGDB stops a debug build at a line of the .dx source and checks
// that gdb names the source there, in the backtrace of a task's stack,
// and prints the locals.
func TestGDB(t *testing.T) {
	gdb, err := exec.LookPath("gdb")
	if err != nil {
		t.Skip("no gdb")
	}
	bin, src := buildProgram(t, sharedCache(t), "-g")
	cmd := exec.Command(gdb, "-batch", "-nx", "-iex", gdbKeepASLR,
		"-ex", "break "+src+":"+linePanic,
		"-ex", "run task",
		"-ex", "bt",
		"-ex", "info locals",
		"-ex", "print total_1",
		"-ex", "print f_.label_2.len",
		"-ex", "up",
		"-ex", "print p_2",
		"-ex", "print p_2.m_x",
		bin)
	cmd.Env = append(os.Environ(), "DEOX_WORKERS=1")
	raw, _ := cmd.CombinedOutput()
	out := string(raw)
	if !strings.Contains(out, "Breakpoint 1, ") {
		if strings.Contains(out, "ptrace") || strings.Contains(out, "Cannot create process") || strings.Contains(out, "not permitted") {
			t.Skipf("gdb cannot run a process here:\n%s", out)
		}
		t.Fatalf("gdb did not stop at the breakpoint:\n%s", out)
	}
	file := "debug.dx"
	for _, want := range []string{
		"Breakpoint 1, dxe_main_f_inner (p_n=8, ",                      // stopped in inner, by its .dx line
		file + ":" + linePanic + "\n" + linePanic + "\t",               // and shows the source line
		"panic(f\"boom {label}\")",                                     // its text
		"#0  dxe_main_f_inner (",                                       // the backtrace, innermost first
		" in dxe_main_f_outer (p_n=7) at " + src + ":" + lineCallInner, // a frame up the task's stack
		" in dxe_main_f_worker (",
		file + ":" + lineWorker,
		file + ":" + lineTaskCall, // the task's closure, which calls worker
		"total_1 = 16",            // info locals
		"label_2_live = true",     // the frame struct, with its owned local
		"$1 = 16",                 // print total_1
		"$2 = 3",                  // print f_.label_2.len: "n=8"
		"$3 = {m_x = 7, m_y = 1}", // print p_2 in outer: fields are m_<name>
		"$4 = 7",                  // print p_2.m_x
	} {
		if !strings.Contains(out, want) {
			t.Errorf("gdb output lacks %q", want)
		}
	}
	if t.Failed() {
		t.Logf("gdb output:\n%s", out)
	}
}

// TestLLDB is TestGDB with lldb.
func TestLLDB(t *testing.T) {
	lldb, err := exec.LookPath("lldb")
	if err != nil {
		t.Skip("no lldb")
	}
	bin, src := buildProgram(t, sharedCache(t), "-g")
	cmd := exec.Command(lldb, "-b", "-x",
		"-o", lldbKeepASLR,
		"-o", "breakpoint set -f "+src+" -l "+linePanic,
		"-o", "run task",
		"-o", "bt",
		"-o", "frame variable total_1",
		"-o", "up",
		"-o", "frame variable p_2",
		"-o", "kill",
		bin)
	cmd.Env = append(os.Environ(), "DEOX_WORKERS=1")
	raw, _ := cmd.CombinedOutput()
	out := string(raw)
	// lldb is often installed without the means to launch a process (no
	// debug server, no ptrace), which is not this program's fault; a
	// lldb that runs one and misses this program's breakpoint is
	// (lldbStopped, #2504).
	if !lldbStopped(t, lldb, out) {
		return
	}
	for _, want := range []string{
		"dxe_main_f_inner(p_n=8, ",
		"debug.dx:" + linePanic,
		"dxe_main_f_outer(p_n=7) at debug.dx:" + lineCallInner,
		"dxe_main_f_worker(",
		"debug.dx:" + lineWorker,
		"(dx_int) total_1 = 16",
		"(dxt_Point) p_2 = (m_x = 7, m_y = 1)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("lldb output lacks %q", want)
		}
	}
	if t.Failed() {
		t.Logf("lldb output:\n%s", out)
	}
}
