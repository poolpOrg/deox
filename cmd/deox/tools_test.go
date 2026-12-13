package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestFix checks `deox fix`: the fixes of a syntax error and of the
// errors the check finds after it, in rounds, each printed at its line
// in the file as it was; -n and -d writing nothing and exiting 1; what
// is written checking clean; and a second run having nothing to do.
func TestFix(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	const before = `import "strings"
import "math"

fn bump(n: mut int) { n += 1 }

fn main() {
    var a = 1
    mut b = 2
    let c = 3
    c = 4
    a += b + c
    bump(c)
    let xs: List[int] = []
    let s = strings.trim("  x  ", " ")
    println(f"{a} {xs.len()} {s}")
}
`
	const after = `import "strings"

fn bump(n: mut int) { n += 1 }

fn main() {
    let mut a = 1
    let mut b = 2
    let mut c = 3
    c = 4
    a += b + c
    bump(&c)
    let xs: List[int] = []
    let s = strings.trim("  x  ", " ")
    println(f"{a} {xs.len()} {s}")
}
`
	const notes = `main.dx:2: Remove the unused import "math"
main.dx:7: Write let mut for var
main.dx:8: Write let mut for mut
main.dx:9: Declare c with let mut
main.dx:12: Pass it as a mutable borrow: add &
`
	path := filepath.Join(dir, "main.dx")
	if err := os.WriteFile(path, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, errs, code := cli(t, cache, dir, "", "fix", "-n", "main.dx"); code != 1 || out != notes {
		t.Errorf("deox fix -n: exit %d\n%s%s", code, out, errs)
	}
	if out, _, code := cli(t, cache, dir, "", "fix", "-d", "main.dx"); code != 1 || !strings.Contains(out, "+    bump(&c)\n") {
		t.Errorf("deox fix -d: exit %d\n%s", code, out)
	}
	if now, _ := os.ReadFile(path); string(now) != before {
		t.Fatal("deox fix -n or -d wrote the file")
	}
	if out, errs, code := cli(t, cache, dir, "", "fix", "."); code != 0 || out != notes {
		t.Errorf("deox fix .: exit %d\n%s%s", code, out, errs)
	}
	if now, _ := os.ReadFile(path); string(now) != after {
		t.Errorf("deox fix wrote:\n%s", now)
	}
	if out, errs, code := cli(t, cache, dir, "", "check", "main.dx"); code != 0 {
		t.Errorf("the fixed file does not check: exit %d\n%s%s", code, out, errs)
	}
	if out, _, code := cli(t, cache, dir, "", "fix", "-n", "..."); code != 0 || out != "" {
		t.Errorf("a second deox fix -n: exit %d\n%s", code, out)
	}
}

// TestCLIMistakes checks what deox says to the usual mistakes at the
// command line (errors-firstrun): one line each, the command or file
// it may have meant, the command's own usage when its PATH is missing,
// and exit 2 for a usage mistake, 1 for a missing file or program.
func TestCLIMistakes(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.dx"), []byte("fn main() {\n    println(\"hi\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"lib", "empty"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "lib", "add.dx"), []byte("fn add(a: int, b: int) -> int => a + b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		code int
		want string // the whole of standard error
	}{
		{[]string{"rnu", "hello.dx"}, 2, "deox: there is no command \"rnu\"; did you mean run? `deox help` lists them\n"},
		{[]string{"buidl", "hello.dx"}, 2, "deox: there is no command \"buidl\"; did you mean build? `deox help` lists them\n"},
		{[]string{"zzz"}, 2, "deox: there is no command \"zzz\"; `deox help` lists them\n"},
		{[]string{"help", "tset"}, 2, "deox help: there is no command \"tset\"; did you mean test? `deox help` lists them\n"},
		{[]string{"fmt"}, 2, "usage: deox fmt [-l|-check|-d] PATH...\n       deox fmt -\n"},
		{[]string{"run", "nofile.dx"}, 1, "deox run: nofile.dx: no such file or directory\n"},
		{[]string{"run", "hello"}, 1, "deox run: hello: no such file or directory; did you mean hello.dx?\n"},
		{[]string{"check", "helo.dx"}, 1, "deox check: helo.dx: no such file or directory; did you mean hello.dx?\n"},
		{[]string{"fmt", "nofile.dx"}, 1, "deox fmt: nofile.dx: no such file or directory\n"},
		{[]string{"check", "empty"}, 1, "deox check: no .dx files in empty for " + runtime.GOOS + "/" + runtime.GOARCH + "\n"},
		{[]string{"run", "empty"}, 1, "deox run: no .dx files in empty for " + runtime.GOOS + "/" + runtime.GOARCH + "\n"},
		{[]string{"build", "-target", "linux/amd65", "hello.dx"}, 2, "deox build: target \"linux/amd65\": unknown architecture \"amd65\"; did you mean amd64? (known: 386, amd64, arm, arm64, riscv32, riscv64, wasm32)\n"},
		{[]string{"run", "lib"}, 1, "deox run: lib has no fn main: a program starts at fn main(); for a package of tests, deox test lib\n"},
		{[]string{"test", "hello.dx"}, 2, "deox test: hello.dx is a file; deox test DIR runs the tests of the package in DIR: deox test .\n"},
	} {
		out, errs, code := cli(t, cache, dir, "", c.args...)
		if code != c.code || errs != c.want {
			t.Errorf("deox %s: exit %d, want %d\n%s%s--- want\n%s", strings.Join(c.args, " "), code, c.code, out, errs, c.want)
		}
	}
	for _, cmd := range []string{"build", "test", "check"} {
		_, errs, code := cli(t, cache, dir, "", cmd)
		if code != 2 || !strings.HasPrefix(errs, "usage: deox "+cmd+" ") || strings.Count(errs, "\n") > 4 {
			t.Errorf("deox %s alone: exit %d\n%s", cmd, code, errs)
		}
	}
	if _, errs, code := cli(t, cache, dir, "", "build", "-target", "linux/amd65", "hello.dx"); code != 2 || !strings.Contains(errs, "; did you mean amd64?") {
		t.Errorf("a mistyped target: exit %d\n%s", code, errs)
	}
}

// TestFixNewcomer checks deox fix on what a newcomer from another
// language writes (errors-newcomer): nil, null and True for None and
// true, a struct built with parentheses, a method read where it was
// meant to be called, and println given a format and its arguments,
// which is valid and warned of, and written as the f-string.
func TestFixNewcomer(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	const before = `struct P {
    x: int
    y: int
}

fn find(xs: List[int], v: int) -> int? {
    for x in xs {
        if x == v { return Some(x) }
    }
    return nil
}

fn main() {
    let xs = [1, 2]
    let n = 3
    let s: string? = null
    let ok = True
    let p = P(x: 1, y: 2)
    let m = xs.len
    println("n = {} of {}", n, m)
    println(f"{p.x} {ok} {s or "none"} {find(xs, 2) or 0} {xs.len}")
}
`
	const after = `struct P {
    x: int
    y: int
}

fn find(xs: List[int], v: int) -> int? {
    for x in xs {
        if x == v { return Some(x) }
    }
    return None
}

fn main() {
    let xs = [1, 2]
    let n = 3
    let s: string? = None
    let ok = true
    let p = P{ x: 1, y: 2 }
    let m = xs.len()
    println(f"n = {n} of {m}")
    println(f"{p.x} {ok} {s or "none"} {find(xs, 2) or 0} {xs.len()}")
}
`
	const notes = `main.dx:10: Write None for nil
main.dx:16: Write None for null
main.dx:17: Write true for True
main.dx:18: Write the struct literal
main.dx:19: Call len
main.dx:20: Write the f-string
main.dx:21: Call len
`
	path := filepath.Join(dir, "main.dx")
	if err := os.WriteFile(path, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, errs, code := cli(t, cache, dir, "", "fix", "main.dx"); code != 0 || out != notes {
		t.Errorf("deox fix: exit %d\n%s%s", code, out, errs)
	}
	if now, _ := os.ReadFile(path); string(now) != after {
		t.Errorf("deox fix wrote:\n%s", now)
	}
	if out, errs, code := cli(t, cache, dir, "", "run", "main.dx"); code != 0 || out != "n = 3 of 2\n1 true none 2 2\n" {
		t.Errorf("the fixed file: exit %d\n%s%s", code, out, errs)
	}
}

// TestFixKeepsImportsUsedInFStrings checks that a package used only
// inside an f-string is not taken for an unused import.
func TestFixKeepsImportsUsedInFStrings(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := "import \"strings\"\n\nfn main() {\n    println(f\"{strings.trim(\"  x  \", \" \")} {{ }}\")\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, errs, code := cli(t, cache, dir, "", "fix", "-n", "main.dx"); code != 0 || out != "" {
		t.Errorf("deox fix -n: exit %d\n%s%s", code, out, errs)
	}
}

// TestFixWrittenOwn checks that deox fix removes own written on a
// parameter or a receiver of a function with a body (#608 step 10), and
// leaves it on drop's receiver, in a function type and on a closure's
// parameter.
func TestFixWrittenOwn(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `struct Conn {
    id: int
}

fn (c: own Conn) drop() => println(f"drop {c.id}")

fn (c: own Conn) close() -> int { return c.id }

fn keep(c: own  Conn, n: own int) -> int => c.id + n

fn sink[T](x: own T) { drop(x) }

fn call(f: fn(own Conn) -> int, c: Conn) -> int => f(c)

fn main() {
    let f = fn(c: own Conn) -> int => c.id
    println(f"{keep(Conn{ id: 1 }, 2)} {call(f, Conn{ id: 3 })} {Conn{ id: 4 }.close()}")
    sink(Conn{ id: 5 })
}
`
	want := strings.NewReplacer("fn (c: own Conn) close", "fn (c: Conn) close", "keep(c: own  Conn, n: own int)", "keep(c: Conn, n: int)", "sink[T](x: own T)", "sink[T](x: T)").Replace(src)
	path := filepath.Join(dir, "main.dx")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, errs, code := cli(t, cache, dir, "", "fix", "main.dx"); code != 0 || strings.Count(out, "Remove own: the body says what it keeps") != 4 {
		t.Errorf("deox fix: exit %d\n%s%s", code, out, errs)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("deox fix wrote\n%s\nwant\n%s", got, want)
	}
}

// TestFixWrittenBorrow checks that deox fix takes out a written
// `-> borrow T`, and its `from p`, where the body says the same (#608
// step 11, part 3b; a method of a generic type since part 5), and
// leaves it where the word is the only way: on a function that calls
// itself. The program prints the same before and after.
func TestFixWrittenBorrow(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `struct Rec {
    name: string
    tags: List[string]
}

struct Box[T] {
    label: string
    item: T
}

fn name_of(r: Rec) -> borrow string => r.name

fn pick(a: Rec, b: Rec) -> borrow string from b {
    return b.name
}

fn (r: Rec) first() -> borrow string => r.tags[0]

fn down(r: Rec, n: int) -> borrow string from r {
    if n == 0 { return r.name }
    return down(r, n - 1)
}

fn (b: Box[T]) label() -> borrow string => b.label

fn main() {
    let r = Rec{ name: "a", tags: ["x"] }
    let b = Box[int]{ label: "l", item: 1 }
    println(f"{name_of(r)} {pick(r, r)} {r.first()} {down(r, 2)} {b.label()}")
}
`
	want := strings.NewReplacer("name_of(r: Rec) -> borrow string", "name_of(r: Rec) -> string", "-> borrow string from b {", "-> string {", "first() -> borrow string", "first() -> string", "label() -> borrow string", "label() -> string").Replace(src)
	path := filepath.Join(dir, "main.dx")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	const printed = "a a x a l\n"
	if out, errs, code := cli(t, cache, dir, "", "check", "main.dx"); code != 1 || strings.Count(errs, "says it again") != 4 {
		t.Errorf("deox check: exit %d\n%s%s", code, out, errs)
	}
	if out, errs, code := cli(t, cache, dir, "", "fix", "main.dx"); code != 0 || strings.Count(out, "Take out the words the body says") != 4 {
		t.Errorf("deox fix: exit %d\n%s%s", code, out, errs)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("deox fix wrote\n%s\nwant\n%s", got, want)
	}
	if out, errs, code := cli(t, cache, dir, "", "run", "main.dx"); code != 0 || out != printed {
		t.Errorf("deox run after the fix: exit %d\n%s%s", code, out, errs)
	}
}

// TestFixSliceResult checks that deox fix takes `borrow` out of a slice
// result, -> borrow []T, whose type says it (#608 step 11, part 4), and
// its `from p` where the body says which parameter it views (part 7).
// The program prints the same before and after.
func TestFixSliceResult(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `struct Column {
    buf: List[float]
    n: int
}

fn (c: Column) values() -> borrow []float => c.buf[..c.n]

fn tail(xs: []string) -> borrow []string {
    return xs[1..]
}

fn shorter(a: []int, b: []int) -> borrow []int from a => a[..b.len()]

fn main() {
    let c = Column{ buf: [1.0, 2.0, 3.0], n: 2 }
    let names = ["a", "b", "c"]
    println(f"{c.values().len()} {tail(names)[0]} {shorter([1, 2, 3], [0])[0]}")
}
`
	want := strings.NewReplacer("values() -> borrow []float", "values() -> []float", "tail(xs: []string) -> borrow []string", "tail(xs: []string) -> []string", "-> borrow []int from a =>", "-> []int =>").Replace(src)
	path := filepath.Join(dir, "main.dx")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	const printed = "2 b 1\n"
	if out, errs, code := cli(t, cache, dir, "", "check", "main.dx"); code != 1 || strings.Count(errs, "a slice result is a borrow by its type") != 2 {
		t.Errorf("deox check: exit %d\n%s%s", code, out, errs)
	}
	if out, errs, code := cli(t, cache, dir, "", "fix", "main.dx"); code != 0 || strings.Count(out, "Take out borrow: the type says it") != 2 || strings.Count(out, "Take out the words the body says") != 1 {
		t.Errorf("deox fix: exit %d\n%s%s", code, out, errs)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("deox fix wrote\n%s\nwant\n%s", got, want)
	}
	if out, errs, code := cli(t, cache, dir, "", "run", "main.dx"); code != 0 || out != printed {
		t.Errorf("deox run after the fix: exit %d\n%s%s", code, out, errs)
	}
}

// TestLentResult checks a result lent with nothing written (#608 step
// 11, part 5): a resource that is a part of a borrowed parameter, of a
// type that is not generic and of a type parameter, read by its caller
// where it lies and dropped once, with its owner, on both backends. A
// written -> borrow T the body says is refused, deox fix takes it out,
// and the program prints the same. Run under DEOX_CFLAGS with the
// sanitizers, a double drop is an error.
func TestLentResult(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `struct Res {
    n: int
}

fn (r: own Res) drop() { println(f"drop {r.n}") }

fn (r: Res) get() -> int => r.n

struct Box {
    r: Res
}

fn (b: Box) res() -> borrow Res => b.r

struct Holder[W] {
    w: W
}

fn (h: Holder[W]) sink() -> borrow W => h.w

struct Bag[T] {
    items: List[T]
}

fn (b: Bag[T]) first() -> T? => b.items.get(0)

fn pick[T](xs: List[T], i: int) -> T => xs[i]

fn main() {
    {
        let b = Box{ r: Res{ n: 1 } }
        let held = b.res()
        println(f"held {held.get()} {b.res().get()}")
    }
    {
        let h = Holder[Res]{ w: Res{ n: 2 } }
        println(f"sink {h.sink().get()}")
        let hi = Holder[int]{ w: 3 }
        println(f"int {hi.sink() + 1}")
    }
    {
        let bag = Bag[Res]{ items: [Res{ n: 4 }] }
        if let Some(r) = bag.first() { println(f"first {r.get()}") }
        let rs = [Res{ n: 5 }, Res{ n: 6 }]
        println(f"pick {pick(rs, 1).get()}")
    }
    println("end")
}
`
	want := strings.NewReplacer("res() -> borrow Res", "res() -> Res", "sink() -> borrow W", "sink() -> W").Replace(src)
	path := filepath.Join(dir, "main.dx")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	const printed = "held 1 1\ndrop 1\nsink 2\nint 4\ndrop 2\nfirst 4\npick 6\ndrop 5\ndrop 6\ndrop 4\nend\n"
	if out, errs, code := cli(t, cache, dir, "", "check", "main.dx"); code != 1 || strings.Count(errs, "says it again") != 2 {
		t.Errorf("deox check: exit %d\n%s%s", code, out, errs)
	}
	if out, errs, code := cli(t, cache, dir, "", "fix", "main.dx"); code != 0 || strings.Count(out, "Take out the words the body says") != 2 {
		t.Errorf("deox fix: exit %d\n%s%s", code, out, errs)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("deox fix wrote\n%s\nwant\n%s", got, want)
	}
	backends := []string{"-backend=c"}
	if _, err := exec.LookPath("clang"); err == nil {
		backends = append(backends, "-backend=llvm")
	}
	for _, b := range backends {
		if out, errs, code := cli(t, cache, dir, "", "run", b, "main.dx"); code != 0 || out != printed {
			t.Errorf("deox run %s: exit %d\n%s%s", b, code, out, errs)
		}
	}
}

// TestFixHides checks that a local that hides another local of its
// function is refused (#1479), and that deox fix renames it and exactly
// its uses to a numbered name, the fallback where no better name was
// written: the program prints what it printed before the rule, where
// the outer i was read after the loop.
func TestFixHides(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `fn main() {
    let i = 42
    for i in 0..3 {
        println(f"foo {i}")
    }
    println(i)
    let total = i + 1
    let add = fn(total: int) -> int => total + 1
    println(add(total))
}
`
	want := `fn main() {
    let i = 42
    for i2 in 0..3 {
        println(f"foo {i2}")
    }
    println(i)
    let total = i + 1
    let add = fn(total2: int) -> int => total2 + 1
    println(add(total))
}
`
	path := filepath.Join(dir, "main.dx")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, errs, code := cli(t, cache, dir, "", "check", "main.dx"); code != 1 || !strings.Contains(errs, "i hides the local i declared at line 2 of the same function") || !strings.Contains(errs, "total hides the local total declared at line 7") {
		t.Errorf("deox check: exit %d\n%s%s", code, out, errs)
	}
	if out, errs, code := cli(t, cache, dir, "", "fix", "main.dx"); code != 0 || !strings.Contains(out, "Rename it i2 (a name that says what it holds is better)") {
		t.Errorf("deox fix: exit %d\n%s%s", code, out, errs)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("deox fix wrote\n%s\nwant\n%s", got, want)
	}
	if out, errs, code := cli(t, cache, dir, "", "run", "main.dx"); code != 0 || out != "foo 0\nfoo 1\nfoo 2\n42\n44\n" {
		t.Errorf("deox run after the fix: exit %d\n%s%s", code, out, errs)
	}
}

// TestFixHidesTwoFiles checks that the rename of a hidden local takes
// its uses from its own file: two files of a package that each hide a
// local at the same line and column are fixed each with its own uses,
// and the package runs as before.
func TestFixHidesTwoFiles(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	a := `fn a() {
    let k = 1
    if true {
        let k = 2
        println(f"{k}")
    }
    println(f"{k}")
}
`
	b := `fn b() {
    let k = 3
    if true {
        let k = 4
        println(f"{k} {k}")
    }
    println(f"{k}")
}

fn main() {
    a()
    b()
}
`
	for name, src := range map[string]string{"a.dx": a, "b.dx": b} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, errs, code := cli(t, cache, dir, "", "fix", "."); code != 0 {
		t.Fatalf("deox fix: exit %d\n%s%s", code, out, errs)
	}
	for name, want := range map[string]string{
		"a.dx": strings.Replace(strings.Replace(a, "let k = 2", "let k2 = 2", 1), `println(f"{k}")
    }`, `println(f"{k2}")
    }`, 1),
		"b.dx": strings.Replace(strings.Replace(b, "let k = 4", "let k2 = 4", 1), `println(f"{k} {k}")`, `println(f"{k2} {k2}")`, 1),
	} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("deox fix wrote %s\n%s\nwant\n%s", name, got, want)
		}
	}
	if out, errs, code := cli(t, cache, dir, "", "run", "."); code != 0 || out != "2\n1\n4 4\n3\n" {
		t.Errorf("deox run after the fix: exit %d\n%s%s", code, out, errs)
	}
}

