// Package format prints a parsed file back in the canonical style: four
// spaces of indentation, one space around binary operators, aligned
// match arrows, comments kept where they were, and blank lines between
// items kept (collapsed to one). A block that fitted on one line in the
// source and holds at most one statement stays on one line; a call or
// literal whose arguments started a new line keeps one per line.
package format

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"

	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/lexer"
	"github.com/poolpOrg/aljunalang/internal/parser"
	"github.com/poolpOrg/aljunalang/internal/token"
)

// Source formats the file src, named name in messages. A file that does
// not parse is returned unchanged with the parse error.
func Source(name string, src []byte) ([]byte, error) {
	f, comments, err := parser.ParseFileComments(name, src)
	if err != nil {
		return src, err
	}
	p := &printer{comments: comments}
	p.file(f)
	for p.ci < len(p.comments) {
		p.flushCommentsBefore(1 << 30)
	}
	out := p.buf.Bytes()
	out = bytes.TrimRight(out, "\n")
	if len(out) > 0 {
		out = append(out, '\n')
	}
	return out, nil
}

type printer struct {
	buf      bytes.Buffer
	indent   int
	comments []lexer.Comment
	ci       int
	lastLine int // the source line of the last item printed
}

const indentUnit = "    "

func (p *printer) pad() string { return strings.Repeat(indentUnit, p.indent) }

// line writes one line at the current indentation, with a trailing
// comment from source line end if there is one.
func (p *printer) line(text string, end int) {
	p.buf.WriteString(p.pad())
	p.buf.WriteString(text)
	if p.ci < len(p.comments) && p.comments[p.ci].Pos.Line == end {
		p.buf.WriteString("  ")
		p.buf.WriteString(p.comments[p.ci].Text)
		p.ci++
	}
	p.buf.WriteByte('\n')
	if end > p.lastLine {
		p.lastLine = end
	}
}

// flushCommentsBefore writes the comments that precede source line n,
// each on its own line, keeping a blank line before a comment that had
// one.
func (p *printer) flushCommentsBefore(n int) {
	for p.ci < len(p.comments) && p.comments[p.ci].Pos.Line < n {
		c := p.comments[p.ci]
		if p.lastLine > 0 && c.Pos.Line > p.lastLine+1 {
			p.buf.WriteByte('\n')
		}
		for i, l := range strings.Split(c.Text, "\n") {
			if i == 0 {
				p.buf.WriteString(p.pad())
			}
			p.buf.WriteString(strings.TrimRight(l, " \t\r"))
			p.buf.WriteByte('\n')
		}
		p.lastLine = c.Pos.Line + strings.Count(c.Text, "\n")
		p.ci++
	}
}

// item prints one line-level item (a declaration, a statement, a field):
// the comments before it, a blank line if the source had one, the text,
// and its trailing comment.
func (p *printer) item(start, end int, text string) {
	p.begin(start)
	p.line(text, end)
}

// begin starts an item at source line start: the comments before it and
// a blank line if the source had one. An item whose text holds blocks
// calls begin before building the text, so that comments inside the
// blocks are not pulled out in front of it.
func (p *printer) begin(start int) {
	p.flushCommentsBefore(start)
	if p.lastLine > 0 && start > p.lastLine+1 {
		p.buf.WriteByte('\n')
	}
}

// capture runs f with output redirected and returns what it wrote.
func (p *printer) capture(f func()) string {
	saved := p.buf
	p.buf = bytes.Buffer{}
	f()
	out := p.buf.String()
	p.buf = saved
	return out
}

// endLine is the last source line a node spans: the greatest position
// in its subtree, found by reflection so that no node kind is missed.
func endLine(n any) int {
	max := 0
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Interface, reflect.Ptr:
			if !v.IsNil() {
				walk(v.Elem())
			}
		case reflect.Struct:
			if v.Type() == reflect.TypeOf(token.Pos{}) {
				if l := int(v.FieldByName("Line").Int()); l > max {
					max = l
				}
				return
			}
			for i := 0; i < v.NumField(); i++ {
				walk(v.Field(i))
			}
		case reflect.Slice:
			for i := 0; i < v.Len(); i++ {
				walk(v.Index(i))
			}
		}
	}
	walk(reflect.ValueOf(n))
	return max
}

// ---------------------------------------------------------------------------
// Declarations

