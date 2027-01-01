package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// The debugger tests run gdb and lldb in batch mode on testdata/dbgtypes.dx,
// built with -g, and read what they print. The program marks the lines to
// stop on with "stop: NAME" comments.

var (
	typesOnce sync.Once
	typesBin  string
	typesErr  error
)

// typesProgram builds testdata/dbgtypes.dx with -g, once, into a
// directory of its own that the debuggers are told to trust.
func typesProgram(t *testing.T) (bin, src string) {
	t.Helper()
	bin0 := driver(t)
	src, err := filepath.Abs("testdata/dbgtypes.dx")
	if err != nil {
		t.Fatal(err)
	}
	typesOnce.Do(func() {
		std, err := filepath.Abs("../../std")
		if err != nil {
			typesErr = err
			return
		}
		dir := filepath.Join(driverDir, "dbgtypes")
		typesBin = filepath.Join(dir, "prog")
		cmd := exec.Command(bin0, "build", "-g", "-o", typesBin, src)
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+filepath.Join(dir, "cache"), "DEOX_STD="+std)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			typesErr = err
			return
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			typesErr = fmt.Errorf("deox build -g: %v\n%s", err, out)
		}
	})
	if typesErr != nil {
		t.Fatal(typesErr)
	}
	// As the debug information names it and a debugger prints it: with
	// slashes, on Windows too.
	return typesBin, filepath.ToSlash(src)
}

// stopLine is the line of testdata/dbgtypes.dx marked "stop: name".
func stopLine(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/dbgtypes.dx")
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(string(data), "\n") {
		if strings.HasSuffix(line, "// stop: "+name) {
			return fmt.Sprint(i + 1)
		}
	}
	t.Fatalf("testdata/dbgtypes.dx has no line marked stop: %s", name)
	return ""
}

// The debuggers start the program with its address space randomized, as
// it runs anywhere else. Both turn randomization off by default, through
// personality(ADDR_NO_RANDOMIZE), which a container's seccomp profile
// refuses (Docker's default does: "Error disabling address space
// randomization: Operation not permitted"), and nothing the tests read
// is an address.
const (
	gdbKeepASLR  = "set disable-randomization off"
	lldbKeepASLR = "settings set target.disable-aslr false"
)

// gdbBatch runs gdb on the program with the commands, each a -ex, and
// returns what it printed. gdb loads the script the program carries: the
// program's directory is on its auto-load safe-path. extra goes before
// the program on the command line.
func gdbBatch(t *testing.T, bin string, extra []string, commands ...string) string {
	t.Helper()
	gdb, err := exec.LookPath("gdb")
	if err != nil {
		t.Skip("no gdb")
	}
	// With slashes: gdb reads a backslash in a command as an escape.
	args := []string{"-batch", "-nx", "-iex", gdbKeepASLR, "-iex", "add-auto-load-safe-path " + filepath.ToSlash(filepath.Dir(bin))}
	for _, c := range commands {
		args = append(args, "-ex", c)
	}
	args = append(args, bin)
	args = append(args, extra...)
	cmd := exec.Command(gdb, args...)
	cmd.Env = append(os.Environ(), "DEOX_WORKERS=2", "LC_ALL=C")
	raw, _ := cmd.CombinedOutput()
	out := string(raw)
	if strings.Contains(out, "ptrace") || strings.Contains(out, "Cannot create process") || strings.Contains(out, "not permitted") {
		t.Skipf("gdb cannot run a process here:\n%s", out)
	}
	if strings.Contains(out, "Python Exception") || strings.Contains(out, "Error occurred in Python") {
		t.Errorf("the script raised an exception:\n%s", out)
	}
	return out
}

// logPAC writes, on arm64 only, what a debugger says of the pointer
// authentication registers and masks it has: the lines of gdb's
// register table that name them or number 89, and lldb's answers. The
// helpers strip signatures by these masks, so a run on an arm64 host
// shows which the tools give rather than taking it from memory (#1952).
func logPAC(t *testing.T, out string) {
	t.Helper()
	if runtime.GOARCH != "arm64" {
		return
	}
	row := regexp.MustCompile(`pauth|ra_sign|code_mask|data_mask|FixAddress|^\s*\S+\s+89\s|^\$[0-9]+ = `)
	for _, l := range strings.Split(out, "\n") {
		if row.MatchString(l) {
			t.Logf("pac: %s", strings.TrimRight(l, " \r"))
		}
	}
}

// pacMark is what gdb writes before "in" in a frame whose return
// address it took from the stack signed by arm64's pointer
// authentication, " [PAC]" (#1952), and nothing elsewhere: so a
// backtrace's pattern matches on either.
const pacMark = `(?:\[PAC\] )?`