// TestFixBorrowMut checks that deox fix rewrites index_mut's result,
// written -> borrow mut E before #608 step 11's part 6, as -> mut E,
// and that the program then runs.
func TestFixBorrowMut(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `struct Grid {
    cells: List[float]
}

fn (g: Grid) index(i: int) -> borrow float => g.cells[i]

fn (g: mut Grid) index_mut(i: int) -> borrow mut float => g.cells[i]

fn main() {
    let mut g = Grid{ cells: [1.0, 2.0] }
    g[0] += 2.0
    println(g[0])
}
`
	want := strings.Replace(src, "-> borrow mut float", "-> mut float", 1)
	path := filepath.Join(dir, "main.dx")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, errs, code := cli(t, cache, dir, "", "fix", "main.dx"); code != 0 || !strings.Contains(out, "Write -> mut E") {
		t.Errorf("deox fix: exit %d\n%s%s", code, out, errs)
	}
	if got, _ := os.ReadFile(path); string(got) != want {
		t.Errorf("deox fix wrote\n%s\nwant\n%s", got, want)
	}
	if out, errs, code := cli(t, cache, dir, "", "run", "main.dx"); code != 0 || out != "3\n" {
		t.Errorf("deox run after the fix: exit %d\n%s%s", code, out, errs)
	}
}

