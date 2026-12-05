package cgen

import (
	"reflect"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// Which loops are unrolled in full.
//
// A loop over a literal range or a fixed array of a few elements is
// marked DX_UNROLL_FULL so that the C compiler keeps what it walks in
// registers and vectorises across rounds (n-body's pair loops, the
// rounds of a hash). The mark is an order, not a hint: both compilers
// obey it whatever the body costs, and marks multiply through a nest.
// Four loops over arrays of 6, 3, 4 and 5 elements around a call to a
// generic function were 360 copies of that function in each instance,
// a megabyte of code and tens of seconds of compilation for one test.
//
// So a loop is marked only when what unrolling makes of it stays
// small: its trips times the cost of its body, where a statement costs
// one, a call what its callee would cost if it were inlined, up to a
// cap, and a loop inside that is itself unrolled its own trips times
// its body.

const (
	// unrollMaxTrips is the longest loop that is unrolled.
	unrollMaxTrips = 64
	// unrollBudget is the most an unrolled loop may cost, in statements:
	// room for the largest loop of rounds in the library, Keccak's 24,
	// and for n-body's nest of two five-trip loops, and no more.
	unrollBudget = 2304
	// unrollCallCap is the most one call is counted for: past it the C
	// compiler is unlikely to inline the callee into every copy.
	unrollCallCap = 256
	// unrollDepth is how far calls are followed into their callees.
	unrollDepth = 3
)

// loopTrips returns how many times a for loop turns when that is
// written in the source: over a range up to an integer literal, or
// over a fixed array. ok is false for any other loop.
func (g *Gen) loopTrips(s *ast.ForStmt) (int64, bool) {
	ii := g.info.Iters[s]
	if ii == nil {
		return 0, false
	}
	switch ii.Kind {
	case checker.IterRange:
		if r, ok := s.Iter.(*ast.RangeExpr); ok {
			return g.smallLiteral(r.Hi)
		}
	case checker.IterArray:
		if t := g.info.Types[s.Iter]; t != nil {
			if arr, ok := types.Underlying(g.typeOf(s.Iter)).(*types.Array); ok && arr.Len >= 0 {
				return arr.Len, true
			}
		}
	}
	return 0, false
}

// unrolls reports whether the loop s is to be unrolled in full.
func (g *Gen) unrolls(s *ast.ForStmt) bool {
	_, ok := g.unrolledCost(s, 0)
	return ok
}

// unrolledCost is the cost of s unrolled, and whether it is unrolled:
// it turns a known, small number of times, comes round at all, and
// fits the budget.
func (g *Gen) unrolledCost(s *ast.ForStmt, depth int) (int64, bool) {
	n, ok := g.loopTrips(s)
	if !ok || n > unrollMaxTrips || s.Body == nil || g.neverTurns(s.Body.Stmts, s.Label) {
		return 0, false
	}
	cost := n * g.unrollCost(reflect.ValueOf(s.Body), depth)
	return cost, cost <= unrollBudget
}

// unrollCost estimates the statements the code under v becomes.
func (g *Gen) unrollCost(v reflect.Value, depth int) int64 {
	switch v.Kind() {
	case reflect.Interface, reflect.Ptr:
		if v.IsNil() {
			return 0
		}
		if v.Kind() != reflect.Ptr || v.Elem().Kind() != reflect.Struct {
			return g.unrollCost(v.Elem(), depth)
		}
		var cost int64
		switch x := v.Interface().(type) {
		case *ast.ForStmt:
			if c, ok := g.unrolledCost(x, depth); ok {
				return c + g.unrollCost(reflect.ValueOf(x.Iter), depth)
			}
		case *ast.CallExpr:
			cost = g.callCost(x, depth)
		case *ast.BinaryExpr:
			if call := g.info.OpCalls[x]; call != nil {
				cost = g.callCost(call, depth) // an operator that is a method
			}
		case *ast.UnaryExpr:
			if call := g.info.OpCalls[x]; call != nil {
				cost = g.callCost(call, depth)
			}
		case *ast.IndexExpr:
			if call := g.info.OpCalls[x]; call != nil {
				cost = g.callCost(call, depth) // m[i, j] that is a call of index()
			}
		case *ast.FString:
			cost = 4 * int64(len(x.Parts))
		case *ast.CmdLit:
			cost = 16 + 4*int64(len(x.Parts))
		case *ast.CollectionLit:
			cost = 16 + 4*int64(len(x.Elems))
		case *ast.FuncLit:
			cost = 16
		}
		if _, isStmt := v.Interface().(ast.Stmt); isStmt {
			cost++
		}
		return cost + g.unrollCost(v.Elem(), depth)
	case reflect.Struct:
		var cost int64
		for i := 0; i < v.NumField(); i++ {
			cost += g.unrollCost(v.Field(i), depth)
		}
		return cost
	case reflect.Slice:
		var cost int64
		for i := 0; i < v.Len(); i++ {
			cost += g.unrollCost(v.Index(i), depth)
		}
		return cost
	}
	return 0
}

// callCost is what a call adds to the code around it, beyond its
// arguments: nothing for a conversion or an operation the compiler
// writes in line, a few statements for the runtime, and for a function
// of the program the cost of its body, since a small one is inlined
// into every copy of an unrolled loop.
func (g *Gen) callCost(x *ast.CallExpr, depth int) int64 {
	ci := g.info.Calls[x]
	if ci == nil {
		return 0
	}
	switch ci.Kind {
	case checker.CallFunc, checker.CallMethod:
	case checker.CallValue:
		return 16
	default:
		return 0
	}
	fn := ci.Fn
	if fn == nil || ci.Dynamic {
		return 16
	}
	if fn.Builtin || fn.Extern != "" || fn.Decl == nil || fn.Decl.Body == nil {
		return 4
	}
	if c, ok := g.unrollCalls[fn]; ok {
		return c
	}
	if depth >= unrollDepth {
		return unrollCallCap
	}
	if g.unrollCalls == nil {
		g.unrollCalls = map[*types.Func]int64{}
	}
	g.unrollCalls[fn] = unrollCallCap // a function that calls itself
	c := 1 + g.unrollCost(reflect.ValueOf(fn.Decl.Body), depth+1)
	if ret, ok := soleReturn(fn.Decl.Body); ok {
		// A function that is one expression, add(a, b) or rotr(x, n),
		// weighs what the expression would written in place: nothing
		// of its own, only the calls inside it. A loop of rounds
		// written with such helpers is then unrolled like the same
		// loop with the helpers written out by hand.
		c = g.unrollCost(reflect.ValueOf(ret), depth+1)
	}
	if c > unrollCallCap {
		c = unrollCallCap
	}
	g.unrollCalls[fn] = c
	return c
}

// soleReturn returns the value of a body that is a single return
// statement.
func soleReturn(b *ast.Block) (ast.Expr, bool) {
	if b == nil || len(b.Stmts) != 1 {
		return nil, false
	}
	r, ok := b.Stmts[0].(*ast.ReturnStmt)
	if !ok || r.Value == nil {
		return nil, false
	}
	return r.Value, true
}
