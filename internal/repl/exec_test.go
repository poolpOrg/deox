package repl

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	ccOnce sync.Once
	ccDir  string
	shared *Compiler
	ccErr  error
)

// TestMain removes what the running sessions built.
func TestMain(m *testing.M) {
	code := m.Run()
	if ccDir != "" {
		os.RemoveAll(ccDir)
	}
	os.Exit(code)
}

// slow skips a test under go test -short, saying what it is.
func slow(t *testing.T, what string) {
	t.Helper()
	if testing.Short() {
		t.Skipf("skipped with -short: %s", what)
	}
}

// compiler is the Compiler the tests share, so that the host is built
// once a run.
func compiler(t *testing.T) *Compiler {
	t.Helper()
	ccOnce.Do(func() {
		if ccDir, ccErr = os.MkdirTemp("", "deox-repl-test-"); ccErr == nil {
			shared, ccErr = HostCompiler(ccDir)
		}
	})
	if ccErr != nil {
		hostUnavailable(t, ccErr)
	}
	return shared
}

// skipper is what hostUnavailable and asanUnavailable need of a test:
// *testing.T, or a recorder that holds them to their decision.
type skipper interface {
	Helper()
	Skipf(format string, args ...any)
	Fatalf(format string, args ...any)
}

// hostUnavailable decides a test whose session's compiler could not be
// had (HostCompiler's err): a C compiler that is not on PATH skips it,
// as "no CC"; any other error fails it, since it is this program's
// (#2504: a skip on any error read a broken host as a missing one).
func hostUnavailable(t skipper, err error) {
	t.Helper()
	var missing *exec.Error
	if errors.As(err, &missing) && errors.Is(err, exec.ErrNotFound) {
		t.Skipf("no %s", missing.Name)
		return
	}
	t.Fatalf("the session's compiler: %v", err)
}

// runSession runs the lines of in in a session that runs its inputs,
// and returns its standard output and error, the program's and the
// session's.
func runSession(t *testing.T, in string) (string, string) {
	t.Helper()
	out, errs, _ := runSessionFast(t, in, false)
	return out, errs
}

// runSessionFast is runSession with the fast path on or off, and the
// number of inputs it answered.
func runSessionFast(t *testing.T, in string, fast bool) (string, string, int) {
	t.Helper()
	s := newSession(t)
	s.noFast = !fast
	dir := t.TempDir()
	out, err := os.Create(filepath.Join(dir, "out"))
	if err != nil {
		t.Fatal(err)
	}
	errs, err := os.Create(filepath.Join(dir, "errs"))
	if err != nil {
		t.Fatal(err)
	}
	s.Start(compiler(t), out, errs)
	Run(s, strings.NewReader(in), out, errs, false, nil)
	out.Close()
	errs.Close()
	o, _ := os.ReadFile(out.Name())
	e, _ := os.ReadFile(errs.Name())
	return string(o), string(e), s.fastHits
}

const dropper = `struct D { n: int }
fn (d: own D) drop() { println(f"drop {d.n}") }
`

