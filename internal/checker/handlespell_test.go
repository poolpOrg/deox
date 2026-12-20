package checker

import (
	"sort"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/parser"
)

// The .copy() deox fix writes after `weak x`'s x copies x alone: an
// operand that is no primary expression is put in parentheses first,
// or `weak *p` would become `*p.copy()` (#608 step 12, part 9c-2).
func TestPrimaryOperand(t *testing.T) {
	t.Parallel()
	src := "fn f() {\nlet a = x\nlet b = x.y\nlet c = x[0]\nlet d = f(x)\nlet e = (x)\nlet g = *p\nlet h = x as int\nlet i = a + b\n}\n"
	f, err := parser.ParseFile("p.dx", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"a": true, "b": true, "c": true, "d": true, "e": true, "g": false, "h": false, "i": false}
	seen := 0
	var stmts []ast.Stmt
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
			stmts = append(stmts, fd.Body.Stmts...)
		}
	}
	for _, s := range stmts {
		l, ok := s.(*ast.LetStmt)
		if !ok {
			continue
		}
		name := l.Pattern.(*ast.BindPat).Name
		if got := primary(l.Value); got != want[name] {
			t.Errorf("let %s: primary is %v, want %v", name, got, want[name])
		}
		seen++
	}
	if seen != len(want) {
		t.Errorf("read %d lets, want %d", seen, len(want))
	}
}

// One check's fixes, applied once, write what the refusals of `weak`
// mean for an immutable ref, a former `weak T`: weak x is x.copy() and
// w.upgrade() Some(w.copy()), with no move to be repaired by a later
// round of deox fix, and the refusal of weak x of a ref reports no "x
// was moved" beside it (#608 step 12, part 9c-2).
func TestWeakOfRefFixOnePass(t *testing.T) {
	t.Parallel()
	src := `struct Label {
    text: string
}

struct Holder {
    seen: Option[weak Label]
}

fn main() {
    let label = ref Label{ text: "x" }
    let h = Holder{ seen: Some(weak label) }
    let w: weak Label = weak label
    let t = match w.upgrade() {
        Some(l) => l.text
        None    => "gone"
    }
    println(f"{label.text} {t} {w.text} {h.seen.is_some()}")
}
`
	_, errs := Check(Config{StdRoot: stdRoot}, "main.dx", []byte(src))
	var edits []struct {
		off, end int
		new      string
	}
	for _, e := range errs {
		if strings.Contains(e.Msg, "was moved") {
			t.Errorf("an error beside the refusals: %s", e.Msg)
		}
		if e.Fix == nil {
			t.Errorf("a refusal with no fix: %s", e.Msg)
			continue
		}
		for _, ed := range e.Fix.Edits {
			edits = append(edits, struct {
				off, end int
				new      string
			}{ed.Off, ed.End, ed.New})
		}
	}
	if len(errs) != 5 {
		t.Errorf("got %d errors, want the 5 refusals: %v", len(errs), errs)
	}
	sort.SliceStable(edits, func(i, j int) bool { return edits[i].off > edits[j].off })
	got := src
	for _, ed := range edits {
		got = got[:ed.off] + ed.new + got[ed.end:]
	}
	for _, want := range []string{
		"seen: Option[ref Label]",
		"let h = Holder{ seen: Some(label.copy()) }",
		"let w: ref Label = label.copy()",
		"let t = match Some(w.copy()) {",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("one round of fixes wrote no %q:\n%s", want, got)
		}
	}
	if _, errs := Check(Config{StdRoot: stdRoot}, "main.dx", []byte(got)); len(errs) != 0 {
		t.Errorf("the fixed program has errors: %v\n%s", errs, got)
	}
}
