package parser

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
)

// TestExamples parses every example program: each is a real program
// and must parse cleanly.
func TestExamples(t *testing.T) {
	files, err := filepath.Glob("../../examples/*.dx")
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
	f, err := ParseFile("test.dx", []byte(src))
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

// ** binds tighter than * and looser than as and the prefix operators;
// where a type or an operand begins, it is two stars.
func TestPower(t *testing.T) {
	f := parseOK(t, "let x = 2 * y ** n as u64")
	mul := f.Decls[0].(*ast.ValueDecl).Value.(*ast.BinaryExpr)
	pow, ok := mul.Y.(*ast.BinaryExpr)
	if mul.Op != token.MUL || !ok || pow.Op != token.POW {
		t.Fatalf("2 * y ** n should be 2 * (y ** n): %s", ast.Sprint(mul))
	}
	if c, ok := pow.Y.(*ast.CallExpr); !ok || !c.As {
		t.Fatalf("the exponent should be n as u64: %s", ast.Sprint(pow))
	}
	f = parseOK(t, "let x = (-y) ** 2 + -(y ** 2)")
	add := f.Decls[0].(*ast.ValueDecl).Value.(*ast.BinaryExpr)
	if l, ok := add.X.(*ast.BinaryExpr); !ok || l.Op != token.POW {
		t.Fatalf("(-y) ** 2 is a power: %s", ast.Sprint(add))
	}
	f = parseOK(t, "fn f(pp: **mut int) -> int { return **pp * 2 }")
	fd := f.Decls[0].(*ast.FuncDecl)
	pt, ok := fd.Params[0].Type.(*ast.PtrType)
	if !ok || pt.Mut {
		t.Fatalf("**mut int should be *(*mut int): %s", ast.Sprint(fd.Params[0].Type))
	}
	if inner, ok := pt.Elem.(*ast.PtrType); !ok || !inner.Mut {
		t.Fatalf("**mut int should be *(*mut int): %s", ast.Sprint(pt))
	}
	s := dump(t, "fn f(pp: **int) -> int { return **pp * 2 }")
	if strings.Count(s, "Op=*") != 3 || strings.Contains(s, "Op=**") {
		t.Fatalf("**pp should be two dereferences: %s", s)
	}
	parseOK(t, "unit N = kg * m / s**2")
	parseOK(t, "fn f(a: f64[m**-2]) { }")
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

// for i, x in xs, Go's spelling, is read as the tuple pattern (i, x)
// with its comma kept, for the checker to say what deox writes (#1540).
func TestForComma(t *testing.T) {
	f := parseOK(t, "fn main() {\n    for i, x in xs => g(i, x)\n}")
	s := f.Decls[0].(*ast.FuncDecl).Body.Stmts[0].(*ast.ForStmt)
	tp, ok := s.Pattern.(*ast.TuplePat)
	if !ok || len(tp.Elems) != 2 || !s.Comma.IsValid() || s.Comma.Col != 10 {
		t.Fatalf("for i, x: %s", ast.Sprint(s))
	}
	if s := parseOK(t, "fn main() {\n    for (i, x) in xs => g(i, x)\n}").Decls[0].(*ast.FuncDecl).Body.Stmts[0].(*ast.ForStmt); s.Comma.IsValid() {
		t.Fatalf("for (i, x) has no comma of its own: %s", ast.Sprint(s))
	}
}

func TestInterfaceReceiverMode(t *testing.T) {
	f := parseOK(t, "interface It { type Item\n fn next(mut) -> Option[Item] }")
	d := f.Decls[0].(*ast.InterfaceDecl)
	if len(d.AssocTypes) != 1 || d.AssocTypes[0].Name != "Item" || len(d.AssocTypes[0].Bounds) != 0 {
		t.Fatalf("assoc types: %s", ast.Sprint(d))
	}
	// type Failure: Error + Formattable, a bound on an associated type
	// (#1441).
	bd := parseOK(t, "interface Sender { type Failure: Error + Formattable\n fn send() -> Result[int, Failure] }").Decls[0].(*ast.InterfaceDecl)
	if len(bd.AssocTypes) != 1 || bd.AssocTypes[0].Name != "Failure" || len(bd.AssocTypes[0].Bounds) != 2 {
		t.Fatalf("a bounded associated type: %s", ast.Sprint(bd))
	}
	m := d.Methods[0]
	if m.Receiver == nil || m.Receiver.Mode != ast.Mut || len(m.Params) != 0 {
		t.Fatalf("receiver: %s", ast.Sprint(m))
	}
}

// TestInterfaceMethodAttrs reads an attribute before an interface
// method, on its line or on the one above, as before a function: an
// effect of docs/effects.md is promised on the interface.
func TestInterfaceMethodAttrs(t *testing.T) {
	f := parseOK(t, "interface Filter {\n @noblock fn run(mut, buf: mut []f32)\n @nopanic\n fn reset(mut)\n fn name() -> string\n}")
	d := f.Decls[0].(*ast.InterfaceDecl)
	if len(d.Methods) != 3 {
		t.Fatalf("methods: %d", len(d.Methods))
	}
	for i, want := range []string{"noblock", "nopanic", ""} {
		m := d.Methods[i]
		got := ""
		if len(m.Attrs) == 1 {
			got = m.Attrs[0].Name
		}
		if got != want || len(m.Attrs) > 1 {
			t.Errorf("method %s: attributes %s, want %q", m.Name, ast.Sprint(m), want)
		}
	}
	if _, err := ParseFile("t.dx", []byte("interface It {\n @noblock type Item\n}")); err == nil {
		t.Error("an attribute before an associated type was accepted")
	}
}

func TestErrorsAndRecovery(t *testing.T) {
	src, err := os.ReadFile("testdata/errors/recovery.dx")
	if err != nil {
		t.Fatal(err)
	}
	_, err = ParseFile("t.dx", src)
	if err == nil {
		t.Fatal("expected errors")
	}
	errs := err.(ErrorList)
	if len(errs) < 2 {
		t.Fatalf("expected at least 2 errors, got %v", errs)
	}
	for _, e := range errs {
		if !strings.HasPrefix(e.Error(), "t.dx:") {
			t.Errorf("error without position: %v", e)
		}
	}
}

// TestMessages parses each testdata/errors/messageNN.dx, as the file
// t.dx, and checks that its errors hold the text of messageNN.want: an
// error inside an f-string's braces is reported where it is, and does
// not take the statement around it away; a keyword used as a name is
// said to be one; and the other refusals with their messages. The
// front end in deox is compared with this parser on the same files
// (tools/frontend/compare_test.go).
func TestMessages(t *testing.T) {
	files, err := filepath.Glob("testdata/errors/message*.dx")
	if err != nil || len(files) == 0 {
		t.Fatalf("no cases in testdata/errors: %v", err)
	}
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(strings.TrimSuffix(file, ".dx") + ".want")
		if err != nil {
			t.Fatal(err)
		}
		w := strings.TrimSuffix(string(want), "\n")
		_, perr := ParseFile("t.dx", src)
		if perr == nil || !strings.Contains(perr.Error(), w) {
			t.Errorf("%s: got %v, want an error containing %q", file, perr, w)
		}
	}
}

// x as T binds tighter than every binary operator and looser than a
// prefix one, chains left to right, and leaves as a name elsewhere.
func TestAs(t *testing.T) {
	conv := func(e ast.Expr) *ast.CallExpr {
		t.Helper()
		c, ok := e.(*ast.CallExpr)
		if !ok || !c.As {
			t.Fatalf("not a conversion: %s", ast.Sprint(e))
		}
		return c
	}
	value := func(src string) ast.Expr {
		t.Helper()
		return parseOK(t, src).Decls[0].(*ast.ValueDecl).Value
	}
	// a + b as f64 is a + (b as f64).
	b := value("let x = a + b as f64").(*ast.BinaryExpr)
	conv(b.Y)
	// -x as u8 converts -x.
	if _, ok := conv(value("let x = -n as u8")).Args[0].Value.(*ast.UnaryExpr); !ok {
		t.Fatal("-n as u8 should convert -n")
	}
	// xs.len() as int - 1 is (xs.len() as int) - 1.
	b = value("let x = xs.len() as int - 1").(*ast.BinaryExpr)
	conv(b.X)
	// x as u8 as int is (x as u8) as int.
	outer := conv(value("let x = n as u8 as int"))
	conv(outer.Args[0].Value)
	// A qualified, a generic and a tuple type.
	for _, src := range []string{"let x = n as time.Duration", "let x = p as (int, string)", "let x = q as [4]u8"} {
		conv(value(src))
	}
}

// in, as, with and where are reserved (#901): each is refused as a name
// with the message every keyword gets, and each still does its work.
func TestReservedWords(t *testing.T) {
	for src, word := range map[string]string{
		"fn f() {\n    for in in 0..3 { }\n}":                "in",
		"fn f(as: int) { }":                                  "as",
		"fn f() {\n    let with = 1\n}":                      "with",
		"fn f(where: int) { }":                               "where",
		"struct S {\n    in: int\n}":                         "in",
		"fn f() -> int {\n    return as\n}":                  "as",
		"fn f(s: S) -> int => s.with":                        "with",
		"fn f() {\n    g(where: 1)\n}":                       "where",
		"fn f() {\n    where:\n    loop { }\n}":              "where",
		"fn f() {\n    match x {\n        as => 1\n    }\n}": "as",
	} {
		want := word + " is a keyword and cannot be used as a name; pick another"
		_, err := ParseFile("test.dx", []byte(src))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: want %q, got %v", src, want, err)
		}
	}
	parseOK(t, "fn f[T](xs: List[T]) -> int where T: ordered {\n    with a = arena.new() {\n        for x in xs { g(x as int) }\n    }\n    return 0\n}")
	// A build condition's with("name"), and an asm operand's in(reg).
	parseOK(t, "@build(os == \"linux\" && with(\"blas\"))\nfn f() { }")
	parseOK(t, "fn f(a: u64) {\n    unsafe {\n        asm {\n            amd64 {\n                \"nop\"\n                in(reg) a\n                d = in(reg) a\n            }\n        }\n    }\n}")
}