func (p *printer) file(f *ast.File) {
	for _, a := range f.Attrs {
		p.item(a.At.Line, endLine(a), p.attr(a))
	}
	for _, d := range f.Decls {
		p.decl(d)
	}
}

func (p *printer) attr(a *ast.Attr) string {
	s := "@" + a.Name
	if len(a.Args) > 0 {
		s += "(" + p.exprList(a.Args) + ")"
	}
	return s
}

// attrs prints the attributes that sat on lines of their own above a
// declaration at line declLine, grouped as they were, and returns the
// text of those that shared the declaration's line, to prefix it.
func (p *printer) attrs(attrs []*ast.Attr, declLine int) string {
	var inline []string
	for i := 0; i < len(attrs); {
		a := attrs[i]
		if a.At.Line == declLine {
			inline = append(inline, p.attr(a))
			i++
			continue
		}
		var group []string
		j := i
		for j < len(attrs) && attrs[j].At.Line == a.At.Line {
			group = append(group, p.attr(attrs[j]))
			j++
		}
		p.item(a.At.Line, a.At.Line, strings.Join(group, " "))
		i = j
	}
	if len(inline) == 0 {
		return ""
	}
	return strings.Join(inline, " ") + " "
}

// empty reports whether a body with no members and no comment inside
// can print as `{ }`.
func (p *printer) empty(members int, start, end int) bool {
	return members == 0 && !(p.ci < len(p.comments) && p.comments[p.ci].Pos.Line >= start && p.comments[p.ci].Pos.Line <= end)
}

func pub(b bool) string {
	if b {
		return "pub "
	}
	return ""
}

func (p *printer) decl(d ast.Decl) {
	switch d := d.(type) {
	case *ast.ImportDecl:
		s := "import "
		if d.Alias != "" {
			s += d.Alias + " "
		}
		p.item(d.At.Line, endLine(d), s+fmt.Sprintf("%q", d.Path))
	case *ast.LinkDecl:
		p.item(d.At.Line, endLine(d), fmt.Sprintf("link %q", d.Lib))
	case *ast.ValueDecl:
		pre := p.attrs(d.Attrs, d.At.Line)
		kw := "let"
		if d.Mutable {
			kw = "var"
		}
		s := pre + pub(d.Pub) + kw + " " + d.Name
		if d.Type != nil {
			s += ": " + p.typ(d.Type)
		}
		if d.Value != nil {
			s += " = " + p.expr(d.Value)
		}
		p.item(d.At.Line, endLine(d), s)
	case *ast.FuncDecl:
		pre := p.attrs(d.Attrs, d.At.Line)
		p.begin(d.At.Line)
		p.line(pre+p.funcDecl(d, false), endLine(d))
	case *ast.StructDecl:
		pre := p.attrs(d.Attrs, d.At.Line)
		p.begin(d.At.Line)
		s := pre + pub(d.Pub) + "struct " + d.Name + p.typeParams(d.TypeParams)
		if len(d.Implements) > 0 {
			s += " : " + p.typeList(d.Implements)
		}
		if p.empty(len(d.Fields), d.At.Line, endLine(d)) {
			p.line(s+" { }", endLine(d))
			return
		}
		body := p.capture(func() {
			p.indent++
			p.lastLine = d.At.Line
			for _, f := range d.Fields {
				p.item(f.At.Line, endLine(f), pub(f.Pub)+f.Name+": "+p.typ(f.Type))
			}
			p.flushCommentsBefore(endLine(d))
			p.indent--
		})
		p.line(s+" {\n"+body+p.pad()+"}", endLine(d))
	case *ast.EnumDecl:
		pre := p.attrs(d.Attrs, d.At.Line)
		p.begin(d.At.Line)
		s := pre + pub(d.Pub) + "enum " + d.Name + p.typeParams(d.TypeParams)
		if p.empty(len(d.Variants), d.At.Line, endLine(d)) {
			p.line(s+" { }", endLine(d))
			return
		}
		body := p.capture(func() {
			p.indent++
			p.lastLine = d.At.Line
			for _, v := range d.Variants {
				t := v.Name
				if len(v.Fields) > 0 {
					var fs []string
					for _, f := range v.Fields {
						if f.Name != "" {
							fs = append(fs, f.Name+": "+p.typ(f.Type))
						} else {
							fs = append(fs, p.typ(f.Type))
						}
					}
					t += "(" + strings.Join(fs, ", ") + ")"
				}
				p.item(v.At.Line, endLine(v), t)
			}
			p.flushCommentsBefore(endLine(d))
			p.indent--
		})
		p.line(s+" {\n"+body+p.pad()+"}", endLine(d))
	case *ast.InterfaceDecl:
		pre := p.attrs(d.Attrs, d.At.Line)
		p.begin(d.At.Line)
		s := pre + pub(d.Pub) + "interface " + d.Name + p.typeParams(d.TypeParams)
		if p.empty(len(d.AssocTypes)+len(d.Methods), d.At.Line, endLine(d)) {
			p.line(s+" { }", endLine(d))
			return
		}
		body := p.capture(func() {
			p.indent++
			p.lastLine = d.At.Line
			for _, a := range d.AssocTypes {
				p.item(d.At.Line+1, d.At.Line+1, "type "+a)
			}
			for _, m := range d.Methods {
				p.item(m.At.Line, endLine(m), p.funcDecl(m, true))
			}
			p.flushCommentsBefore(endLine(d))
			p.indent--
		})
		p.line(s+" {\n"+body+p.pad()+"}", endLine(d))
	case *ast.TypeDecl:
		pre := p.attrs(d.Attrs, d.At.Line)
		p.item(d.At.Line, endLine(d), pre+pub(d.Pub)+"type "+d.Name+p.typeParams(d.TypeParams)+" = "+p.typ(d.Type))
	}
}

