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
)

// The lines of testdata/debug.aj the tests name.
const (
	linePanic     = "20" // inner: panic(...)
	lineCallInner = "30" // outer: let r = inner(s, names)
	lineWorker    = "35" // worker: let v = outer(n)
	lineMainCall  = "47" // main: let m = outer(5)
	lineSpawnCall = "50" // main: spawn worker(...)
	lineClosure   = "53" // the spawned closure: let w = outer(9)
	lineApplyBody = "58" // the closure f: return outer(n)
	lineApply     = "60" // main: let m = f(4)
)

var (
	driverOnce sync.Once
	driverPath string
	driverErr  error
	driverDir  string
)

// TestMain removes the directory the driver was built into.
func TestMain(m *testing.M) {
	code := m.Run()
	if driverDir != "" {
		os.RemoveAll(driverDir)
	}
	os.Exit(code)
}

// driver builds the aljuna command once for the tests of this package.
func driver(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no C compiler")
	}
	driverOnce.Do(func() {
		driverDir, driverErr = os.MkdirTemp("", "aljuna-driver-")
		if driverErr != nil {
			return
		}
		driverPath = filepath.Join(driverDir, "aljuna")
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

// buildProgram runs `aljuna build` on testdata/debug.aj with the given
// flags, in a cache of its own, and returns the executable and the
// absolute path of the source.
func buildProgram(t *testing.T, cache string, flags ...string) (bin, src string) {
	t.Helper()
	src, err := filepath.Abs("testdata/debug.aj")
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
	cmd.Env = append(os.Environ(), "ALJUNA_CACHE="+cache, "ALJUNA_STD="+std)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("aljuna %s: %v\n%s", strings.Join(args, " "), err, out)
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
// spawned function and in a spawned closure.
func TestPanicTrace(t *testing.T) {
	cache := t.TempDir()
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
			at("main.inner", linePanic), at("main.outer", lineCallInner), at("main.worker", lineWorker), at("<spawn>", lineSpawnCall)}},
		{"closure", "panic: boom n=10\n", []string{
			at("main.inner", linePanic), at("main.outer", lineCallInner), at("<spawn>", lineClosure)}},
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
				if got := runPanic(t, bin, []string{"ALJUNA_BACKTRACE=0"}, tc.mode); got != tc.msg {
					t.Errorf("with ALJUNA_BACKTRACE=0, stderr:\n%s\nwant only:\n%s", got, tc.msg)
				}
			}
		})
	}
}

// TestStdPackageInPlace checks that `aljuna test` on a package of a
// standard library source tree tests against that tree however the
// directory is named. std/io is the witness: its tests import os, which
// imports io back, and against the embedded copy that is a second io
// whose types are not the tested package's.
func TestStdPackageInPlace(t *testing.T) {
	bin := driver(t)
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "ALJUNA_STD=") && !strings.HasPrefix(kv, "ALJUNA_CACHE=") {
			env = append(env, kv)
		}
	}
	env = append(env, "ALJUNA_CACHE="+t.TempDir())
	for _, tc := range []struct{ dir, arg string }{
		{std, "io"},
		{std, "io/"},
		{filepath.Join(std, "io"), "."},
	} {
		cmd := exec.Command(bin, "test", tc.arg)
		cmd.Dir = tc.dir
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "ok: ") {
			t.Errorf("aljuna test %s in %s: %v\n%s", tc.arg, tc.dir, err, out)
		}
	}
}

// TestDebugCache checks that a debug build and a release build of the
// same program share no object: neither the units nor the runtime.
func TestDebugCache(t *testing.T) {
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

// TestDebugLLVM checks that -g with the LLVM backend is refused with a
// message that says what to do instead.
func TestDebugLLVM(t *testing.T) {
	cmd := exec.Command(driver(t), "build", "-g", "-backend=llvm", "-o", filepath.Join(t.TempDir(), "prog"), "testdata/debug.aj")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected an error, got:\n%s", out)
	}
	if !strings.Contains(string(out), "-g is not supported by the LLVM backend") || !strings.Contains(string(out), "C backend") {
		t.Errorf("the error does not say to use the C backend:\n%s", out)
	}
}

// TestGDB stops a debug build at a line of the .aj source and checks
// that gdb names the source there, in the backtrace of a task's stack,
// and prints the locals.
func TestGDB(t *testing.T) {
	gdb, err := exec.LookPath("gdb")
	if err != nil {
		t.Skip("no gdb")
	}
	bin, src := buildProgram(t, t.TempDir(), "-g")
	cmd := exec.Command(gdb, "-batch", "-nx",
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
	cmd.Env = append(os.Environ(), "ALJUNA_WORKERS=1")
	raw, _ := cmd.CombinedOutput()
	out := string(raw)
	if !strings.Contains(out, "Breakpoint 1, ") {
		if strings.Contains(out, "ptrace") || strings.Contains(out, "Cannot create process") || strings.Contains(out, "not permitted") {
			t.Skipf("gdb cannot run a process here:\n%s", out)
		}
		t.Fatalf("gdb did not stop at the breakpoint:\n%s", out)
	}
	file := "debug.aj"
	for _, want := range []string{
		"Breakpoint 1, aje_main_f_inner (p_n=8, ",                      // stopped in inner, by its .aj line
		file + ":" + linePanic + "\n" + linePanic + "\t",               // and shows the source line
		"panic(f\"boom {label}\")",                                     // its text
		"#0  aje_main_f_inner (",                                       // the backtrace, innermost first
		" in aje_main_f_outer (p_n=7) at " + src + ":" + lineCallInner, // a frame up the task's stack
		" in aje_main_f_worker (",
		file + ":" + lineWorker,
		file + ":" + lineSpawnCall, // the task's entry, on the spawn statement
		"total_1 = 16",             // info locals
		"label_2_live = true",      // the frame struct, with its owned local
		"$1 = 16",                  // print total_1
		"$2 = 3",                   // print f_.label_2.len: "n=8"
		"$3 = {m_x = 7, m_y = 1}",  // print p_2 in outer: fields are m_<name>
		"$4 = 7",                   // print p_2.m_x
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
	bin, src := buildProgram(t, t.TempDir(), "-g")
	cmd := exec.Command(lldb, "-b", "-x",
		"-o", "breakpoint set -f "+src+" -l "+linePanic,
		"-o", "run task",
		"-o", "bt",
		"-o", "frame variable total_1",
		"-o", "up",
		"-o", "frame variable p_2",
		"-o", "kill",
		bin)
	cmd.Env = append(os.Environ(), "ALJUNA_WORKERS=1")
	raw, _ := cmd.CombinedOutput()
	out := string(raw)
	if !strings.Contains(out, "stop reason = breakpoint") {
		// lldb is often installed without the means to launch a process
		// (no debug server, no ptrace): that is not this program's fault.
		t.Skipf("lldb did not run the program to the breakpoint:\n%s", out)
	}
	for _, want := range []string{
		"aje_main_f_inner(p_n=8, ",
		"debug.aj:" + linePanic,
		"aje_main_f_outer(p_n=7) at debug.aj:" + lineCallInner,
		"aje_main_f_worker(",
		"debug.aj:" + lineWorker,
		"(aj_int) total_1 = 16",
		"(ajt_Point) p_2 = (m_x = 7, m_y = 1)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("lldb output lacks %q", want)
		}
	}
	if t.Failed() {
		t.Logf("lldb output:\n%s", out)
	}
}