// TestRunning runs sessions and compares what they print: the values
// shown, the program's output in its place among them, and the errors.
func TestRunning(t *testing.T) {
	cases := []struct {
		name, in, out, errs string
	}{
		{"a value is kept across inputs", `let a = 2
let b = a * 21
b
`, "a: int = 2\nb: int = 42\nint = 42\n", ""},
		{"a list built over three inputs", `let mut xs = [int][]
xs.push(1)
for i in 2..4 { xs.push(i * i) }
xs
`, "xs: List[int] = []\nList[int] = [1, 4, 9]\n", ""},
		{"values are dropped last first at :quit", dropper + `let a = D{n: 1}
let b = D{n: 2}
let a = D{n: 3}
:quit
`, "struct D\nfn (d: own D) drop()\na: D = D{n: 1}\nb: D = D{n: 2}\na: D = D{n: 3}\ndrop 3\ndrop 2\ndrop 1\n", ""},
		{"an input that fails through ? drops its own values and is forgotten", dropper + `struct Big { n: int }
fn (b: Big) message() -> string { return f"{b.n} is too big" }
fn small(x: int) -> Result[int, Big] {
    if x > 1 { return Err(Big{n: x}) }
    return Ok(x)
}

let a = D{n: 1}
let c = D{n: 2}; let z = small(5)?
c
a
`, "struct D\nfn (d: own D) drop()\nstruct Big\nfn (b: Big) message() -> string\nfn small(x: int) -> Result[int, Big]\na: D = D{n: 1}\ndrop 2\nD = D{n: 1}\ndrop 1\n",
			"error: 5 is too big\n[8]:1:1: undefined: c\n"},
		{"an import in the middle of a session", `let x = 2.0
import "math"
math.sqrt(x * 8.0)
`, "x: float = 2\nfloat = 4\n", ""},
		{"a task scope in an input", `import "task"
let mut total = 0
with s = task.scope() {
    for i in 0..4 { s.start(fn() { return Ok }) }
    s.wait()?
    total = 4
}
total
`, "total: int = 0\nint = 4\n", ""},
		{"the program's output in its place", `println("one")
let x = 1
println(f"two {x}")
`, "one\nx: int = 1\ntwo 1\n", ""},
		// b is moved: it is shown with no value, not passed on, and dropped once.
		{"a resource moved in its own input is not passed on", dropper + `let a = D{n: 1}
let b = D{n: 2}; let c = b
c.n
`, "struct D\nfn (d: own D) drop()\na: D = D{n: 1}\nb: D\nc: D = D{n: 2}\nint = 2\ndrop 2\ndrop 1\n", ""},
		// A list is a value: zs is a copy, and ys is passed on too.
		{"a value copied in its own input is passed on", `let xs = [1, 2]
let ys = [int][]; let zs = ys
zs
`, "xs: List[int] = [1, 2]\nys: List[int] = []\nzs: List[int] = []\nList[int] = []\n", ""},
		{"a let mut changed through a function", `fn bump(n: mut int) { n += 1 }
let mut n = 1
bump(&n)
n
`, "fn bump(n: mut int)\nn: int = 1\nint = 2\n", ""},
		{"a type is not redefined while a value holds one", `struct P { x: int }
let p = P{x: 1}
struct P { x: float }
:reset
struct P { x: int }
struct P { x: float }
let p = P{x: 1.5}
`, "struct P\np: P = P{x: 1}\nstruct P\nstruct P\np: P = P{x: 1.5}\n",
			"[3]: P cannot be redefined while p holds one: its bytes are laid out for the old P; choose another name, or :reset\n"},
	}
	// Each runs compiled, and with the fast path, which answers some of
	// its inputs and leaves the rest to the host.
	for _, c := range cases {
		for _, fast := range []bool{false, true} {
			name := c.name
			if fast {
				name += ", fast"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				out, errs, _ := runSessionFast(t, c.in, fast)
				if out != c.out {
					t.Errorf("printed\n%s\nwant\n%s", out, c.out)
				}
				if errs != c.errs {
					t.Errorf("errors\n%s\nwant\n%s", errs, c.errs)
				}
			})
		}
	}
}