// TestArrowBodies: an if, an else, a for and a while take `=> stmt`, the
// block of that one statement (#900).
func TestArrowBodies(t *testing.T) {
	body := func(src string) []ast.Stmt {
		t.Helper()
		return parseOK(t, "fn f() {\n"+src+"\n}").Decls[0].(*ast.FuncDecl).Body.Stmts
	}
	arrow := func(b *ast.Block) ast.Stmt {
		t.Helper()
		if b == nil || !b.Arrow || len(b.Stmts) != 1 {
			t.Fatalf("not a => body of one statement: %s", ast.Sprint(b))
		}
		return b.Stmts[0]
	}
	if _, ok := arrow(body("for x in xs => total += x")[0].(*ast.ForStmt).Body).(*ast.AssignStmt); !ok {
		t.Error("for: the body should be the assignment")
	}
	if _, ok := arrow(body("while n > 0 => n -= 1")[0].(*ast.WhileStmt).Body).(*ast.AssignStmt); !ok {
		t.Error("while: the body should be the assignment")
	}
	if _, ok := arrow(body("while let Some(v) = <-ch => out <- v")[0].(*ast.WhileStmt).Body).(*ast.SendStmt); !ok {
		t.Error("while let: the body should be the send")
	}
	// if, else if and else, the else on a line of its own too.
	for _, src := range []string{"if a => f() else if b => g() else => h()", "if a => f()\nelse if b => g()\nelse => h()"} {
		s := body(src)[0].(*ast.IfStmt)
		arrow(s.Then)
		elif := s.Else.(*ast.IfStmt)
		arrow(elif.Then)
		arrow(elif.Else.(*ast.Block))
	}
	// The two forms mix, and after =>, a { opens a block.
	s := body("if a { f() } else => g()")[0].(*ast.IfStmt)
	if s.Then.Arrow {
		t.Error("a braced branch is not a => body")
	}
	arrow(s.Else.(*ast.Block))
	if b := body("for x in xs => { f(x) }")[0].(*ast.ForStmt).Body; b.Arrow {
		t.Error("=> { ... } is the block")
	}
	// An else belongs to the nearest if (the user's decision, #900).
	outer := body("if a => if b => f() else => g()")[0].(*ast.IfStmt)
	inner, ok := arrow(outer.Then).(*ast.IfStmt)
	if !ok || outer.Else != nil || inner.Else == nil {
		t.Fatalf("the else should be the inner if's: %s", ast.Sprint(outer))
	}
	// Braces give it to the outer one.
	outer = body("if a { if b => f() } else => g()")[0].(*ast.IfStmt)
	inner, ok = outer.Then.Stmts[0].(*ast.IfStmt)
	if !ok || outer.Else == nil || inner.Else != nil {
		t.Fatalf("the else should be the outer if's: %s", ast.Sprint(outer))
	}
	// And so through a loop between the two.
	outer = body("if a => for x in xs => if b => f() else => g()")[0].(*ast.IfStmt)
	if outer.Else != nil {
		t.Fatalf("the else should be the innermost if's: %s", ast.Sprint(outer))
	}
	// A guard is not a body: p if c => x is an arm with a guard, and an
	// arm's body may be an if written with =>.
	m := body("match v {\n    n if n > 0 => if n > 9 => big() else => small()\n    _ => none()\n}")[0].(*ast.ExprStmt).X.(*ast.MatchExpr)
	if len(m.Arms) != 2 || m.Arms[0].Guard == nil {
		t.Fatalf("match: %s", ast.Sprint(m))
	}
	if _, ok := m.Arms[0].Body.(*ast.IfExpr); !ok {
		t.Fatalf("the arm's body should be the if: %s", ast.Sprint(m.Arms[0].Body))
	}
	// As a value, and with a closure as the statement: the closure's
	// body ends at the else.
	v := body("let v = if c => fn(x) => x * 2 else => fn(x) => x")[0].(*ast.LetStmt).Value.(*ast.IfExpr).If
	if _, ok := arrow(v.Then).(*ast.ExprStmt).X.(*ast.FuncLit); !ok || v.Else == nil {
		t.Fatalf("if as a value: %s", ast.Sprint(v))
	}
	// break, continue and return are what an arm takes.
	loop := body("for x in xs {\n    if x == 0 => continue\n    if x > 9 => break\n    if x == 5 => return\n}")[0].(*ast.ForStmt)
	for _, st := range loop.Body.Stmts {
		arrow(st.(*ast.IfStmt).Then)
	}
	// A loop is a statement too, and follows the => of a loop or an if:
	// a loop in a loop, an if in a loop, a loop in an if.
	nest := body("for x in xs => for y in ys => g(x, y)")[0].(*ast.ForStmt)
	in2, ok := arrow(nest.Body).(*ast.ForStmt)
	if !ok {
		t.Fatalf("a loop in a loop: %s", ast.Sprint(nest))
	}
	arrow(in2.Body)
	if _, ok := arrow(body("while a => if b => g()")[0].(*ast.WhileStmt).Body).(*ast.IfStmt); !ok {
		t.Error("an if in a loop should be the statement")
	}
	cond := body("if a => while b => g() else => loop { break }")[0].(*ast.IfStmt)
	if _, ok := arrow(cond.Then).(*ast.WhileStmt); !ok {
		t.Fatalf("a loop in an if: %s", ast.Sprint(cond))
	}
	if _, ok := arrow(cond.Else.(*ast.Block)).(*ast.LoopStmt); !ok {
		t.Fatalf("a loop in an else: %s", ast.Sprint(cond))
	}
	// A loop follows the => of a function, a method or a closure with no
	// result, and an arm's (#1466): the body is the block of the loop,
	// and the arm the bare block of it, a statement as an assignment is.
	file := func(src string) *ast.File {
		t.Helper()
		f, err := ParseFile("test.dx", []byte(src))
		if err != nil {
			t.Fatalf("%q: %v", src, err)
		}
		return f
	}
	fd := file("fn f() => for a in xs => for b in ys => g(a, b)").Decls[0].(*ast.FuncDecl)
	if st, ok := fd.ArrowBody(); !ok {
		t.Fatalf("a loop after a function's =>: %s", ast.Sprint(fd))
	} else if lp, ok := st.(*ast.ForStmt); !ok {
		t.Fatalf("the body should be the loop: %s", ast.Sprint(st))
	} else if _, ok := arrow(lp.Body).(*ast.ForStmt); !ok {
		t.Fatalf("a loop in the loop: %s", ast.Sprint(lp))
	}
	md := file("fn (g: G) each() => while let Some(x) = g.next() => f(x)").Decls[0].(*ast.FuncDecl)
	if st, ok := md.ArrowBody(); !ok {
		t.Fatalf("a while let after a method's =>: %s", ast.Sprint(md))
	} else if _, ok := st.(*ast.WhileStmt); !ok {
		t.Fatalf("the method's body should be the while: %s", ast.Sprint(st))
	}
	lit := body("let each = fn(xs: []int) => for x in xs => f(x)")[0].(*ast.LetStmt).Value.(*ast.FuncLit)
	if lit.Expr != nil || lit.Body == nil {
		t.Fatalf("a closure's loop is its body's block: %s", ast.Sprint(lit))
	}
	if _, ok := arrow(lit.Body).(*ast.ForStmt); !ok {
		t.Fatalf("the closure's body should be the loop: %s", ast.Sprint(lit.Body))
	}
	m = body("match v {\n    0 => for x in xs => f(x)\n    _ => while a { g() }\n}")[0].(*ast.ExprStmt).X.(*ast.MatchExpr)
	for _, arm := range m.Arms {
		be, ok := arm.Body.(*ast.BlockExpr)
		if !ok || !be.Bare || len(be.Block.Stmts) != 1 {
			t.Fatalf("an arm's loop is the bare block of it: %s", ast.Sprint(arm.Body))
		}
	}
	// The dangling else stays where SYNTAX §8 puts it: with no if in
	// the loop, it is the if's after the function's =>.
	fd = file("fn f() => if a => for x in xs => x else => y").Decls[0].(*ast.FuncDecl)
	st, _ := fd.ArrowBody()
	if is, ok := st.(*ast.IfStmt); !ok || is.Else == nil {
		t.Fatalf("the else should be the if's: %s", ast.Sprint(fd))
	} else if _, ok := arrow(is.Then).(*ast.ForStmt); !ok {
		t.Fatalf("the if's body should be the loop: %s", ast.Sprint(is))
	}
	// And with an if in the loop, the innermost if's.
	fd = file("fn f() => if a => for x in xs => if b => x else => y").Decls[0].(*ast.FuncDecl)
	st, _ = fd.ArrowBody()
	if is, ok := st.(*ast.IfStmt); !ok || is.Else != nil {
		t.Fatalf("the else should be the innermost if's: %s", ast.Sprint(fd))
	}
	// Where a result is wanted, a loop does not follow =>; a loop is not
	// an expression, break carries no value, and nothing follows => on
	// the next line, nor a let.
	for src, want := range map[string]string{
		"fn f() -> int => for x in xs { }":                 "a loop does not follow the => of a function with a result",
		"fn (g: G) f() -> int => while a { }":              "a loop does not follow the => of a function with a result",
		"fn f() {\n    let g = fn() -> int => loop { }\n}": "a loop does not follow the => of a closure with a result",
		"fn f() {\n    let x = for x in xs { }\n}":         "a loop is not an expression",
		"fn f() {\n    g(while a { })\n}":                  "a loop is not an expression",
		"fn f() {\n    loop { break 1 }\n}":                "break carries no value",
		"fn f() {\n    if a =>\n}":                         "expected expression",
		"fn f() {\n    if a => let x = 1\n}":               "expected expression",
	} {
		_, err := ParseFile("test.dx", []byte(src))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: want %q, got %v", src, want, err)
		}
	}
}