func (p *printer) funcDecl(d *ast.FuncDecl, inInterface bool) string {
	var sb strings.Builder
	if !inInterface {
		sb.WriteString(pub(d.Pub))
	}
	if d.Extern != "" {
		fmt.Fprintf(&sb, "extern %q ", d.Extern)
	}
	sb.WriteString("fn ")
	var params []string
	if d.Receiver != nil {
		if inInterface || d.Receiver.Type == nil {
			params = append(params, d.Receiver.Mode.String())
		} else {
			fmt.Fprintf(&sb, "(%s) ", p.param(d.Receiver))
		}
	}
	sb.WriteString(d.Name)
	sb.WriteString(p.typeParams(d.TypeParams))
	for _, prm := range d.Params {
		params = append(params, p.param(prm))
	}
	if d.Variadic {
		params = append(params, "...")
	}
	sb.WriteString("(" + strings.Join(params, ", ") + ")")
	if d.Result != nil {
		sb.WriteString(" -> ")
		if d.ResultBorrow {
			sb.WriteString("borrow ")
		}
		sb.WriteString(p.typ(d.Result))
		if d.From != "" {
			sb.WriteString(" from " + d.From)
		}
	}
	if len(d.Where) > 0 {
		var cs []string
		for _, c := range d.Where {
			if c.Equal != nil {
				cs = append(cs, p.typ(c.Left)+" == "+p.typ(c.Equal))
			} else {
				cs = append(cs, p.typ(c.Left)+": "+p.boundList(c.Bounds))
			}
		}
		sb.WriteString(" where " + strings.Join(cs, ", "))
	}
	if d.Body != nil {
		sb.WriteString(" " + p.block(d.Body))
	}
	return sb.String()
}

func (p *printer) param(prm *ast.Param) string {
	mode := ""
	if prm.Mode != ast.Borrow {
		mode = prm.Mode.String() + " "
	}
	if prm.Type == nil {
		return prm.Name
	}
	if prm.Name == "" {
		return mode + p.typ(prm.Type)
	}
	return prm.Name + ": " + mode + p.typ(prm.Type)
}

