package cgen

import (
	"fmt"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// subtle.barrier and subtle.mask_of (docs/secrets.md, step 3) are
// open-coded at each call by both backends, as a mask a comparison
// makes is: a value barrier, which costs no instruction, would cost a
// call. emitBuiltin's bodies are the instances a call that is not
// open-coded would reach.

// secretWidth is the width of the integer a secret of type t holds.
func secretWidth(t types.Type) int {
	if b := basicOf(types.SecretElem(t)); b != nil {
		return intBits(b)
	}
	return 64
}

// ctBarrierC passes the C expression v, of the secret type t, through
// deox_core.h's barrier of its width.
func (g *Gen) ctBarrierC(t types.Type, v string) string {
	if secretWidth(t) == 128 {
		return fmt.Sprintf("((%s)dx_ct_barrier_u128((unsigned __int128)(%s)))", g.cType(t), v)
	}
	return fmt.Sprintf("((%s)dx_ct_barrier_u64((uint64_t)(%s)))", g.cType(t), v)
}

// ctMaskOfC carries v, a mask of type Secret[size], to the secret type
// t: narrowed, all ones stays all ones; widened to 128 bits, it is
// sign-extended. It passes a barrier on the way.
func (g *Gen) ctMaskOfC(t types.Type, v string) string {
	return fmt.Sprintf("((%s)(__int128)(int64_t)dx_ct_barrier_u64((uint64_t)(%s)))", g.cType(t), v)
}

// genCtOpCall is the C backend's call site hook: the code of
// subtle.barrier or subtle.mask_of, and whether x was one.
func (g *Gen) genCtOpCall(x *ast.CallExpr, ci *checker.CallInfo) (string, bool) {
	if ci.Kind != checker.CallFunc {
		return "", false
	}
	op := checker.CtOp(ci.Fn)
	if op == "" || len(ci.Args) != 1 {
		return "", false
	}
	sig := types.Subst(ci.Sig, g.currentBinds()).(*types.Signature)
	arg := g.genExpr(ci.Args[0], false)
	if op == "subtle.barrier" {
		return g.ctBarrierC(sig.Result, arg), true
	}
	return g.ctMaskOfC(sig.Result, arg), true
}

// ctOp is the LLVM backend's: the barrier in IR (ctBarrier), at the
// width of the secret.
func (l *llGen) ctOp(op string, ci *checker.CallInfo) llVal {
	sig := types.Subst(ci.Sig, l.g.currentBinds()).(*types.Signature)
	p := sig.Params[0].Type
	a := l.coerce(l.expr(ci.Args[0], p), p)
	t := sig.Result
	ty := l.scalar(t)
	bits := secretWidth(t)
	if op == "subtle.barrier" {
		if bits == 128 || bits == 64 {
			return llVal{t: t, v: l.ctBarrier(ty, a.v)}
		}
		w := l.tmp()
		l.emit("%s = zext %s %s to i64", w, ty, a.v)
		b := l.ctBarrier("i64", w)
		r := l.tmp()
		l.emit("%s = trunc i64 %s to %s", r, b, ty)
		return llVal{t: t, v: r}
	}
	// mask_of: a Secret[size], which is an i64.
	b := l.ctBarrier("i64", a.v)
	switch {
	case bits == 64:
		return llVal{t: t, v: b}
	case bits == 128:
		r := l.tmp()
		l.emit("%s = sext i64 %s to i128", r, b)
		return llVal{t: t, v: r}
	}
	r := l.tmp()
	l.emit("%s = trunc i64 %s to %s", r, b, ty)
	return llVal{t: t, v: r}
}
