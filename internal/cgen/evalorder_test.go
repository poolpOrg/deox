package cgen

import (
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// The order in which operands are evaluated and values dropped, held
// to the SPEC's rules (§2.9 "Evaluation order and temporaries", §11.14)
// on both backends at -O0 and -O2. Where TestOperandsEvaluated asks
// whether an operand runs, this asks when. Each operand and each drop
// prints a tag; a case's expected tags are written from the rule that
// orders them, not read from a run. A case the SPEC leaves open is
// marked open: its output is logged per backend and not held, and
// the backends must still agree with each other.
//
// In a case, # stands for the case's number, so #1 is the tag of its
// first operand: case 12's #1 is 121. Tags are "e N" for an operand
// (t, u, b, nb, none, some, mv, fa), "mk N" and "drop N" for a
// resource.

const orderPrelude = `struct R {
    id: int
}

fn (r: own R) drop() => println(f"drop {r.id}")

fn mk(n: int) -> R {
    println(f"mk {n}")
    return R{ id: n }
}

fn use1(r: R) -> int => r.id

fn use2(a: R, b: R) -> int => a.id + b.id

fn consume(r: R) {
    println(f"take {r.id}")
    drop(r)
}

struct Two {
    x: R
    y: R
}

fn (s: own Two) drop() => println("two")

struct Pair {
    x: R
    y: R
}

fn t(n: int) -> int {
    println(f"e {n}")
    return n
}

fn u(n: int) -> int {
    println(f"e {n}")
    return 1
}

fn b(n: int) -> bool {
    println(f"e {n}")
    return true
}

fn nb(n: int) -> bool {
    println(f"e {n}")
    return false
}

fn none(n: int) -> Option[int] {
    println(f"e {n}")
    return None
}

fn some(n: int) -> Option[int] {
    println(f"e {n}")
    return Some(n)
}

fn opt(n: int) -> Option[int] => Some(n)

struct V {
    x: int
}

fn (v: V) plus(y: int) -> int => v.x + y

fn mv(n: int) -> V {
    println(f"e {n}")
    return V{ x: n }
}

fn fa(n: int) -> [4]int {
    println(f"e {n}")
    return [4]int{}
}

fn fl(n: int) -> List[int] {
    println(f"e {n}")
    return [1, 2, 3, 4]
}

struct S3 {
    x: int
    y: int
    z: int
}

struct Q {
    f: int
}

fn mq(n: int) -> Q {
    println(f"e {n}")
    return Q{ f: 0 }
}

fn add3(a: int, b: int, c: int) -> int => a + b + c

fn ll(xs: List[int]) -> int => xs.len()

fn ml(m: Map[int, int]) -> int => m.len()

fn d2(a: int, b: int = t(-1), c: int = t(-2)) -> int => a + b + c

fn take[T](x: T) -> int => 1

`

// ordE, ordMk and ordDrop write expected tags: ordE(1, 2) is "e #1",
// "e #2". The ord prefix keeps the helpers off cgen's own names.
func ordTags(kind string, ks ...int) []string {
	var out []string
	for _, k := range ks {
		out = append(out, fmt.Sprintf("%s #%d", kind, k))
	}
	return out
}

func ordE(ks ...int) []string    { return ordTags("e", ks...) }
func ordMk(ks ...int) []string   { return ordTags("mk", ks...) }
func ordDrop(ks ...int) []string { return ordTags("drop", ks...) }

// ordWritten is the rule of §2.9: operands in the order written.
func ordWritten(ks ...int) []string { return ordE(ks...) }

// ordReversed is the rule of §11.14 for a scope's locals and a statement's
// temporaries: dropped in the reverse of the order they were made.
func ordReversed(ks ...int) []string {
	r := make([]int, len(ks))
	for i, k := range ks {
		r[len(ks)-1-i] = k
	}
	return ordDrop(r...)
}

func ordCat(parts ...[]string) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func ordLit(s ...string) []string { return s }

// orderExpr is an expression whose operands' order the SPEC fixes: it
// is placed in every expression position, its tags in want.
type orderExpr struct {
	name string
	expr string
	want []string
}

func orderExprs() []orderExpr {
	x := []orderExpr{
		{"a call's arguments", "add3(t(#1), t(#2), t(#3))", ordWritten(1, 2, 3)},
		{"nested calls' arguments", "add3(t(#1), add3(t(#2), t(#3), t(#4)), t(#5))", ordWritten(1, 2, 3, 4, 5)},
		{"a method's receiver and its argument", "mv(#1).plus(t(#2))", ordWritten(1, 2)},
		{"a struct literal written against declared order", "S3{ z: t(#1), x: t(#2), y: t(#3) }.y", ordWritten(1, 2, 3)},
		{"a List literal's elements", "ll([t(#1), t(#2), t(#3)])", ordWritten(1, 2, 3)},
		{"an array literal's elements", "([t(#1), t(#2), t(#3)])[0]", ordWritten(1, 2, 3)},
		{"a Map literal's keys and values", "ml([int, int]{t(#1): t(#2), t(#3): t(#4)})", ordWritten(1, 2, 3, 4)},
		{"a tuple's elements", "(t(#1), t(#2), t(#3)).1", ordWritten(1, 2, 3)},
		{"a match subject and its guards", "match t(#1) { w if nb(#2) => w, w if b(#3) => w, _ => 0 }", ordWritten(1, 2, 3)},
		{"an interpolation's parts", `f"{t(#1)}-{t(#2)}".len()`, ordWritten(1, 2)},
		{"an or that falls back, beside other operands", "add3(t(#1), none(#2) or t(#3), t(#4))", ordWritten(1, 2, 3, 4)},
		{"an or that does not, beside other operands", "add3(t(#1), some(#2) or t(#3), t(#4))", ordWritten(1, 2, 4)},
		{"a collection and its index", "fa(#1)[u(#2)]", ordWritten(1, 2)},
		{"a slice's collection and bounds", "fl(#1)[u(#2)..u(#3)].len()", ordWritten(1, 2, 3)},
		{"arguments, then defaults", "d2(t(#1))", ordCat(ordWritten(1), ordLit("e -1", "e -2"))},
		{"&& with both sides", "take(b(#1) && b(#2))", ordWritten(1, 2)},
		{"|| with both sides", "take(nb(#1) || b(#2))", ordWritten(1, 2)},
	}
	for _, op := range []string{"+", "-", "*", "/", "%", "==", "!=", "<", "<=", ">", ">=", "&", "|", "^", "<<", ">>"} {
		x = append(x, orderExpr{"the operands of " + op, "take(t(#1) " + op + " u(#2))", ordWritten(1, 2)})
	}
	return x
}

// orderStmt is a case of statements: decls go at package level, ret is
// the case function's result type, its body is body, and want is its
// tags. open marks an order the SPEC does not fix.
type orderStmt struct {
	name string
	ret  string
	body string
	want []string
	open bool
}

func orderStmts() []orderStmt {
	return []orderStmt{
		// Assignment: the value, then the target (§2.9).
		{name: "a[i()] = v()", body: "let mut a = [0, 0, 0]\na[u(#1)] = t(#2)", want: ordWritten(2, 1)},
		{name: "a[i()].f = v()", body: "let mut qs = [Q{ f: 0 }, Q{ f: 0 }]\nqs[u(#1)].f = t(#2)", want: ordWritten(2, 1)},
		{name: "a[i()] += v()", body: "let mut a = [0, 0, 0]\na[u(#1)] += t(#2)", want: ordWritten(2, 1)},
		{name: "a range's bounds", body: "for _ in t(#1)..t(#2) { }", want: ordWritten(1, 2)},
		{name: "? beside other operands, Some", ret: "Option[int]", body: "discard add3(t(#1), some(#2)?, t(#3))\nreturn None", want: ordWritten(1, 2, 3)},
		{name: "? beside other operands, None", ret: "Option[int]", body: "discard add3(t(#1), none(#2)?, t(#3))\nreturn None", want: ordWritten(1, 2)},

		// x.f = v() with x a call is refused (the target must be a
		// variable, a field or an element), so a[i()].f = v() above
		// stands for it.

		// Drops (§11.14). deox has no defer; onexit is its cleanup.
		{name: "locals at a scope's end", body: "let a = mk(#1)\nlet b = mk(#2)\nlet c = mk(#3)", want: ordCat(ordMk(1, 2, 3), ordReversed(1, 2, 3))},
		{name: "locals on return", body: "let a = mk(#1)\nlet b = mk(#2)\nif t(#3) > 0 {\n    return\n}\nlet c = mk(#4)", want: ordCat(ordMk(1, 2), ordE(3), ordReversed(1, 2))},
		{name: "locals on break", body: "for i in 0..3 {\n    let a = mk(#1)\n    let b = mk(#2)\n    if i == 0 {\n        break\n    }\n}\ndiscard t(#3)", want: ordCat(ordMk(1, 2), ordReversed(1, 2), ordE(3))},
		{name: "locals on continue", body: "for i in 0..2 {\n    let a = mk(#1)\n    if i == 0 {\n        continue\n    }\n    let b = mk(#2)\n}\ndiscard t(#3)", want: ordCat(ordMk(1), ordDrop(1), ordMk(1, 2), ordReversed(1, 2), ordE(3))},
		{name: "locals on ?", ret: "Option[int]", body: "let a = mk(#1)\nlet x = none(#2)?\nlet b = mk(#3)\nreturn Some(x)", want: ordCat(ordMk(1), ordE(2), ordDrop(1))},
		{name: "a statement's temporaries against the next statement", body: "discard use2(mk(#1), mk(#2))\ndiscard t(#3)", want: ordCat(ordMk(1, 2), ordReversed(1, 2), ordE(3))},
		{name: "a temporary between locals", body: "let a = mk(#1)\ndiscard use1(mk(#2))\nlet c = mk(#3)", want: ordCat(ordMk(1, 2), ordDrop(2), ordMk(3), ordReversed(1, 3))},
		{name: "a value moved by let", body: "let a = mk(#1)\nlet c = a\ndiscard t(#2)", want: ordCat(ordMk(1), ordE(2), ordDrop(1))},
		{name: "a value moved into a call", body: "let a = mk(#1)\nconsume(a)\ndiscard t(#2)", want: ordCat(ordMk(1), ordLit("take #1"), ordDrop(1), ordE(2))},
		{name: "onexit between drops", body: "let a = mk(#1)\nonexit println(\"ox #\")\nlet c = mk(#2)", want: ordCat(ordMk(1, 2), ordDrop(2), ordLit("ox #"), ordDrop(1))},
		{name: "onexit reads at exit", body: "let mut x = #1\nonexit discard t(x)\nx = #2", want: ordE(2)},
		{name: "onexit on return", body: "let a = mk(#1)\nonexit println(\"ox #\")\nif t(#2) > 0 {\n    return\n}\nlet c = mk(#3)", want: ordCat(ordMk(1), ordE(2), ordLit("ox #"), ordDrop(1))},
		{name: "a struct's own drop, then its fields in declared order", body: "let s = Two{ y: mk(#2), x: mk(#1) }", want: ordCat(ordMk(2, 1), ordLit("two"), ordDrop(1, 2))},
		{name: "a struct's fields in declared order", body: "let s = Pair{ y: mk(#2), x: mk(#1) }", want: ordCat(ordMk(2, 1), ordDrop(1, 2))},
		{name: "a List's elements first to last", body: "let xs: List[R] = [mk(#1), mk(#2), mk(#3)]", want: ordCat(ordMk(1, 2, 3), ordDrop(1, 2, 3))},
		{name: "an array's elements first to last", body: "let xs = [mk(#1), mk(#2), mk(#3)]", want: ordCat(ordMk(1, 2, 3), ordDrop(1, 2, 3))},
		{name: "a tuple's elements first to last", body: "let p = (mk(#1), mk(#2))", want: ordCat(ordMk(1, 2), ordDrop(1, 2))},
		{name: "an assignment drops the old value after the new is made", body: "let mut a = mk(#1)\na = mk(#2)\ndiscard t(#3)", want: ordCat(ordMk(1, 2), ordDrop(1), ordE(3), ordDrop(2))},
		{name: "let _ drops at once", body: "let _ = mk(#1)\ndiscard t(#2)", want: ordCat(ordMk(1), ordDrop(1), ordE(2))},
		{name: "an if condition's temporaries before its body", body: "if use1(mk(#1)) > 0 {\n    discard t(#2)\n}", want: ordCat(ordMk(1), ordDrop(1), ordE(2))},
		{name: "a while condition's temporaries each round", body: "let mut k = 0\nwhile use1(mk(#1)) > k {\n    k += 1000000\n    discard t(#2)\n}", want: ordCat(ordMk(1), ordDrop(1), ordE(2), ordMk(1), ordDrop(1))},
		{name: "an if let subject's temporaries through the if", body: "if let Some(_) = opt(use1(mk(#1))) {\n    discard t(#2)\n}\ndiscard t(#3)", want: ordCat(ordMk(1), ordE(2), ordDrop(1), ordE(3))},
		{name: "a match guard's temporaries", body: "match t(#1) {\n    _ if use1(mk(#2)) > 0 => {\n        discard t(#3)\n    }\n    _ => {}\n}", want: ordCat(ordE(1), ordMk(2), ordDrop(2), ordE(3))},

		// Open: the SPEC says a closure's environment drops what it
		// captured, not in what order.
		{name: "a closure's captures", body: "let a = mk(#1)\nlet c2 = mk(#2)\nlet f = fn() -> int => use1(a) + use1(c2)\ndiscard f()\ndiscard t(#3)", want: ordCat(ordMk(1, 2), ordE(3)), open: true},
	}
}

// orderPositions places an orderExpr: body has %s for the expression.
var orderPositions = []struct {
	name    string
	body    string
	pkg     bool
	generic bool
}{
	{name: "a let", body: "let v = take(%s)\ndiscard take(v)"},
	{name: "an argument", body: "discard add3(1, take(%s), 2)"},
	{name: "a closure's body", body: "let c = fn() -> int => take(%s)\ndiscard c()"},
	{name: "a package-level let", pkg: true},
	{name: "a generic at two types", generic: true},
}

type orderCase struct {
	name string
	want []string
	open bool
}

func ordIndent(s string) string {
	return "    " + strings.ReplaceAll(s, "\n", "\n    ") + "\n"
}

func orderProgram() (src string, pkgWant []string, cases map[int]orderCase) {
	var decls, body strings.Builder
	cases = map[int]orderCase{}
	decls.WriteString(orderPrelude)
	body.WriteString("fn main() {\n")
	n := 0
	num := func(s string) string { return strings.ReplaceAll(s, "#", strconv.Itoa(n)) }
	nums := func(ss []string) []string {
		var out []string
		for _, s := range ss {
			out = append(out, num(s))
		}
		return out
	}
	call := func(ret string) {
		fmt.Fprintf(&body, "    println(\"case %d\")\n", n)
		if ret != "" {
			fmt.Fprintf(&body, "    discard case_%d()\n", n)
		} else {
			fmt.Fprintf(&body, "    case_%d()\n", n)
		}
	}
	for _, pos := range orderPositions {
		for _, x := range orderExprs() {
			n++
			ex := num(x.expr)
			want := nums(x.want)
			name := x.name + " in " + pos.name
			switch {
			case pos.pkg:
				fmt.Fprintf(&decls, "let pk_%d = take(%s)\n\n", n, ex)
				pkgWant = append(pkgWant, want...)
				continue
			case pos.generic:
				fmt.Fprintf(&decls, "fn case_%d[T](v: T) {\n    discard take(v)\n    discard take(%s)\n}\n\n", n, ex)
				fmt.Fprintf(&body, "    println(\"case %d\")\n    case_%d(1)\n    case_%d(\"s\")\n", n, n, n)
				want = append(want, want...)
			default:
				fmt.Fprintf(&decls, "fn case_%d() {\n%s}\n\n", n, ordIndent(fmt.Sprintf(pos.body, ex)))
				call("")
			}
			cases[n] = orderCase{name: name, want: want}
		}
	}
	for _, s := range orderStmts() {
		n++
		ret := ""
		if s.ret != "" {
			ret = " -> " + s.ret
		}
		fmt.Fprintf(&decls, "fn case_%d()%s {\n%s}\n\n", n, ret, ordIndent(num(s.body)))
		call(s.ret)
		cases[n] = orderCase{name: s.name, want: nums(s.want), open: s.open}
	}
	body.WriteString("}\n")
	return decls.String() + body.String(), pkgWant, cases
}

// ordSplitCases splits a run's output at its "case N" headers; case 0 is
// what ran before main's first.
func ordSplitCases(out string) map[int][]string {
	parts := map[int][]string{}
	cur := 0
	for _, l := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if rest, ok := strings.CutPrefix(l, "case "); ok {
			if k, err := strconv.Atoi(rest); err == nil {
				cur = k
				parts[cur] = []string{}
				continue
			}
		}
		parts[cur] = append(parts[cur], l)
	}
	return parts
}

