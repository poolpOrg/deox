package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// print(x, to: w) and println(x, to: w) write the line to w, which is
// anything with a write(data: string) method that returns a Result, as
// an io.Writer has: a file, a socket, standard error, a buffer (SPEC
// §5.5). Each is the call
//
//	printed(w.write(x + "\n"))
//
// println adds the newline for good. print adds it for now, as it
// does to standard output, until it stops adding one anywhere (#899):
// printNewline is the one place that says so.
//
// where the prelude's printed takes the write's Result and drops it,
// so a failed write is dropped as one to standard output is. The call
// is rewritten where it stands, before it is checked, so that the
// checker, the build-time evaluator and both backends see a method
// call like any other: the destination's own rules apply (a write that
// changes it needs a mutable place, a write that parks parks the
// task), and print needs no runtime of its own for it. This is why it
// works wherever the destination does, a freestanding target included.

// printTo rewrites e when it is the prelude's print with a
// destination, and reports whether it was: the caller then checks e as
// the call it has become. A second argument that is not named is
// refused here, with the name it needs.
// printNewline says whether print, like println, adds a newline. It
// does until #899's last step, which sets it to false with the
// runtime's print.
const printNewline = true

func (c *Checker) printTo(e *ast.CallExpr) bool {
	id, ok := e.Fun.(*ast.Ident)
	if !ok || (id.Name != "print" && id.Name != "println") || len(e.Args) < 2 || c.trapIdents[id] {
		return false
	}
	name := id.Name
	fn, ok := c.fn.scope.Lookup(name).(*types.Func)
	if !ok || fn != c.prelude.Scope.LookupLocal(name) {
		// A print of the program's own.
		return false
	}
	var text, to *ast.Arg
	why := ""
	for _, a := range e.Args {
		switch {
		case a.Spread:
			return false
		case a.Name == "to" && to == nil:
			to = a
		case a.Name == "to":
			why = name + " takes one destination; for two, print twice"
		case (a.Name == "" || a.Name == "s") && text == nil && to == nil:
			text = a
		case a.Name == "" && to != nil:
			why = "the destination comes last, after what is printed: " + name + "(x, to: w)"
		case a.Name == "":
			why = name + " prints one value; to print to something else than standard output, name it: " + name + "(x, to: w), where w has a write method, as os.stderr(), a file and a socket have"
		default:
			why = name + " has no parameter " + a.Name + "; it takes what to print and, by name, where: " + name + "(x, to: w)"
		}
		if why != "" {
			c.errorf(a.At, "%s", why)
			// What is left is a print of what it prints alone, which
			// the caller checks; the rest is checked here, once.
			keep := e.Args[0]
			for _, b := range e.Args {
				if b.Name == "" {
					keep = b
					break
				}
			}
			for _, b := range e.Args {
				if b != keep {
					c.expr(b.Value, nil)
				}
			}
			e.Args = []*ast.Arg{{At: keep.At, Value: keep.Value}}
			return false
		}
	}
	if text == nil || to == nil {
		return false
	}
	// &w is how an argument that the call changes is written; the
	// method call that this becomes takes the place itself.
	dest := to.Value
	amp := false
	if u, ok := dest.(*ast.UnaryExpr); ok && u.Op == token.AND {
		dest = u.X
		amp = true
	}
	at := e.At
	var line ast.Expr = text.Value
	if name == "println" || printNewline {
		line = &ast.BinaryExpr{At: text.At, Op: token.ADD, X: text.Value, Y: &ast.BasicLit{At: text.At, Kind: token.RAWSTRING, Lit: "\n"}}
	}
	write := &ast.CallExpr{
		At:   to.At,
		Fun:  &ast.SelectorExpr{At: to.At, X: dest, Sel: "write"},
		Args: []*ast.Arg{{At: text.At, Value: line}},
		End:  e.End,
	}
	fun := &ast.Ident{At: at, Name: "printed"}
	c.trapIdents[fun] = true
	c.printCalls[fun] = true
	c.printDests[write.Fun.(*ast.SelectorExpr)] = true
	c.printAmps[write.Fun.(*ast.SelectorExpr)] = amp
	e.Fun = fun
	e.Args = []*ast.Arg{{At: to.At, Value: write}}
	return true
}

// printDest holds a checked print(x, to: w) to the way an argument is
// written: &w when the destination's write changes it, as a buffer's
// does, and w alone when it does not, as a file's or a socket's.
func (c *Checker) printDest(e *ast.CallExpr) {
	if len(e.Args) != 1 {
		return
	}
	write, ok := e.Args[0].Value.(*ast.CallExpr)
	if !ok {
		return
	}
	sel, ok := write.Fun.(*ast.SelectorExpr)
	if !ok || !c.printDests[sel] {
		return
	}
	s := c.info.Selections[sel]
	if s == nil || s.Kind != SelMethod || s.Sig == nil || s.Sig.Recv == nil {
		return
	}
	changes := s.Sig.Recv.Mode == ast.Mut
	switch amp := c.printAmps[sel]; {
	case changes && !amp:
		c.errorf(sel.At, "%s's write changes it, so the destination is written with &, as an argument that a call changes is: print(x, to: &w)", s.Recv)
	case !changes && amp:
		c.errorf(sel.At, "%s's write does not change it, so the destination is written without &: print(x, to: w)", s.Recv)
	}
}