// wantLines checks that out holds each of the lines, whole.
func wantLines(t *testing.T, out string, lines ...string) {
	t.Helper()
	have := map[string]bool{}
	for _, l := range strings.Split(out, "\n") {
		have[strings.TrimRight(l, " \r")] = true
	}
	for _, l := range lines {
		if !have[l] {
			t.Errorf("the output lacks the line %q", l)
		}
	}
	if t.Failed() {
		t.Logf("output:\n%s", out)
	}
}

// valuesWant is what a debugger shows for the locals of values() in
// testdata/dbgtypes.dx, one of each kind of value, under their source
// names. The Map and the Set are apart: gdb shows their elements as
// children.
var valuesWant = []string{
	`s = "h\u{E9}llo\n\"q\""`,
	`empty = ""`,
	`sb = "abc"`,
	`some = Some(42)`,
	`none = None`,
	`opt_s = Some("text")`,
	`good = Ok(5)`,
	`bad = Err("broken")`,
	`circle = Circle{r: 1.5}`,
	`rect = Rect{w: 3, h: 4}`,
	`label = Label("tag")`,
	`nothing = Empty`,
	`color = Green`,
	`p = Point{x: 3, y: 4}`,
	`pair = (7, "seven")`,
	`counted = ref Point{x: 5, y: 6} (count 3)`,
	`counted2 = ref Point{x: 5, y: 6} (count 3)`,
	`node = ref Node{value: 9, next: None} (count 1)`,
	`w = ref Point{x: 5, y: 6} (count 3)`,
	`c = chan(len 2, cap 4)`,
	`f = fn main.double`,
	`k = 5`,
	`add = <closure 1>`,
	`dur = 1m30.5s`,
	`date = 1970-01-02T02:01:01+01:00`,
	`flag = true`,
	`ratio = 2.5`,
	`speed = 2.5 meter/second`,
	`letter = 'x'`,
	`small = 200`,
	`half = 0.0999756`,
	`brain = 0.100098`,
}

// TestGDBValues checks the pretty-printers: every kind of value, as the
// source writes it, under the name the source gives it.
func TestGDBValues(t *testing.T) {
	bin, _ := typesProgram(t)
	out := gdbBatch(t, bin, nil,
		"break dbgtypes.dx:"+stopLine(t, "values"), "run",
		"deox-locals",
		"print f_.xs_4", "print arr_6", "print/r p_20",
		"info locals")
	wantLines(t, out, valuesWant...)
	wantLines(t, out,
		`xs = List[int] (len 3, cap 8) = {10, 20, 30}`,
		`names = List[string] (len 2, cap 8) = {"ann", "bob"}`,
		`arr = [4]int = {1, 2, 3, 4}`,
		`sl = []int (len 2) = {2, 3}`,
		`seen = Set[int] (len 1) = {7}`,
		`$1 = List[int] (len 3, cap 8) = {10, 20, 30}`,
		`$2 = [4]int = {1, 2, 3, 4}`,
		`$3 = {m_x = 3, m_y = 4}`,  // print/r: the C value, as it lies
		`p_20 = Point{x: 3, y: 4}`, // info locals: C names, printed values
		`color_19 = Green`,
	)
	// A Map's order is its table's, which a seed decides.
	if !strings.Contains(out, `m = Map[string, int] (len 2) = {["one"] = 1, ["two"] = 2}`) &&
		!strings.Contains(out, `m = Map[string, int] (len 2) = {["two"] = 2, ["one"] = 1}`) {
		t.Errorf("the Map is not printed with its pairs:\n%s", out)
	}
	for _, temp := range []string{"\nt12 = ", "\npad_ = ", "\nf_ = "} {
		if i := strings.Index(out, "\ns = "); i >= 0 && strings.Contains(out[i:strings.Index(out, "$1 = ")], temp) {
			t.Errorf("deox-locals lists the temporary %q", strings.TrimSpace(temp))
		}
	}
}