// TestAsmFunc: a whole function in assembly, extern "c" fn f(...) asm
// { blocks } (docs/asm.md, #963): the blocks are the function's Asm,
// and it has no Body. What may precede asm is the checker's to say.
func TestAsmFunc(t *testing.T) {
	f := parseOK(t, "extern \"c\" fn ctx_switch(from: *mut Ctx, to: *Ctx) asm {\n    amd64 {\n        \"ret\"\n        clobber(\"rax\")\n        options(switches)\n    }\n    arm64 { \"ret\" }\n}\n\nextern \"interrupt\" fn entry() asm {\n    amd64 { \"iretq\" }\n}\n\nfn plain() asm {\n    amd64 { \"ret\" }\n}\n\nfn after() { }")
	if len(f.Decls) != 4 {
		t.Fatalf("%d declarations, want 4", len(f.Decls))
	}
	d := f.Decls[0].(*ast.FuncDecl)
	if d.Extern != "c" || d.Body != nil || d.Asm == nil || len(d.Asm.Blocks) != 2 || d.Asm.Blocks[0].Arch != "amd64" || len(d.Asm.Blocks[0].Items) != 3 || len(d.Params) != 2 {
		t.Fatalf("ctx_switch: %s", ast.Sprint(d))
	}
	if d = f.Decls[1].(*ast.FuncDecl); d.Extern != "interrupt" || d.Asm == nil || d.Body != nil {
		t.Fatalf("entry: %s", ast.Sprint(d))
	}
	// Without extern it parses, and the checker asks for the convention.
	if d = f.Decls[2].(*ast.FuncDecl); d.Extern != "" || d.Asm == nil {
		t.Fatalf("plain: %s", ast.Sprint(d))
	}
	if d = f.Decls[3].(*ast.FuncDecl); d.Asm != nil || d.Body == nil {
		t.Fatalf("after: %s", ast.Sprint(d))
	} // What a template names: a symbol and a constant, neither in a
	// register.
	f = parseOK(t, "extern \"c\" fn entry() asm {\n    amd64 {\n        \"call {h}\"\n        h = sym(on_timer)\n        n = const(8 * 5)\n    }\n}\n")
	items := f.Decls[0].(*ast.FuncDecl).Asm.Blocks[0].Items
	if len(items) != 3 {
		t.Fatalf("%d items, want 3", len(items))
	}
	for i, dir := range []string{"sym", "const"} {
		if it := items[i+1]; it.Kind != ast.AsmOperand || it.Dir != dir || it.Name == "" || it.X == nil || it.Reg != nil || it.Class != nil {
			t.Fatalf("item %d: %+v", i+1, it)
		}
	}
}

