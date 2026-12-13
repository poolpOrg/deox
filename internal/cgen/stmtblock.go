package cgen

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// tempBlock reports whether the statement s is written in a C block of
// its own, which holds its temporaries. The temps are declared where
// they are made, at the function's scope otherwise, and most have their
// address taken (passed to copy, drop and method helpers), so the C
// compiler cannot give one statement's slots to the next: a frame was
// the sum of every temp of the function (stack-frames notes).
//
// A temp of a statement lives no longer than the statement in deox
// (SPEC §2.2), and the checker refuses every way a later statement could
// reach one: a borrow of a temporary past its statement ("this borrows
// a temporary that is destroyed at the end of the statement"), a slice
// kept in a struct, a tuple or a generic type (an Option, a Result, a
// List), a borrow returned from a parameter passed by value, a closure
// keeping a borrow past its scope, and & of anything but a mutable
// variable, field or element, so that no raw pointer is ever taken of a
// temp (checker testdata/err/tempborrows.dx holds each refusal). A
// closure's environment is on the stack only when the checker finds it
// does not escape (ClosureInfo.Escapes), which is when it is passed
// straight to a parameter that is not own: the callee cannot keep it,
// so it ends with the call, inside the statement. Any other closure, one
// a variable, a field or a collection holds, has its environment from
// malloc or none. An interface value owns its box or lends one declared
// at the function's scope (lendInto), and a string or a List owns a
// counted buffer on the heap. The one value left that could reach into a
// temp is a slice, through a temp copy of a named owner the C code
// made: a let or an assignment of a type holding one, or whose variable
// the checker marks as a borrow, keeps its temps where they were
// (escapes).
func (g *Gen) tempBlock(s ast.Stmt) bool {
	if g.fn == nil {
		return false
	}
	switch s := s.(type) {
	case *ast.ExprStmt, *ast.SendStmt, *ast.ReturnStmt, *ast.IfStmt, *ast.ForStmt, *ast.WhileStmt, *ast.LoopStmt:
		return true
	case *ast.AssignStmt:
		var t types.Type
		if id, ok := s.LHS.(*ast.Ident); ok {
			if v, ok := g.info.Uses[id].(*types.Var); ok {
				t = v.Type
			}
		} else if rt, ok := g.info.Types[s.LHS]; ok {
			t = rt
		}
		return t != nil && !escapes(g.subst(t), map[types.Type]bool{})
	case *ast.LetStmt:
		p, ok := s.Pattern.(*ast.BindPat)
		if !ok || s.Value == nil {
			return false // a pattern's bindings are declared where they are taken apart
		}
		v := g.info.Defs[p]
		if v == nil || v.Borrowed || v.MutBind || g.info.Borrowed[s.Value] || g.info.PlaceReturns[s.Value] {
			return false
		}
		return !escapes(g.subst(v.Type), map[types.Type]bool{})
	}
	return false
}

// predeclare declares the variable of the let s before the statement's
// block, where a later statement reads it; the let assigns it.
func (g *Gen) predeclare(s *ast.LetStmt) {
	v := g.info.Defs[s.Pattern.(*ast.BindPat)]
	t := g.subst(v.Type)
	cv := g.newLocal(v, t)
	if !cv.inFrame {
		g.w("%s %s;", g.cType(t), cv.name)
	}
	g.fn.letVar = cv
}

// escapes reports whether a value of type t holds a slice, at any depth:
// the value a statement's C code may make point into one of its own
// temps (tempBlock).
//
// Raw pointers are not here, and that rests on one refusal: the
// checker allows & only of a mutable variable, field or element, so
// that even in unsafe no pointer is taken of a temporary ("& needs a
// mutable variable, field, or element"). Were that loosened, a *T kept
// in a let could point into a block that has ended, and *types.Ptr
// would have to join the cases below. TestEscapesRawPointers fails when
// the checker accepts & of a temporary while escapes says no for *T.
func escapes(t types.Type, seen map[types.Type]bool) bool {
	if t == nil || seen[t] {
		return false
	}
	seen[t] = true
	switch x := t.(type) {
	case *types.Slice:
		return true
	case *types.Array:
		return escapes(x.Elem, seen)
	case *types.Tuple:
		for _, e := range x.Elems {
			if escapes(e, seen) {
				return true
			}
		}
		return false
	case *types.Named:
		for _, a := range x.Args {
			if escapes(a, seen) {
				return true
			}
		}
		return escapes(x.Underlying(), seen)
	case *types.Struct:
		for _, f := range x.Fields {
			if escapes(f.Type, seen) {
				return true
			}
		}
		return false
	case *types.Enum:
		for _, v := range x.Variants {
			for _, f := range v.Fields {
				if escapes(f.Type, seen) {
					return true
				}
			}
		}
		return false
	}
	return false
}
