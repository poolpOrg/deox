package checker

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Bounds (SPEC §2.6). Every index is checked at run time unless the
// source proves it within the collection, and an index the source
// proves outside it is an error. The proofs are of a few shapes, each
// sound on its own:
//
//   - a constant index, or one masked or reduced by a constant, on a
//     fixed array;
//   - xs[xs.len() - k] for a constant k of at least 1: the subtraction
//     traps when it would go below zero;
//   - an index variable v, or v + j for a constant j, with a fact about
//     v where the index is evaluated: v + k < c or v + k < xs.len() for
//     a constant k of at least j, from a `for v in lo..hi` loop or from
//     a test that guards the code, `if v < xs.len() { .. }`,
//     `while v + 1 < xs.len() { .. }`, `if v < xs.len() - 2 { .. }`, the
//     right of `v < n && ..`, or the code after
//     `if v >= xs.len() { return }`; `let w = v` and `w = v` give w the
//     facts v has there;
//   - a product index, xs[v * k + w] or xs[v * k] for a constant k of
//     at least 2, with v < xs.len() / d for a d of at least k, from
//     `for v in 0..xs.len() / d`, and w a constant below k or a
//     variable with w < c for a c of at most k: the index is at most
//     k * (xs.len() / k) - 1, and its product and sum cannot overflow,
//     which Info.IndexArith records (#1592);
//   - a fact about one collection's length holds for another's after
//     a test that says they are equal, `if a.len() != b.len() { return }`.
//
// A fact holds from the test to the first statement that could change
// v or the length of xs: an assignment to either, &v or &xs, a method
// that takes xs by anything but a borrow, `match mut`. A variable that
// a closure changes, a package-level one, a `mut` parameter or a
// `match mut` binding has no facts: something else could change it.
// A `mut` slice parameter's length is the exception: only the
// function's own assignment of the whole slice, or &xs, changes it.
// An index is an int, and is proven at least zero as nonneg.go says.
//
// The same tests say what @nopanic asks of a divisor and a shift count
// (Info.SafeOps): d != 0, from `if d == 0 { return }` and its kin, or
// for a signed d at least 1; n below the width of what is shifted.
//
// The same facts, the other way round, prove an index out of range:
// v >= xs.len() or v >= c where it is used. So does a loop whose
// variable reaches past the end, `for i in 0..=xs.len() { xs[i] }`,
// when the index is evaluated on every round and nothing in the body
// leaves the loop early.
//
// A load or store of a Simd's N lanes at v, `Simd[T, N].load(xs, v)` or
// `x.store(&xs, v)`, is the N indices v to v + N - 1 at once: proven by a
// fact v + k < xs.len() with k at least N - 1, which is what
// `v + N <= xs.len()` says, or by a constant v on a fixed array, and
// refused when a constant v puts a lane past the array's end.
// load_first and store_first reach n lanes, n checked wherever they
// run: proven as for N, or by n written xs.len() - v (lanes).
//
// Info.InBounds holds the indices that need no check, and
// Info.LanesInBounds the loads and stores; both backends read them.

type boundKind int

const (
	below   boundKind = iota // v < the bound
	atLeast                  // v >= the bound
	nonZero                  // v != 0
	sameLen                  // the collection v has of's length
)

// ixBound is one fact about an index variable: compared with a constant
// c, or with the length of the collection of. A below fact may be
// about v + off: v + off < the bound, so that v + j is within it too
// for every j up to off. An atLeast fact is about v itself. A below
// fact on a length may divide it by div, a constant of at least 2:
// v + off < of.len() / div, from `for v in 0..xs.len() / div`. That
// is below the length too, so a reader that does not look at div
// reads a weaker fact, which still holds.
type ixBound struct {
	kind boundKind
	c    int64
	of   *types.Var
	off  int64
	div  int64
	at   token.Pos // the test or the loop it comes from
}

// facts maps each index variable to what is known about it. A value
// is never changed in place: with returns a new one.
type facts map[*types.Var][]ixBound

func (f facts) with(v *types.Var, b ixBound) facts {
	n := make(facts, len(f)+1)
	for k, x := range f {
		n[k] = x
	}
	n[v] = append(append([]ixBound(nil), f[v]...), b)
	return n
}

type boundsPass struct {
	c *Checker
	// unstable are the variables no fact may be about: changed by a
	// closure, which may run anywhere.
	unstable map[*types.Var]bool
	// storeArgs are the &ys a Simd's store writes through: they change
	// ys's elements and never its length.
	storeArgs map[ast.Expr]bool
	// nonneg are the locals that are never negative (nonneg.go).
	nonneg map[*types.Var]bool
}

// checkBounds runs over a function body once it has been checked.
func (c *Checker) checkBounds(body *ast.Block) {
	if body == nil {
		return
	}
	p := &boundsPass{c: c, unstable: map[*types.Var]bool{}, storeArgs: map[ast.Expr]bool{}}
	walkAST(reflect.ValueOf(body), func(n any) {
		if call, ok := n.(*ast.CallExpr); ok {
			if ci := c.info.Calls[call]; lanesArgs(ci) && strings.HasPrefix(lanesCall(ci), "store") {
				p.storeArgs[unparenExpr(ci.Args[0])] = true
			}
		}
		if fl, ok := n.(*ast.FuncLit); ok {
			if ci := c.info.Closures[fl]; ci != nil {
				for v := range ci.mutated {
					p.unstable[v] = true
				}
			}
		}
	})
	p.nonneg = p.nonNegLocals(body)
	p.stmts(body.Stmts, facts{})
}

// ---------------------------------------------------------------------------
// Statements

func (p *boundsPass) stmts(list []ast.Stmt, f facts) {
	for _, s := range list {
		f = p.drop(f, s)
		p.stmt(s, f)
		f = p.after(s, f)
	}
}

// drop removes the facts s could make false.
func (p *boundsPass) drop(f facts, s any) facts {
	var out facts
	for v, bs := range f {
		if p.touches(s, v) {
			if out == nil {
				out = copyFacts(f)
			}
			delete(out, v)
			continue
		}
		for _, b := range bs {
			if b.of != nil && p.touches(s, b.of) {
				if out == nil {
					out = copyFacts(f)
				}
				var keep []ixBound
				for _, b2 := range out[v] {
					if b2.of == nil || !p.touches(s, b2.of) {
						keep = append(keep, b2)
					}
				}
				out[v] = keep
				break
			}
		}
	}
	if out == nil {
		return f
	}
	return out
}

func copyFacts(f facts) facts {
	n := make(facts, len(f))
	for k, v := range f {
		n[k] = v
	}
	return n
}

