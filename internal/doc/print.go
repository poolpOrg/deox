package doc

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/format"
	"github.com/poolpOrg/deox/internal/token"
)

// printer writes one declaration as source, in the formatter's spelling,
// keeping apart the type names a reader may want to follow.
type printer struct {
	out     Decl
	imports map[string]string // local name -> import path, of the file
	tparams map[string]bool   // names that are type parameters here
	where   string            // the declaration, for problem reports
	problem func(format string, args ...any)
}

func (p *printer) text(s string) {
	if s == "" {
		return
	}
	if n := len(p.out); n > 0 && p.out[n-1].Name == "" {
		p.out[n-1].Text += s
		return
	}
	p.out = append(p.out, Piece{Text: s})
}

// docLines writes a member's doc comment above it, as in the source.
func (p *printer) docLines(doc string) {
	if doc == "" {
		return
	}
	for _, line := range strings.Split(doc, "\n") {
		if line == "" {
			p.text("    ///\n")
		} else {
			p.text("    /// " + line + "\n")
		}
	}
}

// hiddenAttrs say how a declaration is implemented or built, not how it
// is used.
var hiddenAttrs = map[string]bool{"builtin": true, "inline": true, "noinline": true, "cold": true, "test": true, "bench": true}

// attrs writes the attributes a caller cares about on a line of their
// own above the declaration.
func (p *printer) attrs(attrs []*ast.Attr) {
	var kept []string
	for _, a := range attrs {
		if hiddenAttrs[a.Name] {
			continue
		}
		s := "@" + a.Name
		if len(a.Args) > 0 {
			var args []string
			for _, x := range a.Args {
				text, ok := exprText(x)
				if !ok {
					p.problem("%s: an argument of @%s is not printed", p.where, a.Name)
				}
				args = append(args, text)
			}
			s += "(" + strings.Join(args, ", ") + ")"
		}
		kept = append(kept, s)
	}
	if len(kept) > 0 {
		p.text(strings.Join(kept, " ") + "\n")
	}
}

func (p *printer) value(d *ast.ValueDecl) {
	kw := "let "
	if d.Mutable {
		kw = "mut "
	} else if d.Const {
		kw = "const "
	}
	p.text(pub(d.Pub) + kw + d.Name)
	if d.Type != nil {
		p.text(": ")
		p.typ(d.Type)
	}
	if d.Value != nil {
		// A value that is not a short expression is implementation: it
		// is elided, which is a choice and not a failure to print.
		text, ok := exprText(d.Value)
		if !ok || len(text) > 80 {
			text = "..."
		}
		p.text(" = " + text)
	}
}

func (p *printer) funcSig(d *ast.FuncDecl, inInterface bool) {
	if !inInterface {
		p.text(pub(d.Pub))
	}
	if d.Extern != "" {
		p.text(fmt.Sprintf("extern %q ", d.Extern))
	}
	p.text("fn ")
	first := true
	sep := func() {
		if !first {
			p.text(", ")
		}
		first = false
	}
	bareMode := ""
	if d.Receiver != nil {
		if inInterface || d.Receiver.Type == nil {
			bareMode = d.Receiver.Mode.String()
		} else {
			p.text("(")
			p.param(d.Receiver)
			p.text(") ")
		}
	}
	if d.Owner != nil {
		p.typ(d.Owner)
		p.text(".")
	}
	p.text(d.Name)
	p.typeParams(d.TypeParams)
	p.text("(")
	if bareMode != "" {
		sep()
		p.text(bareMode)
	}
	for _, prm := range d.Params {
		sep()
		p.param(prm)
	}
	if d.Variadic {
		sep()
		p.text("...")
	}
	p.text(")")
	if d.Result != nil {
		p.text(" -> ")
		if d.ResultMut {
			p.text("mut ")
		}
		p.typ(d.Result)
		if d.From != "" {
			p.text(" from " + d.From)
		}
	}
	for i, c := range d.Where {
		if i == 0 {
			p.text(" where ")
		} else {
			p.text(", ")
		}
		p.typ(c.Left)
		if c.Equal != nil {
			p.text(" == ")
			p.typ(c.Equal)
		} else {
			p.text(": ")
			p.typeList(c.Bounds, " + ")
		}
	}
}

func (p *printer) param(prm *ast.Param) {
	if prm.Type == nil {
		p.text(prm.Name)
		return
	}
	if prm.Name != "" {
		p.text(prm.Name + ": ")
	}
	if prm.Mode != ast.Borrow {
		p.text(prm.Mode.String() + " ")
	}
	if prm.Variadic {
		p.text("..")
	}
	p.typ(prm.Type)
	if prm.Default != nil {
		// What a call that leaves the argument out passes: part of the
		// signature, unless it is long enough to be implementation.
		text, ok := exprText(prm.Default)
		if !ok {
			text = format.Expr(prm.Default)
		}
		if len(text) > 60 {
			text = "..."
		}
		p.text(" = " + text)
	}
}

func (p *printer) typeParams(tps []*ast.TypeParam) {
	if len(tps) == 0 {
		return
	}
	p.text("[")
	for i, tp := range tps {
		if i > 0 {
			p.text(", ")
		}
		p.text(tp.Name)
		if len(tp.Bounds) > 0 {
			p.text(": ")
			p.typeList(tp.Bounds, " + ")
		}
	}
	p.text("]")
}

