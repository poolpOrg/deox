package parser

import (
	"sort"
	"strings"
	"testing"
)

// weak is no keyword since #608 step 12's 9c-3B: weak T, weak mut T and
// weak x are refused, each with the edit deox fix makes, and read on as
// ref T, shared T and x; and a name weak stays a name, called, indexed,
// subtracted from and multiplied, declared and given as a type's
// parameter.
func TestWeakRefused(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{"fn f(n: weak Node) { }", "fn f(n: ref Node) { }"},
		{"fn f(n: weak mut Node) { }", "fn f(n: shared Node) { }"},
		{"fn f(n: Option[weak  mut Node]) { }", "fn f(n: Option[shared Node]) { }"},
		{"fn f() { let w = weak b }", "fn f() { let w = b.copy() }"},
		{"fn f() { let w = weak a.b }", "fn f() { let w = a.b.copy() }"},
		{"fn f() { let w = weak xs[0] }", "fn f() { let w = xs[0].copy() }"},
		{"fn f() { let w = weak g(x) }", "fn f() { let w = g(x).copy() }"},
		{"fn f() { let w = weak shared x }", "fn f() { let w = (shared x).copy() }"},
		{"fn f() { let w = Some(weak b) }", "fn f() { let w = Some(b.copy()) }"},
	} {
		_, err := ParseFile("t.dx", []byte(c.src))
		el, ok := err.(ErrorList)
		if !ok || len(el) != 1 || el[0].Fix == nil {
			t.Errorf("%q: want one refusal with a fix, got %v", c.src, err)
			continue
		}
		edits := el[0].Fix.Edits
		sort.SliceStable(edits, func(i, j int) bool { return edits[i].Off > edits[j].Off })
		got := c.src
		for _, e := range edits {
			got = got[:e.Off] + e.New + got[e.End:]
		}
		if got != c.want {
			t.Errorf("%q: the fix writes %q, want %q", c.src, got, c.want)
		}
		if _, err := ParseFile("t.dx", []byte(got)); err != nil {
			t.Errorf("%q: the fixed source does not parse: %v", got, err)
		}
	}
	for _, src := range []string{
		"fn f() { let weak = 1\n discard weak - 1\n discard weak }",
		"fn f() { discard weak(1) }",
		"fn f() { discard weak[0] }",
		"fn f() { discard !weak }",
		"fn f() { discard weak * p }",
		"struct S[weak] { weak: int\n other: Option[weak] }",
		"fn f(x: weak[int]) { }",
		"fn f(x: weak.Node) { }",
		"fn weak() { }",
		"fn f() { let a = n as weak * 2\n let b = n as weak ** 2 }",
		"fn f() { let weak = true\n if weak and true { } }",
	} {
		if _, err := ParseFile("t.dx", []byte(src)); err != nil && strings.Contains(err.Error(), "weak") {
			t.Errorf("%q: a name weak is refused: %v", src, err)
		}
	}
}