// TestFastPath runs sessions with the fast path and without it, and
// compares what they print: the evaluator's text is the compiled
// path's. Each says how many of its inputs the evaluator answers.
func TestFastPath(t *testing.T) {
	saved := fastSteps
	fastSteps = 100_000
	defer func() { fastSteps = saved }()
	// The evaluator does not compare untyped constants, 1 < 2, which is
	// compiled.
	cases := []struct {
		name, in string
		hits     int
	}{
		{"integers and bool", `2 + 3 * 4
u64.max / 3
-7 as i8
i64.min
255 as u8
1 < 2
`, 5},
		{"floats as %g writes them", `0.1 + 0.2
1e20
1.5e-5
0.0001
123456.0
1234567.0
-2.5
1.0 / 3.0
0.1 as f32
1.0 / 0.0
`, 10},
		{"a rune", `'é'
`, 1},
		{"aggregates", `struct P { x: int, y: float }
(1, 2.5, true)
[1, 2, 3]
P{x: 1, y: 0.5}
[[[[[[1]]]]]]
`, 2},
		{"a long array", `fn squares() -> [25]int {
    let mut a = [25]int{}
    for i in 0..25 { a[i as int] = i * i }
    return a
}
squares()
`, 1},
		{"session functions and lets, read by compiled inputs", `fn area(r: float) -> float { return 3.14159 * r * r }
let a = area(2.0)
let b = a / 4.0; let n = 3
struct P { x: int, y: float }
let p = P{x: n, y: b}
println(f"{a} {b} {n} {p.x}")
(a, p)
let a = 1
a
`, 6},
		{"a value the evaluator does not hold is compiled", `let s = "hi"
s.len()
let mut m = 5
m + 1
let k = 2
let c = m + k
c
`, 1},
		{"an input that runs out of the budget is compiled", `fn spin(n: int) -> int {
    let mut t = 0
    for i in 0..n { t += i % 7 }
    return t
}
spin(10)
spin(1000000)
let big = spin(1000000)
big + 1
`, 1},
		{"a trap is the compiled input's", `let z = 0
10 / z
`, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fo, fe, hits := runSessionFast(t, c.in, true)
			co, ce, _ := runSessionFast(t, c.in, false)
			if fo != co {
				t.Errorf("printed with the fast path\n%s\nand without\n%s", fo, co)
			}
			if stripTrace(fe) != stripTrace(ce) {
				t.Errorf("errors with the fast path\n%s\nand without\n%s", fe, ce)
			}
			if hits != c.hits {
				t.Errorf("the fast path answered %d inputs, want %d\n%s", hits, c.hits, fo)
			}
		})
	}
}

// stripTrace leaves out the lines of a panic's trace.
func stripTrace(errs string) string {
	var kept []string
	for _, l := range strings.SplitAfter(errs, "\n") {
		if !strings.HasPrefix(l, "  at ") {
			kept = append(kept, l)
		}
	}
	return strings.Join(kept, "")
}

// TestRedefine runs sessions that redefine a function after a value of
// an earlier input took it: a closure, a function value and a method
// table reach the new body, and a value made before one of the types
// it passes was redefined keeps the old one.
func TestRedefine(t *testing.T) {
	cases := []struct {
		name, in, out string
	}{
		{"a closure reaches the new body", `fn area(r: float) -> float { return r }
let f = fn(x: float) -> float { return area(x) }
f(2.0)
fn area(r: float) -> float { return 3.0 * r * r }
f(2.0)
`, "fn area(r: float) -> float\nf: fn(float) -> float = <fn(float) -> float>\nfloat = 2\nfn area(r: float) -> float\nfloat = 12\n"},
		{"a function value of a caller reaches the new callee", `fn inc(x: int) -> int { return x + 1 }
fn twice(x: int) -> int { return inc(inc(x)) }
let h = twice
fn inc(x: int) -> int { return x + 10 }
h(1)
`, "fn inc(x: int) -> int\nfn twice(x: int) -> int\nh: fn(int) -> int = <fn(int) -> int>\nfn inc(x: int) -> int\nint = 21\n"},
		{"a method table reaches the new method", `interface Shape { fn area() -> float }
struct Sq { s: float }
fn (q: Sq) area() -> float { return q.s }
let sh: Shape = Sq{s: 3.0}
fn (q: Sq) area() -> float { return q.s * q.s }
sh.area()
`, "interface Shape\nstruct Sq\nfn (q: Sq) area() -> float\nsh: Shape = <Shape>\nfn (q: Sq) area() -> float\nfloat = 9\n"},
		{"a value made before a type was redefined keeps the old body", `struct P { x: int }
fn px(p: P) -> int { return p.x as int }
let g = fn() -> int { return px(P{x: 7}) }
struct P { x: float }
fn px(p: P) -> int { return (p.x * 2.0) as int }
g()
px(P{x: 1.5})
`, "struct P\nfn px(p: P) -> int\ng: fn() -> int = <fn() -> int>\nstruct P\nfn px(p: P) -> int\nint = 7\nint = 3\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			out, errs := runSession(t, c.in)
			if out != c.out {
				t.Errorf("printed\n%s\nwant\n%s", out, c.out)
			}
			if errs != "" {
				t.Errorf("errors\n%s", errs)
			}
		})
	}
}