// TestGDBFrames checks the backtrace and the locals of a frame: source
// names for the functions, arguments and locals, of two locals with one
// name (an if let that narrows its subject) the innermost in scope, no
// frame of the runtime, and everything back with -no-filters. An interface value shows its dynamic type.
func TestGDBFrames(t *testing.T) {
	bin, src := typesProgram(t)
	out := gdbBatch(t, bin, nil,
		"break dbgtypes.dx:"+stopLine(t, "shadow"), "run",
		"bt", "deox-locals", "up", "deox-locals",
		"bt -no-filters",
		"break dbgtypes.dx:"+stopLine(t, "iface"), "continue", "bt 1")
	wantLines(t, out,
		`#0  main.parse (text="abc", limit=200) at `+src+":"+stopLine(t, "shadow"),
		`text = "abc"`,
		`limit = 200`,
		`note = "shadow"`, // the inner note, a string; the outer is an Option
		`n = 52`,          // in main, one frame up
		`#0  main.describe (n=Named(Dog{age: 3})) at `+src+":"+stopLine(t, "iface"),
	)
	filtered, raw, ok := strings.Cut(out, "\n#0  dxe_main_f_parse (")
	if !ok {
		t.Fatalf("bt -no-filters does not show the C frames:\n%s", out)
	}
	if !regexp.MustCompile(`#1  0x[0-9a-f]+ ` + pacMark + `in main\.main \(\) at `).MatchString(filtered) {
		t.Errorf("the backtrace does not name main.main:\n%s", filtered)
	}
	// The backtrace alone: gdb's own line for a frame it selects (up)
	// is not a filter's to write.
	from := strings.Index(filtered, "#0  main.parse")
	if from < 0 {
		t.Fatalf("the filtered backtrace has no frame of main.parse:\n%s", out)
	}
	filtered = filtered[from:]
	to := strings.Index(filtered, "\ntext = ")
	if to < 0 {
		t.Fatalf("no locals follow the filtered backtrace:\n%s", out)
	}
	filtered = filtered[:to]
	for _, runtime := range []string{"dx_main_task", "dx_task_entry", "dxe_main_f_"} {
		if strings.Contains(filtered, runtime) {
			t.Errorf("the filtered backtrace shows %s", runtime)
		}
		if !strings.Contains(raw, runtime) && runtime != "dxe_main_f_" {
			t.Errorf("bt -no-filters does not show %s", runtime)
		}
	}
}

// TestGDBBreakAndStep checks breakpoints by source name, on a function
// and on a method, natively and through deox-break, and that stepping
// follows the source's lines and steps into the function called, not
// into the runtime's arithmetic on the way.
func TestGDBBreakAndStep(t *testing.T) {
	bin, _ := typesProgram(t)
	out := gdbBatch(t, bin, nil,
		"break main.parse", "break main.Dog.name", "deox-break describe",
		"run", "next", "next", "bt 1",
		"continue", "bt 1",
		"continue", "bt 1",
		"delete", "break dbgtypes.dx:103", "run", "step", "bt 2", "finish", "next", "deox-locals")
	wants := []string{
		"Breakpoint 1, dxe_main_f_parse (p_text=\"abc\", p_limit=200)",
		"\n52\t    let total = limit + text.len() as int\n",                        // next
		"\n53\t    let note = if total > 100 { Some(\"shadow\") } else { None }\n", // next
		"#0  main.parse (text=\"abc\", limit=200)",
		"#0  main.describe (n=Named(Dog{age: 3}))",
		"#0  main.Dog.name (d=Dog{age: 3})", // the receiver under its own name
		// step at `let date = time.at(86400 + 3661, 3600)`: into time.at,
		// past the checked addition of its argument.
		"#0  time.at (secs=90061, offset=3600)",
		"in main.values () at ",
		// The date, read by deox-locals once it is the variable's, on every
		// architecture.
		"date = 1970-01-02T02:01:01+01:00",
	}
	// finish's value, where the ABI lets gdb find it: arm64 returns a
	// structure of this size through memory whose address, x8, the
	// callee need not keep or give back (AAPCS64), so gdb reads what x8
	// holds by then (#1952); amd64 gives it back in rax.
	if runtime.GOARCH != "arm64" {
		wants = append(wants, "Value returned is $1 = 1970-01-02T02:01:01+01:00")
	}
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("gdb output lacks %q", want)
		}
	}
	if t.Failed() {
		t.Logf("gdb output:\n%s", out)
	}
	if out := gdbBatch(t, bin, nil, "deox-break main.nothing"); !strings.Contains(out, "no function main.nothing in the program") {
		t.Errorf("deox-break on a name that is no function:\n%s", out)
	}
}

// tasksWant matches the task list at the "tasks" stop: the main task
// running, and one task parked in each way the program parks one.
var tasksWant = []string{
	`^\* 1 +running on worker [0-9]+ \(thread [0-9]+\) +main\.tasks at dbgtypes\.dx:[0-9]+$`,
	`^  2 +parked: chan send on 0x[0-9a-f]+ +main\.sender at dbgtypes\.dx:[0-9]+$`,
	`^  3 +parked: chan receive on 0x[0-9a-f]+ +main\.receiver at dbgtypes\.dx:[0-9]+$`,
	`^  4 +parked: sleep +time\.sleep at clock\.dx:[0-9]+$`,
	`^  5 +parked: select on 2 channel operations +main\.chooser at dbgtypes\.dx:[0-9]+$`,
	`^  6 +parked: chan receive on 0x[0-9a-f]+ +<closure [0-9]+> at dbgtypes\.dx:[0-9]+$`,
}

func wantMatches(t *testing.T, out string, patterns ...string) {
	t.Helper()
	for _, p := range patterns {
		if !regexp.MustCompile("(?m)" + p).MatchString(out) {
			t.Errorf("no line of the output matches %s", p)
		}
	}
	if t.Failed() {
		t.Logf("output:\n%s", out)
	}
}