// orderBuilds builds src on both backends at -O0 and -O2 and runs each
// binary, calling got with the build's name and its output.
func orderBuilds(t *testing.T, src string, got func(t *testing.T, build, out string, err error)) {
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "order.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v\n%s", errs, src)
	}
	for _, level := range []string{"-O0", "-O2"} {
		t.Run("c"+level, func(t *testing.T) {
			t.Parallel()
			c, err := Generate(info)
			if err != nil {
				t.Fatal(err)
			}
			bin := compileCAt(t, []string{level}, c)
			out, err := exec.Command(bin).CombinedOutput()
			got(t, "c"+level, string(out), err)
		})
		t.Run("llvm"+level, func(t *testing.T) {
			t.Parallel()
			if _, err := exec.LookPath(clangPath()); err != nil {
				t.Skip("no clang")
			}
			c, ll, err := GenerateLLVM(info)
			if err != nil {
				t.Fatal(err)
			}
			bin := compileLLVMAt(t, level, nil, c, ll)
			out, err := exec.Command(bin).CombinedOutput()
			got(t, "llvm"+level, string(out), err)
		})
	}
}

// TestEvaluationOrder holds every case's tags to the SPEC's order.
func TestEvaluationOrder(t *testing.T) {
	needCC(t)
	t.Parallel()
	src, pkgWant, cases := orderProgram()
	// Each build's output of the open cases, to compare across builds.
	type openRun struct{ build, out string }
	opens := make(chan openRun, 64)
	t.Run("builds", func(t *testing.T) {
		orderBuilds(t, src, func(t *testing.T, build, out string, err error) {
			if err != nil {
				t.Fatalf("run: %v\n%s", err, out)
			}
			parts := ordSplitCases(out)
			if g := strings.Join(parts[0], "\n"); g != strings.Join(pkgWant, "\n") {
				t.Errorf("start-up (the package-level lets): want\n%s\ngot\n%s", strings.Join(pkgWant, "\n"), g)
			}
			keys := make([]int, 0, len(cases))
			for k := range cases {
				keys = append(keys, k)
			}
			sort.Ints(keys)
			for _, k := range keys {
				c := cases[k]
				g, ok := parts[k]
				if !ok {
					t.Errorf("case %d, %s: never ran", k, c.name)
					continue
				}
				if c.open {
					t.Logf("case %d, %s (open in the SPEC): %q", k, c.name, g)
					opens <- openRun{build, fmt.Sprintf("%d %q", k, g)}
					if !strings.HasPrefix(strings.Join(g, "\n"), strings.Join(c.want, "\n")) {
						t.Errorf("case %d, %s: want it to start %q, got %q", k, c.name, c.want, g)
					}
					continue
				}
				if strings.Join(g, "\n") != strings.Join(c.want, "\n") {
					t.Errorf("case %d, %s: want %q, got %q", k, c.name, c.want, g)
				}
			}
		})
	})
	close(opens)
	byCase := map[string][]string{}
	for r := range opens {
		k := strings.SplitN(r.out, " ", 2)[0]
		byCase[k] = append(byCase[k], r.build+" "+r.out)
	}
	for k, runs := range byCase {
		first := strings.SplitN(runs[0], " ", 2)[1]
		for _, r := range runs[1:] {
			if strings.SplitN(r, " ", 2)[1] != first {
				t.Errorf("open case %s: the builds disagree: %q", k, runs)
				break
			}
		}
	}
}

