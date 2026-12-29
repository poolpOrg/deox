package checker

import (
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/parser"
)

// The .copy() deox fix writes in w.upgrade()'s Some(w.copy()) copies w
// alone: an operand that is no primary expression is put in parentheses
// first, or *p.upgrade() would become Some(*p.copy()) (#608 step 12,
// part 9c-2).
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
