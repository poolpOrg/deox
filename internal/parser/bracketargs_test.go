package parser_test

import (
	"bufio"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/format"
	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/token"
)

// The table of what is written between the brackets after an
// expression (#2151): every type form, alone, in a tuple, nested, as an
// instance's argument and under a pointer, and every expression an index
// may hold, dereferences of every kind of operand among them, at every
// place such brackets stand. Each cell is a statement
// in a function, and its outcome is how the parser reads it: the
// arguments as a type, as an expression, or refused.
//
// testdata/bracketargs.golden holds the outcomes main's parser gave
// (DEOX_UPDATE_BRACKETARGS=1 writes it, at the merge base it was made
// from). A cell main accepted must read the same now; one main refused
// may be accepted now, which is the feature, and is logged. The front end
// in deox reads every cell as the Go parser does (tools/frontend).

const bracketGolden = "testdata/bracketargs.golden"

// bracketBases are the type forms.
var bracketBases = []string{
	"N", "G[int]", "pkg.N", "*N", "*mut N", "**N", "[]N", "[3]N", "[4]u8",
	"fn(int) -> N", "chan N", "ref N", "shared N", "N?",
}

// bracketTypes is each base alone, in a tuple, in a nested tuple, as an
// instance's argument, under a pointer, and optional.
func bracketTypes() []string {
	var out []string
	for _, b := range bracketBases {
		out = append(out, b, "(int, "+b+")", "((int, "+b+"), bool)", "G["+b+"]", "*"+b, "("+b+", int)?")
	}
	return out
}

// bracketValues are what an index may hold that a type argument might be
// taken for.
var bracketValues = []string{
	"i", "-i", "i + 1", "*p", "*p + 1", "**q", "*(p)", "*p.f",
	"(fn(x: int) -> int => x)(0)", "(fn(x) => x)(0)", "(fn() { })()",
	"f(1)", "g[int](1)", "v.m(1)", "xs.len() - 1",
	"(1, k)", "(1, *p)", "(*p, 2)", "((1, 2), 3)", "(1, (fn() => 2)())", "(1, [])",
	"[3]int{1, 2, 3}", "[1, 2][0]", "chan int()", "ref x", "shared N{ v: 1 }",
}

// bracketDerefs are dereferences of an element of a literal, of a
// parenthesised expression, of a call and of an index; each is a cell
// alone and inside a tuple.
var bracketDerefs = []string{
	"*[p][0]", "*[p, q][i]", "**[pp][0]", "*[2]*int{p, q}[0]", "*[]{p}[0]", "*[*int][p][0]",
	"*(p)", "*(xs[0])", "*(f(1))", "*(p) + 1",
	"*f(1)", "*v.m(1)", "*g[int](1)", "*(fn() => p)()",
	"*ps[0]", "*ps[i + 1]", "*m[k]", "**pps[0][1]",
}

func bracketValueArgs() []string {
	out := append([]string{}, bracketValues...)
	for _, d := range bracketDerefs {
		out = append(out, d, "(1, "+d+")", "("+d+", 2)")
	}
	return out
}

// bracketPlaces are the statements with the brackets, ARG where the
// argument goes.
var bracketPlaces = []string{
	"let x = f[ARG](y)",
	"let x = G[ARG]{}",
	"let x = v.m[ARG](y)",
	"let x = List[ARG].new()",
	"let x = xs[ARG]",
	"let x = xs[ARG..]",
	"let x = xs[..ARG]",
	"m[ARG] = 1",
}

func bracketCells() []string {
	var cells []string
	seen := map[string]bool{}
	args := append(bracketTypes(), bracketValueArgs()...)
	for _, place := range bracketPlaces {
		for _, a := range args {
			c := strings.Replace(place, "ARG", a, 1)
			if !seen[c] {
				seen[c] = true
				cells = append(cells, c)
			}
		}
	}
	return cells
}

// bracketSource is the file a cell is parsed in.
func bracketSource(cell string) string {
	return "fn f() {\n    " + cell + "\n}\n"
}

// bracketOutcome is how the parser reads a cell: "refused" and the first
// error, or each argument of the first brackets after an expression,
// "type" and the type it spells or "expr" and the expression.
func bracketOutcome(cell string) string {
	f, err := parser.ParseFile("cell.dx", []byte(bracketSource(cell)))
	if err != nil {
		msg := err.Error()
		if el, ok := err.(parser.ErrorList); ok && len(el) > 0 {
			msg = el[0].Msg
		}
		return "refused " + strings.Join(strings.Fields(msg), " ")
	}
	ix := firstIndex(reflect.ValueOf(f))
	if ix == nil {
		return "noindex " + strings.Join(strings.Fields(ast.Sprint(f.Decls)), " ")
	}
	var parts []string
	for _, a := range ix.Index {
		if r, ok := a.(*ast.RangeExpr); ok {
			parts = append(parts, "range("+argReading(r.Lo)+"; "+argReading(r.Hi)+")")
			continue
		}
		parts = append(parts, argReading(a))
	}
	return strings.Join(parts, " | ")
}