// TestScript checks that a file whose first line is #!/usr/bin/env deox
// runs as a program, its arguments passed on, both executed through its
// #! line and as `deox FILE.dx ARG...`.
func TestScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no #! on Windows")
	}
	cache, dir := t.TempDir(), t.TempDir()
	src := "#!/usr/bin/env deox\n// greet says hello to each argument.\n\nimport \"os\"\n\nfn main() {\n    for a in os.args()[1..] {\n        println(f\"hello, {a}\")\n    }\n}\n"
	path := filepath.Join(dir, "greet.dx")
	if err := os.WriteFile(path, []byte(src), 0o755); err != nil {
		t.Fatal(err)
	}
	const want = "hello, ada\nhello, bob\n"
	if out, errs, code := cli(t, cache, dir, "", "greet.dx", "ada", "bob"); code != 0 || out != want {
		t.Errorf("deox greet.dx: exit %d\n%s%s", code, out, errs)
	}
	cmd := exec.Command("./greet.dx", "ada", "bob")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "PATH="+filepath.Dir(driver(t))+string(os.PathListSeparator)+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != want {
		t.Errorf("./greet.dx: %v\n%s", err, out)
	}
	if out, _, code := cli(t, cache, dir, "", "fmt", "-l", "greet.dx"); code != 0 || out != "" {
		t.Errorf("deox fmt -l: the #! line is not kept: exit %d %s", code, out)
	}
	if out, _, code := cli(t, cache, dir, "", "doc", "greet.dx"); code != 0 || strings.Contains(out, "#!") || !strings.Contains(out, "greet says hello") {
		t.Errorf("deox doc: exit %d\n%s", code, out)
	}
	t.Run("statements", func(t *testing.T) { testScriptStatements(t, cache) })
}

