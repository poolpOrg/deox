package checker

import (
	"fmt"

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
// borrow of an @arena struct or an Option of one, or something that
// owns storage of its own, a string, a List[int], a ref T, which the
// arena drops when it is released. What has a destructor is refused: it
// would run at the release, not when the value is last used.
func (c *Checker) arenaField(st, name string, ft types.Type, pos token.Pos) {
	if c.deferBounds {
		// Declarations are still being resolved: whether what the field
		// holds has a destructor depends on methods not all seen yet.
		file := c.file
		c.pendingBounds = append(c.pendingBounds, func() {
			saved := c.file
			c.file = file
			c.arenaField(st, name, ft, pos)
			c.file = saved
		})
		return
	}
	if arenaView(ft) {
		return
	}
	if holdsView(ft) {
		c.errorf(pos, "field %s of the @arena struct %s is %s; an @arena struct holds what an arena made as borrow T or Option[borrow T] of an @arena struct, and no other borrow (docs/arenas.md)", name, st, ft)
		return
	}
	if types.IsTrivial(ft) {
		return
	}
	if d, why := destructorIn(ft, map[*types.Named]bool{}); d != nil {
		what := fmt.Sprintf("%s, which %s", ft, why)
		if !types.Identical(d, ft) {
			what = fmt.Sprintf("%s, which holds %s, which %s", ft, d, why)
		}
		c.errorf(pos, "field %s of the @arena struct %s is %s; the arena would drop it when it is released, not when it is last used. Keep the %s as an ordinary owner beside the arena, and give the node what it needs to find it, such as an index (docs/arenas.md)", name, st, what, d)
	}
}

// arenaMutField checks a mut field of an @arena struct, one assigned
// through a shared borrow: a borrow, an Option of one, or a plain value.
// Replacing one leaves nothing dangling, since what a borrow pointed at
// stays in the arena, and destroys nothing. Replacing an owned value
// would drop the old one while a borrow of it may still be in use.
func (c *Checker) arenaMutField(st, name string, ft types.Type, pos token.Pos) {
	if arenaView(ft) || (types.IsTrivial(ft) && !holdsView(ft)) {
		return
	}
	c.errorf(pos, "field %s of the @arena struct %s is mut and %s, which owns what it holds: replacing it would drop the old value while a borrow of it may still be in use. A mut field is a borrow T, an Option[borrow T] or a plain value; make the field a borrow of a value made in the arena, or leave it without mut (docs/arenas.md)", name, st, ft)
}

// arenaAssign checks n.f = v (or n.f += v) where f is a mut field of
// what an arena made, assigned whole through the borrow n. A borrow it
// stores must be of the arena n is of, as make requires of a literal.
func (c *Checker) arenaAssign(s *ast.AssignStmt, lhs *operand) {
	rhs := c.valueExpr(s.RHS, lhs.typ, "assignment")
	if rhs.mode == invalid {
		return
	}
	c.fixOpen(rhs, lhs.typ)
	if s.Op != token.ASSIGN {
		switch {
		case !types.IsNumeric(lhs.typ):
			c.errorf(s.At, "%s needs a numeric target, not %s; write the assignment out: n.%s = n.%s %s value", s.Op, lhs.typ, lhs.arenaMut, lhs.arenaMut, opOfAssign(s.Op))
		case s.Op >= token.REM_ASSIGN && !types.IsInteger(lhs.typ):
			c.errorf(s.At, "%s needs an integer target, not %s", s.Op, lhs.typ)
		case !c.assignable(rhs, lhs.typ):
			c.errorf(rhs.pos, "cannot use %s with %s of type %s", c.describe(rhs), s.Op, lhs.typ)
		case rhs.isUntyped():
			c.recordType(rhs, lhs.typ)
		}
		return
	}
	c.assignTo(rhs, lhs.typ, "assignment to the mut field "+lhs.arenaMut, rhs.pos)
	if arenaView(lhs.typ) {
		same := map[*types.Var]bool{}
		for _, p := range c.placesOf(lhs) {
			same[p.root] = true
		}
		for _, p := range c.placesOf(rhs) {
			if !same[p.root] {
				c.errorf(rhs.pos, "this stores a borrow of %s in %s, a field of what another arena made, or of an arena not known to be the same here; what an arena's value points to must be in the same arena. Assign it where both are borrows of one arena variable (docs/arenas.md)", rootName(p), lhs.arenaMut)
				break
			}
		}
	}
	c.consume(rhs, "assign")
}

// arenaSelection returns the selection of e when e reads a field of
// what an arena made, through its borrow: n.f, for n a borrow T.
func (c *Checker) arenaSelection(e ast.Expr) *Selection {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	if s := c.info.Selections[sel]; s != nil && s.Kind == SelField && types.ArenaPtr(s.Recv) != nil {
		return s
	}
	return nil
}

// destructorIn finds, in t or in what it holds, a type whose drop does
// something besides freeing memory: one that declares fn drop, or a
// file or a connection, which dropping closes. An interface or a closure
// may hold one without its type saying so. why says which.
func destructorIn(t types.Type, seen map[*types.Named]bool) (types.Type, string) {
	switch x := t.(type) {
	case *types.Tuple:
		for _, e := range x.Elems {
			if d, why := destructorIn(e, seen); d != nil {
				return d, why
			}
		}
	case *types.Array:
		return destructorIn(x.Elem, seen)
	case *types.Ref:
		return destructorIn(x.Elem, seen)
	case *types.Chan:
		return destructorIn(x.Elem, seen)
	case *types.Signature:
		if x.Extern == "" {
			return t, "is a closure, and may own a value with a destructor"
		}
	case *types.Named:
		if seen[x] {
			return nil, ""
		}
		seen[x] = true
		if x.Method("drop") != nil {
			return t, "has a destructor (fn drop)"
		}
		for _, a := range x.Args {
			if d, why := destructorIn(a, seen); d != nil {
				return d, why
			}
		}
		switch u := x.Underlying().(type) {
		case *types.Struct:
			for _, f := range u.Fields {
				if d, why := destructorIn(f.Type, seen); d != nil {
					return d, why
				}
			}
		case *types.Enum:
			for _, v := range u.Variants {
				for _, f := range v.Fields {
					if d, why := destructorIn(f.Type, seen); d != nil {
						return d, why
					}
				}
			}
		case *types.Interface:
			return t, "is an interface, and may hold a value with a destructor"
		case *types.Opaque:
			switch x.Obj.Name() {
			case "File", "Listener", "Conn", "Udp", "Child":
				return t, "closes what it holds when it is dropped"
			}
		default:
			return destructorIn(u, seen)
		}
	}
	return nil, ""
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