// TestGDBTasks checks the task list, the view of a parked task's stack
// (its backtrace and its locals, read as any frame's), going back to the
// thread, and a command applied to every task.
func TestGDBTasks(t *testing.T) {
	bin, _ := typesProgram(t)
	logPAC(t, gdbBatch(t, bin, nil, "break dbgtypes.dx:"+stopLine(t, "tasks"), "run", "maint print registers", "print $pauth_cmask"))
	out := gdbBatch(t, bin, nil,
		"break dbgtypes.dx:"+stopLine(t, "tasks"), "run",
		"info tasks",
		"task 2", "bt", "deox-locals", "task",
		"task 6", "deox-locals",
		"task off", "bt 1",
		"task apply all bt",
		"task 99")
	wantMatches(t, out, tasksWant...)
	wantMatches(t, out,
		// task 2: the frame selected is the program's, not the runtime's.
		`^#[0-9]+ +0x[0-9a-f]+ `+pacMark+`in main\.sender \(c=chan\(len 0, cap 0, 1 task sending\)\) at .*dbgtypes\.dx:[0-9]+$`,
		`^#[0-9]+ +0x[0-9a-f]+ `+pacMark+`in <closure [0-9]+> \(\) at .*dbgtypes\.dx:[0-9]+$`,
		`^c = chan\(len 0, cap 0, 1 task sending\)$`,
		`^\[Current task is 2: parked: chan send on 0x[0-9a-f]+\]$`,
		// task 6, a group's task: its captured channel, which the closure
		// reads through its environment, and its local, not yet set.
		`^quiet = `,
		`^held = `,
		// task off: the thread's own stack again.
		`^#0  main\.tasks \(\) at `,
		`^Task 1 \(running on worker [0-9]+ \(thread [0-9]+\)\):$`,
		`^Task 4 \(parked: sleep\):$`,
		`^#[0-9]+ +0x[0-9a-f]+ `+pacMark+`in main\.sleeper \(\) at `,
		`^#[0-9]+ +0x[0-9a-f]+ `+pacMark+`in main\.chooser \(a=chan\(len 0, cap 0, 1 task receiving\), b=chan\(len 0, cap 0, 1 task receiving\)\) at `,
		`^there is no task 99; .deox-tasks. lists them$`,
	)
	// Under a task's view the thread's own frame is not shown.
	view := out[strings.Index(out, "\n#"):]
	if i := strings.Index(view, "[Current task is 2"); i < 0 || strings.Contains(view[:i], "main.tasks") {
		t.Errorf("the backtrace of task 2 shows the frames of the thread it is viewed from:\n%s", out)
	}
}

// TestGDBScriptFile checks the other way to the script: the file `deox
// gdb-script` writes, sourced, with auto-loading declined.
func TestGDBScriptFile(t *testing.T) {
	gdb, err := exec.LookPath("gdb")
	if err != nil {
		t.Skip("no gdb")
	}
	bin, _ := typesProgram(t)
	cache := t.TempDir()
	path, errs, code := cli(t, cache, "", "", "gdb-script")
	path = strings.TrimSpace(path)
	if code != 0 || !strings.HasSuffix(path, "deox_gdb.py") {
		t.Fatalf("deox gdb-script: exit %d: %s%s", code, path, errs)
	}
	text, _, code := cli(t, cache, "", "", "gdb-script", "-print")
	onDisk, err := os.ReadFile(path)
	if code != 0 || err != nil || text != string(onDisk) {
		t.Fatalf("deox gdb-script -print differs from the file it installs (exit %d, %v)", code, err)
	}
	cmd := exec.Command(gdb, "-batch", "-nx", "-iex", gdbKeepASLR, "-iex", "set auto-load python-scripts off", "-x", path,
		"-ex", "break dbgtypes.dx:"+stopLine(t, "shadow"), "-ex", "run", "-ex", "bt 1", bin)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	raw, _ := cmd.CombinedOutput()
	if out := string(raw); strings.Contains(out, "Breakpoint 1, ") && !strings.Contains(out, `#0  main.parse (text="abc", limit=200)`) {
		t.Errorf("with the script sourced, the backtrace is not the source's:\n%s", out)
	}
}

