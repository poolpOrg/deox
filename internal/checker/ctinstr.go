package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// Secrets in the CPU's instructions (docs/secrets.md, step 10). An
// intrinsic of std/internal/cpu marked @ct names an instruction that
// runs in time that does not depend on its operands, which is a claim
// about the processor made by hand, one instruction at a time. Such an
// intrinsic takes secret lanes where its signature has lanes, and its
// result has secret lanes when one of its operands has them; with
// public operands it is called as any function is.

// checkCtAttr reads d's @ct: it is for an intrinsic of std/internal/cpu,
// a @builtin @cpu function, and is recorded in CtInstr.
func (c *Checker) checkCtAttr(d *ast.FuncDecl, fo *types.Func) {
	a := attrOf(d.Attrs, "ct")
	if a == nil {
		return
	}
	if len(a.Args) > 0 {
		c.chapterf(chapterSecrets, a.At, "@ct takes no argument; write @ct")
		return
	}
	if fo.Pkg == nil || fo.Pkg.Path != "internal/cpu" || !hasAttr(d.Attrs, "builtin") || !hasAttr(d.Attrs, "cpu") {
		c.chapterf(chapterSecrets, a.At, "@ct is for an instruction of std/internal/cpu, a @builtin @cpu function, that runs in time that does not depend on its operands; code written in deox is held to that by Secret[T]")
		return
	}
	c.info.CtInstr[fo] = true
}

// ctInstrCall checks a call of a @ct intrinsic with an operand of
// secret lanes against the signature with secret lanes in every vector
// parameter and in the result, and returns false when the callee is no
// such intrinsic or every operand is public.
func (c *Checker) ctInstrCall(callee *operand, e *ast.CallExpr, want types.Type) (*operand, bool) {
	fn, sig := callee.fn, callee.sig
	if fn == nil || sig == nil || !c.info.CtInstr[fn] || len(e.Args) != len(sig.Params) {
		return nil, false
	}
	before := c.snapshot()
	secret := false
	for i, a := range e.Args {
		pt := sig.Params[i].Type
		if !types.IsSimd(pt) || a.Name != "" {
			continue
		}
		x := c.valueExpr(a.Value, c.secretLanesOf(pt), "argument")
		if x.mode != invalid && types.SecretLanes(x.typ) {
			secret = true
		}
	}
	c.restore(before)
	if !secret {
		return nil, false
	}
	s := *sig
	s.Params = make([]*types.Param, len(sig.Params))
	for i, p := range sig.Params {
		q := *p
		q.Type = c.secretLanesOf(p.Type)
		s.Params[i] = &q
	}
	s.Result = c.secretLanesOf(sig.Result)
	cl := *callee
	cl.sig = &s
	op := c.callSig(&cl, e, want)
	c.scopeCall(&cl, e, op)
	return op, true
}

// secretLanesOf is t with secret lanes when t is a Simd of public
// integer lanes, and t otherwise.
func (c *Checker) secretLanesOf(t types.Type) types.Type {
	if !types.IsSimd(t) || types.SecretLanes(t) {
		return t
	}
	n := t.(*types.Named)
	lane, ok := n.Args[0].(*types.Basic)
	if !ok || lane.IsFloat() {
		return t
	}
	return n.Origin().Instantiate([]types.Type{c.secretOf(lane), n.Args[1]})
}
