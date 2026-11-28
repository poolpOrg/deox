package checker

import (
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// The volatile and atomic packages (docs/freestanding.md, step 4) are
// builtins the backends open-code at each call: one access of the
// pointee's width, and an atomic's order as the instruction's. What
// their signatures cannot say is checked here: that the call is in
// unsafe, that the pointee is a number one access moves (an integer,
// for an atomic), and that an order is a variant written at the call
// and one the operation can have.

// MemOp names the volatile or atomic operation fn is, "volatile.read"
// or "atomic.fence", or "" for any other function.
func MemOp(fn *types.Func) string {
	if fn == nil || !fn.Builtin || fn.Pkg == nil || fn.Recv != nil {
		return ""
	}
	if fn.Pkg.Path != "volatile" && fn.Pkg.Path != "atomic" {
		return ""
	}
	return fn.Pkg.Path + "." + fn.Name()
}

// MemOrder is the order written at a call of an atomic operation,
// "Relaxed" to "SeqCst", which the checker has made sure is a variant.
func (info *Info) MemOrder(e ast.Expr) string {
	if v := info.Variants[unparenExpr(e)]; v != nil {
		return v.Variant.Name
	}
	return ""
}

func (c *Checker) checkMemOp(op string, fn *types.Func, binds map[*types.TypeParam]types.Type, args []ast.Expr, at token.Pos) {
	if op != "atomic.fence" && c.fn.unsafe == 0 {
		c.errorf(at, "%s goes through a raw pointer and needs an unsafe block: unsafe { %s(...) } (SPEC §2.7)", op, op)
	}
	if len(fn.Sig.TypeParams) == 1 {
		c.checkMemPointee(op, binds[fn.Sig.TypeParams[0]], at)
	}
	for i, p := range fn.Sig.Params {
		if p.Name == "order" && i < len(args) && args[i] != nil {
			c.checkMemOrder(op, args[i])
		}
	}
}

// checkMemPointee refuses what one access cannot move: a number wider
// than 64 bits, and for an atomic anything but an integer.
func (c *Checker) checkMemPointee(op string, t types.Type, at token.Pos) {
	if t == nil {
		return
	}
	if _, ok := t.(*types.TypeParam); ok {
		c.errorf(at, "%s needs a concrete number type, and %s is a type parameter: the access's width is the instruction's; call it where the type is known", op, t)
		return
	}
	b, ok := types.Underlying(t).(*types.Basic)
	if !ok {
		return // the bound has refused it
	}
	if b.Kind == types.I128 || b.Kind == types.U128 {
		c.errorf(at, "%s cannot move a %s in one access: point it at a u64, or at two u64 halves read one after the other", op, t)
		return
	}
	if strings.HasPrefix(op, "atomic.") && !b.IsInteger() {
		c.errorf(at, "%s works on an integer, and %s is not one: an atomic value is a counter, a flag or an index, kept in an integer type such as u%d", op, t, floatBits(b))
	}
}

func floatBits(b *types.Basic) int {
	switch {
	case b.IsHalf():
		return 16
	case b.Kind == types.F32:
		return 32
	}
	return 64
}

// checkMemOrder asks an order written as a variant, which decides the
// instruction, and one the operation can have, as C11 does: a load
// does not release, a store does not acquire, and a fence that is
// Relaxed orders nothing.
func (c *Checker) checkMemOrder(op string, e ast.Expr) {
	name := c.info.MemOrder(e)
	if name == "" {
		c.errorf(e.Pos(), "the order of %s is written as a variant at the call, atomic.Order.SeqCst or another: it decides the instruction, so it is not a value computed at run time", op)
		return
	}
	switch {
	case op == "atomic.load" && (name == "Release" || name == "AcqRel"):
		c.errorf(e.Pos(), "a load cannot be %s, which orders the writes before it: write atomic.Order.Acquire, or atomic.Order.SeqCst", name)
	case op == "atomic.store" && (name == "Acquire" || name == "AcqRel"):
		c.errorf(e.Pos(), "a store cannot be %s, which orders the reads after it: write atomic.Order.Release, or atomic.Order.SeqCst", name)
	case op == "atomic.fence" && name == "Relaxed":
		c.errorf(e.Pos(), "a Relaxed fence orders nothing: write atomic.Order.Acquire, Release, AcqRel or SeqCst, or leave the fence out")
	}
}