// TestGDBCore checks post-mortem debugging: the program ends in a panic,
// which aborts, and the core it leaves has the stack of the task that
// panicked and of every other, read with the same commands.
func TestGDBCore(t *testing.T) {
	if _, err := exec.LookPath("gdb"); err != nil {
		t.Skip("no gdb")
	}
	if pattern, err := os.ReadFile("/proc/sys/kernel/core_pattern"); err != nil || strings.TrimSpace(string(pattern)) != "core" {
		t.Skipf("the kernel does not write a core file named core in the working directory (core_pattern %q)", strings.TrimSpace(string(pattern)))
	}
	bin, src := typesProgram(t)
	dir := t.TempDir()
	run := exec.Command("sh", "-c", "ulimit -c unlimited && exec \"$0\"", bin)
	run.Dir = dir
	var stderr bytes.Buffer
	run.Stderr = &stderr
	if err := run.Run(); err == nil || !strings.Contains(stderr.String(), "panic: shadow") {
		t.Fatalf("the program did not panic: %v\n%s", err, stderr.String())
	}
	core := filepath.Join(dir, "core")
	if _, err := os.Stat(core); err != nil {
		matches, _ := filepath.Glob(filepath.Join(dir, "core*"))
		if len(matches) == 0 {
			t.Skip("the panic left no core file here (a limit on core size that cannot be raised)")
		}
		core = matches[0]
	}
	out := gdbBatch(t, bin, []string{core}, "bt", "deox-locals", "info tasks", "task 2", "deox-locals", "task apply 5 bt")
	wantMatches(t, out,
		// The task that panicked, at the line of the panic.
		`^#[0-9]+ +0x[0-9a-f]+ `+pacMark+`in main\.main \(\) at `+regexp.QuoteMeta(src)+`:[0-9]+$`,
		`^\* 1 +running on worker [0-9]+ \(thread [0-9]+\) +main\.main at dbgtypes\.dx:[0-9]+$`,
		`^  2 +parked: chan send on 0x[0-9a-f]+ +main\.sender at dbgtypes\.dx:[0-9]+$`,
		`^c = chan\(len 0, cap 0, 1 task sending\)$`,
		`^#[0-9]+ +0x[0-9a-f]+ `+pacMark+`in main\.chooser \(`,
	)
}

// typesProgramLLVM builds testdata/dbgtypes.dx with -g under the LLVM
// backend and returns the program and the absolute path of its source.
func typesProgramLLVM(t *testing.T) (bin, src string) {
	t.Helper()
	if _, err := llvmClang(); err != nil {
		t.Skip("no clang")
	}
	src, err := filepath.Abs("testdata/dbgtypes.dx")
	if err != nil {
		t.Fatal(err)
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin = filepath.Join(dir, "prog")
	build := exec.Command(driver(t), "build", "-g", "-backend=llvm", "-o", bin, src)
	build.Env = append(os.Environ(), "DEOX_CACHE="+filepath.Join(dir, "cache"), "DEOX_STD="+std)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("deox build -g -backend=llvm: %v\n%s", err, out)
	}
	return bin, src
}

// TestGDBLLVMValues checks what a debug build of the LLVM backend says
// of the program's values, which is what the C backend's says: the IR
// names each variable as the C backend does and each type by the name
// the C unit defines it under, so the same scripts, unchanged, show
// every kind of value as the source writes it, the arguments on the
// line of a stop, the innermost of two locals with one name, the
// receiver under its own name, and gdb's own print on the C names.
func TestGDBLLVMValues(t *testing.T) {
	bin, src := typesProgramLLVM(t)
	out := gdbBatch(t, bin, nil,
		"break dbgtypes.dx:"+stopLine(t, "values"),
		"break dbgtypes.dx:"+stopLine(t, "shadow"),
		"break dbgtypes.dx:"+stopLine(t, "iface"),
		"break main.Dog.name",
		"run", "deox-locals", "print xs_4", "print arr_6", "print/r p_20", "ptype p_20", "info locals",
		"continue", "bt", "deox-locals", "up", "deox-locals",
		"continue", "bt 1", "deox-locals",
		"continue", "bt 1")
	wantLines(t, out, valuesWant...)
	wantLines(t, out,
		`xs = List[int] (len 3, cap 8) = {10, 20, 30}`,
		`names = List[string] (len 2, cap 8) = {"ann", "bob"}`,
		`arr = [4]int = {1, 2, 3, 4}`,
		`sl = []int (len 2) = {2, 3}`,
		`seen = Set[int] (len 1) = {7}`,
		`$1 = List[int] (len 3, cap 8) = {10, 20, 30}`,
		`$2 = [4]int = {1, 2, 3, 4}`,
		`$3 = {m_x = 3, m_y = 4}`, // print/r: the C value, as it lies
		`type = struct dxt_Point {`,
		`    dx_int m_x;`,
		`p_20 = Point{x: 3, y: 4}`, // info locals: C names, printed values
		`color_19 = Green`,
		// At shadow, in parse: the arguments on the line of the stop
		// and in the backtrace, and the inner note, a string.
		`#0  main.parse (text="abc", limit=200) at `+src+":"+stopLine(t, "shadow"),
		`text = "abc"`,
		`limit = 200`,
		`note = "shadow"`,
		`n = 52`, // in main, one frame up
		// A breakpoint on a method by its source name stops with the
		// receiver in place, under its own name.
		`#0  main.Dog.name (d=Dog{age: 3}) at `+src+":38",
		`d = Dog{age: 3}`,
		`#0  main.describe (n=Named(Dog{age: 3})) at `+src+":"+stopLine(t, "iface"),
	)
	if !strings.Contains(out, "hit Breakpoint 2, ll_dxe_main_f_parse (p_text=\"abc\", p_limit=200) at ") {
		t.Errorf("the line of the stop in parse does not show its arguments")
	}
	if !strings.Contains(out, `m = Map[string, int] (len 2) = {["one"] = 1, ["two"] = 2}`) &&
		!strings.Contains(out, `m = Map[string, int] (len 2) = {["two"] = 2, ["one"] = 1}`) {
		t.Errorf("the Map is not printed with its pairs")
	}
	// The outer note is hidden by the inner one, not listed beside it.
	if at := strings.Index(out, "\nnote = \"shadow\""); at >= 0 {
		if rest := out[at+1:]; strings.Contains(rest[:strings.Index(rest, "\n#1")+1], "note = Some") {
			t.Errorf("deox-locals lists the outer note beside the inner one")
		}
	}
	if t.Failed() {
		t.Logf("gdb output:\n%s", out)
	}
}