// after is what holds once s has run and control goes on to the next
// statement: the test of an if whose other side leaves.
func (p *boundsPass) after(s ast.Stmt, f facts) facts {
	switch s := s.(type) {
	case *ast.LetStmt:
		if bp, ok := s.Pattern.(*ast.BindPat); ok && s.Value != nil {
			return p.copyOf(p.c.info.Defs[bp], s.Value, f)
		}
		return f
	case *ast.AssignStmt:
		if s.Op == token.ASSIGN {
			return p.copyOf(p.indexVar(s.LHS), s.RHS, f)
		}
		return f
	}
	is, ok := s.(*ast.IfStmt)
	if !ok || is.Let != nil {
		return f
	}
	thenLeaves := p.c.terminates(is.Then)
	switch {
	case is.Else == nil && thenLeaves:
		return p.cond(is.Cond, false, f)
	case is.Else != nil && !thenLeaves && p.c.stmtTerminates(is.Else) && !p.touchesAny(is.Then, is.Cond):
		return p.cond(is.Cond, true, f)
	}
	return f
}

// copyOf gives w, just set to e, the facts of the index variable e
// names: they are about the value, which w now holds.
func (p *boundsPass) copyOf(w *types.Var, e ast.Expr, f facts) facts {
	if w == nil || !p.stable(w) || !types.IsInteger(w.Type) {
		return f
	}
	v := p.indexVar(e)
	if v == nil || v == w || len(f[v]) == 0 {
		return f
	}
	n := copyFacts(f)
	n[w] = append([]ixBound(nil), f[v]...)
	return n
}

// touchesAny reports whether s changes a variable the comparisons in
// cond are about, which would make what cond said false once s ran.
func (p *boundsPass) touchesAny(s any, cond ast.Expr) bool {
	found := false
	walkAST(reflect.ValueOf(cond), func(n any) {
		if id, ok := n.(*ast.Ident); ok {
			if v, ok := p.c.info.Uses[id].(*types.Var); ok && p.touches(s, v) {
				found = true
			}
		}
	})
	return found
}

func (p *boundsPass) stmt(s ast.Stmt, f facts) {
	switch s := s.(type) {
	case *ast.Block:
		p.stmts(s.Stmts, f)
	case *ast.ExprStmt:
		p.expr(s.X, f)
	case *ast.IfStmt:
		p.ifStmt(s, f)
	case *ast.WhileStmt:
		p.expr(s.Cond, f)
		if s.Let == nil {
			p.stmts(s.Body.Stmts, p.cond(s.Cond, true, f))
		} else {
			p.stmts(s.Body.Stmts, f)
		}
	case *ast.ForStmt:
		p.expr(s.Iter, f)
		inner := p.rangeFacts(s, f)
		p.loopPast(s, inner)
		p.stmts(s.Body.Stmts, inner)
	case *ast.LoopStmt:
		p.stmts(s.Body.Stmts, f)
	case *ast.ExitStmt:
		// It runs when the function leaves, after whatever comes next.
		p.stmt(s.Stmt, facts{})
	case *ast.AssignStmt:
		op := map[token.Kind]token.Kind{token.QUO_ASSIGN: token.QUO, token.REM_ASSIGN: token.REM, token.SHL_ASSIGN: token.SHL, token.SHR_ASSIGN: token.SHR}[s.Op]
		p.safeOp(s, op, s.LHS, s.RHS, f)
		p.children(s, f)
	default:
		p.children(s, f)
	}
}

func (p *boundsPass) ifStmt(s *ast.IfStmt, f facts) {
	p.expr(s.Cond, f)
	if s.Let != nil {
		p.stmts(s.Then.Stmts, f)
		if s.Else != nil {
			p.stmt(s.Else, f)
		}
		return
	}
	p.stmts(s.Then.Stmts, p.cond(s.Cond, true, f))
	switch e := s.Else.(type) {
	case *ast.Block:
		p.stmts(e.Stmts, p.cond(s.Cond, false, f))
	case *ast.IfStmt:
		p.ifStmt(e, p.cond(s.Cond, false, f))
	}
}

// ---------------------------------------------------------------------------
// Expressions

func (p *boundsPass) expr(e ast.Expr, f facts) {
	switch x := e.(type) {
	case nil:
	case *ast.IndexExpr:
		p.index(x, f)
		p.indexAdd(x, f)
		p.expr(x.X, f)
		for _, i := range x.Index {
			p.expr(i, f)
		}
	case *ast.BinaryExpr:
		p.safeOp(x, x.Op, x.X, x.Y, f)
		p.expr(x.X, f)
		switch x.Op {
		case token.LAND:
			p.expr(x.Y, p.drop(p.cond(x.X, true, f), x.Y))
		case token.LOR:
			p.expr(x.Y, p.drop(p.cond(x.X, false, f), x.Y))
		default:
			p.expr(x.Y, f)
		}
	case *ast.CallExpr:
		p.lanes(x, f)
		p.prefixCount(x)
		p.safeConv(x, f)
		p.children(x, f)
	case *ast.IfExpr:
		p.ifStmt(x.If, f)
	case *ast.BlockExpr:
		p.stmts(x.Block.Stmts, f)
	case *ast.FuncLit:
		// The body runs later, when nothing said here need hold.
		if x.Body != nil {
			p.stmts(x.Body.Stmts, facts{})
		}
		p.expr(x.Expr, facts{})
	case *ast.TypeExpr:
	default:
		p.children(e, f)
	}
}

// children goes through the parts of a node that has no rule of its
// own, with the same facts.
func (p *boundsPass) children(n any, f facts) {
	v := reflect.ValueOf(n)
	if v.Kind() == reflect.Ptr {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return
	}
	for i := 0; i < v.NumField(); i++ {
		p.value(v.Field(i), f)
	}
}

func (p *boundsPass) value(v reflect.Value, f facts) {
	switch v.Kind() {
	case reflect.Interface, reflect.Ptr:
		if v.IsNil() {
			return
		}
		switch x := v.Interface().(type) {
		case *ast.Block:
			p.stmts(x.Stmts, f)
		case ast.Stmt:
			p.stmt(x, f)
		case ast.Expr:
			p.expr(x, f)
		case ast.Pattern, ast.Type:
		default:
			if v.Kind() == reflect.Ptr && v.Elem().Kind() == reflect.Struct {
				p.children(x, f)
			}
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			p.value(v.Index(i), f)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			p.value(v.Field(i), f)
		}
	}
}

// ---------------------------------------------------------------------------
// What a test says

