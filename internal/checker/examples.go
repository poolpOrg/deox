package checker

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/poolpOrg/deoxlang/internal/ast"
	"github.com/poolpOrg/deoxlang/internal/lexer"
	"github.com/poolpOrg/deoxlang/internal/parser"
	"github.com/poolpOrg/deoxlang/internal/token"
)

// An example is a block of code in a `///` comment, under a line that
// is `Example:` and nothing else, indented further than the comment's
// text: it ends at the first line that is not, blank comment lines
// inside it kept (SYNTAX §2). It is written as code that imports the
// package would be, the package's members named through it,
// strings.trim(s), and the test build of the package runs it as a
// test of its own, example_NAME, NAME the declaration the comment
// documents.
//
// The examples of a file become one file of the test build, made so
// that each example's code stands on the lines and in the columns it
// has in the comment: the comment's slashes and indent are blanks, the
// package's name in front of a member is blanks too, the `Example:`
// line opens the test function and the line under the block closes it.
// An error in an example then has the place it has in the file, which
// is where it is reported.

// exampleFiles returns the files of the examples in the given files of
// the package in dir, and records the name of each against the file it
// was made from.
func (c *Checker) exampleFiles(dir string, files []*ast.File) []*ast.File {
	name := filepath.Base(dir)
	declared := map[string]bool{}
	for _, f := range files {
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok {
				declared[fd.Name] = true
			}
		}
	}
	var out []*ast.File
	for _, f := range files {
		if strings.HasSuffix(f.Name, "_test.dx") {
			continue
		}
		src, ok := c.cfg.Overlay[f.Name]
		if !ok {
			var err error
			if src, err = os.ReadFile(f.Name); err != nil {
				continue
			}
		}
		text, n := exampleSource(src, f, name, declared)
		if n == 0 {
			continue
		}
		path := strings.TrimSuffix(f.Name, ".dx") + "_examples_test.dx"
		ef, err := parser.ParseFile(path, []byte(text))
		if c.exampleOf == nil {
			c.exampleOf = map[string]string{}
		}
		c.exampleOf[path] = f.Name
		if err != nil {
			for _, e := range err.(parser.ErrorList) {
				c.errors = append(c.errors, &Error{File: e.File, Pos: e.Pos, Msg: "in an example: " + e.Msg})
			}
		}
		if ef != nil {
			out = append(out, ef)
		}
	}
	return out
}

// exampleSource is the text of the file of f's examples, and how many
// there are. pkg is the package's name, which is blanked where it
// qualifies a member; declared are the names functions of the package
// already have, which a test function's name must not take.
func exampleSource(src []byte, f *ast.File, pkg string, declared map[string]bool) (string, int) {
	lines := strings.SplitAfter(string(src), "\n")
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = ""
		if strings.HasSuffix(l, "\n") {
			out[i] = "\n"
		}
	}
	// What a doc comment line says, past its slashes, or false.
	doc := func(i int) (string, int, bool) {
		l := strings.TrimRight(lines[i], "\r\n")
		t := strings.TrimLeft(l, " \t")
		if !strings.HasPrefix(t, "///") || strings.HasPrefix(t, "////") {
			return "", 0, false
		}
		return t[3:], len(l) - len(t) + 3, true
	}
	indentOf := func(s string) int { return len(s) - len(strings.TrimLeft(s, " \t")) }
	n := 0
	for i := 0; i < len(lines); i++ {
		text, _, ok := doc(i)
		if !ok || strings.TrimSpace(text) != "Example:" {
			continue
		}
		base := indentOf(text)
		// The block: the lines below, indented further than base, and
		// blank comment lines between them.
		first, last := i+1, i
		for j := i + 1; j < len(lines); j++ {
			t, _, ok := doc(j)
			if !ok {
				break
			}
			if strings.TrimSpace(t) == "" {
				continue
			}
			if indentOf(t) <= base {
				break
			}
			last = j
		}
		if last < first || last+1 >= len(lines) {
			continue
		}
		name := "example_" + documented(f, last+1)
		for k := 2; declared[name]; k++ {
			name = fmt.Sprintf("example_%s_%d", documented(f, last+1), k)
		}
		declared[name] = true
		out[i] = "@test fn " + name + "() {\n"
		for j := first; j <= last; j++ {
			t, at, _ := doc(j)
			code := strings.Repeat(" ", at) + unqualify(t, pkg)
			out[j] = strings.TrimRight(code, " \t\r") + "\n"
		}
		out[last+1] = "}\n"
		i = last + 1
		n++
	}
	return strings.Join(out, ""), n
}

// documented names the declaration that starts at the given 0-based
// line, or under it past attributes and comments: what an example in
// the comment above it is the example of.
func documented(f *ast.File, line int) string {
	best, name := -1, "doc"
	for _, d := range f.Decls {
		at := d.Pos().Line - 1
		if at < line || (best >= 0 && at >= best) {
			continue
		}
		var n string
		switch d := d.(type) {
		case *ast.FuncDecl:
			n = d.Name
			if d.Receiver != nil {
				if t := typeName(d.Receiver.Type); t != "" {
					n = t + "_" + n
				}
			}
		case *ast.StructDecl:
			n = d.Name
		case *ast.EnumDecl:
			n = d.Name
		case *ast.InterfaceDecl:
			n = d.Name
		case *ast.TypeDecl:
			n = d.Name
		case *ast.ValueDecl:
			n = d.Name
		default:
			continue
		}
		best, name = at, n
	}
	return name
}

// typeName is the name of a receiver's type, without arguments.
func typeName(t ast.Type) string {
	if n, ok := t.(*ast.NamedType); ok && len(n.Path) > 0 {
		return n.Path[len(n.Path)-1]
	}
	return ""
}

// unqualify blanks pkg and its dot wherever pkg names a member, outside
// literals and inside the parts of an f-string, so that the columns of
// the rest stay where they are.
func unqualify(code, pkg string) string {
	toks, _ := lexer.All([]byte(code))
	b := []byte(code)
	for i, t := range toks {
		switch {
		case t.Kind == token.IDENT && t.Lit == pkg && i+1 < len(toks) && toks[i+1].Kind == token.PERIOD &&
			!(i > 0 && toks[i-1].Kind == token.PERIOD) && toks[i+1].Pos.Offset == t.Pos.Offset+len(pkg):
			for k := t.Pos.Offset; k <= t.Pos.Offset+len(pkg) && k < len(b); k++ {
				b[k] = ' '
			}
		case t.Kind == token.FSTRING:
			// The literal sits in the code after the f and the quote.
			at := strings.Index(code[t.Pos.Offset:], t.Lit)
			if at < 0 {
				continue
			}
			start := t.Pos.Offset + at
			lit := t.Lit
			for p := 0; p < len(lit); p++ {
				if lit[p] != '{' {
					continue
				}
				if p+1 < len(lit) && lit[p+1] == '{' {
					p++
					continue
				}
				end := strings.IndexByte(lit[p:], '}')
				if end < 0 {
					break
				}
				inner := unqualify(lit[p+1:p+end], pkg)
				copy(b[start+p+1:], inner)
				p += end
			}
		}
	}
	return string(b)
}
