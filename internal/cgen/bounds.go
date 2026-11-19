package cgen

import (
	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/checker"
	"github.com/poolpOrg/aljunalang/internal/token"
	"github.com/poolpOrg/aljunalang/internal/types"
)

// Indices that need no bounds check (SPEC §2.6).
//
// Indexing is checked, always. A check is left out only where the
// source alone proves that it cannot fail, so that leaving it out
// changes nothing a program can observe:
//
//   - a constant index below the length of a fixed array, a[3];
//   - an index masked or reduced by a constant that keeps it below
//     the length of a fixed array, a[i & 15] and a[i % 16] on a [16]T;
//   - the variable of a `for i in lo..hi` loop, which cannot be
//     assigned, where lo is not negative and hi is a constant no
//     greater than the length of the fixed array indexed, a[i];
//   - the same variable where hi is xs.len() and xs, the collection
//     indexed, is a binding that cannot be assigned or changed for as
//     long as the loop runs: a borrowed parameter, a `let`.
//
// Anything else keeps its check: an index computed from the loop
// variable (a[i + 1]), a collection that the body could shorten, a
// bound that is a variable. Both backends ask indexProven.

// rangeFact is what a `for v in lo..hi` loop says about v while its
// body is generated.
type rangeFact struct {
	below int64      // v < below, a constant; 0 when the bound is not one
	lenOf *types.Var // v < lenOf.len(): the collection the bound was read from
}

// enterRange records the facts of a range loop over its variable and
// returns what leaves them again.
func (g *Gen) enterRange(s *ast.ForStmt) func() {
	r, ok := s.Iter.(*ast.RangeExpr)
	bp, isBind := s.Pattern.(*ast.BindPat)
	if !ok || !isBind || r.Hi == nil {
		return func() {}
	}
	v := g.info.Defs[bp]
	if v == nil || v.Mutable {
		return func() {}
	}
	// The loop variable never goes below lo: an unsigned type, or a
	// constant lo that is not negative.
	if b, basic := types.Underlying(v.Type).(*types.Basic); !basic || !b.IsUnsigned() {
		lo := int64(0)
		if r.Lo != nil {
			n, isConst := g.constInt(r.Lo)
			if !isConst {
				return func() {}
			}
			lo = n
		}
		if lo < 0 {
			return func() {}
		}
	}
	var f rangeFact
	if n, isConst := g.constInt(r.Hi); isConst {
		f.below = n
		if r.Inclusive {
			f.below = n + 1
		}
	} else if !r.Inclusive {
		f.lenOf = g.lenSource(r.Hi)
	}
	if f.below <= 0 && f.lenOf == nil {
		return func() {}
	}
	if g.ranges == nil {
		g.ranges = map[*types.Var]rangeFact{}
	}
	g.ranges[v] = f
	return func() { delete(g.ranges, v) }
}

// lenSource returns the variable xs when e is xs.len() and xs cannot be
// assigned, pushed to or shortened while a loop over 0..xs.len() runs:
// a borrowed parameter or a `let`, whose value is fixed, or a slice
// that is not a `var` (a view never changes its own length).
func (g *Gen) lenSource(e ast.Expr) *types.Var {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return nil
	}
	ci := g.info.Calls[call]
	if ci == nil || ci.Recv == nil || len(ci.Args) != 0 {
		return nil
	}
	isLen := ci.Kind == checker.CallBuiltin && ci.Builtin == "len"
	if ci.Kind == checker.CallMethod && ci.Fn != nil && ci.Fn.Builtin && ci.Fn.Name() == "len" && ci.Derefs == 0 {
		isLen = true
	}
	if !isLen {
		return nil
	}
	id, ok := unparen(ci.Recv).(*ast.Ident)
	if !ok {
		return nil
	}
	v, ok := g.info.Uses[id].(*types.Var)
	if !ok || v == nil || v.Mutable || v.Pkg != nil {
		return nil
	}
	if v.IsParam && v.Mode != ast.Borrow {
		return nil
	}
	return v
}

// indexProven reports whether the index of x is known, from the source
// alone, to be within the collection.
func (g *Gen) indexProven(x *ast.IndexExpr) bool {
	if len(x.Index) != 1 {
		return false
	}
	if _, slice := x.Index[0].(*ast.RangeExpr); slice {
		return false
	}
	idx := unparen(x.Index[0])
	xt := g.typeOf(x.X)
	if arr, ok := types.Underlying(xt).(*types.Array); ok {
		if n, isConst := g.constInt(idx); isConst {
			return n >= 0 && n < arr.Len
		}
		if b, ok := idx.(*ast.BinaryExpr); ok && indexUnsigned(g.typeOf(idx)) {
			switch b.Op {
			case token.AND:
				// i & c is at most c, whichever side c is on.
				for _, side := range []ast.Expr{b.X, b.Y} {
					if c, isConst := g.constInt(side); isConst && c >= 0 && c < arr.Len {
						return true
					}
				}
			case token.REM:
				if c, isConst := g.constInt(b.Y); isConst && c > 0 && c <= arr.Len {
					return true
				}
			}
		}
	}
	id, ok := idx.(*ast.Ident)
	if !ok {
		return false
	}
	v, ok := g.info.Uses[id].(*types.Var)
	if !ok || v == nil {
		return false
	}
	f, ok := g.ranges[v]
	if !ok {
		return false
	}
	if arr, isArr := types.Underlying(xt).(*types.Array); isArr && f.below > 0 && f.below <= arr.Len {
		return true
	}
	if f.lenOf != nil {
		if base, isIdent := unparen(x.X).(*ast.Ident); isIdent && g.info.Uses[base] == types.Object(f.lenOf) {
			switch u := types.Underlying(xt).(type) {
			case *types.Slice, *types.Array:
				return true
			case *types.Basic:
				return u.Kind == types.String || u.Kind == types.Bytes
			case *types.Opaque:
				return u.Name == "List"
			}
		}
	}
	return false
}

func indexUnsigned(t types.Type) bool {
	b, ok := types.Underlying(t).(*types.Basic)
	return ok && b.IsUnsigned()
}
