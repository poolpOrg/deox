package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// Bounded time under @realtime (docs/effects.md, SPEC §6.1). A loop that
// nothing bounds, a while, a loop or a for over an iterator, and a
// recursion, are refused in what a @realtime function reaches. A for
// over a range or a collection is bounded by it. @bound(n) is the way
// out: before a loop it promises at most n rounds, before a function
// at most n calls of itself under one another. n is a constant size
// above 0. The promise is trusted, as a builtin's effects are, and
// `deox test -effects` aborts on a round or a call past it.

// checkLoopAttrs checks the attributes written before a loop: @bound
// is the only one.
func (c *Checker) checkLoopAttrs(attrs []*ast.Attr) {
	for _, a := range attrs {
		if a.Name != "bound" {
			if _, ok := attrKinds[a.Name]; ok {
				c.errorf(a.At, "@%s does not go before a loop; @bound(n) is the attribute a loop takes", a.Name)
			} else {
				c.errorf(a.At, "unknown attribute @%s; a loop takes @bound(n), the most rounds it runs", a.Name)
			}
			continue
		}
		c.checkBoundAttr(a, "rounds the loop runs")
	}
	seen := false
	for _, a := range attrs {
		if a.Name == "bound" {
			if seen {
				c.errorf(a.At, "@bound is written twice; remove one")
			}
			seen = true
		}
	}
}

// checkBoundAttr checks @bound's argument, in the scope it is written
// in: one constant size above 0. what says what it bounds.
func (c *Checker) checkBoundAttr(a *ast.Attr, what string) {
	if len(a.Args) != 1 || (a.ArgNames != nil && a.ArgNames[0] != "") {
		c.errorf(a.At, "@bound takes one argument, the most %s, a constant size above 0: @bound(64)", what)
		return
	}
	x := a.Args[0]
	op := c.expr(x, types.Typ[types.Size])
	if op.mode == invalid {
		return
	}
	if !c.assignable(op, types.Typ[types.Size]) {
		c.errorf(x.Pos(), "@bound takes a size, and this has type %s", op.typ)
		return
	}
	r, _ := c.constRat(x, c.fn.scope, 0)
	if r == nil || !r.IsInt() {
		c.errorf(x.Pos(), "@bound takes the most %s as a constant, known when the program is built: a literal or a const, @bound(64)", what)
		return
	}
	n := r.Num()
	if n.Sign() <= 0 || !n.IsUint64() {
		c.errorf(x.Pos(), "@bound(%s) bounds nothing: the most %s is a size above 0", n, what)
		return
	}
	c.info.Consts[x] = &Folded{Int: n}
}

// Bound is the n of the @bound(n) among attrs, and whether there is
// one the checker accepted.
func Bound(info *Info, attrs []*ast.Attr) (uint64, bool) {
	a := attrOf(attrs, "bound")
	if a == nil || len(a.Args) != 1 {
		return 0, false
	}
	k := info.Consts[a.Args[0]]
	if k == nil || k.IsFloat || k.Int == nil || k.Int.Sign() <= 0 || !k.Int.IsUint64() {
		return 0, false
	}
	return k.Int.Uint64(), true
}

// LoopAttrs are the attributes written before a loop statement, nil
// for any other statement.
func LoopAttrs(s ast.Stmt) []*ast.Attr {
	switch l := s.(type) {
	case *ast.ForStmt:
		return l.Attrs
	case *ast.WhileStmt:
		return l.Attrs
	case *ast.LoopStmt:
		return l.Attrs
	}
	return nil
}

// HasBound reports whether fn, or a loop in its body, carries @bound:
// the sanitizer of `deox test -effects` counts them, in C.
func HasBound(fn *types.Func) bool {
	if fn == nil || fn.Decl == nil {
		return false
	}
	if hasAttr(fn.Decl.Attrs, "bound") {
		return true
	}
	found := false
	if fn.Decl.Body != nil {
		walkChildren(fn.Decl.Body, func(n any) bool {
			if s, ok := n.(ast.Stmt); ok && hasAttr(LoopAttrs(s), "bound") {
				found = true
			}
			return !found
		})
	}
	return found
}

// unboundedLoop records, for the effects pass, a loop that nothing
// bounds: it breaks @realtime alone.
func (e *effectsPass) unboundedLoop(ef *effectFunc, s ast.Stmt) {
	if hasAttr(LoopAttrs(s), "bound") {
		return
	}
	var what, fix string
	switch l := s.(type) {
	case *ast.WhileStmt:
		what = "loops while a condition holds, which bounds nothing"
		if l.Let != nil {
			what = "loops while a pattern matches, which bounds nothing"
		}
		fix = "bound its rounds with @bound(n), or loop over a range"
	case *ast.LoopStmt:
		what = "loops until a break, which bounds nothing"
		fix = "bound its rounds with @bound(n), or loop over a range"
	case *ast.ForStmt:
		what = "loops over an iterator, which may not end"
		fix = "bound its rounds with @bound(n), or loop over a range or a collection"
	default:
		return
	}
	ef.sources = append(ef.sources, effectSource{pos: s.Pos(), breaks: Realtime, what: what, fix: fix})
}
