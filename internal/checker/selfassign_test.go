package checker

import (
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
)

// TestSelfAssignMove: in c = Link(next: Some(c)), the copy of c in the
// value assigned to c is a move, in a loop and with a use of c after
// it (#608 step 12, part 5): c is overwritten right after, so nothing
// reads the old value. Two copies of c in that value stay copies.
func TestSelfAssignMove(t *testing.T) {
	for _, tc := range []struct {
		src  string
		line int
		move bool
	}{
		{src: "enum Chain {\n    Link(n: int, next: Option[Chain])\n    End\n}\n\nfn main() {\n    let mut c = Chain.End\n    for i in 0..3 {\n        c = Chain.Link(n: i, next: Some(c))\n    }\n    if let Link(n, _) = c { println(f\"{n}\") }\n}\n", line: 9, move: true},
		{src: "fn main() {\n    let mut s = \"a\"\n    for _ in 0..3 {\n        s = f\"{s}{s.len()}\"\n    }\n    println(s)\n}\n", line: 4, move: false},
		{src: "struct P {\n    a: List[int]\n    b: List[int]\n}\n\nfn main() {\n    let mut l = [1]\n    for _ in 0..2 {\n        let p = P{ a: l, b: l }\n        l = p.a\n    }\n    println(f\"{l.len()}\")\n}\n", line: 9, move: false},
		// A read of c after the copy, in the same value: the copy stays.
		{src: "enum Chain {\n    Link(next: Option[Chain], n: int)\n    End\n}\n\nfn count(c: Chain) -> int => match c {\n    Link(next, _) => 1\n    End => 0\n}\n\nfn main() {\n    let mut c = Chain.End\n    for i in 0..3 {\n        c = Chain.Link(next: Some(c), n: count(c))\n    }\n    if let Link(_, n) = c { println(f\"{n}\") }\n}\n", line: 14, move: false},
	} {
		info, errs := Check(Config{StdRoot: stdRoot}, "self.dx", []byte(tc.src))
		if len(errs) > 0 {
			t.Fatalf("%v", errs)
		}
		copies, moves := 0, 0
		for e := range info.ValueCopies {
			if id, ok := e.(*ast.Ident); ok && e.Pos().Line == tc.line && (id.Name == "c" || id.Name == "l") {
				copies++
				if info.ValueMoves[e] {
					moves++
				}
			}
		}
		if tc.move && (copies != 1 || moves != 1) {
			t.Errorf("line %d: %d copies, %d of them moves; want the one copy a move:\n%s", tc.line, copies, moves, tc.src)
		}
		if !tc.move && moves != 0 {
			t.Errorf("line %d: %d moves, want none:\n%s", tc.line, moves, tc.src)
		}
	}
}

// TestSelfAssignSecret pins what the move rule relies on: a type that
// holds a secret is never a value, so v = wrap(v) of one records no value
// copy at all, and the rule never applies to it (cgen's
// selfassignsecret.dx runs it on both backends).
func TestSelfAssignSecret(t *testing.T) {
	src := "struct Key {\n    name: string\n    @secret\n    k: string\n}\n\nfn wrap(k: Key) -> Key => k\n\nfn main() {\n    let mut c = Key{ name: \"n\", k: f\"key-{1}\" }\n    for _ in 0..3 {\n        c = wrap(c)\n    }\n    println(c.name)\n}\n"
	info, errs := Check(Config{StdRoot: stdRoot}, "secret.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("%v", errs)
	}
	for e := range info.ValueCopies {
		if id, ok := e.(*ast.Ident); ok && id.Name == "c" {
			t.Errorf("c, which holds a secret, is a recorded value copy at line %d", e.Pos().Line)
		}
	}
}