// testScriptStatements runs a script whose statements stand at the top
// level, the body of an implicit main (SPEC §11.15): installed without the
// .dx suffix and run through its #! line, under both backends; a ? at the top
// level that fails prints the error and exits 1; a function that uses a
// top-level let is refused with what to do instead.
func testScriptStatements(t *testing.T, cache string) {
	dir, bin := t.TempDir(), t.TempDir()
	src := "#!/usr/bin/env deox\nimport \"os\"\nimport \"os/process\"\n\nfn shout(s: string) -> string => f\"{s}!\"\n\nlet argv = os.args()\nfor a in argv[1..] {\n    println(shout(a))\n}\nprocess.command(\"true\").run()?\nif argv.len() > 2 {\n    return Ok\n}\nlet text = os.read_file(\"/nonexistent/x\")?\nprintln(text)\n"
	if err := os.WriteFile(filepath.Join(bin, "shout"), []byte(src), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Dir(driver(t)) + string(os.PathListSeparator) + os.Getenv("PATH")
	for _, tc := range []struct {
		args       []string
		out, errs  string
		wantStatus int
	}{
		{args: []string{"ada"}, out: "ada!\n", errs: "error: read /nonexistent/x: not found\n", wantStatus: 1},
		{args: []string{"ada", "bob"}, out: "ada!\nbob!\n"},
	} {
		cmd := exec.Command(filepath.Join(bin, "shout"), tc.args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "PATH="+path)
		var out, errs strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &errs
		err := cmd.Run()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		if code != tc.wantStatus || out.String() != tc.out || errs.String() != tc.errs {
			t.Errorf("shout %v: exit %d, want %d\n%q, want %q\n%q, want %q", tc.args, code, tc.wantStatus, out.String(), tc.out, errs.String(), tc.errs)
		}
	}
	if _, err := exec.LookPath("clang"); err == nil {
		if out, errs, code := cli(t, cache, dir, "", "run", "-backend=llvm", filepath.Join(bin, "shout"), "ada", "bob"); code != 0 || out != "ada!\nbob!\n" {
			t.Errorf("deox run -backend=llvm shout: exit %d\n%s%s", code, out, errs)
		}
	}
	if out, _, code := cli(t, cache, dir, "", "fmt", "-l", filepath.Join(bin, "shout")); code != 0 || out != "" {
		t.Errorf("deox fmt -l shout: exit %d %s", code, out)
	}
	bad := "#!/usr/bin/env deox\nlet name = \"ada\"\n\nfn greet() {\n    println(name)\n}\n\ngreet()\n"
	if err := os.WriteFile(filepath.Join(dir, "bad"), []byte(bad), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, errs, code := cli(t, cache, dir, "", "./bad"); code != 1 || !strings.Contains(errs, "bad:5:13: name is a let of the script's top level") || !strings.Contains(errs, "pass it to the function as a parameter") {
		t.Errorf("deox ./bad: exit %d\n%s", code, errs)
	}
}

// TestEmbed checks that an @embed value holds the file's bytes as they
// are, NUL and invalid UTF-8 included, on both backends, and that a
// change to the file alone changes what the next run prints: the file
// is part of what the build depends on.
func TestEmbed(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("data/blob.bin", "\x00\x01\xff\\x41\"{")
	write("main.dx", "@embed(\"data/blob.bin\")\nlet blob: string\n\nfn main() {\n    let mut sb = \"\"\n    for i in 0..blob.len() {\n        sb.push(f\"{blob[i]} \")\n    }\n    println(sb)\n}\n")
	const want = "0 1 255 92 120 52 49 34 123 \n"
	backends := []string{"-backend=c"}
	if _, err := exec.LookPath("clang"); err == nil {
		backends = append(backends, "-backend=llvm")
	}
	for _, b := range backends {
		if out, errs, code := cli(t, cache, dir, "", "run", b, "main.dx"); code != 0 || out != want {
			t.Errorf("deox run %s: exit %d\n%q\n%s", b, code, out, errs)
		}
	}
	write("data/blob.bin", "A")
	if out, errs, code := cli(t, cache, dir, "", "run", "main.dx"); code != 0 || out != "65 \n" {
		t.Errorf("after the file changed: exit %d\n%q\n%s", code, out, errs)
	}
}

// TestFuzz checks the round of a @fuzz function: the tests run it on
// its corpus, the empty input at least; -fuzz finds an input that makes
// it fail and writes it to testdata/fuzz/NAME; and from then on the
// tests fail on that input, naming it.
func TestFuzz(t *testing.T) {
	if testing.Short() {
		t.Skip("builds for fuzzing and fuzzes")
	}
	if runtime.GOOS == "windows" {
		t.Skip("no -fuzz on Windows")
	}
	cache, dir := t.TempDir(), t.TempDir()
	pkg := filepath.Join(dir, "p")
	if err := os.Mkdir(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	src := "pub fn first(s: string) -> u8 {\n    if s.len() > 0 && s[0] == 'q' { panic(\"q is not handled\") }\n    if s.len() > 0 { return s[0] }\n    return 0\n}\n"
	test := "@fuzz fn first_never_panics(data: string) {\n    discard first(data)\n}\n"
	for name, text := range map[string]string{"p.dx": src, "p_test.dx": test} {
		if err := os.WriteFile(filepath.Join(pkg, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, errs, code := cli(t, cache, dir, "", "test", "p"); code != 0 || !strings.Contains(out, "ok   first_never_panics (1 input") {
		t.Fatalf("deox test before fuzzing: exit %d\n%s%s", code, out, errs)
	}
	out, errs, code := cli(t, cache, dir, "", "test", "-fuzz=first_never_panics", "-fuzztime=60s", "p")
	if code != 1 || !strings.Contains(out, "FAIL first_never_panics: an input makes it fail") {
		t.Fatalf("deox test -fuzz: exit %d\n%s%s", code, out, errs)
	}
	kept := corpusFiles(t, filepath.Join(pkg, "testdata", "fuzz", "first_never_panics"))
	if len(kept) != 1 {
		t.Fatalf("kept: %v", kept)
	}
	if data, _ := os.ReadFile(kept[0]); len(data) == 0 || data[0] != 'q' {
		t.Errorf("the input kept is %q", data)
	}
	out, errs, code = cli(t, cache, dir, "", "test", "p")
	if code != 1 || !strings.Contains(out, "FAIL first_never_panics (2 inputs") || !strings.Contains(out, "input testdata/fuzz/first_never_panics/crash-") || !strings.Contains(out, "q is not handled") {
		t.Errorf("deox test after fuzzing: exit %d\n%s%s", code, out, errs)
	}
	if _, errs, code := cli(t, cache, dir, "", "test", "-fuzz=nothing", "p"); code == 0 || !strings.Contains(errs, "has no @fuzz function nothing; it has first_never_panics") {
		t.Errorf("an unknown name: exit %d\n%s", code, errs)
	}
}

func corpusFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, filepath.Join(dir, e.Name()))
	}
	return out
}

// TestFieldsLoops runs `for f in fields[T]` (docs/reflection.md, step
// 1) under each backend: a describer, a field-wise comparison, break and
// continue in a round, a generic struct, and the fields another package
// sees, pub ones only; then deox expand prints the unrolled function and
// checks it.
func TestFieldsLoops(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	files := map[string]string{
		"deox.mod": "module example.com/m\n",
		"shape/shape.dx": `pub struct Shape {
    pub name: string
    sides: int
}

pub fn count[T: fields[formattable]]() -> int {
    let mut n: int = 0
    for f in fields[T] { n += 1 }
    return n
}

pub fn own_count() -> int { return count[Shape]() }

pub fn square() -> Shape { return Shape{ name: "square", sides: 4 } }
`,
		"cmd/main.dx": `import "strings"
import "example.com/m/shape"

fn describe[T: fields[formattable]](v: T) -> string {
    let mut parts = [string][]
    for f in fields[T] {
        parts.push(f"{f.name}: {f.get(v)}")
    }
    return "{" + strings.join(parts, ", ") + "}"
}

fn differs[T: fields[equatable]](a: T, b: T) -> Option[string] {
    for f in fields[T] {
        if f.get(a) != f.get(b) { return Some(f.name) }
    }
    return None
}

fn until_stop[T: fields[formattable]](v: T) -> string {
    let mut out = ""
    for f in fields[T] {
        if f.index == 1 { continue }
        if f.name == "stop" { break }
        out = out + f"{f.name}={f.get(v)} "
    }
    return out
}

struct Point {
    x: int
    y: int
    label: string
}

struct Pair[A, B] {
    a: A
    b: B
    c: f64
    stop: bool
    d: int
}

fn main() {
    let p = Point{ x: 1, y: 2, label: "origin" }
    println(describe(p))
    println(f"{differs(p, Point{ x: 1, y: 3, label: "origin" }) or "none"} {differs(p, p) or "none"}")
    println(until_stop(Pair[int, string]{ a: 7, b: "bee", c: 0.5, stop: true, d: 9 }))
    println(f"{describe(shape.square())} {shape.count[shape.Shape]()} {shape.own_count()}")
}
`,
	}
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const want = "{x: 1, y: 2, label: origin}\ny none\na=7 c=0.5 \n{name: square} 2 2\n"
	runs := [][]string{{"run", "cmd"}, {"run", "-O", "cmd"}}
	if _, err := exec.LookPath("clang"); err == nil {
		runs = append(runs, []string{"run", "-backend=llvm", "cmd"})
	}
	for _, args := range runs {
		if out, errs, code := cli(t, cache, dir, "", args...); code != 0 || out != want {
			t.Errorf("deox %s: exit %d\n%s\nwant:\n%s%s", strings.Join(args, " "), code, out, want, errs)
		}
	}
	expanded := `fn differs_Point(a: Point, b: Point) -> Option[string] {
    // field x
    {
        if a.x != b.x { return Some("x") }
    }
    // field y
    {
        if a.y != b.y { return Some("y") }
    }
    // field label
    {
        if a.label != b.label { return Some("label") }
    }
    return None
}
`
	if out, errs, code := cli(t, cache, dir, "", "expand", "cmd", "differs[Point]"); code != 0 || out != expanded {
		t.Errorf("deox expand differs[Point]: exit %d\n%s\nwant:\n%s%s", code, out, expanded, errs)
	}
	for _, call := range []string{"describe[shape.Shape]", "until_stop[Pair[int, string]]"} {
		if out, errs, code := cli(t, cache, dir, "", "expand", "cmd", call); code != 0 || !strings.Contains(out, "// field") {
			t.Errorf("deox expand %s: exit %d\n%s%s", call, code, out, errs)
		}
	}
	if out, _, _ := cli(t, cache, dir, "", "expand", "cmd", "describe[shape.Shape]"); strings.Contains(out, "sides") {
		t.Errorf("an expansion in another package unrolled a field that is not pub:\n%s", out)
	}
	if _, errs, code := cli(t, cache, dir, "", "expand", "cmd", "describe"); code != 2 || !strings.Contains(errs, "names no type arguments") {
		t.Errorf("deox expand without type arguments: exit %d\n%s", code, errs)
	}
}

// TestMatchType runs a serializer written with a union bound and
// `match type f.type` (docs/reflection.md, step 2) under each backend:
// built-in fields, a nested struct through an interface, and a match
// type that is a value; then deox expand keeps the arm each field takes.
func TestMatchType(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `import "strings"

interface Encode {
    fn encode(out: mut string)
}

fn quote(s: string) -> string { return "\"" + s + "\"" }

fn encode[T: fields[int | f64 | bool | string | Encode]](v: T, out: mut string) {
    out.push("{")
    for f in fields[T] {
        if f.index > 0 { out.push(",") }
        out.push(quote(f.name))
        out.push(":")
        match type f.type {
            int | f64 | bool => out.push(f"{f.get(v)}")
            string           => out.push(quote(f.get(v)))
            Encode           => f.get(v).encode(&out)
        }
    }
    out.push("}")
}

struct Point {
    x: f64
    y: f64
}

fn (p: Point) encode(out: mut string) { encode(p, &out) }

struct Place {
    name: string
    at: Point
    visits: int
    open: bool
}

fn size_of_field[T: fields[int | string]](v: T) -> int {
    let mut n = 0
    for f in fields[T] {
        n += match type f.type {
            int    => f.get(v)
            string => f.get(v).len() as int
        }
    }
    return n
}

struct Pair { a: int, b: string }

fn main() {
    let mut out = ""
    encode(Place{ name: "home", at: Point{ x: 1.5, y: -2.0 }, visits: 3, open: true }, &out)
    println(out)
    println(f"{size_of_field(Pair{ a: 40, b: "ab" })}")
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	const want = "{\"name\":\"home\",\"at\":{\"x\":1.5,\"y\":-2},\"visits\":3,\"open\":true}\n42\n"
	runs := [][]string{{"run", "main.dx"}, {"run", "-O", "main.dx"}}
	if _, err := exec.LookPath("clang"); err == nil {
		runs = append(runs, []string{"run", "-backend=llvm", "main.dx"})
	}
	for _, args := range runs {
		if out, errs, code := cli(t, cache, dir, "", args...); code != 0 || out != want {
			t.Errorf("deox %s: exit %d\n%s\nwant:\n%s%s", strings.Join(args, " "), code, out, want, errs)
		}
	}
	for call, line := range map[string]string{"encode[Place]": "v.at.encode(&out)", "size_of_field[Pair]": "n += v.b.len() as int"} {
		out, errs, code := cli(t, cache, dir, "", "expand", "main.dx", call)
		if code != 0 || !strings.Contains(out, line) || strings.Contains(out, "match type") {
			t.Errorf("deox expand %s: exit %d\n%s%s", call, code, out, errs)
		}
	}
}

// TestTags builds and runs a function that reads its fields' tags
// (docs/reflection.md, step 3): a tag that is there and one that is not,
// under both backends, and deox expand, which writes each as what it
// is for the field.
func TestTags(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `import "strings"

struct User {
    @tag("json", "id") @tag("sql", "user_id")
    id: int
    @tag("json", "-")
    password_hash: string
    name: string
}

fn keys[T: fields[formattable]](v: T, key: string) -> string {
    let mut parts = [string][]
    for f in fields[T] {
        let k = f.tag("json") or f.name
        if k == "-" { continue }
        let col = match f.tag("sql") {
            Some(c) => c
            None    => "-"
        }
        parts.push(f"{k}/{col}={f.get(v)}")
    }
    return strings.join(parts, key)
}

fn main() {
    println(keys(User{ id: 7, password_hash: "x", name: "bob" }, ","))
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	const want = "id/user_id=7,name/-=bob\n"
	runs := [][]string{{"run", "main.dx"}, {"run", "-O", "main.dx"}}
	if _, err := exec.LookPath("clang"); err == nil {
		runs = append(runs, []string{"run", "-backend=llvm", "main.dx"})
	}
	for _, args := range runs {
		if out, errs, code := cli(t, cache, dir, "", args...); code != 0 || out != want {
			t.Errorf("deox %s: exit %d\n%s\nwant:\n%s%s", strings.Join(args, " "), code, out, want, errs)
		}
	}
	out, errs, code := cli(t, cache, dir, "", "expand", "main.dx", "keys[User]")
	for _, line := range []string{`let k = Some("id") or "id"`, `let k = "name"`, `match Some("user_id") {`} {
		if code != 0 || !strings.Contains(out, line) {
			t.Errorf("deox expand keys[User]: exit %d, no %q\n%s%s", code, line, out, errs)
		}
	}
}

// asanOptions is what a program built with AddressSanitizer runs
// under: its leak checker, where there is one. ASan on macOS has none,
// and a program asked for it there aborts before main.
func asanOptions() string {
	if runtime.GOOS == "darwin" {
		return "ASAN_OPTIONS=detect_leaks=0"
	}
	return "ASAN_OPTIONS=detect_leaks=1"
}

// TestBuildValues builds and runs a decoder that makes a struct field
// by field (docs/reflection.md, step 4): T{ for f in fields[T] { ... } },
// a nested struct through fn Self.decode, and failures part way, which
// drop the fields already made. Under both backends, under
// AddressSanitizer's leak checker, and through deox expand, which
// writes the literal out with a block a field.
func TestBuildValues(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `import "encoding/json"

interface Decode {
    fn Self.decode(raw: json.Value) -> Result[Self, string]
}

fn decode[T: fields[int | string | Decode]](raw: json.Value) -> Result[T, string] {
    return Ok(T{
        for f in fields[T] {
            let key = f.tag("json") or f.name
            let v = raw.get(key) or return Err(f"missing {key}")
            f: match type f.type {
                int    => (v.as_number() or return Err(f"{key}: not a number")) as int
                string => v.as_string() or return Err(f"{key}: not a string")
                Decode => f.type.decode(v)?
            }
        }
    })
}

struct Point {
    x: int
    y: int
}

fn Point.decode(raw: json.Value) -> Result[Point, string] { return decode(raw) }

struct Place {
    @tag("json", "title")
    name: string
    at: Point
    visits: int
}

fn show(text: string) {
    let raw = json.parse(text) or panic("bad json")
    match decode[Place](raw) {
        Ok(p)  => println(f"{p.name} ({p.at.x}, {p.at.y}) {p.visits}")
        Err(e) => println(f"error: {e}")
    }
}

fn main() {
    show("{\"title\": \"home\", \"at\": {\"x\": 1, \"y\": -2}, \"visits\": 3}")
    show("{\"title\": \"home\", \"at\": {\"x\": 1}, \"visits\": 3}")
    show("{\"title\": \"home\", \"at\": {\"x\": 1, \"y\": 2}, \"visits\": \"x\"}")
    show("{\"title\": \"a name long enough to be on the heap\", \"at\": {\"x\": 1, \"y\": 2}, \"visits\": true}")
    show("{\"at\": {\"x\": 1, \"y\": 2}, \"visits\": 3}")
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	const want = "home (1, -2) 3\nerror: missing y\nerror: visits: not a number\nerror: visits: not a number\nerror: missing title\n"
	runs := [][]string{{"run", "main.dx"}, {"run", "-O", "main.dx"}}
	if _, err := exec.LookPath("clang"); err == nil {
		runs = append(runs, []string{"run", "-backend=llvm", "main.dx"})
	}
	for _, args := range runs {
		if out, errs, code := cli(t, cache, dir, "", args...); code != 0 || out != want {
			t.Errorf("deox %s: exit %d\n%s\nwant:\n%s%s", strings.Join(args, " "), code, out, want, errs)
		}
	}
	out, errs, code := cli(t, cache, dir, "", "expand", "main.dx", "decode[Place]")
	for _, line := range []string{"return Ok(Place{", "// field at", "at: {", "Point.decode(v)?", "(v.as_number() or return Err(f\"{key}: not a number\")) as int"} {
		if code != 0 || !strings.Contains(out, line) || strings.Contains(out, "fields[") {
			t.Errorf("deox expand decode[Place]: exit %d, no %q\n%s%s", code, line, out, errs)
		}
	}
	if testing.Short() {
		t.Skip("builds the runtime under a sanitizer")
	}
	bin := filepath.Join(dir, "prog")
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	build := exec.Command(driver(t), "build", "-o", bin, "main.dx")
	build.Dir = dir
	build.Env = append(os.Environ(), "DEOX_CACHE="+t.TempDir(), "DEOX_STD="+std, "DEOX_CFLAGS=-fsanitize=address")
	if bout, err := build.CombinedOutput(); err != nil {
		if strings.Contains(string(bout), "asan") || strings.Contains(string(bout), "sanitize") {
			t.Skipf("this C compiler has no AddressSanitizer to link:\n%s", bout)
		}
		t.Fatalf("build under AddressSanitizer: %v\n%s", err, bout)
	}
	run := exec.Command(bin)
	run.Env = append(os.Environ(), asanOptions())
	if rout, err := run.CombinedOutput(); err != nil || string(rout) != want {
		t.Errorf("under AddressSanitizer: %v\n%s", err, rout)
	}
}

// TestExpandConst prints the value the compiler computed for a const
// (docs/consteval.md, step 6): a table of the standard library, and a
// struct, an enum, a string and a tuple of a program's own, each as a
// literal that deox check accepts back, with the same value.
func TestExpandConst(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `struct Point {
    x: i32
    name: string
}

enum Shape {
    Dot
    Square(side: u8)
}

fn make() -> (Point, Shape, [3]bool) {
    return (Point{ x: -4, name: "a\"b\\c\n" }, Shape.Square(side: 9), [true, false, true])
}

const made: (Point, Shape, [3]bool) = make()
let later: int = 3

fn main() {
    println(made.0.name)
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	const want = "const made: (Point, Shape, [3]bool) = (Point{ x: -4, name: \"a\\\"b\\\\c\\n\" }, Shape.Square(side: 9), [true, false, true])\n"
	out, errs, code := cli(t, cache, dir, "", "expand", "main.dx", "made")
	if code != 0 || out != want {
		t.Fatalf("deox expand main.dx made: exit %d\n%s\nwant:\n%s%s", code, out, want, errs)
	}
	// Written back in place of the call, the program is the same.
	back := strings.Replace(src, "const made: (Point, Shape, [3]bool) = make()\n", out, 1)
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(back), 0o644); err != nil {
		t.Fatal(err)
	}
	if again, errs, code := cli(t, cache, dir, "", "expand", "main.dx", "made"); code != 0 || again != want {
		t.Errorf("the expansion written back: exit %d\n%s%s", code, again, errs)
	}
	if _, errs, code := cli(t, cache, dir, "", "expand", "main.dx", "later"); code != 1 || !strings.Contains(errs, "later is a let") {
		t.Errorf("deox expand of a let: exit %d\n%s", code, errs)
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	// std/hash as the standard library's own, from this tree.
	t.Setenv("DEOX_STD", std)
	out, errs, code = cli(t, cache, dir, "", "expand", filepath.Join(std, "hash"), "crc32_of")
	if code != 0 || !strings.HasPrefix(out, "const crc32_of: [256]u32 = [\n    0, 1996959894, 3993919788,") || !strings.Contains(out, " 755167117,\n]\n") {
		t.Fatalf("deox expand std/hash crc32_of: exit %d\n%.300s%s", code, out, errs)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(out+"\nfn main() {\n    println(f\"{crc32_of[255]}\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, errs, code := cli(t, cache, dir, "", "run", "main.dx"); code != 0 || got != "755167117\n" {
		t.Errorf("the table written out: exit %d\n%s%s", code, got, errs)
	}
}

// TestConstHeap runs evalheap.dx, whose strings, lists and box the
// compiler computed and froze into static data (docs/consteval.md,
// step 5), and literalvalues.dx, whose literals of library types the
// compiler converted (docs/literals.md, step 4), a bigint's list among
// them copied from static data in a loop, under AddressSanitizer's
// leak checker: reading, copying and iterating over them leaks nothing
// and frees nothing static.
func TestConstHeap(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the runtime under a sanitizer")
	}
	for _, c := range []struct{ file, last string }{
		{"evalheap.dx", "7 seven seven\n"},
		{"literalvalues.dx", "deox\n"},
	} {
		t.Run(c.file, func(t *testing.T) {
			dir := t.TempDir()
			src, err := os.ReadFile("../../internal/checker/testdata/ok/" + c.file)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "main.dx"), src, 0o644); err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(dir, "prog")
			std, err := filepath.Abs("../../std")
			if err != nil {
				t.Fatal(err)
			}
			build := exec.Command(driver(t), "build", "-o", bin, "main.dx")
			build.Dir = dir
			build.Env = append(os.Environ(), "DEOX_CACHE="+t.TempDir(), "DEOX_STD="+std, "DEOX_CFLAGS=-fsanitize=address")
			if bout, err := build.CombinedOutput(); err != nil {
				if strings.Contains(string(bout), "asan") || strings.Contains(string(bout), "sanitize") {
					t.Skipf("this C compiler has no AddressSanitizer to link:\n%s", bout)
				}
				t.Fatalf("build under AddressSanitizer: %v\n%s", err, bout)
			}
			run := exec.Command(bin)
			run.Env = append(os.Environ(), "ASAN_OPTIONS=detect_leaks=1")
			rout, err := run.CombinedOutput()
			if strings.Contains(string(rout), "detect_leaks is not supported") {
				t.Skip("this platform has no leak checker")
			}
			if err != nil || !strings.HasSuffix(string(rout), c.last) {
				t.Errorf("under AddressSanitizer: %v\n%s", err, rout)
			}
		})
	}
}

// TestVariantsLoops builds and runs functions that walk an enum's
// variants (docs/reflection.md, step 6): one that describes a value,
// payloads by name and by position, and one that makes a variant from
// its name, under both backends; a payload read from another variant,
// which panics; and deox expand of both.
func TestVariantsLoops(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `import "strings"

enum Shape {
    Circle(r: int)
    Rect(w: int, h: int)
    Label(string)
    Empty
}

fn describe[T: variants[formattable]](x: T) -> string {
    for v in variants[T] {
        if v.is(x) {
            let mut parts = [string][]
            for p in fields[v] { parts.push(f"{p.name}={p.get(x)}") }
            return f"{v.name}#{v.index}({strings.join(parts, ", ")})"
        }
    }
    return "?"
}

fn make[T: variants[int | string]](name: string, n: int) -> Option[T] {
    for v in variants[T] {
        if v.name == name {
            return Some(v{
                for p in fields[v] {
                    p: match type p.type {
                        int    => n + p.index as int
                        string => f"{name}-{n}"
                    }
                }
            })
        }
    }
    return None
}

fn main() {
    println(describe(Shape.Circle(r: 2)))
    println(describe(Shape.Rect(w: 3, h: 4)))
    println(describe(Shape.Label("hi")))
    println(describe(Shape.Empty))
    for name in ["Circle", "Rect", "Label", "Empty", "Nope"] {
        match make[Shape](name, 10) {
            Some(s) => println(describe(s))
            None    => println("none")
        }
    }
    println(describe(Some(3)))
}
`
	wrong := `enum Shape {
    Circle(r: int)
    Rect(w: int, h: int)
}
fn sum[T: variants[int]](x: T) -> int {
    let mut n = 0
    for v in variants[T] {
        for p in fields[v] { n += p.get(x) }
    }
    return n
}
fn main() { println(f"{sum(Shape.Circle(r: 2))}") }
`
	for name, text := range map[string]string{"main.dx": src, "wrong.dx": wrong} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const want = "Circle#0(r=2)\nRect#1(w=3, h=4)\nLabel#2(_0=hi)\nEmpty#3()\nCircle#0(r=10)\nRect#1(w=10, h=11)\nLabel#2(_0=Label-10)\nEmpty#3()\nnone\nSome#0(_0=3)\n"
	runs := [][]string{{"run", "main.dx"}, {"run", "-O", "main.dx"}}
	if _, err := exec.LookPath("clang"); err == nil {
		runs = append(runs, []string{"run", "-backend=llvm", "main.dx"})
	}
	for _, args := range runs {
		if out, errs, code := cli(t, cache, dir, "", args...); code != 0 || out != want {
			t.Errorf("deox %s: exit %d\n%s\nwant:\n%s%s", strings.Join(args, " "), code, out, want, errs)
		}
	}
	if _, errs, code := cli(t, cache, dir, "", "run", "wrong.dx"); code == 0 || !strings.Contains(errs, "panic: field w of variant Rect read from another variant of Shape") {
		t.Errorf("deox run wrong.dx: exit %d\n%s", code, errs)
	}
	for call, line := range map[string]string{
		"describe[Shape]": "if (match x { Rect(_, _) => true, _ => false }) {",
		"make[Shape]":     "return Some(Shape.Empty)",
	} {
		out, errs, code := cli(t, cache, dir, "", "expand", "main.dx", call)
		if code != 0 || !strings.Contains(out, line) || strings.Contains(out, "variants[") {
			t.Errorf("deox expand %s: exit %d, no %q\n%s%s", call, code, line, out, errs)
		}
	}
}

// TestVariantTagLoops builds and runs a function that reads each
// variant's tag (#442 step 2): v.tag(KEY) as an Option, v.tag(KEY) or a
// fallback, and the same at build time in a const, under both backends;
// and deox expand of it, which writes the tags in.
func TestVariantTagLoops(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `enum Body {
    @tag("proto", "4") Text(string)
    @tag("proto", "5") @tag("json", "blob")
    Blob(bytes)
    Empty
}

fn numbers[T: variants[string | bytes]]() -> string {
    let mut out = ""
    for v in variants[T] {
        match v.tag("proto") {
            Some(n) => out = f"{out}{v.name}={n} "
            None    => out = f"{out}{v.name}=- "
        }
        out = f"{out}[{v.tag("json") or v.name}] "
    }
    return out
}

fn number_of[T: variants[string | bytes]](x: T) -> string {
    for v in variants[T] {
        if v.is(x) { return v.tag("proto") or "none" }
    }
    return "?"
}

const table: string = numbers[Body]()

fn main() {
    println(numbers[Body]())
    println(table)
    println(number_of(Body.Text("x")))
    println(number_of(Body.Empty))
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	const line = "Text=4 [Text] Blob=5 [blob] Empty=- [Empty] "
	const want = line + "\n" + line + "\n4\nnone\n"
	runs := [][]string{{"run", "main.dx"}, {"run", "-O", "main.dx"}}
	if _, err := exec.LookPath("clang"); err == nil {
		runs = append(runs, []string{"run", "-backend=llvm", "main.dx"})
	}
	for _, args := range runs {
		if out, errs, code := cli(t, cache, dir, "", args...); code != 0 || out != want {
			t.Errorf("deox %s: exit %d\n%s\nwant:\n%s%s", strings.Join(args, " "), code, out, want, errs)
		}
	}
	for call, line := range map[string]string{
		"numbers[Body]":   `match Some("5") {`,
		"number_of[Body]": `{ return "none" }`,
	} {
		out, errs, code := cli(t, cache, dir, "", "expand", "main.dx", call)
		if code != 0 || !strings.Contains(out, line) || strings.Contains(out, ".tag(") {
			t.Errorf("deox expand %s: exit %d, no %q\n%s%s", call, code, line, out, errs)
		}
	}
}

// TestTrapOperators builds and runs a type whose operator methods are
// `@trap` (#471): a + b, a += b, -a and a * b are what Ok holds, under
// both backends and in a const, the methods keep their Result, and a
// failure panics naming the type, the operator and the error; a const
// that fails is a compile error.
func TestTrapOperators(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `enum Oops { Big }
fn (e: Oops) message() -> string { return "past 100" }

struct N { v: int }

fn n(v: int) -> Result[N, Oops] {
    if v > 100 || v < -100 { return Err(Oops.Big) }
    return Ok(N{ v: v })
}

@trap fn (a: N) add(b: N) -> Result[N, Oops] { return n(a.v + b.v) }
@trap fn (a: N) mul(b: N) -> Result[N, Oops] { return n(a.v * b.v) }
@trap fn (a: N) neg() -> Result[N, Oops] { return n(-a.v) }

const seven: N = N{ v: 3 } + N{ v: 4 }

fn main() {
    let a = N{ v: 40 }
    let mut s = a + a
    s += N{ v: 1 }
    println(f"{s.v} {(-a).v} {(a * N{ v: 2 }).v} {seven.v}")
    match a.mul(a) {
        Ok(_)  => println("ok")
        Err(e) => println(e.message())
    }
    println(f"{(a * a).v}")
}
`
	bad := `enum Oops { Big }
fn (e: Oops) message() -> string { return "past 100" }
struct N { v: int }
@trap fn (a: N) add(b: N) -> Result[N, Oops] {
    if a.v + b.v > 100 { return Err(Oops.Big) }
    return Ok(N{ v: a.v + b.v })
}
const big: N = N{ v: 99 } + N{ v: 2 }
fn main() { println(f"{big.v}") }
`
	for name, text := range map[string]string{"main.dx": src, "bad.dx": bad} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const want = "81 -40 80 7\npast 100\n"
	runs := [][]string{{"run", "main.dx"}, {"run", "-O", "main.dx"}}
	if _, err := exec.LookPath("clang"); err == nil {
		runs = append(runs, []string{"run", "-backend=llvm", "main.dx"})
	}
	for _, args := range runs {
		out, errs, code := cli(t, cache, dir, "", args...)
		if code == 0 || out != want || !strings.Contains(errs, "panic: N *: past 100") {
			t.Errorf("deox %s: exit %d\n%s\nwant:\n%s and a panic%s", strings.Join(args, " "), code, out, want, errs)
		}
	}
	if _, errs, code := cli(t, cache, dir, "", "run", "bad.dx"); code == 0 || !strings.Contains(errs, "its evaluation traps: it panics: N +: past 100") {
		t.Errorf("deox run bad.dx: exit %d\n%s", code, errs)
	}
}

// TestDecimalOperatorsPanic: a Decimal sum, difference or product past
// 38 digits panics, naming the operation (#471), under both backends,
// and a const that overflows is a compile error.
func TestDecimalOperatorsPanic(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	progs := map[string]string{
		"add.dx":   "import \"math/decimal\"\nfn main() {\n    let most: decimal.Decimal = 99999999999999999999999999999999999999\n    println(f\"{most + 1}\")\n}\n",
		"sub.dx":   "import \"math/decimal\"\nfn main() {\n    let most: decimal.Decimal = 99999999999999999999999999999999999999\n    println(f\"{-most - 1}\")\n}\n",
		"mul.dx":   "import \"math/decimal\"\nfn main() {\n    let x: decimal.Decimal = 0.0000000000000000000001\n    let mut y = x\n    y *= x\n    println(f\"{y}\")\n}\n",
		"const.dx": "import \"math/decimal\"\nconst most: decimal.Decimal = 99999999999999999999999999999999999999\nconst over: decimal.Decimal = most * 2\nfn main() { println(f\"{over}\") }\n",
	}
	for name, text := range progs {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	backends := [][]string{{"run"}}
	if _, err := exec.LookPath("clang"); err == nil {
		backends = append(backends, []string{"run", "-backend=llvm"})
	}
	for name, op := range map[string]string{"add.dx": "+", "sub.dx": "-", "mul.dx": "*"} {
		for _, b := range backends {
			args := append(append([]string{}, b...), name)
			want := "panic: decimal.Decimal " + op + ": decimal: the result needs more than 38 digits"
			if out, errs, code := cli(t, cache, dir, "", args...); code == 0 || out != "" || !strings.Contains(errs, want) {
				t.Errorf("deox %s: exit %d, stdout %q, no %q\n%s", strings.Join(args, " "), code, out, want, errs)
			}
		}
	}
	if _, errs, code := cli(t, cache, dir, "", "run", "const.dx"); code == 0 || !strings.Contains(errs, "it panics: decimal.Decimal *: decimal: the result needs more than 38 digits") {
		t.Errorf("deox run const.dx: exit %d\n%s", code, errs)
	}
}

// TestTypedJSON builds and runs a program that encodes a struct with
// json.encode and decodes it back with json.decode (docs/reflection.md,
// step 7), from a package of its own, whose pub fields json walks: tags,
// a nested struct, Lists and Options of structs and of strings, a raw
// Value, and mismatches that name where they are. Under both backends,
// and under AddressSanitizer's leak checker, since every mismatch is a
// failure part way through a struct.
func TestTypedJSON(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `import "encoding/json"

struct Point {
    pub x: int
    pub y: int
}

fn (p: Point) encode_json(out: mut string) { json.encode_to(p, &out) }
fn Point.decode_json(v: json.Value) -> Result[Point, json.Error] { return json.from_value(v) }

struct Place {
    @tag("json", "title")
    pub name: string
    pub at: Point
    pub path: List[Point]
    pub home: Option[Point]
    pub visits: int
    pub rating: float
    pub open: bool
    pub note: Option[string]
    pub tags: List[string]
    @tag("json", "-")
    pub secret: Option[string]
    pub extra: json.Value
}

fn show(text: string) {
    match json.decode[Place](text) {
        Ok(p)  => println(json.encode(p))
        Err(e) => println(e.message())
    }
}

fn main() {
    let mut path = [Point][]
    path.push(Point{ x: 1, y: 2 })
    path.push(Point{ x: 3, y: 4 })
    let mut tags = [string][]
    tags.push("a\"b")
    let p = Place{ name: "home", at: Point{ x: 1, y: -2 }, path: path, home: None, visits: 3, rating: 4.5, open: true,
        note: Some("hi"), tags: tags, secret: Some("pw"), extra: json.Value.Null }
    let text = json.encode(p)
    println(text)
    show(text)
    show("{\"title\": \"x\", \"at\": {\"x\": 1, \"y\": 2}, \"path\": [{\"x\": 1, \"y\": 2}, {\"x\": 1}], \"visits\": 1, \"rating\": 1, \"open\": false, \"tags\": [], \"extra\": [1]}")
    show("{\"title\": \"x\", \"at\": {\"x\": 1.5, \"y\": 2}, \"path\": [], \"visits\": 1, \"rating\": 1, \"open\": false, \"tags\": [], \"extra\": 1}")
    show("{\"title\": \"x\", \"at\": {\"x\": 1, \"y\": 2}, \"path\": [], \"visits\": 1, \"rating\": 1, \"open\": false, \"tags\": [3], \"extra\": 1}")
    show("{\"title\": \"x\", \"at\": {\"x\": 1, \"y\": 2}, \"path\": [], \"home\": {\"x\": 5, \"y\": 6}, \"visits\": 1, \"rating\": 1, \"open\": false, \"tags\": [], \"extra\": {\"k\": true}}")
    show("[1]")
    show("{\"title\": 3}")
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	const want = "{\"title\":\"home\",\"at\":{\"x\":1,\"y\":-2},\"path\":[{\"x\":1,\"y\":2},{\"x\":3,\"y\":4}],\"home\":null,\"visits\":3,\"rating\":4.5,\"open\":true,\"note\":\"hi\",\"tags\":[\"a\\\"b\"],\"extra\":null}\n{\"title\":\"home\",\"at\":{\"x\":1,\"y\":-2},\"path\":[{\"x\":1,\"y\":2},{\"x\":3,\"y\":4}],\"home\":null,\"visits\":3,\"rating\":4.5,\"open\":true,\"note\":\"hi\",\"tags\":[\"a\\\"b\"],\"extra\":null}\njson: path[1].y is missing\njson: at.x is 1.5, which is not an integer an i64 holds\njson: tags[0] is a number where a string was wanted\n{\"title\":\"x\",\"at\":{\"x\":1,\"y\":2},\"path\":[],\"home\":{\"x\":5,\"y\":6},\"visits\":1,\"rating\":1,\"open\":false,\"note\":null,\"tags\":[],\"extra\":{\"k\":true}}\njson: the value is an array where an object was wanted\njson: title is a number where a string was wanted\n"
	runs := [][]string{{"run", "main.dx"}, {"run", "-O", "main.dx"}}
	if _, err := exec.LookPath("clang"); err == nil {
		runs = append(runs, []string{"run", "-backend=llvm", "main.dx"})
	}
	for _, args := range runs {
		if out, errs, code := cli(t, cache, dir, "", args...); code != 0 || out != want {
			t.Errorf("deox %s: exit %d\n%s\nwant:\n%s%s", strings.Join(args, " "), code, out, want, errs)
		}
	}
	if testing.Short() {
		t.Skip("builds the runtime under a sanitizer")
	}
	bin := filepath.Join(dir, "prog")
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	build := exec.Command(driver(t), "build", "-o", bin, "main.dx")
	build.Dir = dir
	build.Env = append(os.Environ(), "DEOX_CACHE="+t.TempDir(), "DEOX_STD="+std, "DEOX_CFLAGS=-fsanitize=address")
	if bout, err := build.CombinedOutput(); err != nil {
		if strings.Contains(string(bout), "asan") || strings.Contains(string(bout), "sanitize") {
			t.Skipf("this C compiler has no AddressSanitizer to link:\n%s", bout)
		}
		t.Fatalf("build under AddressSanitizer: %v\n%s", err, bout)
	}
	run := exec.Command(bin)
	run.Env = append(os.Environ(), asanOptions())
	if rout, err := run.CombinedOutput(); err != nil || string(rout) != want {
		t.Errorf("under AddressSanitizer: %v\n%s", err, rout)
	}
}

// TestHeaderImport builds and runs a program that imports C headers as
// packages (SPEC §9), the system's: stdlib.h and math.h under aliases,
// math.h with the macros glibc defines more than once, and zlib.h with
// the library linked.
func TestHeaderImport(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang, which reads C headers")
	}
	probe := exec.Command("clang", "-x", "c", "-fsyntax-only", "-")
	probe.Stdin = strings.NewReader("#include <zlib.h>\n")
	if probe.Run() != nil {
		t.Skip("no zlib.h")
	}
	cache, dir := t.TempDir(), t.TempDir()
	src := `import "ffi"
import "zlib.h"
import c "stdlib.h"
import cm "math.h"

link "z"
link "m"

fn main() {
    unsafe {
        println(f"{c.abs(-42 as ffi.c_int)} {cm.sqrt(4.0)}")
        println(f"{ffi.from_cstring(zlib.zlibVersion()).len() > 0}")
        println(f"{zlib.crc32(0, nil, 0)}")
    }
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, errs, code := cli(t, cache, dir, "", "run", "main.dx"); code != 0 || out != "42 2\ntrue\n0\n" {
		t.Errorf("deox run: exit %d\n%s%s", code, out, errs)
	}
}

// TestLinkPkgConfig builds and runs a program that imports a header and
// links a library that only a pkg-config on PATH knows the place of:
// its --cflags find the header, its --libs the library.
func TestLinkPkgConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake pkg-config is a shell script")
	}
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang, which reads C headers")
	}
	cache, dir, lib := t.TempDir(), t.TempDir(), t.TempDir()
	inc := filepath.Join(lib, "include", "fake")
	if err := os.MkdirAll(inc, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inc, "fake.h"), []byte("int fake_answer(void);\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lib, "fake.c"), []byte("int fake_answer(void) { return 42; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("clang", "-c", "-o", filepath.Join(lib, "fake.o"), filepath.Join(lib, "fake.c")).CombinedOutput(); err != nil {
		t.Fatalf("compiling the library: %v\n%s", err, out)
	}
	if out, err := exec.Command("ar", "rcs", filepath.Join(lib, "libfake.a"), filepath.Join(lib, "fake.o")).CombinedOutput(); err != nil {
		t.Fatalf("archiving the library: %v\n%s", err, out)
	}
	bin := t.TempDir()
	script := "#!/bin/sh\n[ \"$2\" = fake ] || { echo \"Package $2 was not found\" >&2; exit 1; }\ncase \"$1\" in --cflags) echo '-I" + filepath.Join(lib, "include") + "';; --libs) echo '-L" + lib + " -lfake';; esac\n"
	if err := os.WriteFile(filepath.Join(bin, "pkg-config"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PKG_CONFIG", "")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	src := `import "fake/fake.h"

link "pkg-config:fake"

fn main() {
    unsafe { println(f"{fake.fake_answer()}") }
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, errs, code := cli(t, cache, dir, "", "run", "main.dx"); code != 0 || out != "42\n" {
		t.Errorf("deox run: exit %d\n%s%s", code, out, errs)
	}
	// A package it does not know is the checker's error, at the line.
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(strings.Replace(src, "pkg-config:fake", "pkg-config:nope", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, code := cli(t, cache, dir, "", "build", "main.dx"); code == 0 || !strings.Contains(errs, `main.dx:3:1: link "pkg-config:nope": pkg-config does not find nope: Package nope was not found`) {
		t.Errorf("deox build with an unknown package: exit %d\n%s", code, errs)
	}
}

// TestLinkFramework links a framework on macOS.
func TestLinkFramework(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("frameworks are macOS's")
	}
	cache, dir := t.TempDir(), t.TempDir()
	src := `import "ffi"

link "framework:Foundation"

extern "c" fn NSHomeDirectory() -> *ffi.c_void

fn main() {
    unsafe { println(f"{NSHomeDirectory() != nil}") }
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, errs, code := cli(t, cache, dir, "", "run", "main.dx"); code != 0 || out != "true\n" {
		t.Errorf("deox run: exit %d\n%s%s", code, out, errs)
	}
}

// TestEffectsCommands checks deox check -why, the tree of what breaks an
// effect in a function's reach, under the calls that reach it, and a
// function that keeps it; and deox fix -effects, the strongest effects
// the checker infers written before each pub function, with -n listing
// them, what is written checking clean, and a second run having nothing
// to do (docs/effects.md, step 8).
func TestEffectsCommands(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	const src = `// A mixer.
import "strings"

/// Renders.
pub fn render(out: mut List[int], names: List[string]) -> int {
    voice(&out)
    return strings.join(names, ",").len()
}

fn voice(out: mut List[int]) {
    out.push(1)
}

/// Scales.
pub fn scale(x: f32) -> f32 { return x * 0.5 }

/// Waits.
pub fn wait(ch: chan int) -> int { return <-ch or 0 }
`
	if err := os.MkdirAll(filepath.Join(dir, "mix"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "mix", "mix.dx")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	const tree = `render  mix/mix.dx:5
  voice  mix/mix.dx:6
    mix/mix.dx:11  calls List.push, and a push may grow the list
  mix/mix.dx:7  calls strings.join, a builtin that is not declared @noalloc
  mix/mix.dx:7  drops the string the call returns, and releasing it may free it
`
	if out, errs, code := cli(t, cache, dir, "", "check", "-why", "noalloc", "mix", "render"); code != 0 || out != tree {
		t.Errorf("deox check -why noalloc mix render: exit %d\n%s%s", code, out, errs)
	}
	if out, errs, code := cli(t, cache, dir, "", "check", "-why", "noalloc", "mix", "scale"); code != 0 || out != "scale keeps @noalloc\n" {
		t.Errorf("deox check -why noalloc mix scale: exit %d\n%s%s", code, out, errs)
	}
	if _, errs, code := cli(t, cache, dir, "", "check", "-why", "fast", "mix", "scale"); code != 2 || !strings.Contains(errs, "fast is not an effect") {
		t.Errorf("deox check -why fast: exit %d\n%s", code, errs)
	}
	const notes = `mix/mix.dx:5: render is @noblock
mix/mix.dx:15: scale is @realtime
mix/mix.dx:18: wait is @nopanic
`
	if out, errs, code := cli(t, cache, dir, "", "fix", "-n", "-effects", "mix"); code != 1 || out != notes {
		t.Errorf("deox fix -n -effects: exit %d\n%s%s", code, out, errs)
	}
	if now, _ := os.ReadFile(path); string(now) != src {
		t.Fatal("deox fix -n -effects wrote the file")
	}
	if out, errs, code := cli(t, cache, dir, "", "fix", "-effects", "mix"); code != 0 || out != notes {
		t.Errorf("deox fix -effects: exit %d\n%s%s", code, out, errs)
	}
	now, _ := os.ReadFile(path)
	for _, want := range []string{"/// Renders.\n@noblock\npub fn render(", "/// Scales.\n@realtime\npub fn scale(", "/// Waits.\n@nopanic\npub fn wait("} {
		if !strings.Contains(string(now), want) {
			t.Errorf("no %q in what deox fix -effects wrote:\n%s", want, now)
		}
	}
	if strings.Contains(string(now), "fn voice") && strings.Contains(string(now), "@noblock\nfn voice") {
		t.Errorf("deox fix -effects wrote on a function that is not pub:\n%s", now)
	}
	if out, errs, code := cli(t, cache, dir, "", "check", "mix"); code != 0 {
		t.Errorf("what deox fix -effects wrote does not check: exit %d\n%s%s", code, out, errs)
	}
	if out, _, code := cli(t, cache, dir, "", "fix", "-n", "-effects", "mix"); code != 0 || out != "" {
		t.Errorf("a second deox fix -n -effects: exit %d\n%s", code, out)
	}
}
