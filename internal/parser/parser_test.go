package parser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/aljunalang/internal/ast"
)

// TestExamples parses every example program; the examples are the
// SYNTAX.md listings and must parse cleanly.
func TestExamples(t *testing.T) {
	files, err := filepath.Glob("../../examples/*.aj")
	if err != nil || len(files) == 0 {
		t.Fatalf("no examples found: %v", err)
	}
	for _, name := range files {
		t.Run(filepath.Base(name), func(t *testing.T) {
			src, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			f, err := ParseFile(name, src)
			if err != nil {
				for _, e := range err.(ErrorList) {
					t.Errorf("%v", e)
				}
			}
			if f == nil || len(f.Decls) == 0 {
				t.Fatal("no declarations parsed")
			}
		})
	}
}

func parseOK(t *testing.T, src string) *ast.File {
	t.Helper()
	f, err := ParseFile("test.aj", []byte(src))
	if err != nil {
		t.Fatalf("parse error: %v\n%s", err, src)
	}
	return f
}

func dump(t *testing.T, src string) string {
	t.Helper()
	return ast.Sprint(parseOK(t, src))
}

func TestPrecedence(t *testing.T) {
	// a + b * c  ->  (+ a (* b c))
	s := dump(t, "let x = a + b * c")
	if !strings.Contains(s, "Op=+") {
		t.Fatalf("missing +: %s", s)
	}
	// The * must be nested under the + (appears after it).
	if strings.Index(s, "Op=+") > strings.Index(s, "Op=*") {
		t.Fatalf("wrong nesting: %s", s)
	}
	// Range binds looser than arithmetic: 0..n+1 is 0..(n+1).
	s = dump(t, "let r = 0..n+1")
	if strings.Index(s, "RangeExpr") > strings.Index(s, "Op=+") {
		t.Fatalf("range should be outermost: %s", s)
	}
	// or is lowest: a == b or c  is  (or (== a b) c)
	s = dump(t, "let v = a == b or c")
	if strings.Index(s, "OrExpr") > strings.Index(s, "Op===") {
		t.Fatalf("or should be outermost: %s", s)
	}
	// or is right-associative: a or b or c is (or a (or b c))
	f := parseOK(t, "let v = a or b or c")
	or := f.Decls[0].(*ast.ValueDecl).Value.(*ast.OrExpr)
	if _, ok := or.Fallback.(*ast.OrExpr); !ok {
		t.Fatalf("or should be right-associative: %s", ast.Sprint(or))
	}
}

func TestStructLitInHeader(t *testing.T) {
	// A struct literal may not start in an if header; the brace is the block.
	f := parseOK(t, "fn f() { if x == y { g() } }")
	fd := f.Decls[0].(*ast.FuncDecl)
	ifs := fd.Body.Stmts[0].(*ast.IfStmt)
	if _, ok := ifs.Cond.(*ast.BinaryExpr); !ok {
		t.Fatalf("cond should be binary: %s", ast.Sprint(ifs))
	}
	// But inside parentheses it is allowed.
	f = parseOK(t, "fn f() { if x == (Point{ x: 1 }) { g() } }")
	s := ast.Sprint(f)
	if !strings.Contains(s, "StructLit") {
		t.Fatalf("expected struct literal: %s", s)
	}
}

func TestOrFallbackForms(t *testing.T) {
	f := parseOK(t, `fn f() {
		let a = x or 1
		let b = y or return Err(e)
		let c = z or break
		let d = w or continue outer
		let e = v or panic("boom")
	}`)
	body := f.Decls[0].(*ast.FuncDecl).Body.Stmts
	want := []string{"BasicLit", "ControlExpr Kind=return", "ControlExpr Kind=break", "ControlExpr Kind=continue Label=\"outer\"", "CallExpr"}
	for i, w := range want {
		fb := body[i].(*ast.LetStmt).Value.(*ast.OrExpr).Fallback
		if s := ast.Sprint(fb); !strings.Contains(s, w) {
			t.Errorf("stmt %d: fallback %s, want %s", i, s, w)
		}
	}
}

func TestFString(t *testing.T) {
	f := parseOK(t, `let s = f"a {x} b {{c}} {y:08x} {g("q")}"`)
	fs := f.Decls[0].(*ast.ValueDecl).Value.(*ast.FString)
	if len(fs.Parts) != 6 {
		t.Fatalf("got %d parts: %s", len(fs.Parts), ast.Sprint(fs))
	}
	if fs.Parts[0].Text != "a " || fs.Parts[2].Text != " b {c} " || fs.Parts[3].Spec != "08x" {
		t.Fatalf("bad parts: %s", ast.Sprint(fs))
	}
	if _, ok := fs.Parts[5].X.(*ast.CallExpr); !ok {
		t.Fatalf("expected call in last part: %s", ast.Sprint(fs))
	}
}

func TestInterfaceReceiverMode(t *testing.T) {
	f := parseOK(t, "interface It { type Item\n fn next(inout) -> Option[Item] }")
	d := f.Decls[0].(*ast.InterfaceDecl)
	if len(d.AssocTypes) != 1 || d.AssocTypes[0] != "Item" {
		t.Fatalf("assoc types: %v", d.AssocTypes)
	}
	m := d.Methods[0]
	if m.Receiver == nil || m.Receiver.Mode != ast.Inout || len(m.Params) != 0 {
		t.Fatalf("receiver: %s", ast.Sprint(m))
	}
}

func TestErrorsAndRecovery(t *testing.T) {
	_, err := ParseFile("t.aj", []byte("fn f( {\n}\nfn g() { let }\nfn h() { }"))
	if err == nil {
		t.Fatal("expected errors")
	}
	errs := err.(ErrorList)
	if len(errs) < 2 {
		t.Fatalf("expected at least 2 errors, got %v", errs)
	}
	for _, e := range errs {
		if !strings.HasPrefix(e.Error(), "t.aj:") {
			t.Errorf("error without position: %v", e)
		}
	}
}

// An error inside an f-string's braces is reported where it is, and
// does not take the statement around it away; a keyword used as a name
// is said to be one.
func TestMessages(t *testing.T) {
	cases := []struct {
		src  string
		want string
	}{
		{"fn main() {\n    print(f\"{1 +}\")\n}", "t.aj:2:17: in f-string: expected expression"},
		{"fn main() {\n    let t = (1, 2)\n    print(f\"{t.1}\")\n}", "in f-string: expected identifier"},
		{"fn main() {\n    var borrow = 1\n}", "borrow is a keyword and cannot be used as a name"},
	}
	for _, tc := range cases {
		_, err := ParseFile("t.aj", []byte(tc.src))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: got %v, want an error containing %q", tc.src, err, tc.want)
		}
	}
}

func TestExtern(t *testing.T) {
	f := parseOK(t, `extern "c" fn write(fd: c_int, buf: *u8, n: size) -> c_ssize_t`)
	d := f.Decls[0].(*ast.FuncDecl)
	if d.Extern != "c" || d.Body != nil || len(d.Params) != 3 {
		t.Fatalf("extern: %s", ast.Sprint(d))
	}
}