// cond adds to f what e being truth says about index variables.
func (p *boundsPass) cond(e ast.Expr, truth bool, f facts) facts {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return p.cond(x.X, truth, f)
	case *ast.UnaryExpr:
		if x.Op == token.NOT {
			return p.cond(x.X, !truth, f)
		}
	case *ast.BinaryExpr:
		switch x.Op {
		case token.LAND:
			// What the left says holds after the right only if the
			// right changes none of it.
			if truth {
				return p.cond(x.Y, true, p.drop(p.cond(x.X, true, f), x.Y))
			}
		case token.LOR:
			if !truth {
				return p.cond(x.Y, false, p.drop(p.cond(x.X, false, f), x.Y))
			}
		case token.LSS, token.LEQ, token.GTR, token.GEQ:
			return p.compare(x, truth, f)
		case token.EQL, token.NEQ:
			// a.len() == b.len(), or a.len() != b.len() being false: a
			// fact on a below b's length holds for a's too (sameLen).
			if (x.Op == token.EQL) == truth {
				if a, b := p.lenOf(x.X), p.lenOf(x.Y); a != nil && b != nil && a != b && !p.touches(x, a) && !p.touches(x, b) {
					return f.with(a, ixBound{kind: sameLen, of: b, at: x.At})
				}
				return f
			}
			// v != 0, or v == 0 being false: a divisor that is not zero.
			for _, pair := range [][2]ast.Expr{{x.X, x.Y}, {x.Y, x.X}} {
				if v := p.numVar(pair[0]); v != nil && !p.touches(x, v) {
					if c, ok := p.constInt(pair[1]); ok && c == 0 {
						return f.with(v, ixBound{kind: nonZero, at: x.At})
					}
				}
			}
		}
	}
	return f
}

// numVar is the variable e names, when facts may be about it, of any
// integer type: what is known of a signed one is only that it is at
// least a constant, or not zero, which a divisor needs.
func (p *boundsPass) numVar(e ast.Expr) *types.Var {
	id, ok := unparenExpr(e).(*ast.Ident)
	if !ok {
		return nil
	}
	v, _ := p.c.info.Uses[id].(*types.Var)
	if v == nil || !p.stable(v) || !types.IsInteger(v.Type) {
		return nil
	}
	return v
}

// compareSigned reads v > c or v >= c, or c < v and c <= v, for a
// variable v of a signed type: a lower bound, which says a divisor is
// neither zero nor -1.
func (p *boundsPass) compareSigned(x *ast.BinaryExpr, truth bool, f facts) facts {
	op := x.Op
	v, other := p.numVar(x.X), x.Y
	if v == nil {
		v, other = p.numVar(x.Y), x.X
		op = map[token.Kind]token.Kind{token.LSS: token.GTR, token.LEQ: token.GEQ, token.GTR: token.LSS, token.GEQ: token.LEQ}[op]
	}
	if v == nil || p.touches(x, v) {
		return f
	}
	if !truth {
		op = map[token.Kind]token.Kind{token.LSS: token.GEQ, token.LEQ: token.GTR, token.GTR: token.LEQ, token.GEQ: token.LSS}[op]
	}
	c, ok := p.constInt(other)
	if !ok {
		return f
	}
	switch {
	case op == token.GEQ:
		return f.with(v, ixBound{kind: atLeast, c: c, at: x.At})
	case op == token.GTR && c < math.MaxInt64:
		return f.with(v, ixBound{kind: atLeast, c: c + 1, at: x.At})
	}
	return f
}

// compare reads v op E, or E op v, for an index variable v.
func (p *boundsPass) compare(x *ast.BinaryExpr, truth bool, f facts) facts {
	op := x.Op
	v, off := p.indexVarOff(x.X)
	other := x.Y
	if v == nil {
		v, off = p.indexVarOff(x.Y)
		other = x.X
		op = map[token.Kind]token.Kind{token.LSS: token.GTR, token.LEQ: token.GEQ, token.GTR: token.LSS, token.GEQ: token.LEQ}[op]
	}
	if v == nil {
		return p.compareSigned(x, truth, f)
	}
	if p.touches(x, v) {
		return f
	}
	if !truth {
		op = map[token.Kind]token.Kind{token.LSS: token.GEQ, token.LEQ: token.GTR, token.GTR: token.LEQ, token.GEQ: token.LSS}[op]
	}
	// v + off op E: the addition traps rather than wrap, so where the
	// test was reached v + off is that sum. What is below a bound is
	// kept with its offset; what is at least one only for v itself.
	at := x.At
	if c, ok := p.constInt(other); ok {
		switch op {
		case token.LSS:
			return f.with(v, ixBound{kind: below, c: c, off: off, at: at})
		case token.LEQ:
			if c < math.MaxInt64 {
				return f.with(v, ixBound{kind: below, c: c + 1, off: off, at: at})
			}
		case token.GEQ:
			if off == 0 {
				return f.with(v, ixBound{kind: atLeast, c: c, at: at})
			}
		case token.GTR:
			if off == 0 && c < math.MaxInt64 {
				return f.with(v, ixBound{kind: atLeast, c: c + 1, at: at})
			}
		}
		return f
	}
	if xs := p.lenOf(other); xs != nil && !p.touches(x, xs) {
		switch op {
		case token.LSS:
			return f.with(v, ixBound{kind: below, of: xs, off: off, at: at})
		case token.LEQ:
			// v + k <= xs.len() for k >= 1 is v + k - 1 < xs.len(): the
			// test before a load of k lanes at v.
			if off >= 1 {
				return f.with(v, ixBound{kind: below, of: xs, off: off - 1, at: at})
			}
		case token.GEQ, token.GTR:
			if off == 0 {
				return f.with(v, ixBound{kind: atLeast, of: xs, at: at})
			}
		}
		return f
	}
	// v + off < xs.len() - k: the subtraction traps below zero, so
	// v + off + k < xs.len(); and v + off <= xs.len() - k for k >= 1
	// is v + off + k - 1 < xs.len().
	if xs, k := p.lenMinus(other); xs != nil && k >= 0 && !p.touches(x, xs) && off <= math.MaxInt64-k {
		switch op {
		case token.LSS:
			return f.with(v, ixBound{kind: below, of: xs, off: off + k, at: at})
		case token.LEQ:
			if k >= 1 {
				return f.with(v, ixBound{kind: below, of: xs, off: off + k - 1, at: at})
			}
		}
	}
	return f
}