func argReading(e ast.Expr) string {
	if e == nil {
		return "none"
	}
	if t := spelledType(e); t != nil {
		return "type " + format.Expr(&ast.TypeExpr{T: t})
	}
	return "expr " + format.Expr(e)
}

// spelledType is the type an argument spells, whether the parser left it
// a type or an expression the checker reads as one, or nil.
func spelledType(e ast.Expr) ast.Type {
	switch e := e.(type) {
	case *ast.TypeExpr:
		return e.T
	case *ast.Ident:
		return &ast.NamedType{At: e.At, Path: []string{e.Name}}
	case *ast.SelectorExpr:
		if id, ok := e.X.(*ast.Ident); ok {
			return &ast.NamedType{At: id.At, Path: []string{id.Name, e.Sel}}
		}
	case *ast.IndexExpr:
		base, ok := spelledType(e.X).(*ast.NamedType)
		if !ok || len(base.Args) > 0 {
			return nil
		}
		n := &ast.NamedType{At: base.At, Path: base.Path}
		for _, a := range e.Index {
			if lit, ok := a.(*ast.BasicLit); ok && lit.Kind == token.INT {
				n.Args = append(n.Args, &ast.ConstType{At: lit.At, Lit: lit.Lit})
				continue
			}
			t := spelledType(a)
			if t == nil {
				return nil
			}
			n.Args = append(n.Args, t)
		}
		return n
	case *ast.TryExpr:
		if t := spelledType(e.X); t != nil {
			return &ast.OptionalType{Elem: t}
		}
	case *ast.ParenExpr:
		return spelledType(e.X)
	case *ast.TupleLit:
		tt := &ast.TupleType{At: e.At}
		for _, el := range e.Elems {
			t := spelledType(el)
			if t == nil {
				return nil
			}
			tt.Elems = append(tt.Elems, t)
		}
		return tt
	case *ast.UnaryExpr:
		if e.Op == token.MUL {
			if pe, ok := e.X.(*ast.ParenExpr); ok {
				// *(T) in an annotation is a pointer to a tuple of one.
				if t := spelledType(pe.X); t != nil {
					return &ast.PtrType{At: e.At, Elem: &ast.TupleType{At: pe.At, Elems: []ast.Type{t}}}
				}
				return nil
			}
			if t := spelledType(e.X); t != nil {
				return &ast.PtrType{At: e.At, Elem: t}
			}
		}
	case *ast.RefExpr:
		if t := spelledType(e.X); t != nil {
			return &ast.RefType{At: e.At, Mut: e.Mut, Shared: e.Shared, Elem: t}
		}
	case *ast.ChanExpr:
		if e.Cap == nil {
			return &ast.ChanType{At: e.At, Elem: e.Elem}
		}
	}
	return nil
}

// firstIndex is the first IndexExpr in v, outermost first.
func firstIndex(v reflect.Value) *ast.IndexExpr {
	switch v.Kind() {
	case reflect.Interface, reflect.Ptr:
		if v.IsNil() {
			return nil
		}
		if ix, ok := v.Interface().(*ast.IndexExpr); ok {
			return ix
		}
		return firstIndex(v.Elem())
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if !v.Type().Field(i).IsExported() {
				continue
			}
			if ix := firstIndex(v.Field(i)); ix != nil {
				return ix
			}
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			if ix := firstIndex(v.Index(i)); ix != nil {
				return ix
			}
		}
	}
	return nil
}

// TestBracketArgs: no cell main's parser accepted is refused or read
// otherwise now.
func TestBracketArgs(t *testing.T) {
	cells := bracketCells()
	if os.Getenv("DEOX_UPDATE_BRACKETARGS") != "" {
		var b strings.Builder
		for _, c := range cells {
			b.WriteString(c + "\t" + bracketOutcome(c) + "\n")
		}
		if err := os.WriteFile(bracketGolden, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	golden, err := os.Open(bracketGolden)
	if err != nil {
		t.Fatal(err)
	}
	defer golden.Close()
	want := map[string]string{}
	sc := bufio.NewScanner(golden)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		cell, outcome, ok := strings.Cut(sc.Text(), "\t")
		if !ok {
			t.Fatalf("%s: a line with no tab: %q", bracketGolden, sc.Text())
		}
		want[cell] = outcome
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if len(want) != len(cells) {
		t.Errorf("%s has %d cells, the table %d", bracketGolden, len(want), len(cells))
	}
	newly := 0
	for _, c := range cells {
		w, ok := want[c]
		if !ok {
			t.Errorf("%s: not in %s", c, bracketGolden)
			continue
		}
		got := bracketOutcome(c)
		switch {
		case got == w:
		case strings.HasPrefix(w, "refused ") && !strings.HasPrefix(got, "refused "):
			newly++
			t.Logf("newly accepted: %s\n\tmain: %s\n\tnow:  %s", c, w, got)
		case strings.HasPrefix(w, "refused ") && strings.HasPrefix(got, "refused "):
			// Refused both ways; the message may differ.
		default:
			t.Errorf("%s:\n\tmain: %s\n\tnow:  %s", c, w, got)
		}
	}
	t.Logf("%d cells, %d newly accepted", len(cells), newly)
}
