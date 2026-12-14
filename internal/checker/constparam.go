package checker

import (
	"fmt"
	"math/big"
	"path/filepath"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// An integer constant given as a numeric type parameter, `return 300`
// in a fn g[T: numeric]() -> T, takes T's type in each instance: it is
// checked against that type where the instance is made, as a constant
// given as a u8 is where it is written (#1634). A float constant is
// given only to a floating T (assignable).

// constParam is an integer constant given as the type parameter tp.
type constParam struct {
	tp   *types.TypeParam
	val  *big.Int
	at   token.Pos
	file string // the file at is in
}

// recordConstParam records e, an untyped integer constant taking the
// type parameter tp, for the instances of the function it is in.
func (c *Checker) recordConstParam(e ast.Expr, tp *types.TypeParam) {
	fn := c.enclosingFunc()
	if fn == nil {
		return
	}
	v, st := c.fold(e, false, types.Typ[types.Int])
	if st != folded || v.i == nil {
		return
	}
	pos := e.Pos()
	if lit := numberLit(e); lit != nil {
		pos = lit.At
	}
	if c.constParams == nil {
		c.constParams = map[*types.Func][]constParam{}
	}
	c.constParams[fn] = appendConstParam(c.constParams[fn], constParam{tp: tp, val: v.i, at: pos, file: c.file})
}

func appendConstParam(ps []constParam, p constParam) []constParam {
	for _, q := range ps {
		if q.tp == p.tp && q.at == p.at && q.file == p.file {
			return ps
		}
	}
	return append(ps, p)
}

// checkConstInstances checks each instance's T against the integer
// constants given as T in the function's body, where the instance is
// made. A T bound to the caller's own type parameter carries the
// constants to the caller's instances.
func (c *Checker) checkConstInstances() {
	if len(c.constParams) == 0 {
		return
	}
	for changed := true; changed; {
		changed = false
		for _, ic := range c.instCalls {
			for _, cp := range c.constParams[ic.fn] {
				tp, isParam := ic.binds[cp.tp].(*types.TypeParam)
				if !isParam || ic.caller == nil {
					continue
				}
				before := len(c.constParams[ic.caller])
				c.constParams[ic.caller] = appendConstParam(c.constParams[ic.caller], constParam{tp: tp, val: cp.val, at: cp.at, file: cp.file})
				changed = changed || len(c.constParams[ic.caller]) != before
			}
		}
	}
	seen := map[string]bool{}
	for _, ic := range c.instCalls {
		for _, cp := range c.constParams[ic.fn] {
			bt, ok := ic.binds[cp.tp]
			if !ok {
				continue
			}
			b, isBasic := types.Underlying(bt).(*types.Basic)
			if !isBasic || !b.IsInteger() || b.IsUntyped() {
				continue
			}
			lo, hi := intRange(b)
			if cp.val.Cmp(lo) >= 0 && cp.val.Cmp(hi) <= 0 {
				continue
			}
			key := fmt.Sprint(ic.file, ic.at, cp.file, cp.at, bt)
			if seen[key] {
				continue
			}
			seen[key] = true
			// Reported where the instance is made, in its own file, as
			// checkDowncastInstances does.
			saved := c.file
			c.file = ic.file
			c.errorf(ic.at, "this instance of %s has %s for %s, and the constant %s given as %s at %s:%s does not fit in %s, which holds %s to %s", ic.fn.Name(), bt, cp.tp.Name, cp.val, cp.tp.Name, filepath.Base(cp.file), cp.at, bt, lo, hi)
			c.file = saved
		}
	}
}