// TestPanicOrder: a panic in the middle of an expression. What ran
// before it printed; its message and trace come next, before any drop
// (§7.6); then each frame's cleanup from the innermost out, a scope's
// drops and onexits in reverse (§11.14); the panicking statement's
// temporaries are not released and no later operand runs.
func TestPanicOrder(t *testing.T) {
	needCC(t)
	t.Parallel()
	src := orderPrelude + `fn boom(n: int) -> int {
    println(f"e {n}")
    let xs = [1, 2]
    return xs[n]
}

fn inner() -> int {
    let b = mk(2)
    return use2(mk(3), mk(4)) + boom(5) + t(6)
}

fn outer() {
    let a = mk(1)
    onexit println("ox 1")
    discard inner()
    println("never")
}

fn main() {
    outer()
}
`
	want := "mk 1\nmk 2\nmk 3\nmk 4\ne 5\npanic\ndrop 2\nox 1\ndrop 1"
	orderBuilds(t, src, func(t *testing.T, build, out string, err error) {
		if err == nil {
			t.Fatalf("the program did not fail:\n%s", out)
		}
		var lines []string
		for _, l := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
			switch {
			case strings.HasPrefix(l, "panic: "):
				lines = append(lines, "panic")
			case strings.HasPrefix(l, "  at "):
			default:
				lines = append(lines, l)
			}
		}
		if g := strings.Join(lines, "\n"); g != want {
			t.Errorf("want\n%s\ngot\n%s\n(whole output:\n%s)", want, g, out)
		}
	})
}
