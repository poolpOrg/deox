package cgen

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// An operand whose value an expression may not need, a call that says
// it ran, in every position an expression takes (#1748 found one such
// operand dropped, differently by the two backends). The table is
// small and exhaustive, not random: each form says whether the SPEC
// evaluates the operand, and the expected output is written from that
// rule, so a backend that drops an operand the program wrote, or runs
// one it did not, prints otherwise.

// operandForm is an expression around the operand call: tmpl has %[1]d
// for the case's number; cond is a bool expression over the value, the
// form's own when it is a bool, with %[2]s for the expression; holds is
// cond's value, and evaluated whether the operand runs at all; fixed
// says the operand prints "f 0" whatever the case (a default argument's
// expression is the function's, not the case's).
type operandForm struct {
	name      string
	tmpl      string
	cond      string
	holds     bool
	evaluated bool
	fixed     bool
}

var operandForms = []operandForm{
	{"array length", "fa(%[1]d).len()", "(%[2]s) == 4", true, true, false},
	{"tuple field of a call", "ft(%[1]d).0", "(%[2]s) == 1", true, true, false},
	{"times zero", "fi(%[1]d) * 0", "(%[2]s) == 0", true, true, false},
	{"x && false", "fb(%[1]d) && false", "(%[2]s)", false, true, false},
	{"false && x", "false && fb(%[1]d)", "(%[2]s)", false, false, false},
	{"true || x", "true || fb(%[1]d)", "(%[2]s)", true, false, false},
	{"Some or x", "Some(3) or fi(%[1]d)", "(%[2]s) == 3", true, false, false},
	{"constant index", "fa(%[1]d)[1]", "(%[2]s) == 0", true, true, false},
	{"cast", "fi(%[1]d) as f64", "(%[2]s) == 2.0", true, true, false},
	{"struct field", "P{ a: 1, b: fi(%[1]d) }.a", "(%[2]s) == 1", true, true, false},
	{"match ignoring its subject", "match fi(%[1]d) { _ => 7 }", "(%[2]s) == 7", true, true, false},
	{"call result", "fi(%[1]d)", "(%[2]s) == 2", true, true, false},
	{"default argument", "dflt()", "(%[2]s) == 2", true, true, true},
}

// operandPosition places a form: body has %[1]s for the expression,
// %[2]s for its condition and %[3]d for the case's number; pkg places
// it at package level instead of in a case function; twice runs the
// case twice (a generic at two types); prints says the position prints
// "t N" when the condition holds; ret makes the case function return
// the condition, which main tests.
type operandPosition struct {
	name   string
	body   string
	pkg    bool
	twice  bool
	prints bool
	ret    bool
}

var operandPositions = []operandPosition{
	{name: "a statement", body: "    discard %[1]s\n"},
	{name: "a discarded let", body: "    let _ = %[1]s\n"},
	{name: "an if's condition", body: "    if %[2]s { println(\"t %[3]d\") }\n", prints: true},
	{name: "a while's condition", body: "    let mut k = 0\n    while k < 1 && %[2]s { k += 1 }\n"},
	{name: "an argument", body: "    discard take(%[1]s)\n"},
	{name: "a short-circuit operand", body: "    if true && %[2]s { println(\"t %[3]d\") }\n", prints: true},
	{name: "a closure's body", body: "    let c = fn() -> bool => %[2]s\n    if c() { println(\"t %[3]d\") }\n", prints: true},
	{name: "an assignment's right side", body: "    let mut v = false\n    v = %[2]s\n    if v { println(\"t %[3]d\") }\n", prints: true},
	{name: "a return", body: "    return %[2]s\n", prints: true, ret: true},
	{name: "a package-level let", pkg: true},
	{name: "a generic at two types", twice: true},
}

const operandsPrelude = `struct P {
    a: int
    b: int
}

fn fi(n: int) -> int {
    println(f"f {n}")
    return 2
}

fn fb(n: int) -> bool {
    println(f"f {n}")
    return true
}

fn fa(n: int) -> [4]int {
    println(f"f {n}")
    return [4]int{}
}

fn ft(n: int) -> (int, int) {
    println(f"f {n}")
    return (1, 2)
}

fn take[T](x: T) -> int => 1

fn dflt(x: int = fi(0)) -> int => x

`

