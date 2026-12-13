// Package format prints a parsed file back in the canonical style, which
// SYNTAX.md §20b states rule by rule: four spaces of indentation, one
// space around binary operators, comments kept where they were, blank
// lines between items kept (collapsed to one), the author's line breaks
// kept inside lists, and arrows, case bodies and trailing comments
// aligned within a run of adjacent lines.
package format

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/lexer"
	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/token"
)

// maxWidth is the line width past which a list literal written on one
// line is wrapped and a select case body moves below its case.
const maxWidth = 100

// alignSpan bounds how far alignment pads a match arrow or a select case
// body: patterns more than alignSpan columns longer than the shortest
// are set apart and align among themselves.
const alignSpan = 24

// Source formats the file src, named name in messages. A file that does
// not parse is returned unchanged with the parse error.
func Source(name string, src []byte) ([]byte, error) {
	f, comments, err := parser.ParseFileComments(name, src)
	if err != nil {
		return src, err
	}
	mk, err := pickMarks(src)
	if err != nil {
		return src, fmt.Errorf("%s: %w", name, err)
	}
	p := &printer{comments: comments, mk: mk, forced: map[ast.Node]bool{}, inline: inlineComments(src, comments)}
	p.file(f)
	for p.ci < len(p.comments) {
		p.flushCommentsBefore(1 << 30)
	}
	out := []byte(alignColumns(p.buf.String(), mk))
	out = bytes.TrimRight(out, "\n")
	if len(out) > 0 {
		out = append(out, '\n')
	}
	return out, nil
}

// Expr prints one expression as the formatter would on one line: the
// default of a parameter, for a signature shown outside its file.
func Expr(e ast.Expr) string {
	p := &printer{forced: map[ast.Node]bool{}}
	return strings.Join(strings.Fields(p.expr(e)), " ")
}

// marks are the bytes the printer leaves in its output where a column is
// to be aligned once every line is known: before a trailing comment
// and before a select case body. They are bytes
// the source does not contain, so that no text is mistaken for one.
type marks struct {
	comment, body string
}

func pickMarks(src []byte) (marks, error) {
	var free []string
	for b := byte(1); b < 0x20 && len(free) < 2; b++ {
		if b == '\t' || b == '\n' || b == '\r' || bytes.IndexByte(src, b) >= 0 {
			continue
		}
		free = append(free, string(rune(b)))
	}
	if len(free) < 2 {
		return marks{}, errors.New("cannot format a file that uses nearly every control character")
	}
	return marks{comment: free[0], body: free[1]}, nil
}

type printer struct {
	buf      bytes.Buffer
	indent   int
	comments []lexer.Comment
	ci       int
	lastLine int // the source line of the last item printed
	mk       marks

	// A list literal written on one line is a candidate for wrapping
	// while the statement that holds it is rendered; forced holds the
	// ones a too-long line has condemned to one element per line.
	cands  []cand
	forced map[ast.Node]bool

	// peek makes lead read comments without taking them (matchExpr).
	peek bool
	// inline marks, by index, the block comments written before a token
	// on their line that is not a closing delimiter: lead places them,
	// and trailing leaves them alone.
	inline []bool
}

type cand struct {
	node ast.Node
	text string
}

const indentUnit = "    "

func (p *printer) pad() string { return strings.Repeat(indentUnit, p.indent) }

// line writes one line at the current indentation, with a trailing
// comment from source line end if there is one.
func (p *printer) line(text string, end int) {
	p.buf.WriteString(p.pad())
	p.buf.WriteString(text)
	p.buf.WriteString(p.trailing(end))
	p.buf.WriteByte('\n')
	if end > p.lastLine {
		p.lastLine = end
	}
}

// trailing takes the next comment when it sits on source line n and
// returns it as the end of an output line, marked for alignment.
func (p *printer) trailing(n int) string {
	if p.ci < len(p.comments) && p.comments[p.ci].Pos.Line == n && !(p.ci < len(p.inline) && p.inline[p.ci]) {
		c := p.comments[p.ci]
		p.ci++
		return p.mk.comment + c.Text
	}
	return ""
}

// openTrail is the comment that follows an opening brace or bracket on
// source line n. When the first member (on line first) shares that line
// the comment is the member's, not the brace's.
func (p *printer) openTrail(n, first int) string {
	if first == n {
		return ""
	}
	return p.trailing(n)
}

func before(a, b token.Pos) bool {
	return a.Line < b.Line || a.Line == b.Line && a.Col < b.Col
}

// commentWithin reports whether a comment not yet printed sits between
// the positions from and to.
func (p *printer) commentWithin(from, to token.Pos) bool {
	for i := p.ci; i < len(p.comments) && before(p.comments[i].Pos, to); i++ {
		if !before(p.comments[i].Pos, from) {
			return true
		}
	}
	return false
}

// width is the number of columns text takes: the text up to a trailing
// comment, alignment marks not counted.
func (p *printer) width(text string) int {
	if i := strings.Index(text, p.mk.comment); i >= 0 {
		text = text[:i]
	}
	return utf8.RuneCountInString(text) - strings.Count(text, p.mk.body)
}

// fit renders one statement or declaration, and renders it again with a
// list literal wrapped, one element per line, for as long as a literal
// written on one line runs past maxWidth. render must write nothing
// itself.
func (p *printer) fit(render func() string) string {
	outer := p.cands
	defer func() { p.cands = outer }()
	for {
		ci, last := p.ci, p.lastLine
		p.cands = nil
		text := render()
		wide := p.widest(text)
		if wide == nil {
			return text
		}
		p.forced[wide] = true
		p.ci, p.lastLine = ci, last
	}
}

