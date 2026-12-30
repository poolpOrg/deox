package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// A public value beside a secret in a generic call (SPEC §4.6 and the
// Inference paragraph, #2229). pick[T](a: T, b: T) called as pick(k, p),
// k a Secret[u8] and p a u8, is pick[Secret[u8]], as pick(p, k) is: T is
// the secret, whatever the order, and the public value is widened where
// a call of a function that is not generic would widen it, a parameter
// of the bare T taken by value. A T that an argument fixed through
// another slot, a []T, a mut T or a List[T], stays as that argument says:
// what such a slot holds stays public.

// fixedHow is how the arguments read so far fixed a type parameter.
type fixedHow int

const (
	fixedConst fixedHow = iota + 1 // only by untyped constants for a bare T
	fixedBare                      // by values for a bare T, taken by value
	fixedOther                     // through another slot, or a mut T
)

// bareParam is the type parameter p's type is, when p takes a value of
// it: not mut, and not a &x for one.
func bareParam(p *types.Param, op *operand) *types.TypeParam {
	tp, ok := p.Type.(*types.TypeParam)
	if !ok || p.Mode == ast.Mut || op.mutRef {
		return nil
	}
	return tp
}

// secretBeside says whether op, which inference could not unify with p,
// is a public value beside a secret or a secret beside public values,
// and in the second case makes T the secret.
func secretBeside(p *types.Param, op *operand, binds map[*types.TypeParam]types.Type, fixedBy map[*types.TypeParam]fixedHow) bool {
	tp := bareParam(p, op)
	if tp == nil || op.typ == nil {
		return false
	}
	cur, ok := binds[tp]
	if !ok {
		return false
	}
	if el := types.SecretElem(cur); el != nil && types.Identical(el, op.typ) {
		// The public value for a T already a Secret[U].
		return true
	}
	el := types.SecretElem(op.typ)
	if el == nil {
		return false
	}
	switch fixedBy[tp] {
	case fixedBare:
		if !types.Identical(el, cur) {
			return false
		}
	case fixedConst:
		// A constant takes the secret's type, as it does a T's.
	default:
		return false
	}
	binds[tp] = op.typ
	return true
}

// noteFixed records how op, for p, fixed the type parameters it bound:
// those prior did not hold.
func noteFixed(p *types.Param, op *operand, tps []*types.TypeParam, prior map[*types.TypeParam]bool, binds map[*types.TypeParam]types.Type, fixedBy map[*types.TypeParam]fixedHow) {
	bare := bareParam(p, op)
	for _, tp := range tps {
		if _, ok := binds[tp]; !ok {
			continue
		}
		switch {
		case bare == tp && op.untyped:
			if !prior[tp] {
				fixedBy[tp] = fixedConst
			}
		case bare == tp:
			if !prior[tp] || fixedBy[tp] == fixedConst {
				fixedBy[tp] = fixedBare
			}
		case mentionsParam(p.Type, func(x *types.TypeParam) bool { return x == tp }):
			fixedBy[tp] = fixedOther
		}
	}
}
