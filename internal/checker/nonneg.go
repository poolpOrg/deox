package checker

import (
	"reflect"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Indices are int (SPEC §4.1), and an index below zero is out of range
// as one past the end is: the bounds pass proves an index in range only
// where it also proves it at least zero. That is so of
//
//   - a value of an unsigned type, and a constant of at least zero;
//   - an index variable with a fact v >= c for c >= 0, or v >= xs.len(),
//     where it is used (`if i < 0 || i >= xs.len() { return }`);
//   - a local that is never negative: every value given to it is at
//     least zero, assuming the same of the locals it is computed from.
//
// A value is at least zero when it is a constant that is, has an
// unsigned type, is a length, a local that is never negative, a sum, a
// product or a quotient of such values (an overflow traps rather than
// wraps), a remainder or a right shift of one, a & with one, or a
// conversion of one that keeps its sign: the plain one, which traps
// unless the value fits, saturate, or a rename to or from a named type
// declared over the same integer. Not truncate, which wraps
// (i8.truncate(200) is -56), nor bits, from_bits or any other
// (#2489). A local's values are its initial value, what a
// `for v in lo..hi` gives it from lo up, and each assignment: v = e,
// v += e, v *= e, v /= e, v |= e and v ^= e with e at least zero,
// v %= e, v >>= e and v &= e with anything, and v -= k, or v = v - k,
// for a constant k when it is the first change of v in the body of an
// if or a while whose test says v >= c for some c >= k. A local whose
// address is taken (&v), or that a closure changes, is never one: what
// changes it is out of sight.
//
// The set is the largest one for which all of that holds, found by
// starting from every local and taking out those with a value that may
// be negative until none is left to take out: each value is at least
// zero where it is computed, so every value the local ever holds is.

// nonNegDef is one value given to a local: by a let, a range loop, or
// an assignment.
type nonNegDef struct {
	op  token.Kind // token.ASSIGN for a let and a loop
	val ast.Expr   // nil for a let without a value: the zero
	// guard is the least value of the local, from the test around a
	// v -= k that is the first change of v in its body; -1 when there
	// is none.
	guard int64
}

// nonNegLocals computes the locals of body that are never negative.
func (p *boundsPass) nonNegLocals(body *ast.Block) map[*types.Var]bool {
	defs := map[*types.Var][]nonNegDef{}
	out := map[*types.Var]bool{}
	candidate := func(v *types.Var) bool {
		return v != nil && p.stable(v) && !v.IsParam && types.IsInteger(v.Type)
	}
	// The least value an if's or a while's test gives each variable,
	// for the v -= k that first changes v in its body.
	guards := map[ast.Stmt]map[*types.Var]int64{}
	guarded := func(cond ast.Expr, b *ast.Block) {
		if cond == nil || b == nil {
			return
		}
		fs := p.cond(cond, true, facts{})
		for v, bs := range fs {
			least := int64(-1)
			for _, fb := range bs {
				if fb.kind == atLeast && fb.of == nil && fb.c > least {
					least = fb.c
				}
			}
			if least < 0 {
				continue
			}
			for _, s := range b.Stmts {
				if p.touches(s, v) {
					if guards[s] == nil {
						guards[s] = map[*types.Var]int64{}
					}
					guards[s][v] = least
					break
				}
			}
		}
	}
	walkAST(reflect.ValueOf(body), func(n any) {
		switch x := n.(type) {
		case *ast.IfStmt:
			if x.Let == nil {
				guarded(x.Cond, x.Then)
			}
		case *ast.WhileStmt:
			if x.Let == nil {
				guarded(x.Cond, x.Body)
			}
		}
	})
	walkAST(reflect.ValueOf(body), func(n any) {
		switch x := n.(type) {
		case *ast.LetStmt:
			if bp, ok := x.Pattern.(*ast.BindPat); ok {
				if v := p.c.info.Defs[bp]; candidate(v) {
					defs[v] = append(defs[v], nonNegDef{op: token.ASSIGN, val: x.Value, guard: -1})
					out[v] = true
				}
			}
		case *ast.ForStmt:
			bp, isBind := x.Pattern.(*ast.BindPat)
			r, isRange := unparenExpr(x.Iter).(*ast.RangeExpr)
			if isBind && isRange {
				if v := p.c.info.Defs[bp]; candidate(v) {
					defs[v] = append(defs[v], nonNegDef{op: token.ASSIGN, val: r.Lo, guard: -1})
					out[v] = true
				}
			}
		}
	})
	excluded := map[*types.Var]bool{}
	walkAST(reflect.ValueOf(body), func(n any) {
		switch x := n.(type) {
		case *ast.AssignStmt:
			id, ok := unparenExpr(x.LHS).(*ast.Ident)
			if !ok {
				return
			}
			v, _ := p.c.info.Uses[id].(*types.Var)
			if !out[v] {
				return
			}
			g := int64(-1)
			if m := guards[x]; m != nil {
				if c, ok := m[v]; ok {
					g = c
				}
			}
			defs[v] = append(defs[v], nonNegDef{op: x.Op, val: x.RHS, guard: g})
		case *ast.UnaryExpr:
			if x.Op == token.AND {
				if id, ok := unparenExpr(x.X).(*ast.Ident); ok {
					if v, _ := p.c.info.Uses[id].(*types.Var); v != nil {
						excluded[v] = true
					}
				}
			}
		}
	})
	for v := range excluded {
		delete(out, v)
	}
	for changed := true; changed; {
		changed = false
		for v := range out {
			for _, d := range defs[v] {
				if !p.nonNegDef(v, d, out) {
					delete(out, v)
					changed = true
					break
				}
			}
		}
	}
	return out
}

// nonNegDef reports whether d gives v a value of at least zero, the
// locals of set assumed never negative.
func (p *boundsPass) nonNegDef(v *types.Var, d nonNegDef, set map[*types.Var]bool) bool {
	is := func(e ast.Expr) bool { return p.nonNegExpr(e, nil, set) }
	switch d.op {
	case token.ASSIGN:
		if d.val == nil {
			return true // the zero
		}
		if b, ok := unparenExpr(d.val).(*ast.BinaryExpr); ok && b.Op == token.SUB && p.names(b.X, v) {
			k, isConst := p.constVal(b.Y)
			return isConst && k >= 0 && d.guard >= k
		}
		return is(d.val)
	case token.ADD_ASSIGN, token.MUL_ASSIGN, token.QUO_ASSIGN, token.OR_ASSIGN, token.XOR_ASSIGN:
		return is(d.val)
	case token.REM_ASSIGN, token.SHR_ASSIGN, token.AND_ASSIGN:
		return true
	case token.SUB_ASSIGN:
		k, isConst := p.constVal(d.val)
		return isConst && k >= 0 && d.guard >= k
	}
	return false
}

// names reports whether e is the variable v.
func (p *boundsPass) names(e ast.Expr, v *types.Var) bool {
	id, ok := unparenExpr(e).(*ast.Ident)
	return ok && p.c.info.Uses[id] == types.Object(v)
}

// nonNegExpr reports whether e is at least zero: by its type, as a
// constant, as a length, from the facts f where it is evaluated, or from
// the locals of set, which are never negative.
func (p *boundsPass) nonNegExpr(e ast.Expr, f facts, set map[*types.Var]bool) bool {
	e = unparenExpr(e)
	if c, ok := p.constVal(e); ok {
		return c >= 0
	}
	if isUnsigned(p.c.info.Types[e]) {
		return true
	}
	switch x := e.(type) {
	case *ast.Ident:
		v, _ := p.c.info.Uses[x].(*types.Var)
		return v != nil && p.nonNegVar(v, f, set)
	case *ast.BinaryExpr:
		l := func() bool { return p.nonNegExpr(x.X, f, set) }
		r := func() bool { return p.nonNegExpr(x.Y, f, set) }
		switch x.Op {
		case token.ADD, token.MUL, token.QUO, token.OR, token.XOR:
			return l() && r()
		case token.REM, token.SHR:
			return l()
		case token.AND:
			return l() || r()
		}
	case *ast.CallExpr:
		ci := p.c.info.Calls[x]
		if ci == nil {
			return false
		}
		if ci.Kind == CallConversion && len(ci.Args) == 1 && types.IsInteger(ci.ConvType) && (ci.Conv == "" || ci.Conv == "saturate" || ci.Conv == "rename") {
			// The plain conversion traps unless the value fits, and
			// saturate clamps to the type's range: either keeps the
			// sign; a rename, x as Count for a type declared over x's,
			// keeps the representation and so the value (main's review
			// of #2491, #2473). A wrapping one does not (#2489).
			return p.nonNegExpr(ci.Args[0], f, set)
		}
		if ci.Recv != nil && len(ci.Args) == 0 {
			name := ci.Builtin
			if ci.Kind == CallMethod && ci.Fn != nil && ci.Fn.Builtin {
				name = ci.Fn.Name()
			}
			return name == "len" || name == "cap"
		}
	}
	return false
}

// nonNegVar reports whether v is at least zero where the facts f hold.
func (p *boundsPass) nonNegVar(v *types.Var, f facts, set map[*types.Var]bool) bool {
	if isUnsigned(v.Type) || set[v] {
		return true
	}
	for _, b := range f[v] {
		if b.kind == atLeast && (b.of != nil || b.c >= 0) {
			return true
		}
	}
	return false
}

// indexAdd records in Info.IndexAdds the index a + b of x, a checked
// index of a collection, when the sum is a 64-bit signed integer and a
// or b is at least zero. Such a sum overflows only past the largest
// int, to a value below zero, which compares as unsigned past any
// length: the bounds check refuses it, so the add needs no check of its
// own. That is what lets i * n + j in a loop compile as tightly as it
// did when indices were unsigned.
func (p *boundsPass) indexAdd(x *ast.IndexExpr, f facts) {
	if len(x.Index) != 1 || p.c.info.InBounds[x] || !p.indexable(x) {
		return
	}
	b, ok := unparenExpr(x.Index[0]).(*ast.BinaryExpr)
	if !ok || b.Op != token.ADD {
		return
	}
	bt := intBasic(p.c.info.Types[b])
	if bt == nil || bt.IsUnsigned() || intWidth(bt) != 64 {
		return
	}
	if p.nonNegExpr(b.X, f, p.nonneg) || p.nonNegExpr(b.Y, f, p.nonneg) {
		p.c.info.IndexAdds[b] = true
	}
}

// safeConv records in Info.SafeOps a conversion of a signed integer
// that is at least zero to an unsigned type as wide or wider, which
// cannot trap: xs.len() as u64.
func (p *boundsPass) safeConv(x *ast.CallExpr, f facts) {
	ci := p.c.info.Calls[x]
	if ci == nil || ci.Kind != CallConversion || ci.Conv != "" || len(ci.Args) != 1 {
		return
	}
	from := intBasic(p.c.info.Types[ci.Args[0]])
	to := intBasic(ci.ConvType)
	if from == nil || to == nil || from.IsUnsigned() || !to.IsUnsigned() || intWidth(to) < intWidth(from) {
		return
	}
	if p.nonNegExpr(ci.Args[0], f, p.nonneg) {
		p.c.info.SafeOps[x] = true
	}
}