// TestRestart runs sessions whose host ends in the middle: a panic, then
// the values named gone, the declarations kept, and :replay. The
// panic's trace is the runtime's, and is left out of what is compared.
func TestRestart(t *testing.T) {
	cases := []struct {
		name, in, out, errs string
	}{
		{"a panic ends the values and keeps the declarations", `fn twice(x: int) -> int { return 2 * x }
let a = 2
let mut xs = [int][]; xs.push(1)
xs[10]
xs
twice(4)
let a = 5
a
`, "fn twice(x: int) -> int\na: int = 2\nxs: List[int] = [1]\nint = 8\na: int = 5\nint = 5\n",
			"panic: index out of range: 10 for length 1\n" +
				"the session restarted: a and xs are gone, and :replay runs again the inputs that made them; its declarations are kept\n" +
				"[5]:1:1: xs is gone: it was a value of input 3, lost when the session restarted; compute it again, or :replay\n"},
		{":replay runs the lost inputs again, in order", `println("one")
let x = 1
let y = x + 1
panic("boom")
:replay
(x, y)
:replay
`, "one\nx: int = 1\ny: int = 2\none\nx: int = 1\ny: int = 2\n(int, int) = (1, 2)\n",
			"panic: boom\n" +
				"the session restarted: x and y are gone, and :replay runs again the inputs that made them; its declarations are kept\n" +
				":replay has nothing to run: no input was lost to a restart\n"},
		{"the input that panicked is not replayed", `let mut n = 0
n += 1
let k = 10 / (n - 1)
n
:replay
n
:replay
`, "n: int = 0\nn: int = 0\nint = 1\n",
			"panic: division by zero\n" +
				"the session restarted: n is gone, and :replay runs again the inputs that made them; its declarations are kept\n" +
				"[4]:1:1: n is gone: it was a value of input 1, lost when the session restarted; compute it again, or :replay\n" +
				":replay has nothing to run: no input was lost to a restart\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			out, errs := runSession(t, c.in)
			errs = stripTrace(errs)
			if out != c.out {
				t.Errorf("printed\n%s\nwant\n%s", out, c.out)
			}
			if errs != c.errs {
				t.Errorf("errors\n%s\nwant\n%s", errs, c.errs)
			}
		})
	}
}

// TestInterrupt sends an interrupt to a session at its prompt, in the
// middle of an input: the input is dropped, and the session goes on.
func TestInterrupt(t *testing.T) {
	t.Parallel()
	pr, pw := io.Pipe()
	intr := make(chan os.Signal, 1)
	var out, errs lockedBuffer
	done := make(chan struct{})
	go func() {
		Run(newSession(t), pr, &out, &errs, true, intr)
		close(done)
	}()
	io.WriteString(pw, "let a = (1,\n")
	for !strings.HasSuffix(out.String(), "...   ") {
		time.Sleep(10 * time.Millisecond)
	}
	intr <- os.Interrupt
	io.WriteString(pw, "let b = 2\n")
	pw.Close()
	<-done
	if got, want := out.String(), "deox> ...   \ndeox> b: int\ndeox> \n"; got != want {
		t.Errorf("printed %q, want %q", got, want)
	}
	if errs.String() != "" {
		t.Errorf("errors:\n%s", errs.String())
	}
}

