package checker

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

// branchFuncProgram is a program whose value at one position is form,
// with x and y in its branches. The functions and the struct are the
// ones the positions use.
func branchFuncProgram(form, x, y, pos string) string {
	var e string
	switch form {
	case "if":
		e = fmt.Sprintf("if c { %s } else { %s }", x, y)
	case "else-if":
		e = fmt.Sprintf("if c { %s } else if !c { %s } else { %s }", x, y, x)
	case "match":
		e = fmt.Sprintf("match c {\n        true => %s,\n        false => %s,\n    }", x, y)
	case "block":
		e = fmt.Sprintf("{\n        let k = 1\n        %s\n    }", x)
	}
	ret := "a"
	body := "    let c = true\n"
	switch pos {
	case "let":
		body += "    let f = " + e + "\n    println(f\"{f(1)}\")\n"
	case "typed let":
		body += "    let f: fn(int) -> int = " + e + "\n    println(f\"{f(1)}\")\n"
	case "argument":
		body += "    println(f\"{take(" + e + ")}\")\n"
	case "inferred argument":
		body += "    let f = same(" + e + ")\n    println(f\"{f(1)}\")\n"
	case "assignment":
		body += "    let mut f = a\n    f = " + e + "\n    println(f\"{f(1)}\")\n"
	case "field":
		body += "    let p = P{ f: " + e + " }\n    println(f\"{take(p.f)}\")\n"
	case "return":
		ret = e
		body += "    println(f\"{pick(c)(1)}\")\n"
	}
	return `fn a(x: int) -> int => x + 1

fn b(x: int) -> int => x * 2

fn g[T](x: T) -> T => x

struct P {
    f: fn(int) -> int
}

fn take(f: fn(int) -> int) -> int => f(1)

fn same[F](f: F) -> F => f

fn pick(c: bool) -> fn(int) -> int {
    return ` + ret + `
}

fn main() {
` + body + "}\n"
}

// branchFuncArms are the kinds of what a branch names: two functions,
// a closure beside a function, and a generic function, which is no
// value (expr.go's funcValue).
var branchFuncArms = []struct{ kind, x, y string }{
	{"functions", "a", "b"},
	{"closure and function", "fn(x: int) -> int => x", "a"},
	{"generic", "g", "a"},
}

var branchFuncForms = []string{"if", "else-if", "match", "block"}

var branchFuncPositions = []string{"let", "typed let", "argument", "inferred argument", "assignment", "field", "return"}

// TestBranchFunctionValues: a named function in a branch of an if or a
// match, or as a block's value, is a value as it is anywhere else
// (#2305): wherever the value goes, a let without a type among them,
// where before the branches' join called it a call that returns
// nothing. A generic function is no value, and says so once, in a
// branch as anywhere: before, a wanted type added "cannot use a value
// of type invalid". DEOX_BRANCH_TABLE=1 prints the whole table, row by
// row.
func TestBranchFunctionValues(t *testing.T) {
	const generic = "g is generic; wrap it in a closure to pass it"
	var rows []string
	for _, arm := range branchFuncArms {
		for _, form := range branchFuncForms {
			if form == "block" && arm.kind == "closure and function" {
				// A block has one value: the closure alone is the
				// closure row of another table.
				continue
			}
			for _, pos := range branchFuncPositions {
				src := branchFuncProgram(form, arm.x, arm.y, pos)
				_, errs := Check(Config{StdRoot: stdRoot}, "branch.dx", []byte(src))
				var got []string
				for _, e := range errs {
					got = append(got, e.Msg)
				}
				msg := strings.Join(got, " | ")
				want := ""
				if arm.kind == "generic" {
					want = generic
					if pos == "inferred argument" {
						// Nothing gives F a type, as for g alone.
						want = "cannot infer F for same; write same[...](...) | " + generic
					}
				}
				rows = append(rows, fmt.Sprintf("%-22s %-8s %-18s %s", arm.kind, form, pos, orOK(msg)))
				if msg != want {
					t.Errorf("%s, %s, %s:\n got %q\nwant %q\n%s", arm.kind, form, pos, msg, want, src)
				}
			}
		}
	}
	if os.Getenv("DEOX_BRANCH_TABLE") != "" {
		sort.Strings(rows)
		t.Logf("the table:\n%s", strings.Join(rows, "\n"))
	}
}

func orOK(msg string) string {
	if msg == "" {
		return "ok"
	}
	return msg
}

// TestBranchNonValues: a branch that is no value at all, a type, a
// package or a method named without its call, says what it is, at its
// own place (#2305). On main each was "this call returns nothing and
// cannot be used as a value in let", at the if.
func TestBranchNonValues(t *testing.T) {
	for _, c := range []struct{ e, want string }{
		{"if c { int } else { a }", "8:20: int is a type, not a value"},
		{"if c { a } else { task }", "8:31: task is a package, not a value"},
		{"if c { xs.len } else { a }", "8:22: len is a method: call it, xs.len()"},
		{"match c { true => a, false => int }", "8:43: int is a type, not a value"},
	} {
		src := "import \"task\"\n\nfn a(x: int) -> int => x\n\nfn main() {\n    let c = true\n    let xs = [1]\n    let f = " + c.e + "\n    println(f\"{xs.len()}\")\n}\n"
		_, errs := Check(Config{StdRoot: stdRoot}, "branch.dx", []byte(src))
		var got []string
		for _, e := range errs {
			got = append(got, e.Pos.String()+": "+e.Msg)
		}
		if strings.Join(got, "\n") != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.e, got, c.want)
		}
	}
}

// TestBranchPointerBuiltins: an if or a match whose branches name
// ffi.from_cstring, outside unsafe and inside it, meets #2298's rule
// (no pointer builtin is a function value, in unsafe or out) through
// the join's funcValue: each branch is refused once, at its place, in
// #2298's words.
func TestBranchPointerBuiltins(t *testing.T) {
	const msg = "ffi.from_cstring cannot be a function value: a value is called where no unsafe is seen; call ffi.from_cstring by name inside unsafe, or wrap that call in a closure (SPEC §11.19)"
	for _, c := range []struct {
		name, src string
		at        []string
	}{
		{"outside unsafe", "import \"ffi\"\n\nfn main() {\n    let c = true\n    let g = if c { ffi.from_cstring } else { ffi.from_cstring }\n    let m = match c {\n        true => ffi.from_cstring,\n        false => ffi.from_cstring,\n    }\n    discard g\n    discard m\n}\n", []string{"5:23", "5:49", "7:20", "8:21"}},
		{"inside unsafe", "import \"ffi\"\n\nfn main() {\n    let c = true\n    unsafe {\n        let g = if c { ffi.from_cstring } else { ffi.from_cstring }\n        let m = match c {\n            true => ffi.from_cstring,\n            false => ffi.from_cstring,\n        }\n        discard g\n        discard m\n    }\n}\n", []string{"6:27", "6:53", "8:24", "9:25"}},
	} {
		_, errs := Check(Config{StdRoot: stdRoot}, "arms.dx", []byte(c.src))
		var got, want []string
		for _, e := range errs {
			got = append(got, e.Pos.String()+": "+e.Msg)
		}
		for _, at := range c.at {
			want = append(want, at+": "+msg)
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, want)
		}
	}
}