// rangeFacts adds what a `for v in lo..hi` loop says about v in its
// body. v cannot be assigned; hi is read once, before the first round,
// so a bound on a length holds only if the body leaves that length as
// it is.
func (p *boundsPass) rangeFacts(s *ast.ForStmt, f facts) facts {
	r, ok := unparenExpr(s.Iter).(*ast.RangeExpr)
	bp, isBind := s.Pattern.(*ast.BindPat)
	if !ok || !isBind || r.Hi == nil {
		return f
	}
	v := p.c.info.Defs[bp]
	if v == nil || v.Mutable || !types.IsInteger(v.Type) {
		return f
	}
	if c, isConst := p.constInt(r.Hi); isConst {
		if r.Inclusive {
			if c == math.MaxInt64 {
				return f
			}
			c++
		}
		return f.with(v, ixBound{kind: below, c: c, at: s.At})
	}
	if xs := p.lenOf(r.Hi); xs != nil && !r.Inclusive && !p.touches(s.Body, xs) && !p.touches(r, xs) {
		return f.with(v, ixBound{kind: below, of: xs, at: s.At})
	}
	// ..xs.len() / k: v < xs.len() / k, which a product index reads
	// (productIndex).
	if xs, k := p.lenDiv(r.Hi); xs != nil && k >= 2 && !r.Inclusive && !p.touches(s.Body, xs) && !p.touches(r, xs) {
		return f.with(v, ixBound{kind: below, of: xs, div: k, at: s.At})
	}
	// ..xs.len() - k: v + k < xs.len(); ..=xs.len() - k, k >= 1:
	// v + k - 1 < xs.len(). The subtraction trapped before the first
	// round if xs was shorter than k.
	if xs, k := p.lenMinus(r.Hi); xs != nil && k >= 0 && !p.touches(s.Body, xs) && !p.touches(r, xs) {
		switch {
		case !r.Inclusive:
			return f.with(v, ixBound{kind: below, of: xs, off: k, at: s.At})
		case k >= 1:
			return f.with(v, ixBound{kind: below, of: xs, off: k - 1, at: s.At})
		}
	}
	return f
}

// loopPast reports the indices a range loop's variable takes past the
// end of what they index, on a round the body cannot skip.
func (p *boundsPass) loopPast(s *ast.ForStmt, f facts) {
	r, ok := unparenExpr(s.Iter).(*ast.RangeExpr)
	bp, isBind := s.Pattern.(*ast.BindPat)
	if !ok || !isBind || r.Hi == nil {
		return
	}
	v := p.c.info.Defs[bp]
	if v == nil || v.Mutable || !types.IsInteger(v.Type) || leavesEarly(s.Body) {
		return
	}
	lo := int64(0)
	if r.Lo != nil {
		n, isConst := p.constInt(r.Lo)
		if !isConst {
			return
		}
		lo = n
	}
	hiConst, isConst := p.constInt(r.Hi)
	var hiLen *types.Var
	if !isConst {
		if !r.Inclusive {
			return
		}
		hiLen = p.lenOf(r.Hi)
		if hiLen == nil || p.touches(s.Body, hiLen) {
			return
		}
	} else {
		last := hiConst
		if !r.Inclusive {
			last--
		}
		if last < lo {
			return // no round at all
		}
		hiConst = last
	}
	for _, st := range s.Body.Stmts {
		unconditional(st, func(x *ast.IndexExpr) {
			if len(x.Index) != 1 {
				return
			}
			if id, ok := unparenExpr(x.Index[0]).(*ast.Ident); !ok || p.c.info.Uses[id] != types.Object(v) {
				return
			}
			if p.c.info.InBounds[x] {
				return
			}
			if hiLen != nil {
				if base := p.baseVar(x); base == hiLen {
					p.c.errorf(x.Index[0].Pos(), "%s[%s] is out of range on the last round: %s goes up to %s.len() in %s..=%s.len(); write ..%s.len() to stop before it",
						base.Name(), v.Name(), v.Name(), base.Name(), exprText(r.Lo, "0"), base.Name(), base.Name())
				}
				return
			}
			if n, ok := p.arrayLen(x); ok && hiConst >= n {
				p.c.errorf(x.Index[0].Pos(), "%s[%s] is out of range: %s goes up to %d in the loop, and %s has %d elements",
					p.baseName(x), v.Name(), v.Name(), hiConst, p.baseName(x), n)
			}
		})
	}
}

// leavesEarly reports whether a loop body can end the loop, or skip
// the rest of a round, before its last round: a break or continue of
// this loop, a return, a ?.
func leavesEarly(b *ast.Block) bool {
	found := false
	var walk func(n any, depth int)
	walk = func(n any, depth int) {
		walkChildren(n, func(c any) bool {
			switch c := c.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt, *ast.TryExpr:
				found = true
			case *ast.BreakStmt:
				if depth == 0 || c.Label != "" {
					found = true
				}
			case *ast.ContinueStmt:
				if depth == 0 || c.Label != "" {
					found = true
				}
			case *ast.ControlExpr:
				if c.Kind == token.RETURN || depth == 0 || c.Label != "" {
					found = true
				}
			case *ast.ForStmt, *ast.WhileStmt, *ast.LoopStmt:
				walk(c, depth+1)
				return false
			}
			return true
		})
	}
	walk(b, 0)
	return found
}

// walkChildren visits the nodes below n, going into a node's own
// children when visit returns true.
func walkChildren(n any, visit func(any) bool) {
	var value func(v reflect.Value)
	value = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Interface, reflect.Ptr:
			if v.IsNil() {
				return
			}
			if v.Kind() == reflect.Ptr && v.Elem().Kind() == reflect.Struct {
				if !visit(v.Interface()) {
					return
				}
			}
			value(v.Elem())
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				value(v.Field(i))
			}
		case reflect.Slice:
			for i := 0; i < v.Len(); i++ {
				value(v.Index(i))
			}
		}
	}
	v := reflect.ValueOf(n)
	if v.Kind() == reflect.Ptr {
		v = v.Elem()
	}
	value(v)
}

// unconditional visits the indices that s evaluates whenever it runs:
// not those in a branch, a loop body, the right of && or ||, a
// fallback, a match arm, a closure or a deferred statement.
func unconditional(s any, visit func(*ast.IndexExpr)) {
	var node func(n any) bool
	node = func(n any) bool {
		switch n := n.(type) {
		case *ast.IndexExpr:
			visit(n)
		case *ast.IfStmt:
			unconditional(n.Cond, visit)
			return false
		case *ast.WhileStmt:
			unconditional(n.Cond, visit)
			return false
		case *ast.ForStmt:
			unconditional(n.Iter, visit)
			return false
		case *ast.MatchExpr:
			unconditional(n.Subject, visit)
			return false
		case *ast.BinaryExpr:
			if n.Op == token.LAND || n.Op == token.LOR {
				unconditional(n.X, visit)
				return false
			}
		case *ast.OrExpr:
			unconditional(n.X, visit)
			return false
		case *ast.LoopStmt, *ast.FuncLit, *ast.ExitStmt, *ast.SelectStmt:
			return false
		}
		return true
	}
	if s == nil || (reflect.ValueOf(s).Kind() == reflect.Ptr && reflect.ValueOf(s).IsNil()) {
		return
	}
	if node(s) {
		walkChildren(s, node)
	}
}

// ---------------------------------------------------------------------------
// Indices