// lockedBuffer is a buffer that a session writes and a test reads.
type lockedBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// TestShown checks the text each kind of value is shown with.
func TestShown(t *testing.T) {
	slow(t, "the text of every kind of value, from a running session")
	t.Parallel()
	in := `struct Point { x: int, y: float }
enum Shape { Dot, Circle(r: float), Poly(List[Point]) }
fn square() -> List[Point] {
    let mut ps = [Point][]
    ps.push(Point{x: 0, y: 0.0})
    return ps
}
struct Temp { c: float }
fn (t: Temp) format() -> string { return f"{t.c} °C" }
42
-7 as i8
3.5
true
'é'
"a \"quoted\"\n\tline"
(1, "two", [3.0, 4.0])
[1, 2, 3]
[string][]
Point{x: 1, y: 2.5}
Shape.Dot
Shape.Circle(1.5)
Shape.Poly(square())
Some(3)
Option[int].None
Result[int, string].Err("no")
Temp{c: 21.5}
let mut long = [int][]
for i in 0..30 { long.push(i) }
long
[[[[[[1]]]]]]
(fn(x: int) -> int { return x })
`
	out, errs := runSession(t, in)
	if errs != "" {
		t.Errorf("errors:\n%s", errs)
	}
	want := `struct Point
enum Shape
fn square() -> List[Point]
struct Temp
fn (t: Temp) format() -> string
int = 42
i8 = -7
float = 3.5
bool = true
rune = é
string = "a \"quoted\"\n\tline"
(int, string, List[float]) = (1, "two", [3, 4])
List[int] = [1, 2, 3]
List[string] = []
Point = Point{x: 1, y: 2.5}
Shape = Shape.Dot
Shape = Shape.Circle(r: 1.5)
Shape = Shape.Poly([Point{x: 0, y: 0}])
int? = Some(3)
int? = None
Result[int, string] = Err("no")
Temp = 21.5 °C
long: List[int] = []
List[int] = [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, ...]
List[List[List[List[List[List[int]]]]]] = [[[[[...]]]]]
fn(int) -> int = <fn(int) -> int>
`
	if out != want {
		t.Errorf("printed\n%s\nwant\n%s", out, want)
	}
}

// TestRunningLeaks counts the boxes alive at the end of a session that
// made, showed, hid and dropped values, as the programs of cgen's
// TestPrograms that count them do: only the session's own values are
// left.
func TestRunningLeaks(t *testing.T) {
	slow(t, "the boxes left by a running session")
	t.Parallel()
	in := `import "runtime"
struct N { v: int }
struct Big {}
fn (b: Big) message() -> string { return "too big" }
fn small(x: int) -> Result[int, Big] {
    if x > 1 { return Err(Big{}) }
    return Ok(x)
}

let base = runtime.live_boxes()
let mut xs = [ref N][]
for i in 0..10 { xs.push(ref N{v: i}) }
xs.len()
let xs = [ref N{v: 1}, ref N{v: 2}]
xs
ref N{v: 3}
let y = ref N{v: 4}; let z = small(5)?
runtime.live_boxes() - base
`
	out, errs := runSession(t, in)
	if errs != "error: too big\n" {
		t.Errorf("errors:\n%s", errs)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	// The ten of the first xs, hidden and alive, and the two of the
	// second: not the one shown, nor the one of the input that failed.
	if last := lines[len(lines)-1]; last != "int = 12" {
		t.Errorf("boxes alive at the end: %s, want 12\n%s", last, out)
	}
}

// TestInterfaceCycles collects cycles through an interface value
// (#2010) in a session: the interface and the struct holding it are
// defined in one input, the concrete type that closes the cycle in a
// later one, so what the interface can hold grows after the holder's
// code was made, and a holder made before that type existed closes a
// cycle after: its box kept the layout of its first unit, and a closed
// map made the holder a candidate only later, which crashed the host
// on the store (the session's map is open, cgen.GenerateInput). Each
// cycle is collected and its drop runs, the early one's when the
// session ends, as for any cycle a session value closes; the 8 boxes
// held to the end show a box counted out that was never counted in.
func TestInterfaceCycles(t *testing.T) {
	slow(t, "cycles through an interface value")
	t.Parallel()
	in := `import "runtime"
interface Named { fn name() -> string }
struct Holder { name: string, item: Option[Named] }
fn (h: own Holder) drop() => println(f"drop holder {h.name}")
struct Tag { n: int }
let mut ballast = [shared Tag][]
for i in 0..8 { ballast.push(shared Tag{ n: i }) }
let base = runtime.live_boxes()
let early = shared Holder{ name: "early", item: None }
struct Back { label: string, owner: Option[shared Holder] }
fn (b: Back) name() -> string => b.label
fn close(name: string) { let h = shared Holder{ name: name, item: None }; h.item = Some(Back{ label: name, owner: Some(h.copy()) }) }
close("first")
runtime.collect_cycles()
runtime.live_boxes() - base
fn keep(name: string) -> Named { let h = shared Holder{ name: name, item: None }; let n: Named = Back{ label: name, owner: Some(h.copy()) }; let k = n.copy(); h.item = Some(n); return k }
let kept = keep("kept")
runtime.collect_cycles()
runtime.live_boxes() - base
kept.name()
drop(kept)
runtime.collect_cycles()
runtime.live_boxes() - base
early.item = Some(Back{ label: "early", owner: Some(early.copy()) })
early.name
match early.item { Some(n) => n.name(), None => "none" }
runtime.collect_cycles()
runtime.live_boxes() - base
ballast.len()
`
	out, errs := runSession(t, in)
	if errs != "" {
		t.Errorf("errors:\n%s", errs)
	}
	// early stays a session value to the end, when its cycle is taken.
	want := []string{"drop holder first", "int = 1", "int = 2", `string = "kept"`, "drop holder kept", "int = 1", `string = "early"`, `string = "early"`, "int = 1", "int = 8", "drop holder early"}
	var got []string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.HasPrefix(l, "drop holder ") || strings.HasPrefix(l, "int = ") || strings.HasPrefix(l, "string = ") {
			got = append(got, l)
		}
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("printed\n%s\nwant\n%s\nsession:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"), out)
	}
}

