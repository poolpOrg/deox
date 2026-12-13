package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// enumerateFor checks the header of for (i, x) in enumerate(xs) (#1540,
// the user's choice): enumerate takes what for takes. Over a List, a
// slice or an array, the loop walks xs as for x in xs does, borrowed,
// with the index beside each element: Iter becomes xs, and Enumerate
// keeps the call. Over anything else, an iterator, it is the prelude's
// enumerate called, with xs checked once. nil when the header is no
// such call: the caller checks it.
func (c *Checker) enumerateFor(s *ast.ForStmt) *operand {
	call := s.Enumerate
	arg := s.Iter
	if call == nil {
		call = c.enumerateCall(s)
		if call == nil {
			return nil
		}
		arg = call.Args[0].Value
	}
	c.walkedLiteral(arg)
	op := c.valueExpr(arg, nil, "enumerate")
	if op.mode != invalid && c.isCollection(op.typ) {
		// The call is not made, but its name is the prelude's
		// enumerate: hover and go-to-definition find it there.
		if id, ok := call.Fun.(*ast.Ident); ok {
			c.info.Uses[id] = c.fn.scope.Lookup(id.Name)
		}
		s.Enumerate, s.Iter = call, arg
		return op
	}
	if s.Enumerate != nil {
		// Checked again, for another instance: still a collection, or
		// said once already.
		return op
	}
	if c.prechecked == nil {
		c.prechecked = map[ast.Expr]*operand{}
	}
	c.prechecked[arg] = op
	return c.valueExpr(s.Iter, nil, "for")
}

// enumerateCall is the header's enumerate(xs), the prelude's, of one
// argument, under a pattern of two, or nil.
func (c *Checker) enumerateCall(s *ast.ForStmt) *ast.CallExpr {
	call, ok := unparenExpr(s.Iter).(*ast.CallExpr)
	if !ok || len(call.Args) != 1 || call.Args[0].Name != "" || call.Args[0].Spread {
		return nil
	}
	id, ok := call.Fun.(*ast.Ident)
	if !ok || id.Name != "enumerate" {
		return nil
	}
	f, ok := c.fn.scope.Lookup(id.Name).(*types.Func)
	if !ok || f.Pkg == nil || f.Pkg.Name != "prelude" {
		return nil
	}
	if tp, ok := s.Pattern.(*ast.TuplePat); !ok || len(tp.Elems) != 2 {
		return nil
	}
	return call
}

// walkedLiteral marks for x in [a, b, c]'s literal: it is only walked,
// and an array walks as a List does without allocating one.
func (c *Checker) walkedLiteral(e ast.Expr) {
	if lit, ok := unparenExpr(e).(*ast.ArrayLit); ok && lit.Type == nil {
		if c.arrayArgs == nil {
			c.arrayArgs = map[*ast.ArrayLit]bool{}
		}
		c.arrayArgs[lit] = true
	}
}

// enumerateValue refuses enumerate(xs) of a List, a slice or an array
// where it is no for loop's iterable: there it walks xs in place, and a
// value of it would have to hold xs. Its argument is checked once; for
// any other, the call goes on with it. ok is false when e is no call of
// the prelude's enumerate.
func (c *Checker) enumerateValue(e *ast.CallExpr, id *ast.Ident) (*operand, bool) {
	if id.Name != "enumerate" || len(e.Args) != 1 || e.Args[0].Name != "" || e.Args[0].Spread {
		return nil, false
	}
	if f, ok := c.fn.scope.Lookup(id.Name).(*types.Func); !ok || f.Pkg == nil || f.Pkg.Name != "prelude" {
		return nil, false
	}
	arg := e.Args[0].Value
	op := c.valueExpr(arg, nil, "enumerate")
	if op.mode == invalid || !c.isCollection(op.typ) {
		if c.prechecked == nil {
			c.prechecked = map[ast.Expr]*operand{}
		}
		c.prechecked[arg] = op
		return nil, false
	}
	if !c.isList(op.typ) {
		c.errorf(arg.Pos(), "enumerate walks a %s in place only as the iterable of a for loop over a pair, for (i, x) in enumerate(xs); anywhere else it takes an iterator", op.typ)
		return c.invalidOp(e.At), true
	}
	// The list's iterator, which consumes it: xs.into_iter(), or
	// (xs).into_iter() for more than a name, a call or a selection.
	edits := []token.Edit{{File: c.file, Off: e.End.Offset, End: e.End.Offset, New: ".into_iter()"}}
	switch arg.(type) {
	case *ast.Ident, *ast.SelectorExpr, *ast.CallExpr, *ast.IndexExpr, *ast.ParenExpr:
	default:
		edits = []token.Edit{{File: c.file, Off: forStart(arg), End: forStart(arg), New: "("}, {File: c.file, Off: e.End.Offset, End: e.End.Offset, New: ").into_iter()"}}
	}
	fix := &token.Fix{Title: "Write enumerate(xs.into_iter())", Edits: edits}
	c.fixf(arg.Pos(), fix, "enumerate walks a %s in place only as the iterable of a for loop over a pair, for (i, x) in enumerate(xs); anywhere else it takes the list's iterator, enumerate(xs.into_iter()), which consumes the list", op.typ)
	return c.invalidOp(e.At), true
}