// TestRecoveryAdvances: an error at the top level whose token is one
// recovery stops at, a field named type after a dot, is reported once
// and the parser goes on; it used to report it until memory ran out.
func TestRecoveryAdvances(t *testing.T) {
	f, err := ParseFile("test.dx", []byte("if let Some(t) = x.type {\n}\nfn f() { }\n"))
	if err == nil || len(f.Decls) != 1 {
		t.Fatalf("want an error and the function after it, got %v and %d declarations", err, len(f.Decls))
	}
}

// A default, a variadic part and a spread argument (SYNTAX §5b).
func TestDefaultsAndVariadics(t *testing.T) {
	f := parseOK(t, "fn connect(addr: string, timeout: int = 30 * second, parts: ..string) { }\nfn main() {\n    connect(a, ..xs)\n    connect(a, parts: ..xs[1..])\n    connect(a, 1, b, c)\n}")
	d := f.Decls[0].(*ast.FuncDecl)
	if len(d.Params) != 3 || d.Params[0].Default != nil || d.Params[0].Variadic {
		t.Fatalf("parameters: %s", ast.Sprint(d))
	}
	if _, ok := d.Params[1].Default.(*ast.BinaryExpr); !ok || d.Params[1].Variadic {
		t.Errorf("timeout: want a default that is the product, got %s", ast.Sprint(d.Params[1]))
	}
	if p := d.Params[2]; !p.Variadic || p.Default != nil || p.Mode != ast.Borrow {
		t.Errorf("parts: want a variadic borrow, got %s", ast.Sprint(p))
	} else if nt, ok := p.Type.(*ast.NamedType); !ok || nt.Path[0] != "string" {
		t.Errorf("parts: the type written is the element's, got %s", ast.Sprint(p.Type))
	}
	body := f.Decls[1].(*ast.FuncDecl).Body.Stmts
	args := func(i int) []*ast.Arg { return body[i].(*ast.ExprStmt).X.(*ast.CallExpr).Args }
	if a := args(0); len(a) != 2 || a[0].Spread || !a[1].Spread || a[1].Name != "" {
		t.Errorf("connect(a, ..xs): %s", ast.Sprint(body[0]))
	} else if _, ok := a[1].Value.(*ast.Ident); !ok {
		t.Errorf("the spread value is xs, got %s", ast.Sprint(a[1].Value))
	}
	if a := args(1); len(a) != 2 || !a[1].Spread || a[1].Name != "parts" {
		t.Errorf("connect(a, parts: ..xs[1..]): %s", ast.Sprint(body[1]))
	} else if _, ok := a[1].Value.(*ast.IndexExpr); !ok {
		t.Errorf("the spread value is xs[1..], got %s", ast.Sprint(a[1].Value))
	}
	for _, a := range args(2) {
		if a.Spread {
			t.Errorf("connect(a, 1, b, c) spreads nothing: %s", ast.Sprint(body[2]))
		}
	}
}

func TestExtern(t *testing.T) {
	f := parseOK(t, `extern "c" fn write(fd: c_int, buf: *u8, n: int) -> c_ssize_t`)
	d := f.Decls[0].(*ast.FuncDecl)
	if d.Extern != "c" || d.Body != nil || len(d.Params) != 3 {
		t.Fatalf("extern: %s", ast.Sprint(d))
	}
}

// A node named by its first token starts at that token, not at the one
// after it: a parameter, a type parameter, a variant, a field of a
// literal or of a pattern, a with binding, a match arm.
func TestNamePositions(t *testing.T) {
	src := `enum E[T] {
    Some(v: T)
    None
}

fn f[U](a: int, b: U) -> int {
    let p = P{ x: a }
    with w = open() {
        let g = fn(q: int) => q
    }
    return match p {
        P{ x: 0 } => 0
        other => 1
    }
}
`
	f := parseOK(t, src)
	col := func(line int, text string) token.Pos {
		lines := strings.Split(src, "\n")
		i := strings.Index(lines[line-1], text)
		if i < 0 {
			t.Fatalf("line %d has no %q", line, text)
		}
		return token.Pos{Line: line, Col: i + 1}
	}
	same := func(what string, got, want token.Pos) {
		t.Helper()
		if got.Line != want.Line || got.Col != want.Col {
			t.Errorf("%s is at %s, want %s", what, got, want)
		}
	}
	e := f.Decls[0].(*ast.EnumDecl)
	same("the type parameter T", e.TypeParams[0].At, col(1, "T"))
	same("the variant Some", e.Variants[0].At, col(2, "Some"))
	same("the variant None", e.Variants[1].At, col(3, "None"))
	fn := f.Decls[1].(*ast.FuncDecl)
	same("the type parameter U", fn.TypeParams[0].At, col(6, "U"))
	same("the parameter a", fn.Params[0].At, col(6, "a: int"))
	same("the parameter b", fn.Params[1].At, col(6, "b: U"))
	lit := fn.Body.Stmts[0].(*ast.LetStmt).Value.(*ast.StructLit)
	same("the field x of the literal", lit.Fields[0].At, col(7, "x: a"))
	with := fn.Body.Stmts[1].(*ast.WithStmt)
	same("the with binding w", with.Bindings[0].At, col(8, "w ="))
	closure := with.Body.Stmts[0].(*ast.LetStmt).Value.(*ast.FuncLit)
	same("the closure parameter q", closure.Params[0].At, col(9, "q: int"))
	m := fn.Body.Stmts[2].(*ast.ReturnStmt).Value.(*ast.MatchExpr)
	same("the first arm", m.Arms[0].At, col(12, "P{"))
	same("the field x of the pattern", m.Arms[0].Pattern.(*ast.StructPat).Fields[0].At, col(12, "x: 0"))
	same("the second arm", m.Arms[1].At, col(13, "other"))
}