// TestClosureCycles collects cycles through a closure's captures in a
// session (#1995). Under the session's open map every closure that
// captures can be traced from the first input: a holder made by an
// input before the closure that closes its cycle keeps its layout, and
// the cycle a later input closes through it is collected. A cycle closed
// and dropped inside one input is taken at once; one whose last outside
// handle is a session value, when the session ends.
func TestClosureCycles(t *testing.T) {
	slow(t, "cycles through a closure's captures")
	t.Parallel()
	in := `import "runtime"
struct Holder { name: string, f: Option[fn() -> string] }
fn (h: own Holder) drop() => println(f"drop holder {h.name}")
let base = runtime.live_boxes()
let early = shared Holder{ name: "early", f: None }
fn close(name: string) { let h = shared Holder{ name: name, f: None }; let g = h.copy(); h.f = Some(fn() -> string { return g.name }) }
close("first")
runtime.collect_cycles()
runtime.live_boxes() - base
let e = early.copy()
early.f = Some(fn() -> string { return e.name })
match early.f { Some(f) => f(), None => "none" }
runtime.collect_cycles()
runtime.live_boxes() - base
`
	out, errs := runSession(t, in)
	if errs != "" {
		t.Errorf("errors:\n%s", errs)
	}
	// early stays a session value to the end, when its cycle is taken.
	want := []string{"drop holder first", "int = 1", `string = "early"`, "int = 1", "drop holder early"}
	var got []string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.HasPrefix(l, "drop holder ") || strings.HasPrefix(l, "int = ") || strings.HasPrefix(l, "string = ") {
			got = append(got, l)
		}
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("printed\n%s\nwant\n%s\nsession:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"), out)
	}
}