// widest picks the longest one-line literal that runs past maxWidth on a
// line of text, or nil when none does. A literal that closes before the
// margin on a line something else made too long is left alone.
func (p *printer) widest(text string) ast.Node {
	if len(p.cands) == 0 {
		return nil
	}
	var pick *cand
	for i, l := range strings.Split(text, "\n") {
		w := p.width(l)
		if i == 0 {
			w += len(p.pad())
		}
		if w <= maxWidth {
			continue
		}
		for k := range p.cands {
			c := &p.cands[k]
			at := strings.LastIndex(l, c.text)
			if at < 0 || w-p.width(l[at+len(c.text):]) <= maxWidth {
				continue // not on this line, or closed before the margin
			}
			if pick == nil || len(c.text) > len(pick.text) {
				pick = c
			}
		}
	}
	if pick == nil {
		return nil
	}
	return pick.node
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

// inlineComments marks the block comments, on one line, that have a
// token after them on that line other than a closing delimiter.
func inlineComments(src []byte, comments []lexer.Comment) []bool {
	marks := make([]bool, len(comments))
	var toks []token.Token
	lx := lexer.New(src)
	for {
		tok := lx.Next()
		if tok.Kind == token.EOF || tok.Kind == token.ILLEGAL {
			break
		}
		if tok.Kind != token.NEWLINE {
			toks = append(toks, tok)
		}
	}
	k := 0
	for i, c := range comments {
		if !c.Block || strings.Contains(c.Text, "\n") {
			continue
		}
		end := token.Pos{Line: c.Pos.Line, Col: c.Pos.Col + len(c.Text)}
		for k < len(toks) && before(toks[k].Pos, end) {
			k++
		}
		if k < len(toks) && toks[k].Pos.Line == end.Line {
			switch toks[k].Kind {
			case token.RPAREN, token.RBRACK, token.RBRACE:
			default:
				marks[i] = true
			}
		}
	}
	return marks
}

// lead takes the block comments written on pos's line before pos, not
// yet printed, and returns them as they were, each followed by a space:
// /* a */ b stays /* a */ b, where the comment would otherwise go to
// the end of the line. A comment on an earlier line, or one that spans
// lines, is not taken here; the line-level machinery places those.
//
// While p.peek is set, as when a match measures its patterns before it
// prints them, the comments are read and not taken, and those on
// earlier lines, which will be out by then, are passed over.
func (p *printer) lead(pos token.Pos) string {
	var sb strings.Builder
	i := p.ci
	for p.peek && i < len(p.comments) && p.comments[i].Pos.Line < pos.Line {
		i++
	}
	for i < len(p.comments) {
		c := p.comments[i]
		if !c.Block || strings.Contains(c.Text, "\n") || c.Pos.Line != pos.Line || !before(c.Pos, pos) {
			break
		}
		sb.WriteString(c.Text + " ")
		i++
	}
	if !p.peek {
		p.ci = i
	}
	return sb.String()
}

func (p *printer) expr(e ast.Expr) string { return p.lead(e.Pos()) + p.exprBare(e) }

func (p *printer) pattern(pt ast.Pattern) string { return p.lead(pt.Pos()) + p.patternBare(pt) }

func (p *printer) typ(t ast.Type) string { return p.lead(t.Pos()) + p.typBare(t) }

func (p *printer) param(prm *ast.Param) string { return p.lead(prm.At) + p.paramBare(prm) }

func (p *printer) stmt(s ast.Stmt) string { return p.lead(s.Pos()) + p.stmtBare(s) }

// firstLine is the first source line of a member that may have
// attributes above it: the comments before that line are its leads.
func firstLine(at token.Pos, attrs []*ast.Attr) int {
	if len(attrs) > 0 && attrs[0].At.Line < at.Line {
		return attrs[0].At.Line
	}
	return at.Line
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

// lines is the first and last source line a node spans: the least and
// greatest positions in its subtree, found by reflection so that no node
// kind is missed.
func lines(n any) (first, last int) {
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Interface, reflect.Ptr:
			if !v.IsNil() {
				walk(v.Elem())
			}
		case reflect.Struct:
			if v.Type() == reflect.TypeOf(token.Pos{}) {
				l := int(v.FieldByName("Line").Int())
				if l > last {
					last = l
				}
				if l > 0 && (first == 0 || l < first) {
					first = l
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
	return first, last
}

func startLine(n any) int {
	first, _ := lines(n)
	return first
}

func endLine(n any) int {
	_, last := lines(n)
	return last
}

// ---------------------------------------------------------------------------
// Declarations

func (p *printer) file(f *ast.File) {
	for _, a := range f.Attrs {
		p.item(a.At.Line, endLine(a), p.attr(a))
	}
	// A script's statements stand among its declarations, in the order
	// written.
	stmts := f.Stmts
	for _, d := range f.Decls {
		for len(stmts) > 0 && stmts[0].Pos().Offset < d.Pos().Offset {
			p.stmtItem(stmts[0])
			stmts = stmts[1:]
		}
		p.decl(d)
	}
	for _, s := range stmts {
		p.stmtItem(s)
	}
}

func (p *printer) attr(a *ast.Attr) string {
	s := "@" + a.Name
	if a.ArgNames != nil {
		parts := make([]string, len(a.Args))
		for i, x := range a.Args {
			parts[i] = p.expr(x)
			if a.ArgNames[i] != "" {
				parts[i] = a.ArgNames[i] + ": " + parts[i]
			}
		}
		return s + "(" + strings.Join(parts, ", ") + ")"
	}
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
func (p *printer) empty(members int, start, end token.Pos) bool {
	return members == 0 && !p.commentWithin(start, end)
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
			kw = "let mut"
		} else if d.Const {
			kw = "const"
		}
		// The comments above the declaration go out before its value is
		// rendered: a list in the value takes the comments it finds.
		p.begin(d.At.Line)
		s := p.fit(func() string {
			s := pre + pub(d.Pub) + kw + " " + d.Name
			if d.Type != nil {
				s += ": " + p.typ(d.Type)
			}
			if d.Value != nil {
				s += " = " + p.expr(d.Value)
			}
			return s
		})
		p.line(s, endLine(d))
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
		if p.empty(len(d.Fields), d.At, d.End) {
			p.line(s+" { }", endLine(d))
			return
		}
		field := func(f *ast.Field) string {
			s := p.lead(f.At) + p.attrs(f.Attrs, f.At.Line) + pub(f.Pub)
			if f.Mut {
				s += "mut "
			}
			return s + f.Name + ": " + p.typ(f.Type)
		}
		if p.oneLine(d.At, d.End) {
			var parts []string
			for _, f := range d.Fields {
				parts = append(parts, field(f))
			}
			p.line(s+" { "+strings.Join(parts, ", ")+" }", endLine(d))
			return
		}
		s += " {" + p.openTrail(d.At.Line, d.Fields[0].At.Line)
		body := p.capture(func() {
			p.indent++
			p.lastLine = d.At.Line
			for _, f := range d.Fields {
				p.flushCommentsBefore(firstLine(f.At, f.Attrs))
				p.item(f.At.Line, endLine(f), field(f))
			}
			p.flushCommentsBefore(endLine(d))
			p.indent--
		})
		p.line(s+"\n"+body+p.pad()+"}", endLine(d))
	case *ast.EnumDecl:
		pre := p.attrs(d.Attrs, d.At.Line)
		p.begin(d.At.Line)
		s := pre + pub(d.Pub) + "enum " + d.Name + p.typeParams(d.TypeParams)
		if p.empty(len(d.Variants), d.At, d.End) {
			p.line(s+" { }", endLine(d))
			return
		}
		variant := func(v *ast.Variant) string {
			t := p.lead(v.At) + p.attrs(v.Attrs, v.At.Line) + v.Name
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
			return t
		}
		if p.oneLine(d.At, d.End) {
			var parts []string
			for _, v := range d.Variants {
				parts = append(parts, variant(v))
			}
			p.line(s+" { "+strings.Join(parts, ", ")+" }", endLine(d))
			return
		}
		s += " {" + p.openTrail(d.At.Line, d.Variants[0].At.Line)
		body := p.capture(func() {
			p.indent++
			p.lastLine = d.At.Line
			for _, v := range d.Variants {
				// The comments on the lines above go out first, so that
				// one written before the variant on its line is its own.
				p.flushCommentsBefore(firstLine(v.At, v.Attrs))
				p.item(v.At.Line, endLine(v), variant(v))
			}
			p.flushCommentsBefore(endLine(d))
			p.indent--
		})
		p.line(s+"\n"+body+p.pad()+"}", endLine(d))
	case *ast.InterfaceDecl:
		pre := p.attrs(d.Attrs, d.At.Line)
		p.begin(d.At.Line)
		s := pre + pub(d.Pub) + "interface " + d.Name + p.typeParams(d.TypeParams)
		if p.empty(len(d.AssocTypes)+len(d.Methods), d.At, d.End) {
			p.line(s+" { }", endLine(d))
			return
		}
		if len(d.AssocTypes) == 0 && len(d.Methods) == 1 && p.oneLine(d.At, d.End) {
			p.line(s+" { "+p.funcDecl(d.Methods[0], true)+" }", endLine(d))
			return
		}
		first := d.At.Line + 1
		if len(d.AssocTypes) == 0 {
			first = d.Methods[0].At.Line
		}
		s += " {" + p.openTrail(d.At.Line, first)
		body := p.capture(func() {
			p.indent++
			p.lastLine = d.At.Line
			for _, a := range d.AssocTypes {
				s := "type " + a.Name
				if len(a.Bounds) > 0 {
					s += ": " + p.boundList(a.Bounds)
				}
				p.item(d.At.Line+1, d.At.Line+1, s)
			}
			for _, m := range d.Methods {
				p.begin(m.At.Line)
				p.line(p.attrs(m.Attrs, m.At.Line)+p.funcDecl(m, true), endLine(m))
			}
			p.flushCommentsBefore(endLine(d))
			p.indent--
		})
		p.line(s+"\n"+body+p.pad()+"}", endLine(d))
	case *ast.TypeDecl:
		pre := p.attrs(d.Attrs, d.At.Line)
		p.item(d.At.Line, endLine(d), pre+pub(d.Pub)+"type "+d.Name+p.typeParams(d.TypeParams)+" = "+p.typ(d.Type))
	case *ast.UnitDecl:
		s := pub(d.Pub) + "unit " + d.Name
		if d.Expr != nil {
			s += " = " + UnitExpr(d.Expr)
		}
		p.item(d.At.Line, endLine(d), s)
	}
}

// UnitExpr spells a unit expression as written: names, * and / with a
// space on each side, ** without, and the parentheses the writer put.
func UnitExpr(e ast.UnitExpr) string {
	switch x := e.(type) {
	case *ast.UnitName:
		return strings.Join(x.Path, ".")
	case *ast.UnitOne:
		return "1"
	case *ast.UnitNum:
		return x.Lit
	case *ast.UnitOp:
		return UnitExpr(x.X) + " " + x.Op.String() + " " + UnitExpr(x.Y)
	case *ast.UnitPow:
		return UnitExpr(x.X) + "**" + x.Lit
	case *ast.UnitParen:
		return "(" + UnitExpr(x.X) + ")"
	}
	return ""
}

// oneLine reports whether a body between the positions from and to was
// written on one line with no comment inside, and so stays on one.
func (p *printer) oneLine(from, to token.Pos) bool {
	return from.Line == to.Line && !p.commentWithin(from, to)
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
	var params []elem
	last := d.At.Line
	if d.Receiver != nil {
		if inInterface || d.Receiver.Type == nil {
			last = d.Receiver.At.Line
			params = append(params, elem{last, last, func() string { return d.Receiver.Mode.String() }})
		} else {
			fmt.Fprintf(&sb, "(%s) ", p.param(d.Receiver))
		}
	}
	if d.Owner != nil {
		sb.WriteString(p.typ(d.Owner) + ".")
	}
	sb.WriteString(d.Name)
	sb.WriteString(p.typeParams(d.TypeParams))
	for _, prm := range d.Params {
		first := prm.At.Line
		last = endLine(prm)
		params = append(params, elem{first, last, func() string { return p.param(prm) }})
	}
	if d.Variadic {
		params = append(params, elem{last, last, func() string { return "..." }})
	}
	sb.WriteString(p.list("(", ")", false, d.ParamsAt.Line, d.ParamsEnd, nil, params))
	if d.Result != nil {
		sb.WriteString(" -> ")
		if d.ResultMut {
			sb.WriteString("mut ")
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
	if st, ok := p.shortBody(d); ok && !inInterface {
		// One statement, and the whole declaration on one line: the body
		// is written => x (#835).
		ci, last, nc := p.ci, p.lastLine, len(p.cands)
		text := sb.String() + " => " + p.shortText(st)
		if !strings.Contains(text, "\n") && len(p.pad())+p.width(text) <= maxWidth {
			return text
		}
		if first, _, _ := strings.Cut(text, "\n"); isLoop(st) && len(p.pad())+p.width(first) <= maxWidth {
			// A loop written after => (#1466) keeps it when its
			// braced body opens on the lines below.
			return text
		}
		p.ci, p.lastLine, p.cands = ci, last, p.cands[:nc]
		if _, written := d.ArrowBody(); written {
			// Too long for one line: the block it stands for, opened.
			body := p.capture(func() {
				p.indent++
				p.lastLine = startLine(st)
				p.stmtItem(st)
				p.indent--
			})
			sb.WriteString(" {\n" + body + p.pad() + "}")
			return sb.String()
		}
	}
	if d.Asm != nil {
		sb.WriteString(" " + p.asmStmt(d.Asm))
	}
	if d.Body != nil {
		sb.WriteString(" " + p.block(d.Body))
	}
	return sb.String()
}

// shortBody returns the statement d's body is, when it may be written
// => x: one return of a value, or in a function with no result one
// call, assignment or send, the statements a match arm takes without
// braces; with no comment inside. A body already written so is one too.
// An empty body and a bare return keep their block.
func (p *printer) shortBody(d *ast.FuncDecl) (ast.Stmt, bool) {
	if st, ok := d.ArrowBody(); ok {
		return st, true
	}
	b := d.Body
	if b == nil || len(b.Stmts) != 1 || p.commentWithin(b.At, b.End) {
		return nil, false
	}
	st := b.Stmts[0]
	switch s := st.(type) {
	case *ast.ReturnStmt:
		// A value that is itself a block, `return { }`, keeps the
		// body's braces: after =>, a { opens the body's block, so
		// => { } would be an empty body and not that value.
		if _, block := s.Value.(*ast.BlockExpr); block {
			return nil, false
		}
		return st, d.Result != nil && s.Value != nil
	case *ast.ExprStmt:
		_, call := s.X.(*ast.CallExpr)
		return st, call && d.Result == nil
	case *ast.AssignStmt, *ast.SendStmt:
		return st, d.Result == nil
	}
	return nil, false
}

// isLoop reports whether st is a for, a while or a loop.
func isLoop(st ast.Stmt) bool {
	switch st.(type) {
	case *ast.ForStmt, *ast.WhileStmt, *ast.LoopStmt:
		return true
	}
	return false
}

// shortText is what follows => for a body shortBody gave: a return's
// value, or the statement.
func (p *printer) shortText(st ast.Stmt) string {
	if r, ok := st.(*ast.ReturnStmt); ok {
		return p.expr(r.Value)
	}
	return p.stmt(st)
}

// shortArms turns on the rule that writes a match arm's => { x } as
// => x (#835). It waited on the C backend running a bare arm's call
// that returns a value in a match used as a statement (#846).
const shortArms = true

// shortArm reports whether st, the one statement of an arm's block, is
// written without the braces: an expression, an assignment or a send,
// what an arm takes bare.
func shortArm(st ast.Stmt) bool {
	if !shortArms {
		return false
	}
	switch s := st.(type) {
	case *ast.ExprStmt:
		// A block in the arm's block keeps the braces: bare, its {
		// would be read as the arm's own.
		_, block := s.X.(*ast.BlockExpr)
		return !block
	case *ast.AssignStmt, *ast.SendStmt:
		return true
	}
	return false
}

func (p *printer) paramBare(prm *ast.Param) string {
	mode := ""
	if prm.Shared {
		mode = "group "
	} else if prm.Mode != ast.Borrow {
		mode = prm.Mode.String() + " "
	}
	if prm.Type == nil {
		return prm.Name
	}
	if prm.Name == "" {
		return mode + p.typ(prm.Type)
	}
	if prm.Variadic {
		mode += ".."
	}
	s := prm.Name + ": " + mode + p.typ(prm.Type)
	if prm.Default != nil {
		s += " = " + p.expr(prm.Default)
	}
	return s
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

func (p *printer) typBare(t ast.Type) string {
	switch t := t.(type) {
	case *ast.BorrowType:
		return "borrow " + p.typ(t.Elem)
	case *ast.BoundParam:
		var bs []string
		for _, b := range t.Bounds {
			bs = append(bs, p.typ(b))
		}
		return t.Name + ": " + strings.Join(bs, " + ")
	case *ast.BoundSet:
		var alts []string
		for _, alt := range t.Alts {
			var reqs []string
			for _, r := range alt {
				reqs = append(reqs, p.typ(r))
			}
			alts = append(alts, strings.Join(reqs, " + "))
		}
		return strings.Join(alts, " | ")
	case *ast.ConstType:
		return t.Lit
	case *ast.UnitArgType:
		return UnitExpr(t.Unit)
	case *ast.NamedType:
		s := strings.Join(t.Path, ".")
		if len(t.Args) > 0 {
			s += "[" + p.typeList(t.Args) + "]"
		}
		if t.Unit != nil {
			s += "[" + UnitExpr(t.Unit) + "]"
		}
		return s
	case *ast.ArrayType:
		return "[" + p.expr(t.Len) + "]" + p.typ(t.Elem)
	case *ast.SliceType:
		return "[]" + p.typ(t.Elem)
	case *ast.TupleType:
		return "(" + p.typeList(t.Elems) + ")"
	case *ast.RefType:
		if t.Shared {
			return "shared " + p.typ(t.Elem)
		}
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
	case *ast.OptionalType:
		return p.typ(t.Elem) + "?"
	case *ast.FallibleType:
		return p.typ(t.Elem) + "!"
	case *ast.PtrType:
		if t.Mut {
			return "*mut " + p.typ(t.Elem)
		}
		return "*" + p.typ(t.Elem)
	case *ast.FuncType:
		var sb strings.Builder
		for _, a := range t.Attrs {
			sb.WriteString(p.attr(a) + " ")
		}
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

func (p *printer) patternBare(pt ast.Pattern) string {
	switch pt := pt.(type) {
	case *ast.WildcardPat:
		return "_"
	case *ast.TypePat:
		var ts []string
		for _, t := range pt.Types {
			ts = append(ts, p.typ(t))
		}
		return strings.Join(ts, " | ")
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
	case *ast.AtPat:
		return pt.Bind.Name + " @ " + p.pattern(pt.Pat)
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
// was on one line in the source and still prints on one, else one
// statement per line. A one-line block whose statement a too-long line
// had wrapped (see fit) opens, as it would on the next run, when the
// source no longer has it on one line.
func (p *printer) block(b *ast.Block) string {
	if b.Arrow && len(b.Stmts) == 1 {
		// A body written => stmt stays so, as a braced one stays braced.
		return "=> " + p.stmt(b.Stmts[0])
	}
	if p.oneLine(b.At, b.End) {
		if len(b.Stmts) == 0 {
			return "{ }"
		}
		ci, last, nc := p.ci, p.lastLine, len(p.cands)
		var parts []string
		for _, s := range b.Stmts {
			parts = append(parts, p.stmt(s))
		}
		text := "{ " + strings.Join(parts, "; ") + " }"
		if !strings.Contains(text, "\n") {
			return text
		}
		p.ci, p.lastLine, p.cands = ci, last, p.cands[:nc]
	}
	first := 0
	if len(b.Stmts) > 0 {
		first = startLine(b.Stmts[0])
	}
	open := "{" + p.openTrail(b.At.Line, first)
	body := p.capture(func() {
		p.indent++
		p.lastLine = b.At.Line // the first statement follows the brace
		for _, s := range b.Stmts {
			p.stmtItem(s)
		}
		p.flushCommentsBefore(b.End.Line)
		p.indent--
	})
	return open + "\n" + body + p.pad() + "}"
}

// stmtItem prints a statement as an item. A labelled loop starts at its
// label, so no blank line comes between what precedes it and the label.
func (p *printer) stmtItem(s ast.Stmt) {
	p.begin(startLine(s))
	p.line(p.fit(func() string { return p.stmt(s) }), endLine(s))
}

// label is the line a loop's label takes above it.
// loopHead is what a loop's keyword follows: its attributes, on its
// line, then its label, on a line of its own.
func (p *printer) loopHead(attrs []*ast.Attr, label string) string {
	var parts []string
	for _, a := range attrs {
		parts = append(parts, p.attr(a))
	}
	out := strings.Join(parts, " ")
	switch {
	case out != "" && label != "":
		return out + "\n" + p.pad() + p.label(label)
	case out != "":
		return out + " "
	}
	return p.label(label)
}

func (p *printer) label(name string) string {
	if name == "" {
		return ""
	}
	return name + ":\n" + p.pad()
}

func (p *printer) stmtBare(s ast.Stmt) string {
	switch s := s.(type) {
	case *ast.ExprStmt:
		return p.expr(s.X)
	case *ast.LetStmt:
		kw := "let"
		if s.Mutable {
			kw = "let mut"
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
	case *ast.FillStmt:
		return s.Name + ": " + p.expr(s.Value)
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
		pat := p.pattern(s.Pattern)
		if tp, ok := s.Pattern.(*ast.TuplePat); ok && s.Comma.IsValid() && len(tp.Elems) == 2 {
			// for i, x in xs stays as written: the checker refuses it,
			// and deox fix, which knows the type walked, rewrites it
			// (#1540).
			pat = p.pattern(tp.Elems[0]) + ", " + p.pattern(tp.Elems[1])
		}
		var iter ast.Expr = s.Iter
		if s.Enumerate != nil {
			// A checked tree's enumerate(xs): printed as written.
			iter = s.Enumerate
		}
		return p.loopHead(s.Attrs, s.Label) + "for " + pat + " in " + p.expr(iter) + " " + p.block(s.Body)
	case *ast.WhileStmt:
		out := p.loopHead(s.Attrs, s.Label) + "while "
		if s.Let != nil {
			out += "let " + p.pattern(s.Let) + " = "
			if s.Own {
				out += "own "
			} else if s.Mut {
				out += "mut "
			}
		}
		return out + p.expr(s.Cond) + " " + p.block(s.Body)
	case *ast.LoopStmt:
		return p.loopHead(s.Attrs, s.Label) + "loop " + p.block(s.Body)
	case *ast.ExitStmt:
		kw := "onexit "
		if s.OnErr {
			kw = "onerror "
		}
		return kw + p.stmt(s.Stmt)
	case *ast.DiscardStmt:
		return "discard " + p.expr(s.X)
	case *ast.WithStmt:
		var bs []string
		for _, b := range s.Bindings {
			bs = append(bs, b.Name+" = "+p.expr(b.Value))
		}
		return "with " + strings.Join(bs, ", ") + " " + p.block(s.Body)
	case *ast.UnsafeStmt:
		return "unsafe " + p.block(s.Body)
	case *ast.AsmStmt:
		return p.asmStmt(s)
	case *ast.Block:
		return p.block(s)
	case *ast.SelectStmt:
		return p.selectStmt(s)
	}
	return fmt.Sprintf("/* unknown statement %T */", s)
}

// asmStmt prints an asm statement a line per item, each block on lines
// of its own, whatever the source did.
func (p *printer) asmStmt(s *ast.AsmStmt) string {
	open := "asm {"
	if len(s.Blocks) > 0 {
		open += p.openTrail(s.At.Line, s.Blocks[0].At.Line)
	}
	body := p.capture(func() {
		p.indent++
		p.lastLine = s.At.Line
		for _, b := range s.Blocks {
			p.begin(b.At.Line)
			first := 0
			if len(b.Items) > 0 {
				first = startLine(b.Items[0])
			}
			p.buf.WriteString(p.pad() + b.Arch + " {" + p.openTrail(b.At.Line, first) + "\n")
			p.indent++
			p.lastLine = b.At.Line
			for _, it := range b.Items {
				p.item(startLine(it), endLine(it), p.asmItem(it))
			}
			p.flushCommentsBefore(b.End.Line)
			p.indent--
			p.line("}", b.End.Line)
		}
		p.flushCommentsBefore(s.End.Line)
		p.indent--
	})
	return open + "\n" + body + p.pad() + "}"
}

func (p *printer) asmItem(it *ast.AsmItem) string {
	switch it.Kind {
	case ast.AsmTemplate:
		return `"` + it.Text.Lit + `"`
	case ast.AsmClobber:
		var regs []string
		for _, r := range it.Regs {
			regs = append(regs, `"`+r.Lit+`"`)
		}
		return "clobber(" + strings.Join(regs, ", ") + ")"
	case ast.AsmOptions:
		var opts []string
		for _, o := range it.Opts {
			opts = append(opts, o.Name)
		}
		return "options(" + strings.Join(opts, ", ") + ")"
	}
	out := ""
	if it.Name != "" {
		out = it.Name + " = "
	}
	out += it.Dir + "("
	if it.Reg == nil && it.Class == nil {
		return out + p.expr(it.X) + ")" // sym(f), const(e)
	}
	if it.Reg != nil {
		out += `"` + it.Reg.Lit + `"`
	} else {
		out += it.Class.Name
	}
	out += ") " + p.expr(it.X)
	if it.Out != nil {
		out += " => " + p.expr(it.Out)
	}
	return out
}

func (p *printer) ifStmt(s *ast.IfStmt) string {
	out := "if "
	if s.Let != nil {
		out += "let " + p.pattern(s.Let) + " = "
		if s.Own {
			out += "own "
		} else if s.Mut {
			out += "mut "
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

// selectStmt prints a select. A case whose body is one statement that
// began on the case's line keeps it there, unless that makes the line
// too wide; any other body is indented below the case.
func (p *printer) selectStmt(s *ast.SelectStmt) string {
	first := 0
	if len(s.Cases) > 0 {
		first = s.Cases[0].At.Line
	}
	open := "select {" + p.openTrail(s.At.Line, first)
	body := p.capture(func() {
		p.indent++
		p.lastLine = s.At.Line
		for _, c := range s.Cases {
			var head string
			switch {
			case c.Default:
				head = "_"
			case c.Send != nil:
				head = p.expr(c.Send.Chan) + " <- " + p.expr(c.Send.Value)
			case c.Bind != nil:
				head = p.pattern(c.Bind) + " = <-" + p.expr(c.Recv)
			default:
				head = "<-" + p.expr(c.Recv)
			}
			p.begin(c.At.Line)
			// One statement begun on the arm's line stays there, its arrow
			// aligned with the arrows of the arms beside it; any other body
			// is a block.
			if len(c.Body) == 0 {
				p.line(head+p.mk.body+" => {}", c.End.Line)
				continue
			}
			if len(c.Body) == 1 && startLine(c.Body[0]) == c.At.Line {
				st := c.Body[0]
				ci, last := p.ci, p.lastLine
				text := p.fit(func() string { return p.stmt(st) })
				if strings.Contains(text, "\n") {
					p.line(head+" => "+text, endLine(st))
					continue
				}
				if len(p.pad())+p.width(head+" => "+text) <= maxWidth {
					p.line(head+p.mk.body+" => "+text, endLine(st))
					continue
				}
				p.ci, p.lastLine = ci, last
			}
			p.line(head+" => {", c.At.Line)
			p.indent++
			for _, st := range c.Body {
				p.stmtItem(st)
			}
			p.indent--
			end := c.End.Line
			if n := len(c.Body); end == 0 && n > 0 {
				end = endLine(c.Body[n-1])
			}
			p.line("}", end)
		}
		p.flushCommentsBefore(endLine(s))
		p.indent--
	})
	return open + "\n" + body + p.pad() + "}"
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

func (p *printer) exprBare(e ast.Expr) string {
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
	case *ast.CmdLit:
		// The text is kept as written: its quotes and spaces are the
		// command's.
		var sb strings.Builder
		if e.Recv != nil {
			sb.WriteString(p.expr(e.Recv) + `.command("`)
		} else {
			sb.WriteString(`cmd"`)
		}
		for _, part := range e.Parts {
			if part.X == nil {
				sb.WriteString(part.Text)
				continue
			}
			sb.WriteString("{")
			if part.Spread {
				sb.WriteString("..")
			}
			sb.WriteString(p.expr(part.X))
			if part.Spec != "" {
				sb.WriteString(":" + part.Spec)
			}
			sb.WriteString("}")
		}
		sb.WriteString(`"`)
		if e.Recv != nil {
			sb.WriteString(")")
		}
		return sb.String()
	case *ast.UnaryExpr:
		return e.Op.String() + p.expr(e.X)
	case *ast.BinaryExpr:
		// A break after the operator is kept, the rest indented once.
		x := p.expr(e.X)
		if startLine(e.Y) > endLine(e.X) {
			p.indent++
			y := p.pad() + p.expr(e.Y)
			p.indent--
			return x + " " + e.Op.String() + "\n" + y
		}
		return x + " " + e.Op.String() + " " + p.expr(e.Y)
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
		if e.As {
			op := " as "
			if e.Downcast {
				op = " as? "
			}
			return p.expr(e.Args[0].Value) + op + p.expr(e.Fun)
		}
		return p.expr(e.Fun) + p.args(e)
	case *ast.IndexExpr:
		return p.expr(e.X) + "[" + p.exprList(e.Index) + "]"
	case *ast.SelectorExpr:
		// A break before the dot is kept, the dot indented once.
		if e.At.Line > endLine(e.X) {
			p.indent++
			pad := p.pad()
			p.indent--
			return p.expr(e.X) + "\n" + pad + "." + e.Sel
		}
		return p.expr(e.X) + "." + e.Sel
	case *ast.StructLit:
		return p.expr(e.Type) + p.structFields(e)
	case *ast.TupleLit:
		var elems []elem
		for _, x := range e.Elems {
			first, last := lines(x)
			elems = append(elems, elem{first, last, func() string { return p.expr(x) }})
		}
		s := p.list("(", ")", false, e.At.Line, e.End, nil, elems)
		if len(e.Elems) == 1 && !strings.Contains(s, ",") {
			// One element needs its comma to be a tuple.
			return s[:len(s)-1] + ",)"
		}
		return s
	case *ast.ArrayLit:
		var elems []elem
		for _, x := range e.Elems {
			first, last := lines(x)
			elems = append(elems, elem{first, last, func() string { return p.expr(x) }})
		}
		if e.Type != nil {
			if len(elems) == 0 {
				return p.typ(e.Type) + "{}"
			}
			return p.typ(e.Type) + p.list("{", "}", true, endLine(e.Type), e.End, e, elems)
		}
		return p.list("[", "]", false, e.At.Line, e.End, e, elems)
	case *ast.CollectionLit:
		var elems []elem
		for i, x := range e.Elems {
			first, last := lines(x)
			if e.Kind == ast.MapColl && i < len(e.Values) {
				v := e.Values[i]
				_, last = lines(v)
				elems = append(elems, elem{first, last, func() string { return p.expr(x) + ": " + p.expr(v) }})
				continue
			}
			elems = append(elems, elem{first, last, func() string { return p.expr(x) }})
		}
		var ts []string
		for _, t := range e.Types {
			ts = append(ts, p.typ(t))
		}
		head := "[" + strings.Join(ts, ", ") + "]"
		if e.Kind == ast.ListColl {
			return head + p.list("[", "]", false, e.Open.Line, e.End, e, elems)
		}
		return head + p.list("{", "}", false, e.Open.Line, e.End, e, elems)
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
		if e.Shared {
			return "shared " + p.expr(e.X)
		}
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

// args renders a call's arguments.
func (p *printer) args(c *ast.CallExpr) string {
	var elems []elem
	for _, a := range c.Args {
		first, last := lines(a)
		elems = append(elems, elem{first, last, func() string {
			spread := ""
			if a.Spread {
				spread = ".."
			}
			if a.Name != "" {
				return a.Name + ": " + spread + p.expr(a.Value)
			}
			return spread + p.expr(a.Value)
		}})
	}
	return p.list("(", ")", false, endLine(c.Fun), c.End, nil, elems)
}

func (p *printer) structFields(e *ast.StructLit) string {
	if e.Fill != nil {
		// T{ for f in fields[T] { ... } }: the loop, as a statement.
		if p.oneLine(e.At, e.End) {
			return "{ " + p.stmt(e.Fill) + " }"
		}
		body := p.capture(func() {
			p.indent++
			p.lastLine = e.At.Line
			p.stmtItem(e.Fill)
			p.flushCommentsBefore(e.End.Line)
			p.indent--
		})
		return "{\n" + body + p.pad() + "}"
	}
	if len(e.Fields) == 0 {
		return "{}"
	}
	var elems []elem
	for _, f := range e.Fields {
		first, last := lines(f)
		elems = append(elems, elem{first, last, func() string { return p.lead(f.At) + f.Name + ": " + p.expr(f.Value) }})
	}
	return p.list("{", "}", true, endLine(e.Type), e.End, nil, elems)
}

// elem is one element of a list: the source lines it spans and how to
// render it. Rendering is deferred so that the comments before an
// element are printed before the element takes the ones inside it.
type elem struct {
	first, last int
	text        func() string
}

// list renders a delimited list: a literal's elements, a call's
// arguments, a struct literal's fields, a function's parameters. The
// opening delimiter is on source line openLine and the closing one at
// closeAt.
//
// A list the source kept on the lines of its neighbours stays that way.
// One the author broke, by starting an element on a new line, is printed
// in rows: the opening delimiter ends its line, each source line of
// elements is a row, indented and ending in a comma, and the closing
// delimiter takes its own line. When every row holds the same number of
// elements their columns are aligned. A comment above a row or at its
// end stays with the row.
//
// node, when not nil, makes the list a candidate for wrapping (see fit).
func (p *printer) list(open, close string, spaced bool, openLine int, closeAt token.Pos, node ast.Node, elems []elem) string {
	if len(elems) == 0 {
		return open + close
	}
	forced := node != nil && p.forced[node]
	broken := elems[0].first > openLine
	for i := 1; i < len(elems) && !broken; i++ {
		broken = elems[i].first > elems[i-1].last
	}
	if !broken && !forced {
		var parts []string
		for _, e := range elems {
			parts = append(parts, e.text())
		}
		// A block comment written before the closer stays before it.
		if tail := p.lead(closeAt); tail != "" {
			parts[len(parts)-1] += " " + strings.TrimSuffix(tail, " ")
		}
		text := open + strings.Join(parts, ", ") + close
		if spaced {
			text = open + " " + strings.Join(parts, ", ") + " " + close
		}
		if node != nil && !strings.Contains(text, "\n") {
			p.cands = append(p.cands, cand{node, text})
		}
		return text
	}

	type row struct {
		lead  string // the comments above, and a blank line if there was one
		cells []string
		trail string
	}
	var rows []row
	var sb strings.Builder
	sb.WriteString(open)
	if !forced {
		sb.WriteString(p.openTrail(openLine, elems[0].first))
	}
	sb.WriteString("\n")
	p.indent++
	if !forced {
		p.lastLine = openLine
	}
	for i := 0; i < len(elems); {
		j := i + 1
		for !forced && j < len(elems) && elems[j].first <= elems[j-1].last {
			j++
		}
		var r row
		if !forced {
			r.lead = p.capture(func() { p.begin(elems[i].first) })
		}
		for _, e := range elems[i:j] {
			r.cells = append(r.cells, e.text())
		}
		// A comment after the closing delimiter is not the row's.
		if end := elems[j-1].last; !forced && p.commentWithin(token.Pos{Line: end}, closeAt) {
			r.trail = p.trailing(end)
			p.lastLine = end
		} else if !forced && end > p.lastLine {
			p.lastLine = end
		}
		rows = append(rows, r)
		i = j
	}
	tail := ""
	if !forced {
		tail = p.capture(func() { p.flushCommentsBefore(closeAt.Line) })
	}

	// Columns align when the rows form a table of one-line cells: the
	// same number in every row, but for a last row that may run short
	// once two full ones have set the columns.
	cols := len(rows[0].cells)
	table := len(rows) > 1 && cols > 1
	for i, r := range rows {
		short := i == len(rows)-1 && i >= 2 && len(r.cells) < cols
		if len(r.cells) != cols && !short {
			table = false
		}
		for _, c := range r.cells {
			if strings.Contains(c, "\n") {
				table = false
			}
		}
	}
	widths := make([]int, cols)
	if table {
		for _, r := range rows {
			for k, c := range r.cells {
				if w := p.width(c); w > widths[k] {
					widths[k] = w
				}
			}
		}
	}
	for _, r := range rows {
		sb.WriteString(r.lead)
		sb.WriteString(p.pad())
		for k, c := range r.cells {
			sb.WriteString(c)
			sb.WriteString(",")
			if k < len(r.cells)-1 {
				sb.WriteString(" ")
				if table {
					sb.WriteString(strings.Repeat(" ", widths[k]-p.width(c)))
				}
			}
		}
		sb.WriteString(r.trail)
		sb.WriteString("\n")
	}
	sb.WriteString(tail)
	p.indent--
	sb.WriteString(p.pad() + close)
	return sb.String()
}

func (p *printer) matchExpr(e *ast.MatchExpr) string {
	head := "match "
	if e.Type {
		head += "type "
	} else if e.Own {
		head += "own "
	} else if e.Mut {
		head += "mut "
	}
	head += p.expr(e.Subject)
	if e.Type && !e.Param {
		head += ".type"
	}
	head += " {"
	armBody := func(arm *ast.MatchArm) string {
		be, ok := arm.Body.(*ast.BlockExpr)
		if ok && be.Bare && len(be.Block.Stmts) == 1 {
			return p.stmt(be.Block.Stmts[0])
		}
		if ok && len(be.Block.Stmts) == 1 && shortArm(be.Block.Stmts[0]) && !p.commentWithin(be.Block.At, be.Block.End) {
			// pattern => { x } is written pattern => x (#835), when x
			// prints on one line.
			ci, last, nc := p.ci, p.lastLine, len(p.cands)
			if text := p.stmt(be.Block.Stmts[0]); !strings.Contains(text, "\n") {
				return text
			}
			p.ci, p.lastLine, p.cands = ci, last, p.cands[:nc]
		}
		if ok {
			return p.block(be.Block)
		}
		return p.expr(arm.Body)
	}
	// A guard is part of what stands left of the arrow.
	armHead := func(arm *ast.MatchArm) string {
		if arm.Guard != nil {
			return p.pattern(arm.Pattern) + " if " + p.expr(arm.Guard)
		}
		return p.pattern(arm.Pattern)
	}
	// Like a block, a match written on one line stays on one, and opens
	// when an arm a too-long line had wrapped no longer prints on one.
	if len(e.Arms) > 0 && p.oneLine(e.At, e.End) {
		ci, last, nc := p.ci, p.lastLine, len(p.cands)
		var arms []string
		for _, arm := range e.Arms {
			arms = append(arms, armHead(arm)+" => "+armBody(arm))
		}
		text := strings.Join(arms, ", ")
		if !strings.Contains(text, "\n") {
			return head + " " + text + " }"
		}
		p.ci, p.lastLine, p.cands = ci, last, p.cands[:nc]
	}
	open := e.At.Line
	if l := endLine(e.Subject); l > open {
		open = l
	}
	first := 0
	if len(e.Arms) > 0 {
		first = e.Arms[0].At.Line
	}
	head += p.openTrail(open, first)
	// One arm to a line, the arrows aligned. A pattern much longer than
	// the shortest does not push the others out: see columns.
	// The widths are measured with the comments each head will take
	// once the comments above its arm are out (peek), and each head is
	// then rendered in its turn, so that a block comment before a
	// pattern is that pattern's and not an earlier arm's body's.
	widths := make([]int, len(e.Arms))
	ci, last, nc := p.ci, p.lastLine, len(p.cands)
	p.peek = true
	for i, arm := range e.Arms {
		widths[i] = utf8.RuneCountInString(armHead(arm))
	}
	p.peek = false
	p.ci, p.lastLine, p.cands = ci, last, p.cands[:nc]
	cols := columns(widths, alignSpan)
	body := p.capture(func() {
		p.indent++
		p.lastLine = open
		for i, arm := range e.Arms {
			p.begin(arm.At.Line)
			pat := armHead(arm)
			pat += strings.Repeat(" ", max(0, cols[i]-utf8.RuneCountInString(pat)))
			p.line(pat+" => "+armBody(arm), endLine(arm))
		}
		p.flushCommentsBefore(endLine(e))
		p.indent--
	})
	return head + "\n" + body + p.pad() + "}"
}

// ---------------------------------------------------------------------------
// Alignment

// alignColumns replaces the marks in the printed text with the spaces
// that align each column within a run: adjacent lines at the same
// indentation that carry the same mark.
func alignColumns(text string, mk marks) string {
	ls := strings.Split(text, "\n")
	alignRuns(ls, mk.body, "", true)
	alignRuns(ls, mk.comment, "  ", false)
	return strings.Join(ls, "\n")
}

// alignRuns aligns one mark. A tiered column is one that a long outlier
// must not drag (see columns). An untiered one, a trailing comment,
// aligns on the longest line of the run.
func alignRuns(ls []string, mark, sep string, tiered bool) {
	indent := func(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }
	for i := 0; i < len(ls); {
		if !strings.Contains(ls[i], mark) {
			i++
			continue
		}
		j := i + 1
		for j < len(ls) && strings.Contains(ls[j], mark) && indent(ls[j]) == indent(ls[i]) {
			j++
		}
		widths := make([]int, j-i)
		for k := range widths {
			widths[k] = utf8.RuneCountInString(ls[i+k][:strings.Index(ls[i+k], mark)])
		}
		span := 1 << 30
		if tiered {
			span = alignSpan
		}
		for k, to := range columns(widths, span) {
			l := ls[i+k]
			at := strings.Index(l, mark)
			ls[i+k] = l[:at] + strings.Repeat(" ", to-widths[k]) + sep + l[at+len(mark):]
		}
		i = j
	}
}

// columns gives each width the column it is padded to: the widest of
// its tier. The first tier is the widths within span of the narrowest;
// those beyond it form tiers among themselves by the same rule, so that
// one long pattern neither drags the short ones out nor, when there are
// several, leaves them ragged.
func columns(widths []int, span int) []int {
	order := make([]int, len(widths))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return widths[order[a]] < widths[order[b]] })
	out := make([]int, len(widths))
	for i := 0; i < len(order); {
		base := widths[order[i]]
		j := i
		for j < len(order) && widths[order[j]]-base <= span {
			j++
		}
		for _, k := range order[i:j] {
			out[k] = widths[order[j-1]]
		}
		i = j
	}
	return out
}