// A bracketed list may end `elem NEWLINE closer`, with or without a
// trailing comma, in every kind of list alike.
func TestNewlineBeforeCloser(t *testing.T) {
	for _, src := range []string{
		"let xs = [\n    1,\n    2\n]",
		"let xs = [\n    1,\n    2,\n]",
		"let t = (\n    1,\n    \"two\"\n)",
		"let p = P{\n    x: 1,\n    y: 2\n}",
		"let v = f(\n    1,\n    2\n)",
		"let m: Map[\n    string,\n    int\n] = Map()",
		"let g = id[\n    int\n](1)",
		"fn add(\n    a: int,\n    b: int\n) -> int { return a + b }",
		"fn first[\n    T,\n    U\n](a: T, b: U) { }",
		"enum E {\n    A(\n        int,\n        int\n    )\n}",
		"type F = fn(\n    int,\n    int\n) -> (\n    int,\n    int\n)",
		"fn f() {\n    match e {\n        A(\n            a,\n            b\n        ) => a\n        (\n            c,\n            d\n        ) => c\n        P{\n            x,\n            y\n        } => x\n    }\n}",
		"let f = fn(\n    a: int,\n    b: int\n) => a + b",
		"let x = (\n    1 + 2\n)",
	} {
		parseOK(t, src)
	}
	// The list still needs its commas.
	if _, err := ParseFile("test.dx", []byte("let xs = [\n    1\n    2\n]")); err == nil {
		t.Error("elements on two lines without a comma parsed")
	}
}

// link, borrow, default and where are keywords only where the grammar
// wants them, and names anywhere else.
func TestContextualKeywords(t *testing.T) {
	f := parseOK(t, "link \"m\"\nfn link(borrow: int, default: int, from: int) -> borrow int from borrow where T: X { return link }")
	if _, ok := f.Decls[0].(*ast.LinkDecl); !ok {
		t.Fatalf("link \"m\" is not a link declaration: %s", ast.Sprint(f.Decls[0]))
	}
	d := f.Decls[1].(*ast.FuncDecl)
	if _, ok := d.Result.(*ast.BorrowType); d.Name != "link" || len(d.Params) != 3 || !ok || d.From != "borrow" || len(d.Where) != 1 {
		t.Fatalf("fn link: %s", ast.Sprint(d))
	}
	// Alone after the arrow, borrow is a type's name.
	d = parseOK(t, "fn f() -> borrow { }").Decls[0].(*ast.FuncDecl)
	if n, ok := d.Result.(*ast.NamedType); !ok || n.Path[0] != "borrow" {
		t.Fatalf("-> borrow: %s", ast.Sprint(d))
	}
	// -> mut E is index_mut's result (docs/operators.md).
	d = parseOK(t, "fn (m: mut M) index_mut(i: int) -> mut f64 { }").Decls[0].(*ast.FuncDecl)
	if !d.ResultMut || d.Result == nil {
		t.Fatalf("-> mut: %s", ast.Sprint(d))
	}
	// -> borrow T is the type borrow T, of the whole type after the
	// word: borrow f64? borrows an f64?.
	d = parseOK(t, "fn f() -> borrow f64? { }").Decls[0].(*ast.FuncDecl)
	if b, ok := d.Result.(*ast.BorrowType); !ok || d.ResultMut {
		t.Fatalf("-> borrow f64?: %s", ast.Sprint(d))
	} else if _, ok := b.Elem.(*ast.OptionalType); !ok {
		t.Fatalf("-> borrow f64?: the borrow is not of the f64?: %s", ast.Sprint(d))
	}
	// A select's `_ =>` arm is taken when nothing is ready; case and
	// default are names.
	d = parseOK(t, "fn f() {\n    let default = 1\n    let case = 2\n    select {\n        <-c => g(case)\n        _ => g(default)\n    }\n}").Decls[0].(*ast.FuncDecl)
	sel := d.Body.Stmts[2].(*ast.SelectStmt)
	if len(sel.Cases) != 2 || !sel.Cases[1].Default || len(sel.Cases[0].Body) != 1 {
		t.Fatalf("select: %s", ast.Sprint(sel))
	}
}

// type, struct, enum, interface and import are keywords only where a
// declaration begins, and names anywhere else.
func TestDeclarationWords(t *testing.T) {
	f := parseOK(t, "import \"os\"\nimport enum \"x/enum\"\npub type Kind = u8\nstruct Token {\n    type: Kind\n    pub interface: string\n}\n"+
		"interface Typed {\n    type Item\n    fn type() -> Kind\n}\nenum E { A, B }\n"+
		"fn (t: Token) type() -> Kind { return t.type }\n"+
		"fn import(type: Kind, struct: int) -> Token {\n    let enum = struct\n    for type in 0..enum { }\n    return Token{ type: type, interface: \"x\" }\n}")
	if len(f.Decls) != 8 {
		t.Fatalf("got %d declarations, want 8", len(f.Decls))
	}
	if d, ok := f.Decls[1].(*ast.ImportDecl); !ok || d.Alias != "enum" {
		t.Fatalf("import enum \"x/enum\": %s", ast.Sprint(f.Decls[1]))
	}
	if d, ok := f.Decls[2].(*ast.TypeDecl); !ok || d.Name != "Kind" || !d.Pub {
		t.Fatalf("pub type Kind: %s", ast.Sprint(f.Decls[2]))
	}
	st := f.Decls[3].(*ast.StructDecl)
	if len(st.Fields) != 2 || st.Fields[0].Name != "type" || st.Fields[1].Name != "interface" || !st.Fields[1].Pub {
		t.Fatalf("struct Token: %s", ast.Sprint(st))
	}
	in := f.Decls[4].(*ast.InterfaceDecl)
	if len(in.AssocTypes) != 1 || in.AssocTypes[0].Name != "Item" || len(in.Methods) != 1 || in.Methods[0].Name != "type" {
		t.Fatalf("interface Typed: %s", ast.Sprint(in))
	}
	if m := f.Decls[6].(*ast.FuncDecl); m.Name != "type" || m.Receiver == nil {
		t.Fatalf("method type: %s", ast.Sprint(m))
	}
	if fn := f.Decls[7].(*ast.FuncDecl); fn.Name != "import" || len(fn.Params) != 2 || fn.Params[0].Name != "type" || len(fn.Body.Stmts) != 3 {
		t.Fatalf("fn import: %s", ast.Sprint(fn))
	}
}