func (p *printer) typeList(ts []ast.Type, sep string) {
	for i, t := range ts {
		if i > 0 {
			p.text(sep)
		}
		p.typ(t)
	}
}

func (p *printer) typ(t ast.Type) {
	switch t := t.(type) {
	case *ast.BoundSet:
		// fields[int | Encode + copyable]
		for i, alt := range t.Alts {
			if i > 0 {
				p.text(" | ")
			}
			p.typeList(alt, " + ")
		}
	case *ast.BoundParam:
		// List[E: Encode]
		p.text(t.Name + ": ")
		p.typeList(t.Bounds, " + ")
	case *ast.NamedType:
		name := strings.Join(t.Path, ".")
		switch {
		case len(t.Path) == 1 && !p.tparams[name]:
			p.out = append(p.out, Piece{Text: name, Name: name})
		case len(t.Path) == 2 && p.imports[t.Path[0]] != "" && !p.tparams[t.Path[0]]:
			p.out = append(p.out, Piece{Text: name, Pkg: p.imports[t.Path[0]], Name: t.Path[1]})
		default:
			p.text(name)
		}
		if len(t.Args) > 0 {
			p.text("[")
			p.typeList(t.Args, ", ")
			p.text("]")
		}
		if t.Unit != nil {
			p.text("[" + format.UnitExpr(t.Unit) + "]")
		}
	case *ast.ArrayType:
		text, ok := exprText(t.Len)
		if !ok {
			p.problem("%s: the length of an array type is not printed", p.where)
		}
		p.text("[" + text + "]")
		p.typ(t.Elem)
	case *ast.SliceType:
		p.text("[]")
		p.typ(t.Elem)
	case *ast.ConstType:
		p.text(t.Lit)
	case *ast.UnitArgType:
		p.text(format.UnitExpr(t.Unit))
	case *ast.TupleType:
		p.text("(")
		p.typeList(t.Elems, ", ")
		p.text(")")
	case *ast.RefType:
		if t.Shared {
			p.text("shared ")
			p.typ(t.Elem)
			break
		}
		p.text("ref ")
		if t.Mut {
			p.text("mut ")
		}
		p.typ(t.Elem)
	case *ast.WeakType:
		p.text("weak ")
		if t.Mut {
			p.text("mut ")
		}
		p.typ(t.Elem)
	case *ast.ChanType:
		p.text("chan ")
		p.typ(t.Elem)
	case *ast.OptionalType:
		p.typ(t.Elem)
		p.text("?")
	case *ast.BorrowType:
		// What an arena made, and (until #608 step 11's part 7) a
		// borrowed result written -> borrow T.
		p.text("borrow ")
		p.typ(t.Elem)
	case *ast.FallibleType:
		p.typ(t.Elem)
		p.text("!")
	case *ast.PtrType:
		p.text("*")
		if t.Mut {
			p.text("mut ")
		}
		p.typ(t.Elem)
	case *ast.FuncType:
		if t.Extern != "" {
			p.text(fmt.Sprintf("extern %q ", t.Extern))
		}
		p.text("fn(")
		for i, prm := range t.Params {
			if i > 0 {
				p.text(", ")
			}
			p.param(prm)
		}
		if t.Variadic {
			if len(t.Params) > 0 {
				p.text(", ")
			}
			p.text("...")
		}
		p.text(")")
		if t.Result != nil {
			p.text(" -> ")
			p.typ(t.Result)
		}
	default:
		p.problem("%s: a type of a kind this generator does not know (%T)", p.where, t)
		// Not a bare ?, which is T?'s suffix.
		p.text("<?>")
	}
}

// exprText prints the short expressions that appear in declarations: a
// constant's value, an array length, an attribute's argument. It reports
// false for anything longer, with "..." as the text.
func exprText(e ast.Expr) (string, bool) {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name, true
	case *ast.BasicLit:
		switch e.Kind {
		case token.STRING:
			return `"` + e.Lit + `"`, true
		case token.RAWSTRING:
			return `r"` + e.Lit + `"`, true
		case token.RUNE:
			return "'" + e.Lit + "'", true
		}
		return e.Lit, true
	case *ast.UnaryExpr:
		if x, ok := exprText(e.X); ok {
			return e.Op.String() + x, true
		}
	case *ast.BinaryExpr:
		x, okx := exprText(e.X)
		y, oky := exprText(e.Y)
		if okx && oky {
			return x + " " + e.Op.String() + " " + y, true
		}
	case *ast.ParenExpr:
		if x, ok := exprText(e.X); ok {
			return "(" + x + ")", true
		}
	case *ast.SelectorExpr:
		if x, ok := exprText(e.X); ok {
			return x + "." + e.Sel, true
		}
	case *ast.TypeExpr:
		p := &printer{tparams: map[string]bool{}, problem: func(string, ...any) {}}
		p.typ(e.T)
		return p.out.String(), true
	case *ast.CallExpr:
		fun, ok := exprText(e.Fun)
		if !ok {
			break
		}
		if e.As {
			v, ok := exprText(e.Args[0].Value)
			if !ok {
				return "...", false
			}
			if e.Downcast {
				return v + " as? " + fun, true
			}
			return v + " as " + fun, true
		}
		var args []string
		for _, a := range e.Args {
			v, ok := exprText(a.Value)
			if !ok {
				return "...", false
			}
			if a.Name != "" {
				v = a.Name + ": " + v
			}
			args = append(args, v)
		}
		return fun + "(" + strings.Join(args, ", ") + ")", true
	}
	return "...", false
}