// index decides whether x needs its check, and whether it certainly
// fails.
func (p *boundsPass) index(x *ast.IndexExpr, f facts) {
	if len(x.Index) != 1 {
		return
	}
	if _, isType := x.Index[0].(*ast.TypeExpr); isType {
		return
	}
	if r, isRange := unparenExpr(x.Index[0]).(*ast.RangeExpr); isRange {
		p.slice(x, r)
		return
	}
	if !p.indexable(x) {
		return
	}
	idx := unparenExpr(x.Index[0])
	if intBasic(p.c.info.Types[idx]) == nil {
		return // not an integer, or an untyped one another check covers
	}
	n, isArray := p.arrayLen(x)
	if c, isConst := p.constInt(idx); isConst {
		if isArray {
			if c >= 0 && c < n {
				p.prove(x)
			} else {
				p.c.errorf(idx.Pos(), "index %d is out of range: %s has %d elements", c, p.baseName(x), n)
			}
		}
		return
	}
	if isArray {
		if b, ok := idx.(*ast.BinaryExpr); ok {
			switch b.Op {
			case token.AND:
				// i & c is at most c, whichever side c is on.
				for _, side := range []ast.Expr{b.X, b.Y} {
					if c, isConst := p.constInt(side); isConst && c >= 0 && c < n {
						p.prove(x)
						return
					}
				}
			case token.REM:
				// i % c is above -c, and at least zero where i is.
				if c, isConst := p.constInt(b.Y); isConst && c > 0 && c <= n && p.nonNegExpr(b.X, f, p.nonneg) {
					p.prove(x)
					return
				}
			}
		}
	}
	base := p.baseVar(x)
	// xs[xs.len() - k] for an unsigned index, whose subtraction traps
	// below zero; an int one may be negative, and keeps its check.
	if xs, k := p.lenMinus(idx); xs != nil && k >= 1 && base == xs && !p.touches(idx, xs) && isUnsigned(p.c.info.Types[idx]) {
		p.prove(x)
		return
	}
	if p.productIndex(x, idx, base, f) {
		return
	}
	v, j := p.indexVarOff(idx)
	if v == nil {
		id, ok := idx.(*ast.Ident)
		if !ok {
			return
		}
		v, _ = p.c.info.Uses[id].(*types.Var)
		if v == nil {
			return
		}
	}
	for _, b := range f[v] {
		if j != 0 {
			break
		}
		switch {
		case b.kind == atLeast && b.of == nil && isArray && b.c >= n:
			p.c.errorf(idx.Pos(), "%s[%s] is out of range: %s is at least %d here (line %d), and %s has %d elements",
				p.baseName(x), v.Name(), v.Name(), b.c, b.at.Line, p.baseName(x), n)
			return
		case b.kind == atLeast && b.of != nil && b.of == base:
			p.c.errorf(idx.Pos(), "%s[%s] is out of range: %s is at least %s.len() here (line %d)",
				base.Name(), v.Name(), v.Name(), base.Name(), b.at.Line)
			return
		}
	}
	if !p.nonNegVar(v, f, p.nonneg) {
		return // it may be below zero
	}
	for _, b := range f[v] {
		if b.kind != below || j > b.off {
			continue
		}
		if (b.of == nil && isArray && b.c <= n) || (b.of != nil && p.sameLength(b.of, base, f)) {
			p.prove(x)
			return
		}
	}
}

// productIndex proves xs[v * k + w] and xs[v * k], the operands of
// each in either order, for a constant k of at least 2 and an int
// index: v at least zero with a fact v < xs.len() / d for a d of at
// least k, and w a constant in 0..k or a variable at least zero with a
// fact w < c for a constant c of at most k. Then v * k + w is at most
// k * (xs.len() / k) - 1, below the length, and so are its product and
// its sum, which cannot overflow: Info.IndexArith marks them, and the
// backends emit them unchecked. A blocked loop,
// `for i in 0..xs.len() / 8 { for j in 0..8 { .. xs[i * 8 + j] } }`,
// then has no check in it (#1592).
func (p *boundsPass) productIndex(x *ast.IndexExpr, idx ast.Expr, base *types.Var, f facts) bool {
	if base == nil {
		return false
	}
	if bt := intBasic(p.c.info.Types[idx]); bt == nil || bt.IsUnsigned() || intWidth(bt) != 64 {
		return false
	}
	var mul, add *ast.BinaryExpr
	var w ast.Expr
	b, ok := idx.(*ast.BinaryExpr)
	if !ok {
		return false
	}
	switch b.Op {
	case token.MUL:
		mul = b
	case token.ADD:
		for _, pair := range [][2]ast.Expr{{b.X, b.Y}, {b.Y, b.X}} {
			if m, isMul := unparenExpr(pair[0]).(*ast.BinaryExpr); isMul && m.Op == token.MUL {
				mul, w, add = m, pair[1], b
				break
			}
		}
	}
	if mul == nil {
		return false
	}
	var v *types.Var
	var k int64
	for _, pair := range [][2]ast.Expr{{mul.X, mul.Y}, {mul.Y, mul.X}} {
		if c, isConst := p.constInt(pair[1]); isConst && c >= 2 {
			if iv := p.indexVar(pair[0]); iv != nil {
				v, k = iv, c
				break
			}
		}
	}
	if v == nil || !p.nonNegVar(v, f, p.nonneg) || !p.belowLenDiv(v, base, k, f) {
		return false
	}
	if w != nil {
		if c, isConst := p.constInt(w); isConst {
			if c < 0 || c >= k {
				return false
			}
		} else if wv := p.indexVar(w); wv == nil || !p.nonNegVar(wv, f, p.nonneg) || !p.belowConst(wv, k, f) {
			return false
		}
	}
	p.prove(x)
	p.c.info.IndexArith[mul] = true
	if add != nil {
		p.c.info.IndexArith[add] = true
	}
	return true
}

// belowLenDiv reports whether a fact says v < xs.len() / d for a d of at
// least k.
func (p *boundsPass) belowLenDiv(v, xs *types.Var, k int64, f facts) bool {
	for _, b := range f[v] {
		if b.kind == below && b.of != nil && p.sameLength(b.of, xs, f) && b.div >= k && b.off >= 0 {
			return true
		}
	}
	return false
}

// sameLength reports whether xs and ys are one collection, or two that
// a test says have the same length, `if a.len() != b.len() { return }`,
// which holds until either length could change (drop).
func (p *boundsPass) sameLength(xs, ys *types.Var, f facts) bool {
	if xs == ys {
		return true
	}
	if ys == nil {
		return false
	}
	for _, pair := range [][2]*types.Var{{xs, ys}, {ys, xs}} {
		for _, b := range f[pair[0]] {
			if b.kind == sameLen && b.of == pair[1] {
				return true
			}
		}
	}
	return false
}

// belowConst reports whether a fact says v < c for a constant c of at
// most k.
func (p *boundsPass) belowConst(v *types.Var, k int64, f facts) bool {
	for _, b := range f[v] {
		if b.kind == below && b.of == nil && b.c <= k && b.off >= 0 {
			return true
		}
	}
	return false
}

