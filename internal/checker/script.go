package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/parser"
)

// A script is a file whose first line is #!, and its statements at the
// top level are the body of a main the checker writes for it,
// `fn main() -> Result[(), Error]`, ending in `return Ok` (SPEC §11.15).

// scriptMain gives the entry package's script its main. A script is a
// package of its own and has no fn main besides.
func (c *Checker) scriptMain(files []*ast.File) {
	var script *ast.File
	for _, f := range files {
		if len(f.Stmts) > 0 {
			script = f
		}
	}
	if script == nil {
		return
	}
	first := script.Stmts[0]
	if len(files) > 1 {
		c.file = script.Name
		c.errorf(first.Pos(), "a script is a package of its own, and its directory holds other .dx files; run it alone, deox run %s, or move it to a directory of its own", script.Name)
		return
	}
	for _, d := range script.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Name == "main" && fd.Receiver == nil && fd.Owner == nil {
			c.file = script.Name
			c.errorf(fd.At, "a script's statements at the top level are its main, so it has no fn main besides; move the statements into this fn main, or its body to the top level")
			return
		}
	}
	sk, err := parser.ParseFile(script.Name, []byte("fn main() -> Result[(), prelude.Error] { return Ok }"))
	if err != nil {
		panic("checker: the script's main does not parse: " + err.Error())
	}
	fd := sk.Decls[0].(*ast.FuncDecl)
	fd.At = first.Pos()
	ret := fd.Body.Stmts[0].(*ast.ReturnStmt)
	stmts := script.Stmts
	if _, ok := stmts[len(stmts)-1].(*ast.ReturnStmt); !ok {
		stmts = append(stmts[:len(stmts):len(stmts)], ret)
		c.scriptReturn = ret
	}
	fd.Body = &ast.Block{At: first.Pos(), Stmts: stmts, End: stmts[len(stmts)-1].Pos()}
	script.Decls = append(script.Decls, fd)
	c.scriptFn = fd
	c.scriptLets = map[string]bool{}
	for _, s := range script.Stmts {
		if l, ok := s.(*ast.LetStmt); ok {
			bindNames(l.Pattern, c.scriptLets)
		}
	}
}

// bindNames adds the names a pattern binds to names.
func bindNames(p ast.Pattern, names map[string]bool) {
	switch p := p.(type) {
	case *ast.BindPat:
		names[p.Name] = true
	case *ast.TuplePat:
		for _, e := range p.Elems {
			bindNames(e, names)
		}
	case *ast.VariantPat:
		for _, a := range p.Args {
			bindNames(a, names)
		}
	case *ast.StructPat:
		for _, f := range p.Fields {
			if f.Pat == nil {
				names[f.Name] = true
			} else {
				bindNames(f.Pat, names)
			}
		}
	}
}

// inScriptMain reports whether the code being checked is the script's
// main or a closure within it, which see its top-level lets.
func (c *Checker) inScriptMain() bool {
	fs := c.fn
	for fs != nil && fs.outer != nil {
		fs = fs.outer
	}
	return fs != nil && fs.fn != nil && fs.fn.Decl == c.scriptFn
}