// t.0 selects a tuple's element. The lexer reads the 0.1 of t.0.1 as a
// float, which the parser takes apart into two positions.
func TestTupleIndex(t *testing.T) {
	sel := func(e ast.Expr) []string {
		var out []string
		for {
			s, ok := e.(*ast.SelectorExpr)
			if !ok {
				return append(out, e.(*ast.Ident).Name)
			}
			out = append(out, s.Sel)
			e = s.X
		}
	}
	for src, want := range map[string]string{
		"let x = t.0":       "0 t",
		"let x = t.12":      "12 t",
		"let x = t.0.1":     "1 0 t",
		"let x = t.1.0.2":   "2 0 1 t",
		"let x = t.0.1.2.3": "3 2 1 0 t",
		"let x = t.a.0.b":   "b 0 a t",
	} {
		got := strings.Join(sel(parseOK(t, src).Decls[0].(*ast.ValueDecl).Value), " ")
		if got != want {
			t.Errorf("%s: selectors %s, want %s", src, got, want)
		}
	}
	// The second position of t.0.1 is reported where it is.
	x := parseOK(t, "let x = t.0.1").Decls[0].(*ast.ValueDecl).Value.(*ast.SelectorExpr)
	if x.At.Col != 12 || x.X.(*ast.SelectorExpr).At.Col != 10 {
		t.Errorf("t.0.1: dots at columns %d and %d, want 10 and 12", x.X.(*ast.SelectorExpr).At.Col, x.At.Col)
	}
	parseOK(t, "fn f() {\n    t.0 = 1\n    g(&t.1, t.0.len(), f\"{t.1}\", t.0..3)\n}")
	for _, src := range []string{"let x = t.01", "let x = t.0x1", "let x = t.1e3", "let x = t.1_0", "let x = t.1.5e3"} {
		if _, err := ParseFile("t.dx", []byte(src)); err == nil || !strings.Contains(err.Error(), "a tuple's elements are t.0, t.1") {
			t.Errorf("%s: got %v, want the tuple position error", src, err)
		}
	}
}