// safeOp records in Info.SafeOps a division, a remainder or a shift of
// x by y, at n, that cannot trap: a divisor that is a constant other
// than zero, and other than -1 for a signed /, or a variable known not
// to be zero, or for a signed / to be at least 1; a shift count that is
// a constant below the width, an unsigned variable known below it, or
// one masked by a constant below it, n & 63.
func (p *boundsPass) safeOp(n ast.Node, op token.Kind, x, y ast.Expr, f facts) {
	b := intBasic(p.c.placeType(x))
	if b == nil {
		return
	}
	safe := false
	switch op {
	case token.QUO, token.REM:
		strict := op == token.QUO && !b.IsUnsigned() // T.min / -1 traps
		if c, ok := p.constVal(y); ok {
			safe = c != 0 && !(strict && c == -1)
			break
		}
		v := p.numVar(y)
		if v == nil {
			break
		}
		for _, fb := range f[v] {
			switch {
			case fb.kind == atLeast && fb.of == nil && fb.c >= 1:
				safe = true
			case fb.kind == nonZero && !strict:
				safe = true
			}
		}
	case token.SHL, token.SHR:
		width := intWidth(b)
		if c, ok := p.constVal(y); ok {
			safe = c >= 0 && c < width
			break
		}
		if m, ok := unparenExpr(y).(*ast.BinaryExpr); ok && m.Op == token.AND {
			for _, side := range []ast.Expr{m.X, m.Y} {
				if c, ok := p.constVal(side); ok && c >= 0 && c < width {
					safe = true
				}
			}
			break
		}
		if v := p.indexVar(y); v != nil && p.nonNegVar(v, f, p.nonneg) {
			for _, fb := range f[v] {
				if fb.kind == below && fb.of == nil && fb.off == 0 && fb.c <= width {
					safe = true
				}
			}
		}
	}
	if safe {
		p.c.info.SafeOps[n] = true
	}
}

// constVal is the value of an integer constant e: a literal, or what
// the checker folded.
func (p *boundsPass) constVal(e ast.Expr) (int64, bool) {
	if c, ok := p.constInt(e); ok {
		return c, true
	}
	if k := p.c.info.Consts[e]; k != nil && !k.IsFloat && k.Int != nil && k.Int.IsInt64() {
		return k.Int.Int64(), true
	}
	return 0, false
}

// intBasic is the integer type of t, or of its lanes for a Simd; nil
// for any other.
func intBasic(t types.Type) *types.Basic {
	if t == nil {
		return nil
	}
	if lane, _, ok := types.SimdShape(t); ok {
		t = lane
	}
	b, ok := types.Underlying(t).(*types.Basic)
	if !ok || !b.IsInteger() || b.IsUntyped() {
		return nil
	}
	return b
}

// intWidth is the width of an integer type in bits.
func intWidth(b *types.Basic) int64 {
	switch b.Kind {
	case types.I8, types.U8:
		return 8
	case types.I16, types.U16:
		return 16
	case types.I32, types.U32, types.Rune:
		return 32
	case types.I128, types.U128:
		return 128
	}
	return 64
}

// lanesCall is "load" or "store" when ci calls one of a Simd's, which
// reach N elements of a slice at once, and "load_first" or
// "store_first" for those that reach n of them.
func lanesCall(ci *CallInfo) string {
	if ci == nil || ci.Fn == nil || !ci.Fn.Builtin || ci.Fn.Recv == nil || ci.Fn.Pkg == nil ||
		ci.Fn.Pkg.Name != "prelude" || ci.Fn.Recv.Obj.Name() != "Simd" || ci.Sig == nil {
		return ""
	}
	switch name := ci.Fn.Name(); name {
	case "load", "store", "load_first", "store_first":
		return name
	}
	return ""
}

// lanesArgs reports whether ci, a lanesCall, has its arguments: the
// collection and the offset, and the count for the _first forms.
func lanesArgs(ci *CallInfo) bool {
	kind := lanesCall(ci)
	if kind == "" {
		return false
	}
	if strings.HasSuffix(kind, "_first") {
		return len(ci.Args) == 3
	}
	return len(ci.Args) == 2
}

// lanes decides whether a load or a store of a Simd needs its check, and
// whether it certainly fails: the N indices from its offset, as index
// does for one.
//
// load_first and store_first reach n of them, and check 0 <= n <= N
// wherever they run, so a proof is of i + n <= len given that: one
// that would hold for N lanes, n `xs.len() - i` itself, or constants
// on a fixed array. A constant n outside 0..N is refused.
func (p *boundsPass) lanes(x *ast.CallExpr, f facts) {
	ci := p.c.info.Calls[x]
	kind := lanesCall(ci)
	if !lanesArgs(ci) {
		return
	}
	vt := ci.Sig.Result
	if strings.HasPrefix(kind, "store") {
		vt = ci.Sig.Recv.Type
	}
	_, n, ok := types.SimdShape(vt)
	if !ok {
		return
	}
	count, first := ast.Expr(nil), strings.HasSuffix(kind, "_first")
	constCount, isConstCount := int64(0), false
	if first {
		count = unparenExpr(ci.Args[2])
		if k, isConst := p.constInt(count); isConst {
			if k < 0 || k > n {
				p.c.errorf(count.Pos(), "%s of %d lanes, and the vector has %d: the count is 0 to %d", kind, k, n, n)
				return
			}
			constCount, isConstCount = k, true
		}
	}
	// The collection: xs, &xs, or a whole view of one, xs[..] or &xs[..].
	src := unparenExpr(ci.Args[0])
	if u, isAddr := src.(*ast.UnaryExpr); isAddr && u.Op == token.AND {
		src = unparenExpr(u.X)
	}
	if ix, isIndex := src.(*ast.IndexExpr); isIndex && len(ix.Index) == 1 {
		r, isRange := unparenExpr(ix.Index[0]).(*ast.RangeExpr)
		if !isRange || r.Lo != nil || r.Hi != nil {
			return
		}
		src = unparenExpr(ix.X)
	}
	id, isIdent := src.(*ast.Ident)
	if !isIdent {
		return
	}
	var base *types.Var
	if v, _ := p.c.info.Uses[id].(*types.Var); v != nil && p.stableCollection(v) {
		base = v
	}
	arrLen, isArray := int64(0), false
	if a, isArr := types.Underlying(p.c.info.Types[src]).(*types.Array); isArr && a.LenParam == nil {
		arrLen, isArray = a.Len, true
	}
	prove := func() {
		if p.c.info.LanesInBounds == nil {
			p.c.info.LanesInBounds = map[*ast.CallExpr]bool{}
		}
		p.c.info.LanesInBounds[x] = true
	}
	at := unparenExpr(ci.Args[1])
	if first {
		if c, isConst := p.constInt(at); isConst && isConstCount && isArray {
			if c >= 0 && c <= arrLen-constCount {
				prove()
			} else {
				p.c.errorf(at.Pos(), "%s of %d lanes at %d is out of range: %s has %d elements", kind, constCount, c, id.Name, arrLen)
			}
			return
		}
		// n is xs.len() - i: i + n is the length, once n >= 0 is checked.
		if v := p.indexVar(at); v != nil && base != nil && p.nonNegVar(v, f, p.nonneg) {
			if b, isSub := count.(*ast.BinaryExpr); isSub && b.Op == token.SUB && p.lenOf(b.X) == base && p.indexVar(b.Y) == v {
				prove()
				return
			}
		}
	}
	if c, isConst := p.constInt(at); isConst {
		if first {
			return
		}
		if isArray {
			if c >= 0 && c <= arrLen-n {
				prove()
			} else if arrLen < n {
				p.c.errorf(at.Pos(), "%s at %d is out of range: %s has %d elements, fewer than the %d lanes", kind, c, id.Name, arrLen, n)
			} else {
				p.c.errorf(at.Pos(), "%s at %d is out of range: its %d lanes are %s[%d..%d], and %s has %d elements; the last %d start at %d",
					kind, c, n, id.Name, c, c+n, id.Name, arrLen, n, arrLen-n)
			}
		}
		return
	}
	v, j := p.indexVarOff(at)
	if v == nil || j > math.MaxInt64-(n-1) || !p.nonNegVar(v, f, p.nonneg) {
		return
	}
	last := j + n - 1 // the offset from v of the last lane
	for _, b := range f[v] {
		if b.kind != below {
			continue
		}
		// v + b.off < c on an array: the last lane, v + last, is below
		// c + last - b.off, which must be within it. A length is not a
		// constant to add to, so there the fact must cover the lane.
		if b.of == nil && isArray && b.c <= arrLen-(last-b.off) {
			prove()
			return
		}
		if b.of != nil && b.of == base && last <= b.off {
			prove()
			return
		}
	}
}

