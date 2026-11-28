package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Arenas (docs/arenas.md): `a.make(T{...})` puts a value of an @arena
// struct T in the arena a and gives back `borrow T`, a view of a, as a
// slice is a view of what it slices; the rules of views (SPEC §2.2) keep
// it, and everything that holds it, inside the scope of a. An @arena
// struct is the one struct that may hold such views, of its own arena:
// make checks that every one its literal holds was made by the same.

// arenaField checks a field of an @arena struct: a plain value, a
// borrow of an @arena struct, or an Option of one. What owns heap
// storage would need the arena to drop it, which it does not yet.
func (c *Checker) arenaField(st, name string, ft types.Type, pos token.Pos) {
	if arenaView(ft) {
		return
	}
	if types.IsTrivial(ft) && !holdsView(ft) {
		return
	}
	c.errorf(pos, "field %s of the @arena struct %s is %s; an @arena struct holds plain values, borrow T and Option[borrow T] of @arena structs, and nothing that owns storage of its own, which the arena would have to drop (docs/arenas.md)", name, st, ft)
}

// borrowType reads `borrow T` written as a type: T is an @arena struct.
func (c *Checker) borrowType(t *ast.BorrowType, scope *types.Scope) types.Type {
	elem := c.typeOf(t.Elem, scope)
	if elem == types.Typ[types.Invalid] {
		return elem
	}
	if !types.IsArenaType(elem) {
		c.errorf(t.At, "borrow %s names what an arena made, and %s is not an @arena struct; a borrowed parameter is written without borrow", elem, elem)
		return types.Typ[types.Invalid]
	}
	return &types.Ptr{Elem: elem, Arena: true}
}

// optionOfArena reports whether arg, given for tp, is the borrow an
// Option[borrow T] holds: the one view a type argument may be.
func (c *Checker) optionOfArena(tp *types.TypeParam, arg types.Type) bool {
	if types.ArenaPtr(arg) == nil || c.optionType == nil {
		return false
	}
	return len(c.optionType.TypeParams) == 1 && c.optionType.TypeParams[0] == tp
}

// isArena reports whether t is std/arena's Arena.
func isArena(t types.Type) bool {
	n, ok := t.(*types.Named)
	return ok && n.Obj != nil && n.Obj.Name() == "Arena" && n.Obj.Pkg != nil && n.Obj.Pkg.Path == "arena"
}

// ArenaMake describes a.make(T{...}): the type it makes.
type ArenaMake struct {
	Type *types.Named
	Fn   *ast.FuncDecl // the function it is in, which the LLVM backend leaves to C
}

// arenaMake checks a.make(T{...}); ok is false when e is no such call.
func (c *Checker) arenaMake(e *ast.CallExpr) (*operand, bool) {
	sel, ok := e.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel != "make" {
		return nil, false
	}
	// The arena is a variable: what make gives back is a view of it,
	// tracked from that variable.
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return nil, false
	}
	if v, ok := c.fn.scope.Lookup(id.Name).(*types.Var); !ok || v.Type == nil || !isArena(v.Type) {
		return nil, false
	}
	recv := c.valueExpr(sel.X, nil, "arena")
	if recv.mode == invalid {
		return recv, true
	}
	if len(e.Args) != 1 || e.Args[0].Name != "" || e.Args[0].Spread {
		c.errorf(e.At, "make takes the value to put in the arena, an @arena struct literal: a.make(Node{ ... })")
		return c.invalidOp(e.At), true
	}
	lit, isLit := e.Args[0].Value.(*ast.StructLit)
	if !isLit {
		c.errorf(e.Args[0].Value.Pos(), "make takes an @arena struct literal, written in the call: a.make(Node{ ... }); the value is built in the arena")
		return c.invalidOp(e.At), true
	}
	saved := c.arenaLit
	c.arenaLit, c.arenaLitPlaces = lit, nil
	op := c.expr(lit, nil)
	places := c.arenaLitPlaces
	c.arenaLit, c.arenaLitPlaces = saved, nil
	if op.mode == invalid {
		return op, true
	}
	n, ok := op.typ.(*types.Named)
	if !ok || !types.IsArenaType(n) {
		c.errorf(lit.Pos(), "%s is not an @arena struct; an arena makes the structs declared @arena struct", op.typ)
		return c.invalidOp(e.At), true
	}
	for _, p := range places {
		if recv.v == nil || p.root != recv.v {
			c.errorf(lit.Pos(), "this %s holds a borrow of %s, and make puts it in another arena; what an arena's value points to must be in the same arena", n, rootName(p))
			break
		}
	}
	var fd *ast.FuncDecl
	for fs := c.fn; fs != nil; fs = fs.outer {
		if fs.outer == nil && fs.fn != nil {
			fd = fs.fn.Decl
		}
	}
	c.info.ArenaMakes[e] = &ArenaMake{Type: n, Fn: fd}
	// A view of the arena, as a slice of it would be.
	out := *recv
	out.typ = &types.Ptr{Elem: n, Arena: true}
	out.pos = e.At
	out.expr = nil
	out.borrowed = true
	out.mutable = false
	out.mutRef = false
	out.field = false
	return &out, true
}

func rootName(p borrowPlace) string {
	if p.root == nil {
		return "a value of its own"
	}
	return p.root.Name()
}

// viewOfPayload makes Some(n), n a borrow of an arena's value, view what
// n views: an Option of such a borrow is a view as the borrow is.
func (c *Checker) viewOfPayload(op *operand, t types.Type, p *operand) {
	if p == nil || p.mode != value || types.ArenaPtr(p.typ) == nil || !arenaView(t) {
		return
	}
	op.v, op.path, op.closed, op.srcs, op.roots, op.tempRef, op.derefs = p.v, p.path, p.closed, p.srcs, p.roots, p.tempRef, p.derefs
	op.borrowed = true
}