// operandsProgram writes the program of cases and the output the SPEC
// gives it: the package-level lets' operands at start-up, in their
// order, then each case under its header. only, when not nil, keeps
// the cases it says yes to.
func operandsProgram(only func(form, pos int) bool) (src, want string, names map[int]string) {
	var decls, body, pkgWant, mainWant strings.Builder
	names = map[int]string{0: "the package-level lets, at start-up"}
	decls.WriteString(operandsPrelude)
	body.WriteString("fn main() {\n")
	n := 0
	for pi, pos := range operandPositions {
		for fi, form := range operandForms {
			if only != nil && !only(fi, pi) {
				continue
			}
			n++
			names[n] = form.name + " in " + pos.name
			e := form.tmpl
			if !form.fixed {
				e = fmt.Sprintf(form.tmpl, n)
			}
			e = "(" + e + ")"
			cond := fmt.Sprintf(form.cond, n, e)
			runs := 0
			if form.evaluated {
				runs = 1
			}
			id := n
			if form.fixed {
				id = 0
			}
			switch {
			case pos.pkg:
				fmt.Fprintf(&decls, "let pk_%d = take(%s)\n\n", n, e)
				for i := 0; i < runs; i++ {
					fmt.Fprintf(&pkgWant, "f %d\n", id)
				}
				continue
			case pos.twice:
				fmt.Fprintf(&decls, "fn case_%d[T](v: T) {\n    discard take(v)\n    discard take(%s)\n}\n\n", n, e)
				fmt.Fprintf(&body, "    println(\"case %d\")\n    case_%d(1)\n    case_%d(\"s\")\n", n, n, n)
				runs *= 2
			case pos.ret:
				fmt.Fprintf(&decls, "fn case_%d() -> bool {\n%s}\n\n", n, fmt.Sprintf(pos.body, e, cond, n))
				fmt.Fprintf(&body, "    println(\"case %d\")\n    if case_%d() { println(\"t %d\") }\n", n, n, n)
			default:
				fmt.Fprintf(&decls, "fn case_%d() {\n%s}\n\n", n, fmt.Sprintf(pos.body, e, cond, n))
				fmt.Fprintf(&body, "    println(\"case %d\")\n    case_%d()\n", n, n)
			}
			fmt.Fprintf(&mainWant, "case %d\n", n)
			for i := 0; i < runs; i++ {
				fmt.Fprintf(&mainWant, "f %d\n", id)
			}
			if pos.prints && form.holds {
				fmt.Fprintf(&mainWant, "t %d\n", n)
			}
		}
	}
	// A range's bounds, evaluated though the loop is empty.
	if only == nil {
		n++
		names[n] = "an empty range's bound"
		fmt.Fprintf(&decls, "fn case_%d() {\n    for _ in fi(%d)..0 { println(\"never\") }\n}\n\n", n, n)
		fmt.Fprintf(&body, "    println(\"case %d\")\n    case_%d()\n", n, n)
		fmt.Fprintf(&mainWant, "case %d\nf %d\n", n, n)
	}
	body.WriteString("}\n")
	return decls.String() + body.String(), pkgWant.String() + mainWant.String(), names
}

// TestOperandsEvaluated runs every form in every position on both
// backends at -O0 and -O2 and holds each to the SPEC's output: an
// operand the expression does not need for its value runs all the
// same, once, unless the form's rule says it does not (a short circuit,
// an `or` whose left side is Some).
func TestOperandsEvaluated(t *testing.T) {
	// probe, do not merge: an edited light test (quick-tier times for #1864).
	needCC(t)
	t.Parallel()
	src, want, names := operandsProgram(nil)
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "operands.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v\n%s", errs, src)
	}
	check := func(t *testing.T, bin string) {
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, out)
		}
		if got := string(out); got != want {
			for _, d := range operandDiffs(want, got) {
				t.Errorf("case %d, %s: want %q, got %q", d.n, names[d.n], d.want, d.got)
			}
			if !t.Failed() {
				t.Errorf("output differs:\nwant:\n%s\ngot:\n%s", want, got)
			}
		}
	}
	for _, level := range []string{"-O0", "-O2"} {
		t.Run("c"+level, func(t *testing.T) {
			t.Parallel()
			c, err := Generate(info)
			if err != nil {
				t.Fatal(err)
			}
			check(t, compileCAt(t, []string{level}, c))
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
			check(t, compileLLVMAt(t, level, nil, c, ll))
		})
	}
}

type operandDiff struct {
	n         int
	want, got string
}

// operandDiffs splits two outputs into the start-up part (case 0) and
// each case's part, under its header, and returns the parts that differ.
func operandDiffs(want, got string) []operandDiff {
	split := func(s string) map[int]string {
		parts := map[int]string{}
		cur := 0
		for _, l := range strings.Split(strings.TrimSuffix(s, "\n"), "\n") {
			var n int
			if _, err := fmt.Sscanf(l, "case %d", &n); err == nil && strings.HasPrefix(l, "case ") {
				cur = n
				continue
			}
			parts[cur] += l + "\n"
		}
		return parts
	}
	w, g := split(want), split(got)
	var out []operandDiff
	seen := map[int]bool{}
	for _, m := range []map[int]string{w, g} {
		for n := range m {
			if seen[n] {
				continue
			}
			seen[n] = true
			if w[n] != g[n] {
				out = append(out, operandDiff{n, w[n], g[n]})
			}
		}
	}
	return out
}