func (p *printer) typeParams(tps []*ast.TypeParam) string {
	if len(tps) == 0 {
		return ""
	}
	var parts []string
	for _, tp := range tps {
		s := tp.Name
		if len(tp.Bounds) > 0 {
			s += ": " + p.boundList(tp.Bounds)
		}
		parts = append(parts, s)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func (p *printer) boundList(ts []ast.Type) string {
	var parts []string
	for _, t := range ts {
		parts = append(parts, p.typ(t))
	}
	return strings.Join(parts, " + ")
}

func (p *printer) typeList(ts []ast.Type) string {
	var parts []string
	for _, t := range ts {
		parts = append(parts, p.typ(t))
	}
	return strings.Join(parts, ", ")
}

// ---------------------------------------------------------------------------
// Types

func (p *printer) typ(t ast.Type) string {
	switch t := t.(type) {
	case *ast.NamedType:
		s := strings.Join(t.Path, ".")
		if len(t.Args) > 0 {
			s += "[" + p.typeList(t.Args) + "]"
		}
		return s
	case *ast.ArrayType:
		return "[" + p.expr(t.Len) + "]" + p.typ(t.Elem)
	case *ast.SliceType:
		return "[]" + p.typ(t.Elem)
	case *ast.TupleType:
		return "(" + p.typeList(t.Elems) + ")"
	case *ast.RefType:
		if t.Mut {
			return "ref mut " + p.typ(t.Elem)
		}
		return "ref " + p.typ(t.Elem)
	case *ast.WeakType:
		if t.Mut {
			return "weak mut " + p.typ(t.Elem)
		}
		return "weak " + p.typ(t.Elem)
	case *ast.ChanType:
		return "chan " + p.typ(t.Elem)
	case *ast.PtrType:
		if t.Mut {
			return "*mut " + p.typ(t.Elem)
		}
		return "*" + p.typ(t.Elem)
	case *ast.FuncType:
		var sb strings.Builder
		if t.Extern != "" {
			fmt.Fprintf(&sb, "extern %q ", t.Extern)
		}
		var params []string
		for _, prm := range t.Params {
			params = append(params, p.param(prm))
		}
		if t.Variadic {
			params = append(params, "...")
		}
		sb.WriteString("fn(" + strings.Join(params, ", ") + ")")
		if t.Result != nil {
			sb.WriteString(" -> " + p.typ(t.Result))
		}
		return sb.String()
	}
	return fmt.Sprintf("/* unknown type %T */", t)
}

// ---------------------------------------------------------------------------
// Patterns

func (p *printer) pattern(pt ast.Pattern) string {
	switch pt := pt.(type) {
	case *ast.WildcardPat:
		return "_"
	case *ast.BindPat:
		return pt.Name
	case *ast.LitPat:
		return p.litPat(pt)
	case *ast.RangePat:
		op := ".."
		if pt.Inclusive {
			op = "..="
		}
		return p.litPat(pt.Lo) + op + p.litPat(pt.Hi)
	case *ast.TuplePat:
		var parts []string
		for _, e := range pt.Elems {
			parts = append(parts, p.pattern(e))
		}
		return "(" + strings.Join(parts, ", ") + ")"
	case *ast.StructPat:
		var parts []string
		for _, f := range pt.Fields {
			if b, ok := f.Pat.(*ast.BindPat); ok && b.Name == f.Name {
				parts = append(parts, f.Name)
			} else {
				parts = append(parts, f.Name+": "+p.pattern(f.Pat))
			}
		}
		return strings.Join(pt.Path, ".") + "{ " + strings.Join(parts, ", ") + " }"
	case *ast.VariantPat:
		s := strings.Join(pt.Path, ".")
		if len(pt.Args) > 0 {
			var parts []string
			for _, a := range pt.Args {
				parts = append(parts, p.pattern(a))
			}
			s += "(" + strings.Join(parts, ", ") + ")"
		}
		return s
	case *ast.OrPat:
		var parts []string
		for _, a := range pt.Alts {
			parts = append(parts, p.pattern(a))
		}
		return strings.Join(parts, " | ")
	}
	return fmt.Sprintf("/* unknown pattern %T */", pt)
}

func (p *printer) litPat(l *ast.LitPat) string {
	s := p.lit(l.Lit)
	if l.Neg {
		return "-" + s
	}
	return s
}

// ---------------------------------------------------------------------------
// Statements and blocks

// block renders a block at the current indentation: on one line when it
// was on one line in the source and holds at most one statement, else
// one statement per line.
func (p *printer) block(b *ast.Block) string {
	if b.End.Line == b.At.Line && !p.commentInside(b) {
		if len(b.Stmts) == 0 {
			return "{ }"
		}
		var parts []string
		for _, s := range b.Stmts {
			parts = append(parts, p.stmt(s))
		}
		return "{ " + strings.Join(parts, "; ") + " }"
	}
	body := p.capture(func() {
		p.indent++
		p.lastLine = b.At.Line // the first statement follows the brace
		for _, s := range b.Stmts {
			p.stmtItem(s)
		}
		p.flushCommentsBefore(b.End.Line)
		p.indent--
	})
	return "{\n" + body + p.pad() + "}"
}

// commentInside reports whether a comment sits within the block's lines.
func (p *printer) commentInside(b *ast.Block) bool {
	return p.ci < len(p.comments) && p.comments[p.ci].Pos.Line >= b.At.Line && p.comments[p.ci].Pos.Line <= b.End.Line
}

func (p *printer) stmtItem(s ast.Stmt) {
	start := s.Pos().Line
	switch l := s.(type) {
	case *ast.ForStmt:
		if l.Label != "" {
			p.item(start, start, l.Label+":")
		}
	case *ast.WhileStmt:
		if l.Label != "" {
			p.item(start, start, l.Label+":")
		}
	case *ast.LoopStmt:
		if l.Label != "" {
			p.item(start, start, l.Label+":")
		}
	}
	p.begin(start)
	p.line(p.stmt(s), endLine(s))
}

func (p *printer) stmt(s ast.Stmt) string {
	switch s := s.(type) {
	case *ast.ExprStmt:
		return p.expr(s.X)
	case *ast.LetStmt:
		kw := "let"
		if s.Mutable {
			kw = "var"
		}
		out := kw + " " + p.pattern(s.Pattern)
		if s.Type != nil {
			out += ": " + p.typ(s.Type)
		}
		if s.Value != nil {
			out += " = " + p.expr(s.Value)
		}
		return out
	case *ast.AssignStmt:
		return p.expr(s.LHS) + " " + s.Op.String() + " " + p.expr(s.RHS)
	case *ast.SendStmt:
		return p.expr(s.Chan) + " <- " + p.expr(s.Value)
	case *ast.ReturnStmt:
		if s.Value != nil {
			return "return " + p.expr(s.Value)
		}
		return "return"
	case *ast.BreakStmt:
		if s.Label != "" {
			return "break " + s.Label
		}
		return "break"
	case *ast.ContinueStmt:
		if s.Label != "" {
			return "continue " + s.Label
		}
		return "continue"
	case *ast.IfStmt:
		return p.ifStmt(s)
	case *ast.ForStmt:
		return "for " + p.pattern(s.Pattern) + " in " + p.expr(s.Iter) + " " + p.block(s.Body)
	case *ast.WhileStmt:
		out := "while "
		if s.Let != nil {
			out += "let " + p.pattern(s.Let) + " = "
			if s.Own {
				out += "own "
			}
		}
		return out + p.expr(s.Cond) + " " + p.block(s.Body)
	case *ast.LoopStmt:
		return "loop " + p.block(s.Body)
	case *ast.DeferStmt:
		kw := "defer "
		if s.OnErr {
			kw = "errdefer "
		}
		return kw + p.stmt(s.Stmt)
	case *ast.DiscardStmt:
		return "discard " + p.expr(s.X)
	case *ast.SpawnStmt:
		return "spawn " + p.expr(s.Call)
	case *ast.WithStmt:
		var bs []string
		for _, b := range s.Bindings {
			bs = append(bs, b.Name+" = "+p.expr(b.Value))
		}
		return "with " + strings.Join(bs, ", ") + " " + p.block(s.Body)
	case *ast.UnsafeStmt:
		return "unsafe " + p.block(s.Body)
	case *ast.Block:
		return p.block(s)
	case *ast.SelectStmt:
		return p.selectStmt(s)
	}
	return fmt.Sprintf("/* unknown statement %T */", s)
}

func (p *printer) ifStmt(s *ast.IfStmt) string {
	out := "if "
	if s.Let != nil {
		out += "let " + p.pattern(s.Let) + " = "
		if s.Own {
			out += "own "
		}
	}
	out += p.expr(s.Cond) + " " + p.block(s.Then)
	// An else that began a new line in the source keeps its line.
	sep := " else "
	if s.Else != nil && s.Else.Pos().Line > s.Then.End.Line {
		sep = "\n" + p.pad() + "else "
	}
	switch el := s.Else.(type) {
	case *ast.IfStmt:
		out += sep + p.ifStmt(el)
	case *ast.Block:
		out += sep + p.block(el)
	}
	return out
}

func (p *printer) selectStmt(s *ast.SelectStmt) string {
	body := p.capture(func() {
		p.indent++
		p.lastLine = s.At.Line
		for _, c := range s.Cases {
			var head string
			switch {
			case c.Default:
				head = "default:"
			case c.Send != nil:
				head = "case " + p.expr(c.Send.Chan) + " <- " + p.expr(c.Send.Value) + ":"
			case c.Bind != nil:
				head = "case " + p.pattern(c.Bind) + " := <-" + p.expr(c.Recv) + ":"
			default:
				head = "case <-" + p.expr(c.Recv) + ":"
			}
			p.item(c.At.Line, c.At.Line, head)
			p.indent++
			for _, st := range c.Body {
				p.stmtItem(st)
			}
			p.indent--
		}
		p.flushCommentsBefore(endLine(s))
		p.indent--
	})
	return "select {\n" + body + p.pad() + "}"
}

// ---------------------------------------------------------------------------
// Expressions

func (p *printer) exprList(xs []ast.Expr) string {
	var parts []string
	for _, x := range xs {
		parts = append(parts, p.expr(x))
	}
	return strings.Join(parts, ", ")
}

func (p *printer) lit(l *ast.BasicLit) string {
	switch l.Kind {
	case token.STRING:
		return `"` + l.Lit + `"`
	case token.RAWSTRING:
		return `r"` + l.Lit + `"`
	case token.RUNE:
		return "'" + l.Lit + "'"
	}
	return l.Lit
}

func (p *printer) expr(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.BasicLit:
		return p.lit(e)
	case *ast.FString:
		var sb strings.Builder
		sb.WriteString(`f"`)
		for _, part := range e.Parts {
			if part.X == nil {
				sb.WriteString(strings.ReplaceAll(strings.ReplaceAll(part.Text, "{", "{{"), "}", "}}"))
				continue
			}
			sb.WriteString("{" + p.expr(part.X))
			if part.Spec != "" {
				sb.WriteString(":" + part.Spec)
			}
			sb.WriteString("}")
		}
		sb.WriteString(`"`)
		return sb.String()
	case *ast.UnaryExpr:
		return e.Op.String() + p.expr(e.X)
	case *ast.BinaryExpr:
		return p.expr(e.X) + " " + e.Op.String() + " " + p.expr(e.Y)
	case *ast.RangeExpr:
		op := ".."
		if e.Inclusive {
			op = "..="
		}
		s := ""
		if e.Lo != nil {
			s = p.expr(e.Lo)
		}
		s += op
		if e.Hi != nil {
			s += p.expr(e.Hi)
		}
		return s
	case *ast.CallExpr:
		return p.expr(e.Fun) + p.args(e)
	case *ast.IndexExpr:
		return p.expr(e.X) + "[" + p.exprList(e.Index) + "]"
	case *ast.SelectorExpr:
		return p.expr(e.X) + "." + e.Sel
	case *ast.StructLit:
		return p.expr(e.Type) + p.structFields(e)
	case *ast.TupleLit:
		if len(e.Elems) == 1 {
			return "(" + p.expr(e.Elems[0]) + ",)"
		}
		return "(" + p.exprList(e.Elems) + ")"
	case *ast.ArrayLit:
		if e.Type != nil {
			return p.typ(e.Type) + p.braced(e.At.Line, e.Elems, func(x ast.Expr) string { return p.expr(x) })
		}
		if len(e.Elems) > 0 && e.Elems[0].Pos().Line > e.At.Line {
			var sb strings.Builder
			sb.WriteString("[\n")
			p.indent++
			for _, x := range e.Elems {
				sb.WriteString(p.pad() + p.expr(x) + ",\n")
			}
			p.indent--
			sb.WriteString(p.pad() + "]")
			return sb.String()
		}
		return "[" + p.exprList(e.Elems) + "]"
	case *ast.ParenExpr:
		return "(" + p.expr(e.X) + ")"
	case *ast.FuncLit:
		var params []string
		for _, prm := range e.Params {
			params = append(params, p.param(prm))
		}
		s := "fn(" + strings.Join(params, ", ") + ")"
		if e.Result != nil {
			s += " -> " + p.typ(e.Result)
		}
		if e.Expr != nil {
			return s + " => " + p.expr(e.Expr)
		}
		return s + " " + p.block(e.Body)
	case *ast.IfExpr:
		return p.ifStmt(e.If)
	case *ast.MatchExpr:
		return p.matchExpr(e)
	case *ast.BlockExpr:
		return p.block(e.Block)
	case *ast.TryExpr:
		return p.expr(e.X) + "?"
	case *ast.OrExpr:
		return p.expr(e.X) + " or " + p.expr(e.Fallback)
	case *ast.ControlExpr:
		s := e.Kind.String()
		if e.Value != nil {
			s += " " + p.expr(e.Value)
		}
		if e.Label != "" {
			s += " " + e.Label
		}
		return s
	case *ast.RefExpr:
		if e.Mut {
			return "ref mut " + p.expr(e.X)
		}
		return "ref " + p.expr(e.X)
	case *ast.WeakExpr:
		return "weak " + p.expr(e.X)
	case *ast.ChanExpr:
		s := "chan " + p.typ(e.Elem) + "("
		if e.Cap != nil {
			s += p.expr(e.Cap)
		}
		return s + ")"
	case *ast.TypeExpr:
		return p.typ(e.T)
	}
	return fmt.Sprintf("/* unknown expression %T */", e)
}

// args renders a call's arguments: on one line, or one per line when the
// first argument started a new line in the source.
func (p *printer) args(c *ast.CallExpr) string {
	if len(c.Args) == 0 {
		return "()"
	}
	one := func(a *ast.Arg) string {
		if a.Name != "" {
			return a.Name + ": " + p.expr(a.Value)
		}
		return p.expr(a.Value)
	}
	if c.Args[0].At.Line == c.At.Line {
		var parts []string
		for _, a := range c.Args {
			parts = append(parts, one(a))
		}
		return "(" + strings.Join(parts, ", ") + ")"
	}
	var sb strings.Builder
	sb.WriteString("(\n")
	p.indent++
	for _, a := range c.Args {
		sb.WriteString(p.pad() + one(a) + ",\n")
	}
	p.indent--
	sb.WriteString(p.pad() + ")")
	return sb.String()
}

func (p *printer) structFields(e *ast.StructLit) string {
	if len(e.Fields) == 0 {
		return "{}"
	}
	one := func(f *ast.FieldInit) string { return f.Name + ": " + p.expr(f.Value) }
	if e.Fields[0].At.Line == e.At.Line {
		var parts []string
		for _, f := range e.Fields {
			parts = append(parts, one(f))
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	}
	var sb strings.Builder
	sb.WriteString("{\n")
	p.indent++
	for _, f := range e.Fields {
		sb.WriteString(p.pad() + one(f) + ",\n")
	}
	p.indent--
	sb.WriteString(p.pad() + "}")
	return sb.String()
}

// braced renders `{ a, b }` or, when the elements started a new line,
// one per line.
func (p *printer) braced(line int, xs []ast.Expr, one func(ast.Expr) string) string {
	if len(xs) == 0 {
		return "{}"
	}
	if xs[0].Pos().Line == line {
		var parts []string
		for _, x := range xs {
			parts = append(parts, one(x))
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	}
	var sb strings.Builder
	sb.WriteString("{\n")
	p.indent++
	for _, x := range xs {
		sb.WriteString(p.pad() + one(x) + ",\n")
	}
	p.indent--
	sb.WriteString(p.pad() + "}")
	return sb.String()
}

func (p *printer) matchExpr(e *ast.MatchExpr) string {
	head := "match "
	if e.Own {
		head += "own "
	}
	head += p.expr(e.Subject) + " {"
	// Arrows align on the longest pattern of ordinary length; a very
	// long pattern (an or-pattern, say) gets a single space and does not
	// push the others out.
	width := 0
	pats := make([]string, len(e.Arms))
	for i, arm := range e.Arms {
		pats[i] = p.pattern(arm.Pattern)
		if n := len(pats[i]); n > width && n <= 24 {
			width = n
		}
	}
	body := p.capture(func() {
		p.indent++
		p.lastLine = e.At.Line
		for i, arm := range e.Arms {
			p.begin(arm.At.Line)
			var b string
			if be, ok := arm.Body.(*ast.BlockExpr); ok && be.Bare && len(be.Block.Stmts) == 1 {
				b = p.stmt(be.Block.Stmts[0])
			} else if ok {
				b = p.block(be.Block)
			} else {
				b = p.expr(arm.Body)
			}
			gap := ""
			if len(pats[i]) < width {
				gap = strings.Repeat(" ", width-len(pats[i]))
			}
			p.line(pats[i]+gap+" => "+b, endLine(arm))
		}
		p.flushCommentsBefore(endLine(e))
		p.indent--
	})
	return head + "\n" + body + p.pad() + "}"
}