// TestForwardingCycles collects cycles through forwarding boxes and
// wrap's boxes in a session (#2042). Under the session's open map every
// such box is a node from the first input: one made by an input before
// the type that closes its cycle exists keeps its layout, and the cycle
// a later input closes through it is collected. A cycle closed and
// dropped inside one input is taken at once; one whose last outside
// handle is a session value, when the session ends.
func TestForwardingCycles(t *testing.T) {
	slow(t, "cycles through forwarding boxes in a session")
	t.Parallel()
	in := `import "runtime"
interface Named { fn name() -> string }
interface Greeter { fn name() -> string
 fn hello() -> string }
struct Holder { name: string, item: Option[Named], err: Option[Error] }
fn (h: own Holder) drop() => println(f"drop holder {h.name}")
fn as_named(g: Greeter) -> Named => g
struct Tag { n: int }
let mut ballast = [shared Tag][]
for i in 0..8 { ballast.push(shared Tag{ n: i }) }
let base = runtime.live_boxes()
let early = shared Holder{ name: "early", item: None, err: None }
struct Back { label: string, owner: Option[shared Holder] }
fn (b: Back) name() -> string => b.label
fn (b: Back) hello() -> string => f"hello {b.label}"
fn (b: Back) message() -> string => b.label
fn forward(name: string) { let h = shared Holder{ name: name, item: None, err: None }; let g: Greeter = Back{ label: name, owner: Some(h.copy()) }; h.item = Some(as_named(g)) }
forward("forwarded")
runtime.collect_cycles()
runtime.live_boxes() - base
fn fails(h: shared Holder) -> Result[int, Back] => Err(Back{ label: "bad", owner: Some(h) })
fn wrapped(name: string) { let h = shared Holder{ name: name, item: None, err: None }; match fails(h.copy()).wrap("context") { Ok(_) => { }, Err(e) => { h.err = Some(e) } } }
wrapped("wrapped")
runtime.collect_cycles()
runtime.live_boxes() - base
let g: Greeter = Back{ label: "early", owner: Some(early.copy()) }
early.item = Some(as_named(g))
early.name
runtime.collect_cycles()
runtime.live_boxes() - base
ballast.len()
`
	out, errs := runSession(t, in)
	if errs != "" {
		t.Errorf("errors:\n%s", errs)
	}
	want := []string{"drop holder forwarded", "int = 1", "drop holder wrapped", "int = 1", `string = "early"`, "int = 1", "int = 8", "drop holder early"}
	var got []string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.HasPrefix(l, "drop holder ") || strings.HasPrefix(l, "int = ") || strings.HasPrefix(l, "string = ") {
			got = append(got, l)
		}
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("printed\n%s\nwant\n%s\nsession:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"), out)
	}
}

// TestInputTime measures what an input costs once the host is running:
// the session's check, the input's own check, the generation and the C
// compile of its unit, and the run. A small input is about 0.2 s of
// processor time; on a machine with a load average of 60 the clock said
// 2 to 3.5 s. The bound is ten times that, for a runner busier still:
// what it catches is an input that waits on something, such as a host
// that never answers. The times are logged.
func TestInputTime(t *testing.T) {
	slow(t, "the time an input takes")
	s := newSession(t)
	dir := t.TempDir()
	out, err := os.Create(filepath.Join(dir, "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	s.Start(compiler(t), out, out)
	defer s.Quit()
	if r := s.Eval("let a = 1\n", true); r.Errors != nil {
		t.Fatal(r.Errors)
	}
	var worst time.Duration
	for i, in := range []string{"let b = a + 1\n", "let mut xs = [int][]\n", "xs.push(b)\n", "xs.len()\n"} {
		start := time.Now()
		r := s.Eval(in, true)
		took := time.Since(start)
		if r.Errors != nil {
			t.Fatal(r.Errors)
		}
		t.Logf("input %d, %q: %v", i+2, strings.TrimSpace(in), took)
		worst = max(worst, took)
	}
	if worst > 30*time.Second {
		t.Errorf("an input took %v", worst)
	}
}

// TestSecretFieldIsNotShown checks that a value with an @secret field is
// shown with the field's place and not its contents (SPEC §3.8), by the
// compiled path and with the fast path on, which leaves such a struct
// to the compiled one.
func TestSecretFieldIsNotShown(t *testing.T) {
	slow(t, "values shown from a running session")
	t.Parallel()
	in := `struct Login { user: string, @secret password: string }
Login{ user: "ann", password: "hunter2" }
let l = Login{ user: "bob", password: "swordfish" }
l
[l]
`
	for _, fast := range []bool{false, true} {
		out, errs, _ := runSessionFast(t, in, fast)
		if errs != "" {
			t.Errorf("fast=%v: errors:\n%s", fast, errs)
		}
		if strings.Contains(out, "hunter2") || strings.Contains(out, "swordfish") {
			t.Errorf("fast=%v: a secret field was shown:\n%s", fast, out)
		}
		for _, want := range []string{`Login{user: "ann", password: …}`, `[Login{user: "bob", password: …}]`} {
			if !strings.Contains(out, want) {
				t.Errorf("fast=%v: want %s in:\n%s", fast, want, out)
			}
		}
	}
}