// TestAsm parses each kind of line of an asm block (docs/asm.md).
func TestAsm(t *testing.T) {
	src := `fn f() {
    unsafe {
        asm {
            amd64 {
                "add {s}, {d}"
                "nop"
                s = inout(reg) sum
                d = in(reg) a + 1
                out("rax") lo
                lateout(reg) r.lo
                inout("rcx") b as u64 => spare
                out("r8") _
                clobber("r9", "r10")
                options(nomem, nostack)
            }
            arm64 { "yield" }
        }
    }
}
`
	f, err := ParseFile("t.dx", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	s := f.Decls[0].(*ast.FuncDecl).Body.Stmts[0].(*ast.UnsafeStmt).Body.Stmts[0].(*ast.AsmStmt)
	if len(s.Blocks) != 2 || s.Blocks[0].Arch != "amd64" || s.Blocks[1].Arch != "arm64" {
		t.Fatalf("blocks: %+v", s.Blocks)
	}
	var got []string
	for _, it := range s.Blocks[0].Items {
		switch it.Kind {
		case ast.AsmTemplate:
			got = append(got, "template "+it.Text.Lit)
		case ast.AsmClobber:
			var regs []string
			for _, r := range it.Regs {
				regs = append(regs, r.Lit)
			}
			got = append(got, "clobber "+strings.Join(regs, " "))
		case ast.AsmOptions:
			var opts []string
			for _, o := range it.Opts {
				opts = append(opts, o.Name)
			}
			got = append(got, "options "+strings.Join(opts, " "))
		case ast.AsmOperand:
			r := ""
			if it.Reg != nil {
				r = `"` + it.Reg.Lit + `"`
			} else {
				r = it.Class.Name
			}
			line := fmt.Sprintf("%s=%s(%s) %s", it.Name, it.Dir, r, asmExpr(it.X))
			if it.Out != nil {
				line += " => " + asmExpr(it.Out)
			}
			got = append(got, line)
		}
	}
	want := []string{
		"template add {s}, {d}",
		"template nop",
		"s=inout(reg) sum",
		"d=in(reg) *ast.BinaryExpr",
		`=out("rax") lo`,
		"=lateout(reg) *ast.SelectorExpr",
		`=inout("rcx") *ast.CallExpr => spare`,
		`=out("r8") _`,
		"clobber r9 r10",
		"options nomem nostack",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("items:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, bad := range []string{
		"fn f() { unsafe { asm { 7 { \"nop\" } } } }",
		"fn f() { unsafe { asm { amd64 { 7 } } } }",
		"fn f() { unsafe { asm { amd64 { out(7) x } } } }",
		"fn f() { unsafe { asm { amd64 { clobber(rax) } } } }",
	} {
		if _, err := ParseFile("t.dx", []byte(bad)); err == nil {
			t.Errorf("%s: parsed", bad)
		}
	}
}

// asmExpr is a name, or the kind of a longer expression.
func asmExpr(e ast.Expr) string {
	if id, ok := e.(*ast.Ident); ok {
		return id.Name
	}
	return fmt.Sprintf("%T", e)
}

// TestConstDecl: const opens a package-level value, with or without
// pub and attributes, and stays a name everywhere else; const mut is
// refused with the let mut that replaces it.
func TestConstDecl(t *testing.T) {
	f := parseOK(t, "const a: [2]u8 = f()\npub const b = 1\n@steps(10)\nconst c = g()\nfn const() { let const = 1 }")
	for i, want := range []struct {
		name string
		pub  bool
		n    int
	}{{"a", false, 0}, {"b", true, 0}, {"c", false, 1}} {
		d, ok := f.Decls[i].(*ast.ValueDecl)
		if !ok || !d.Const || d.Mutable || d.Name != want.name || d.Pub != want.pub || len(d.Attrs) != want.n {
			t.Errorf("declaration %d: got %#v", i, f.Decls[i])
		}
	}
	if d := parseOK(t, "let x = 1").Decls[0].(*ast.ValueDecl); d.Const {
		t.Error("a let is not a const")
	}
	_, err := ParseFile("t.dx", []byte("const mut x = 1"))
	errs, _ := err.(ErrorList)
	if len(errs) != 1 || !strings.Contains(errs[0].Msg, "declared with let mut") || errs[0].Fix == nil || errs[0].Fix.Edits[0].New != "let mut" {
		t.Fatalf("const mut: got %v", err)
	}
}

// TestNewcomerOneError: what another language's programmer writes in a
// first hour is one error for each place, with deox's spelling, and with the edit that
// makes it where there is one (testdata/errors/message31 to 42); the
// rest of the file parses on. And a name not, and, elif or func, used
// as deox reads it, is no error.
func TestNewcomerOneError(t *testing.T) {
	for i := 31; i <= 42; i++ {
		file := fmt.Sprintf("testdata/errors/message%d.dx", i)
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		_, perr := ParseFile("t.dx", src)
		errs, _ := perr.(ErrorList)
		want := 1
		if i == 36 {
			want = 3 // fn add(a int, b int) int: three places, each its edit
		}
		if len(errs) != want {
			t.Errorf("%s: %d errors, want %d: %v", file, len(errs), want, perr)
		}
	}
	fixed := map[int]string{31: "let x = 3", 32: "if a && a {", 33: "if !a {", 34: "if x == 1 {", 35: "fn add(a: int, b: int) -> int {", 37: "} else if x == 2 {", 38: "fn main() {"}
	for i, want := range fixed {
		file := fmt.Sprintf("testdata/errors/message%d.dx", i)
		src, _ := os.ReadFile(file)
		_, perr := ParseFile("t.dx", src)
		errs, _ := perr.(ErrorList)
		if len(errs) == 0 || errs[0].Fix == nil {
			t.Errorf("%s: no fix: %v", file, perr)
			continue
		}
		out := []byte(string(src))
		edits := errs[0].Fix.Edits
		for k := len(edits) - 1; k >= 0; k-- {
			e := edits[k]
			out = append(out[:e.Off:e.Off], append([]byte(e.New), out[e.End:]...)...)
		}
		if !strings.Contains(string(out), want) {
			t.Errorf("%s: fixed to\n%s\nwant a line %q", file, out, want)
		}
		if _, err := ParseFile("t.dx", out); err != nil {
			t.Errorf("%s: the fixed file does not parse: %v", file, err)
		}
	}
	for _, src := range []string{
		"fn main() {\n    let not = 1\n    let and = 2\n    println(f\"{not - 1} {and}\")\n}\n",
		"fn not(x: bool) -> bool => !x\n\nfn main() {\n    println(f\"{not(true)}\")\n}\n",
		"fn main() {\n    let elif = 1\n    let func = 2\n    println(f\"{elif + func}\")\n}\n",
		"fn main() {\n    for (a, b) in [(1, 2)] { println(f\"{a + b}\") }\n}\n",
		"fn main() {\n    let s = f\"{1}{{\"\n    println(s)\n}\n",
	} {
		if _, err := ParseFile("t.dx", []byte(src)); err != nil {
			t.Errorf("valid source refused: %v\n%s", err, src)
		}
	}
}

// TestSharedWord: shared is a keyword (#608 step 12, part 1). shared T
// and shared x are read as ref mut T and ref mut x, marked Shared; a
// kernel's group memory is group [N]T, and shared [N]T is a handle to an
// array, which the checker refuses in a kernel; a call x.shared(...) is refused with the edit
// to agree; and shared as a name gets every keyword's message.
func TestSharedWord(t *testing.T) {
	f, err := ParseFile("t.dx", []byte("fn f(h: shared Node) -> shared Node {\n    let n = shared Node{ v: 1 }\n    return n\n}\n@kernel(workgroup: 8) fn k(i: int, tile: group [8]u32) { }\n"))
	if err != nil {
		t.Fatal(err)
	}
	fd := f.Decls[0].(*ast.FuncDecl)
	rt, ok := fd.Params[0].Type.(*ast.RefType)
	if !ok || !rt.Mut || !rt.Shared {
		t.Errorf("shared Node: got %#v", fd.Params[0].Type)
	}
	if rt, ok := fd.Result.(*ast.RefType); !ok || !rt.Shared {
		t.Errorf("-> shared Node: got %#v", fd.Result)
	}
	let := fd.Body.Stmts[0].(*ast.LetStmt)
	if re, ok := let.Value.(*ast.RefExpr); !ok || !re.Mut || !re.Shared {
		t.Errorf("shared Node{...}: got %#v", let.Value)
	}
	k := f.Decls[1].(*ast.FuncDecl)
	if p := k.Params[1]; !p.Shared || p.Mode != ast.Mut {
		t.Errorf("tile: group [8]u32: Shared %v, mode %v", p.Shared, p.Mode)
	}
	for src, want := range map[string]string{
		"fn f() {\n    let s = x25519.shared(a, b)\n}\n": "x25519.agree(a, b)",
		"fn f(k: Key) {\n    discard k.shared(p)?\n}\n":  "k.agree(p)?",
	} {
		_, perr := ParseFile("t.dx", []byte(src))
		errs, _ := perr.(ErrorList)
		if len(errs) != 1 || errs[0].Fix == nil {
			t.Errorf("%q: want one error with a fix, got %v", src, perr)
			continue
		}
		e := errs[0].Fix.Edits[0]
		out := src[:e.Off] + e.New + src[e.End:]
		if !strings.Contains(out, want) {
			t.Errorf("%q: fixed to %q, want %q", src, out, want)
		}
		if _, err := ParseFile("t.dx", []byte(out)); err != nil {
			t.Errorf("%q: the fixed file does not parse: %v", src, err)
		}
	}
	// shared [N]T in a parameter is a handle to an array, in a kernel
	// too: the checker, which knows a kernel, refuses it there.
	for _, src := range []string{"fn keep(buf: shared [4]int) -> shared [4]int => buf", "@kernel(workgroup: 8) fn k(i: int, tile: shared [8]u32) { }"} {
		f, err := ParseFile("t.dx", []byte(src))
		if err != nil {
			t.Errorf("%q: %v", src, err)
			continue
		}
		prm := f.Decls[0].(*ast.FuncDecl).Params
		if rt, ok := prm[len(prm)-1].Type.(*ast.RefType); !ok || !rt.Shared || prm[len(prm)-1].Shared {
			t.Errorf("%q: the last parameter is %#v", src, prm[len(prm)-1])
		}
	}
	for _, src := range []string{"fn f() {\n    let shared = 1\n}", "fn shared() { }", "struct S {\n    shared: int\n}", "fn f(shared: int) { }"} {
		want := "shared is a keyword and cannot be used as a name; pick another"
		if _, err := ParseFile("t.dx", []byte(src)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: want %q, got %v", src, want, err)
		}
	}
}

// TestSelectDiscardArm: a select arm that receives and keeps nothing is
// written <-ch (SYNTAX §8); _ = <-ch, a name for nothing, is refused
// with the fix that takes `_ = ` out, and the arm is read as <-ch. A
// name, or a tuple pattern, still binds.
func TestSelectDiscardArm(t *testing.T) {
	for src, want := range map[string]string{
		"fn f() {\n    select {\n        _ = <-made => g()\n    }\n}\n":          "        <-made => g()",
		"fn f() {\n    select {\n        _ =  <-a.done() => { g() }\n    }\n}\n": "        <-a.done() => { g() }",
	} {
		f, perr := ParseFile("t.dx", []byte(src))
		errs, _ := perr.(ErrorList)
		if len(errs) != 1 || errs[0].Fix == nil || !strings.Contains(errs[0].Msg, "a select arm that keeps nothing it receives is written <-ch") {
			t.Errorf("%q: want one error with a fix, got %v", src, perr)
			continue
		}
		c := f.Decls[0].(*ast.FuncDecl).Body.Stmts[0].(*ast.SelectStmt).Cases[0]
		if c.Bind != nil || c.Recv == nil {
			t.Errorf("%q: read as %s, want a receive that binds nothing", src, ast.Sprint(c))
		}
		e := errs[0].Fix.Edits[0]
		out := src[:e.Off] + e.New + src[e.End:]
		if !strings.Contains(out, want) {
			t.Errorf("%q: fixed to %q, want %q", src, out, want)
		}
		if _, err := ParseFile("t.dx", []byte(out)); err != nil {
			t.Errorf("%q: the fixed file does not parse: %v", src, err)
		}
	}
	// `_ = x` with no receive is no such arm: the generic name = path
	// says what is wrong, and no fix to <-ch is offered.
	_, perr := ParseFile("t.dx", []byte("fn f() {\n    select {\n        _ = x => g()\n    }\n}\n"))
	if errs, _ := perr.(ErrorList); len(errs) == 0 || strings.Contains(errs[0].Msg, "keeps nothing") || errs[0].Fix != nil {
		t.Errorf("_ = x: want the generic error and no fix, got %v", perr)
	}
	for _, src := range []string{
		"fn f() {\n    select {\n        v = <-made => g(v)\n    }\n}\n",
		"fn f() {\n    select {\n        (a, _) = <-pairs => g(a)\n    }\n}\n",
		"fn f() {\n    select {\n        <-made => g()\n        _      => h()\n    }\n}\n",
	} {
		parseOK(t, src)
	}
}

// TestTypeConstRefused: a type has no constants (SPEC §3.1, #1508), so
// const Pt.ORIGIN = ... is refused saying what to write, a package
// constant or a function without parameters, and read as the package's
// constant so that nothing else is said.
func TestTypeConstRefused(t *testing.T) {
	src := "const Pt.ORIGIN: int = 0\n"
	f, perr := ParseFile("t.dx", []byte(src))
	errs, _ := perr.(ErrorList)
	if len(errs) != 1 || !strings.Contains(errs[0].Msg, "Pt.ORIGIN: a type has no constants (SPEC §3.1); a package-level constant, ORIGIN, or a function without parameters, fn Pt.origin(), says the same") {
		t.Fatalf("want one error naming the forms, got %v", perr)
	}
	if d, ok := f.Decls[0].(*ast.ValueDecl); !ok || d.Name != "ORIGIN" || !d.Const {
		t.Fatalf("read as %s", ast.Sprint(f.Decls[0]))
	}
	// A let says a value, not a constant.
	_, perr = ParseFile("t.dx", []byte("let mut Pt.count = 0\n"))
	if errs, _ := perr.(ErrorList); len(errs) != 1 || !strings.Contains(errs[0].Msg, "Pt.count: a type has no values of its own (SPEC §3.1); a package-level let, count, or a function without parameters, fn Pt.count(), says the same") {
		t.Fatalf("let: %v", perr)
	}
}

// TestTypeArgTypes: a type argument between the brackets after an
// expression, a literal's or a call's, reads as the type the same text
// is in an annotation (#2151): a tuple holding a handle, a pointer, a
// channel or a function type, a nested one, an array type. Where the
// text may be a value, in a tuple or as *T, the parser leaves the
// expression for the checker, and exprAsType reads it as the type. A
// key there stays a value: a dereference, an array literal, a closure.
func TestTypeArgTypes(t *testing.T) {
	for _, arg := range []string{
		"(int, string)",
		"(int, shared N)",
		"(int, ref N)",
		"(int, *int)",
		"(int, **u8)",
		"(int, *mut int)",
		"(int, chan int)",
		"(int, fn(int) -> int)",
		"(int, (bool, shared N))",
		"(int, shared N)?",
		"Option[(int, shared N)]",
		"[3]int",
		"[3](int, int)",
		"(int, [2]u8)",
		"(int, []int)",
		"fn(int) -> (int, shared N)",
		"*[4]u8",
		"**[2]u8",
		"*fn(int) -> int",
		"*shared N",
		"*(int, fn(int) -> int)",
		"*(int, []u8)",
		"(int, *[2]u8)",
		"(int, *fn(int) -> int)",
	} {
		ann := parseOK(t, "let x: G["+arg+"] = 0").Decls[0].(*ast.ValueDecl).Type.(*ast.NamedType).Args[0]
		want := ast.Sprint(ann)
		for _, src := range []string{"let x = G[" + arg + "]{}", "let x = f[" + arg + "](y)"} {
			v := parseOK(t, src).Decls[0].(*ast.ValueDecl).Value
			var ix *ast.IndexExpr
			switch v := v.(type) {
			case *ast.StructLit:
				ix, _ = v.Type.(*ast.IndexExpr)
			case *ast.CallExpr:
				ix, _ = v.Fun.(*ast.IndexExpr)
			}
			if ix == nil || len(ix.Index) != 1 {
				t.Errorf("%s: read as %s", src, ast.Sprint(v))
				continue
			}
			got := exprAsType(ix.Index[0])
			if got == nil {
				t.Errorf("%s: the argument is no type: %s", src, ast.Sprint(ix.Index[0]))
			} else if s := ast.Sprint(got); s != want {
				t.Errorf("%s: the argument reads as\n%s\nwant, as in an annotation,\n%s", src, s, want)
			}
		}
	}
	// A dereference stays one, in a tuple key or alone; so do an array
	// literal and a closure called there.
	for _, src := range []string{
		"let x = m[(1, k)]",
		"let x = m[(1, *p + 1)]",
		"let x = m[(*p, 2)]",
		"let x = xs[*p]",
		"let x = xs[**q]",
		"let x = xs[*(p)]",
		"let x = m[(1, *(p))]",
		"let x = m[([3]int{1, 2, 3}, 1)]",
		"let x = m[[2]u8{1, 2}]",
		"let x = m[([], 1)]",
		"let x = xs[(fn(i: int) -> int => i + 1)(0)]",
		"let x = m[(1, (fn() -> int { return 2 })())]",
	} {
		ix := parseOK(t, src).Decls[0].(*ast.ValueDecl).Value.(*ast.IndexExpr)
		var elems []ast.Expr
		if tl, ok := ix.Index[0].(*ast.TupleLit); ok {
			elems = tl.Elems
		} else {
			elems = ix.Index
		}
		for _, el := range elems {
			if _, ok := el.(*ast.TypeExpr); ok {
				t.Errorf("%s: the key reads as a type: %s", src, ast.Sprint(ix.Index[0]))
			}
		}
	}
}