// prefixCount refuses Mask[T, N].prefix(n) for a constant n outside
// 0..N, as lanes does load_first's.
func (p *boundsPass) prefixCount(x *ast.CallExpr) {
	ci := p.c.info.Calls[x]
	if ci == nil || ci.Fn == nil || !ci.Fn.Builtin || ci.Fn.Recv == nil || ci.Fn.Pkg == nil || ci.Fn.Pkg.Name != "prelude" ||
		ci.Fn.Recv.Obj.Name() != "Mask" || ci.Fn.Name() != "prefix" || ci.Sig == nil || len(ci.Args) != 1 {
		return
	}
	_, n, ok := types.SimdShape(ci.Sig.Result)
	if !ok {
		return
	}
	count := unparenExpr(ci.Args[0])
	if k, isConst := p.constInt(count); isConst && (k < 0 || k > n) {
		p.c.errorf(count.Pos(), "prefix of %d lanes, and the mask has %d: the count is 0 to %d", k, n, n)
	}
}

// slice reports a constant slice of a fixed array that is out of range.
func (p *boundsPass) slice(x *ast.IndexExpr, r *ast.RangeExpr) {
	n, isArray := p.arrayLen(x)
	if !isArray {
		return
	}
	lo, hi := int64(0), n
	if r.Lo != nil {
		c, ok := p.constInt(r.Lo)
		if !ok {
			return
		}
		lo = c
	}
	if r.Hi != nil {
		c, ok := p.constInt(r.Hi)
		if !ok {
			return
		}
		hi = c
		if r.Inclusive {
			hi++
		}
	}
	switch {
	case hi > n:
		p.c.errorf(r.At, "slice %s is out of range: %s has %d elements", rangeText(r), p.baseName(x), n)
	case lo > hi:
		p.c.errorf(r.At, "slice %s starts after it ends", rangeText(r))
	}
}

func (p *boundsPass) prove(x *ast.IndexExpr) {
	if p.c.info.InBounds == nil {
		p.c.info.InBounds = map[*ast.IndexExpr]bool{}
	}
	p.c.info.InBounds[x] = true
}

// indexable reports whether x indexes a collection the facts speak of:
// a fixed array, a slice, a string or bytes, a List.
func (p *boundsPass) indexable(x *ast.IndexExpr) bool {
	switch u := types.Underlying(p.c.info.Types[x.X]).(type) {
	case *types.Array, *types.Slice:
		return true
	case *types.Basic:
		return u.Kind == types.String || u.Kind == types.Bytes
	case *types.Opaque:
		return u.Name == "List"
	}
	return false
}

// arrayLen is the length of the fixed array x indexes.
func (p *boundsPass) arrayLen(x *ast.IndexExpr) (int64, bool) {
	a, ok := types.Underlying(p.c.info.Types[x.X]).(*types.Array)
	if !ok || a.LenParam != nil {
		return 0, false
	}
	return a.Len, true
}

// baseVar is the variable x indexes, when x.X names one a fact may be
// about.
func (p *boundsPass) baseVar(x *ast.IndexExpr) *types.Var {
	id, ok := unparenExpr(x.X).(*ast.Ident)
	if !ok {
		return nil
	}
	v, _ := p.c.info.Uses[id].(*types.Var)
	if v == nil || !p.stableCollection(v) {
		return nil
	}
	return v
}

func (p *boundsPass) baseName(x *ast.IndexExpr) string {
	if id, ok := unparenExpr(x.X).(*ast.Ident); ok {
		return id.Name
	}
	return "the array"
}

// indexVar is the variable e names, when facts may be about it: a
// local of an integer type that only this function's code changes.
func (p *boundsPass) indexVar(e ast.Expr) *types.Var {
	id, ok := unparenExpr(e).(*ast.Ident)
	if !ok {
		return nil
	}
	v, _ := p.c.info.Uses[id].(*types.Var)
	if v == nil || !p.stable(v) || !types.IsInteger(v.Type) {
		return nil
	}
	return v
}

// indexVarOff reads e as v + k, for an index variable v and a constant
// k >= 0 on either side; a lone v is v + 0.
func (p *boundsPass) indexVarOff(e ast.Expr) (*types.Var, int64) {
	if v := p.indexVar(e); v != nil {
		return v, 0
	}
	b, ok := unparenExpr(e).(*ast.BinaryExpr)
	if !ok || b.Op != token.ADD {
		return nil, 0
	}
	for _, pair := range [][2]ast.Expr{{b.X, b.Y}, {b.Y, b.X}} {
		if v := p.indexVar(pair[0]); v != nil {
			if k, isConst := p.constInt(pair[1]); isConst && k >= 0 {
				return v, k
			}
		}
	}
	return nil, 0
}

// stable reports whether only the statements of this function, which
// touches sees, can change v.
func (p *boundsPass) stable(v *types.Var) bool {
	return v.Pkg == nil && !v.MutBind && !(v.IsParam && v.Mode == ast.Mut) && !p.unstable[v]
}

