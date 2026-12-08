package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// Where a value result lies (#608 step 11, docs/borrowed-results.md,
// part 2). The result of a function lies in its parameter p when every
// return gives a part of p: p itself, a field of it, an element, a
// payload, or the result of a call that lies in an argument that is
// itself a part of p. A return of anything else, a value made here or
// a part of another parameter, makes the result a value of its own.
//
// This is what `-> borrow T from p` says today, found and not written.
// It is recorded here, beside the signature, and changes nothing yet:
// a written `-> borrow T` is still what the checker and the backends
// read, and the checks of a borrowed result's returns still hold it to
// what it says. A call of a function whose result lies only by this
// inference gives an owned result, so a function that returns such a
// call's result is a value of its own here (part 2b reads the fact at
// the call). Functions of a package are checked callee first where
// they can be, so the fact comes from below, and a cycle of calls
// lies in nothing: it costs a count, never a wrong result.

// LiesIn is the parameter a function's value result lies in, and the
// line of the first return that gave a part of it.
type LiesIn struct {
	Param string
	Recv  bool
	Line  int
}

// noteLie records what the returned value op is a part of, for a
// function whose result is a value; a closure's returns are its own.
func (c *Checker) noteLie(op *operand) {
	fs := c.fn
	if fs == nil || fs.outer != nil || fs.fn == nil || fs.sig == nil || fs.sig.Result == nil || !types.IsValue(fs.sig.Result) || types.IsTrivial(fs.sig.Result) {
		return
	}
	if !op.borrowed {
		// A constant owns nothing a caller could count: None, a variant
		// with no payload, a literal. It lies wherever the rest does.
		if !ownsNothing(op) {
			fs.liesNot = true
		}
		return
	}
	// A borrow joined with a value one branch made, or an or whose
	// fallback makes one, is not a part of a parameter; a constant in a
	// branch is not such a value (joinValues, orExpr).
	if op.lieOwns {
		fs.liesNot = true
		return
	}
	places := append(c.placesOf(op), op.lieAlso...)
	if len(places) == 0 {
		fs.liesNot = true
		return
	}
	for _, p := range places {
		r := borrowRoot(p.root)
		if r == nil || !r.IsParam || (fs.lies != nil && r != fs.lies) {
			fs.liesNot = true
			return
		}
		if fs.lies == nil {
			fs.lies, fs.liesLine = r, op.pos.Line
		}
	}
}

// recordLie stores what fd's returns said, once its body is checked:
// a body checked again replaces what an earlier check found.
func (c *Checker) recordLie(fd *funcDecl, fs *funcState) {
	if fd == nil || fd.obj == nil {
		return
	}
	if fs.lies == nil || fs.liesNot {
		delete(c.info.Lies, fd.obj)
		return
	}
	in := LiesIn{Param: fs.lies.Name(), Line: fs.liesLine}
	if sig := fd.obj.Sig; sig != nil && sig.Recv != nil && fd.decl.Receiver != nil && fd.decl.Receiver.Name == in.Param {
		in.Recv = true
	}
	c.info.Lies[fd.obj] = in
}

// ownsNothing says whether the returned op is a constant that holds no
// buffer of its own: a literal, or an enum variant without a payload
// (None among them), written bare or qualified. A variable is never
// one, whatever its name: a local named Empty is not the variant.
func ownsNothing(op *operand) bool {
	if op.v != nil {
		return false
	}
	e := op.expr
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	name := ""
	switch x := e.(type) {
	case *ast.BasicLit:
		return true
	case *ast.Ident:
		name = x.Name
	case *ast.SelectorExpr:
		name = x.Sel
	default:
		return false
	}
	n, ok := op.typ.(*types.Named)
	if !ok {
		return false
	}
	en, ok := n.Underlying().(*types.Enum)
	if !ok {
		return false
	}
	v := en.Lookup(name)
	return v != nil && len(v.Fields) == 0
}