// TestLLDBLLVM checks the same build in lldb: a breakpoint by source
// name lands after the stack check with the arguments in place, and
// the formatters and deox-locals show the values.
func TestLLDBLLVM(t *testing.T) {
	bin, _ := typesProgramLLVM(t)
	// The source name is a symbol of its own in an ELF file only, and
	// lldb matches a full name against the linkage name when the debug
	// information has one: on macOS the native breakpoint goes by that
	// name, and deox-break by the source's (TestLLDBTasks).
	byName := "breakpoint set -n main.parse"
	if runtime.GOOS == "darwin" {
		byName = "breakpoint set -n ll_dxe_main_f_parse"
	}
	out := lldbBatch(t, bin,
		byName,
		"breakpoint set -f dbgtypes.dx -l "+stopLine(t, "values"),
		"breakpoint set -f dbgtypes.dx -l "+stopLine(t, "shadow"),
		"run", "deox-locals", "frame variable p_20 color_19 circle_15",
		"continue", "bt 1", "frame variable p_text p_limit",
		"continue", "deox-locals")
	want := append([]string{}, valuesWant...)
	want[0] = `s = "héllo\n\"q\""`
	wantLines(t, out, want...)
	wantLines(t, out,
		`xs = [10, 20, 30]`,
		`(dxt_Point) p_20 = Point{x: 3, y: 4}`,
		`(dxt_Color) color_19 = Green`,
		`(dxt_Shape) circle_15 = Circle{r: 1.5}`,
		`(dx_string) p_text = "abc"`,
		`(dx_int) p_limit = 200`,
		`note = "shadow"`,
	)
	// The breakpoint by name: on the line of the fn, in parse itself.
	if !regexp.MustCompile(`frame #0: 0x[0-9a-f]+ prog.ll_dxe_main_f_parse\(p_text="abc", p_limit=200\) at dbgtypes\.dx:51`).MatchString(out) {
		t.Errorf("%s did not stop in parse on line 50 with its arguments", byName)
	}
	if t.Failed() {
		t.Logf("lldb output:\n%s", out)
	}
}

// TestGDBLLVM checks where a debug build of the LLVM backend is, by its
// IR's own debug information: breakpoints by source name and by line,
// stepping by statement, backtraces in source names and lines without
// the C that leads into the IR, the tasks and the stack of a parked
// one, and a panic trace with files and lines.
func TestGDBLLVM(t *testing.T) {
	bin, src := typesProgramLLVM(t)
	if trace := runPanic(t, bin, nil); !strings.Contains(trace, "panic: shadow\n  at main.main ("+src+":171)\n") {
		t.Errorf("the panic trace of the debug build does not name the line of the panic:\n%s", trace)
	}
	out := gdbBatch(t, bin, nil,
		"break main.parse", "break dbgtypes.dx:"+stopLine(t, "tasks"),
		"run", "bt", "next", "next", "next",
		"continue", "bt", "info tasks", "task 5", "bt")
	for _, want := range []string{
		"Breakpoint 1, ll_dxe_main_f_parse (p_text=\"abc\", p_limit=200) at " + src + ":51",
		"#0  main.parse (text=\"abc\", limit=200) at " + src + ":51",
		"\n52\t    let total = limit + text.len() as int\n",
		"\n53\t    let note = if total > 100 { Some(\"shadow\") } else { None }\n",
		"\n54\t    if let Some(note) = note {\n",
		"#0  main.tasks () at " + src + ":" + stopLine(t, "tasks"),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("gdb output lacks %q", want)
		}
	}
	wantMatches(t, out,
		`^#1 +0x[0-9a-f]+ `+pacMark+`in main\.main \(\) at .*dbgtypes\.dx:167$`,
		`^\* 1 +running on worker [0-9]+ \(thread [0-9]+\) +main\.tasks at dbgtypes\.dx:[0-9]+$`,
		`^  5 +parked: select on 2 channel operations +main\.chooser at dbgtypes\.dx:[0-9]+$`,
		// A parked task's frames have their arguments too.
		`^#[0-9]+ +0x[0-9a-f]+ `+pacMark+`in main\.chooser \(a=chan\(len 0, cap 0, 1 task receiving\), b=chan\(.*\)\) at .*dbgtypes\.dx:129$`,
		`^#[0-9]+ +0x[0-9a-f]+ `+pacMark+`in <closure [0-9]+> \(\) at .*dbgtypes\.dx:152$`,
	)
	// The C functions that lead into the IR are on the generated file's
	// own lines, and a backtrace of the program leaves them out.
	for _, glue := range []string{"main.dx.c", "dx_task_entry"} {
		if strings.Contains(out, glue) {
			t.Errorf("the backtraces show %s", glue)
		}
	}
	if t.Failed() {
		t.Logf("gdb output:\n%s", out)
	}
}