func (p *boundsPass) stableCollection(v *types.Var) bool {
	if !p.stable(v) && !p.fixedSlice(v) {
		return false
	}
	switch u := types.Underlying(v.Type).(type) {
	case *types.Array, *types.Slice:
		return true
	case *types.Basic:
		return u.Kind == types.String || u.Kind == types.Bytes
	case *types.Opaque:
		return u.Name == "List"
	}
	return false
}

// fixedSlice reports whether v is a mut slice parameter: its elements
// may change, and its length only by what this function does to it, an
// assignment of the whole slice or a &v, which touches sees. Nothing
// else reaches the caller's slice during the call (SPEC §2.9).
func (p *boundsPass) fixedSlice(v *types.Var) bool {
	if !v.IsParam || v.Mode != ast.Mut || p.unstable[v] {
		return false
	}
	_, ok := types.Underlying(v.Type).(*types.Slice)
	return ok
}

// lenOf is xs when e is xs.len() of a collection facts may be about.
func (p *boundsPass) lenOf(e ast.Expr) *types.Var {
	call, ok := unparenExpr(e).(*ast.CallExpr)
	if !ok {
		return nil
	}
	ci := p.c.info.Calls[call]
	if ci == nil || ci.Recv == nil || len(ci.Args) != 0 || ci.Derefs != 0 {
		return nil
	}
	isLen := ci.Kind == CallBuiltin && ci.Builtin == "len"
	if ci.Kind == CallMethod && ci.Fn != nil && ci.Fn.Builtin && ci.Fn.Name() == "len" {
		isLen = true
	}
	if !isLen {
		return nil
	}
	id, ok := unparenExpr(ci.Recv).(*ast.Ident)
	if !ok {
		return nil
	}
	v, _ := p.c.info.Uses[id].(*types.Var)
	if v == nil || !p.stableCollection(v) {
		return nil
	}
	return v
}

// lenDiv is xs and k when e is xs.len() / k for a constant k.
func (p *boundsPass) lenDiv(e ast.Expr) (*types.Var, int64) {
	b, ok := unparenExpr(e).(*ast.BinaryExpr)
	if !ok || b.Op != token.QUO {
		return nil, 0
	}
	xs := p.lenOf(b.X)
	if xs == nil {
		return nil, 0
	}
	k, isConst := p.constInt(b.Y)
	if !isConst {
		return nil, 0
	}
	return xs, k
}

// lenMinus is xs and k when e is xs.len() - k for a constant k.
func (p *boundsPass) lenMinus(e ast.Expr) (*types.Var, int64) {
	b, ok := unparenExpr(e).(*ast.BinaryExpr)
	if !ok || b.Op != token.SUB {
		return nil, 0
	}
	xs := p.lenOf(b.X)
	if xs == nil {
		return nil, 0
	}
	k, isConst := p.constInt(b.Y)
	if !isConst {
		return nil, 0
	}
	return xs, k
}

// touches reports whether n could change v: its value, or for a
// collection its length.
func (p *boundsPass) touches(n any, v *types.Var) bool {
	is := func(e ast.Expr) bool {
		id, ok := unparenExpr(e).(*ast.Ident)
		return ok && p.c.info.Uses[id] == types.Object(v)
	}
	found := false
	walkAST(reflect.ValueOf(n), func(x any) {
		if found {
			return
		}
		switch x := x.(type) {
		case *ast.AssignStmt:
			found = is(x.LHS)
		case *ast.UnaryExpr:
			found = x.Op == token.AND && is(x.X) && !p.storeArgs[x]
		case *ast.CallExpr:
			ci := p.c.info.Calls[x]
			if ci != nil && ci.Recv != nil && is(ci.Recv) && !readsOnly(ci) {
				found = true
			}
		case *ast.MatchExpr:
			found = (x.Mut || x.Own) && is(x.Subject)
		case *ast.IfStmt:
			found = (x.Mut || x.Own) && is(x.Cond)
		case *ast.WhileStmt:
			found = (x.Mut || x.Own) && is(x.Cond)
		case *ast.ForStmt:
			if u, ok := x.Iter.(*ast.UnaryExpr); ok && u.Op == token.AND && is(u.X) {
				found = true
			}
		}
	})
	return found
}

// readsOnly reports whether a method call leaves its receiver as it is:
// a receiver taken by borrow, or a builtin that only reads.
func readsOnly(ci *CallInfo) bool {
	if ci.Fn != nil && !ci.Fn.Builtin && ci.Sig != nil && ci.Sig.Recv != nil {
		return ci.Sig.Recv.Mode == ast.Borrow
	}
	name := ci.Builtin
	if name == "" && ci.Fn != nil {
		name = ci.Fn.Name()
	}
	switch name {
	case "len", "get", "is_empty", "contains", "first", "last", "copy", "clone", "iter", "index_of":
		return true
	}
	return false
}

// constInt is the value of an integer literal, possibly negated,
// parenthesised or converted by the plain conversion, which traps
// unless the value fits, so that it is the literal's, or renamed to or
// from a named type declared over the same integer, which keeps the
// representation (main's review of #2491, #2473). Not by truncate,
// whose value may differ, i8.truncate(130) being -126, nor saturate,
// which clamps: a[i8.truncate(130) as int] was proven in range on a
// [200]T and read a[-126], and x / (u8.truncate(256) as u32) a
// division by a constant other than zero (#2490).
func (p *boundsPass) constInt(e ast.Expr) (int64, bool) {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return p.constInt(x.X)
	case *ast.UnaryExpr:
		if x.Op == token.SUB {
			if n, ok := p.constInt(x.X); ok && n != math.MinInt64 {
				return -n, true
			}
		}
	case *ast.BasicLit:
		if x.Kind == token.INT {
			v, err := strconv.ParseInt(strings.ReplaceAll(x.Lit, "_", ""), 0, 64)
			return v, err == nil
		}
	case *ast.CallExpr:
		if ci := p.c.info.Calls[x]; ci != nil && ci.Kind == CallConversion && len(ci.Args) == 1 && (ci.Conv == "" || ci.Conv == "rename") {
			return p.constInt(ci.Args[0])
		}
	}
	return 0, false
}

func isUnsigned(t types.Type) bool {
	b, ok := types.Underlying(t).(*types.Basic)
	return ok && b.IsUnsigned()
}

func exprText(e ast.Expr, none string) string {
	switch x := unparenExpr(e).(type) {
	case nil:
		return none
	case *ast.BasicLit:
		return x.Lit
	case *ast.Ident:
		return x.Name
	}
	return "lo"
}

func rangeText(r *ast.RangeExpr) string {
	op := ".."
	if r.Inclusive {
		op = "..="
	}
	return fmt.Sprintf("%s%s%s", exprText(r.Lo, ""), op, exprText(r.Hi, ""))
}