// lldbProbe is whether lldb runs a process on this machine: a C program
// built -g, stopped at main. lldb is often installed without the means
// to launch one (no debug server, no ptrace), which is no fault of the
// program a test builds; a program that does not stop where lldb stops
// this one is (#2504). Asked once a run.
var lldbProbe struct {
	once              sync.Once
	runs              bool
	out, err, missing string
}

// lldbCanRun is lldbProbe's answer for lldb at path: whether it stopped
// the probe at main, what it said, an error of building the probe, which
// is the machine's C compiler failing on an empty program, and the name
// of that compiler when it is not found by name ($CC, else cc).
func lldbCanRun(lldb string) (bool, string, string, string) {
	lldbProbe.once.Do(func() {
		dir, err := os.MkdirTemp("", "deox-lldb-probe-")
		if err != nil {
			lldbProbe.err = err.Error()
			return
		}
		defer os.RemoveAll(dir)
		src, bin := filepath.Join(dir, "probe.c"), filepath.Join(dir, "probe")
		if err := os.WriteFile(src, []byte("int main(void) { return 0; }\n"), 0o644); err != nil {
			lldbProbe.err = err.Error()
			return
		}
		cc := target.HostCCEnv(target.OnPath)
		if _, err := exec.LookPath(cc); errors.Is(err, exec.ErrNotFound) {
			lldbProbe.missing = cc
			return
		}
		if out, err := exec.Command(cc, "-g", "-O0", "-o", bin, src).CombinedOutput(); err != nil {
			lldbProbe.err = fmt.Sprintf("%s -g of an empty program: %v\n%s", cc, err, out)
			return
		}
		raw, _ := exec.Command(lldb, "-b", "-x", "-o", lldbKeepASLR, "-o", "breakpoint set -n main", "-o", "run", "-o", "kill", bin).CombinedOutput()
		lldbProbe.out = string(raw)
		lldbProbe.runs = strings.Contains(lldbProbe.out, "stop reason = breakpoint")
	})
	return lldbProbe.runs, lldbProbe.out, lldbProbe.err, lldbProbe.missing
}

// lldbStopped decides a test whose lldb run should have stopped at a
// breakpoint, out being what lldb said: a stop goes on; no stop, where
// lldb cannot run a process at all, skips; no stop where it can fails,
// the program being at fault (#2504: every miss was a skip, a wrong line
// table among them). It says whether the test goes on.
func lldbStopped(t skipper, lldb, out string) bool {
	t.Helper()
	if strings.Contains(out, "stop reason = breakpoint") {
		return true
	}
	runs, probe, err, missing := lldbCanRun(lldb)
	return lldbDecide(t, out, runs, probe, err, missing)
}

// lldbDecide is lldbStopped's decision, given the probe's answer: a C
// compiler not found by name (missing) skips, as a missing lldb does.
func lldbDecide(t skipper, out string, runs bool, probe, probeErr, missing string) bool {
	t.Helper()
	switch {
	case strings.Contains(out, "stop reason = breakpoint"):
		return true
	case missing != "":
		t.Skipf("no %s", missing)
	case probeErr != "":
		t.Fatalf("lldb's probe: %s", probeErr)
	case !runs:
		t.Skipf("lldb cannot run a process here: a C program built -g did not stop at main either:\n%s", probe)
	default:
		t.Fatalf("lldb runs a process here, and did not run this program to its breakpoint:\n%s", out)
	}
	return false
}

// skipper is what the decisions of a test that may skip need of it:
// *testing.T, or a recorder that holds them to what they decide.
type skipper interface {
	Helper()
	Skipf(format string, args ...any)
	Fatalf(format string, args ...any)
}

// lldbBatch runs lldb on the program with the script imported.
func lldbBatch(t *testing.T, bin string, commands ...string) string {
	t.Helper()
	lldb, err := exec.LookPath("lldb")
	if err != nil {
		t.Skip("no lldb")
	}
	path, errs, code := cli(t, t.TempDir(), "", "", "lldb-script")
	if code != 0 {
		t.Fatalf("deox lldb-script: exit %d: %s", code, errs)
	}
	args := []string{"-b", "-x", "-o", lldbKeepASLR, "-o", "command script import " + strings.TrimSpace(path)}
	for _, c := range commands {
		args = append(args, "-o", c)
	}
	args = append(args, "-o", "kill", bin)
	cmd := exec.Command(lldb, args...)
	cmd.Env = append(os.Environ(), "DEOX_WORKERS=2")
	raw, _ := cmd.CombinedOutput()
	out := string(raw)
	if !lldbStopped(t, lldb, out) {
		return ""
	}
	if strings.Contains(out, "Traceback (most recent call last)") {
		t.Errorf("the script raised an exception:\n%s", out)
	}
	return out
}

// TestLLDBValues checks lldb's formatters on the same values.
func TestLLDBValues(t *testing.T) {
	bin, _ := typesProgram(t)
	out := lldbBatch(t, bin,
		"breakpoint set -f dbgtypes.dx -l "+stopLine(t, "values"), "run",
		"deox-locals",
		"frame variable p_20 color_19 f_.circle_15 f_.xs_4 arr_6")
	// lldb writes UTF-8 whatever the locale.
	want := append([]string{}, valuesWant...)
	want[0] = `s = "héllo\n\"q\""`
	wantLines(t, out, want...)
	wantLines(t, out,
		`xs = [10, 20, 30]`,
		`names = ["ann", "bob"]`,
		`arr = [1, 2, 3, 4]`,
		`sl = [2, 3]`,
		`seen = Set[int]{7}`,
		`(dxt_Point) p_20 = Point{x: 3, y: 4}`,
		`(dxt_Color) color_19 = Green`,
		`(dxt_Shape) f_.circle_15 = Circle{r: 1.5}`,
		`(dxt_List_int) f_.xs_4 = List[int] (len 3, cap 8) {`,
		`  [2] = 30`,
		`(dxt_arr4_int) arr_6 = [4]int {`,
	)
	if !strings.Contains(out, `m = {"one": 1, "two": 2}`) && !strings.Contains(out, `m = {"two": 2, "one": 1}`) {
		t.Errorf("the Map is not printed with its pairs:\n%s", out)
	}
}

// TestLLDBTasks checks lldb's task list and the stack of a parked task,
// and a breakpoint by source name.
func TestLLDBTasks(t *testing.T) {
	bin, _ := typesProgram(t)
	logPAC(t, lldbBatch(t, bin, "breakpoint set -f dbgtypes.dx -l "+stopLine(t, "tasks"), "run",
		`script print("FixAddress:", hasattr(lldb.SBProcess, "FixAddress"))`, "register read code_mask data_mask"))
	out := lldbBatch(t, bin,
		"deox-break main.parse",
		"breakpoint set -f dbgtypes.dx -l "+stopLine(t, "tasks"), "run", "bt 1",
		"continue",
		"deox-tasks", "deox-task 4", "deox-task all")
	if !strings.Contains(out, "Breakpoint 1: main.parse at dbgtypes.dx:52") || !strings.Contains(out, "dxe_main_f_parse(p_text=\"abc\", p_limit=200) at dbgtypes.dx:52") {
		t.Errorf("deox-break main.parse did not stop in parse, on its first line:\n%s", out)
	}
	if !strings.Contains(out, "deox-tasks") {
		// The first breakpoint stopped, so lldb runs a process here: a
		// second one missed is this program's (#2504).
		t.Fatalf("lldb did not reach the second breakpoint:\n%s", out)
	}
	list := out[strings.Index(out, "(lldb) deox-tasks"):]
	var patterns []string
	for _, p := range tasksWant {
		p = strings.Replace(p, `\(thread [0-9]+\)`, `\(thread #[0-9]+\)`, 1)
		patterns = append(patterns, strings.Replace(p, `^\* 1`, `^[* ] 1`, 1))
	}
	wantMatches(t, list, patterns...)
	wantMatches(t, list,
		`^Task 4 \(parked: sleep\):$`,
		`^  #0 time\.sleep at clock\.dx:[0-9]+$`,
		`^  #1 main\.sleeper at dbgtypes\.dx:[0-9]+$`,
		`^  #2 <closure [0-9]+> at dbgtypes\.dx:[0-9]+$`,
		`^  #0 main\.chooser at dbgtypes\.dx:[0-9]+$`,
	)
}
