package cgen

import (
	"fmt"
	"math/big"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// The 128-bit integers in the generated C. With the C compiler's
// __int128 they are that type, and without it two words (deox_core.h,
// DX_NO_INT128; docs/targets.md, step 5), so the generated code never
// applies a C operator or cast to one: every operation is a dx_i128_ or
// dx_u128_ function, the same text either way.

// wideKind is "i128" or "u128" for those types, else "".
func wideKind(t types.Type) string {
	b, ok := types.Underlying(t).(*types.Basic)
	if !ok {
		return ""
	}
	switch b.Kind {
	case types.I128:
		return "i128"
	case types.U128:
		return "u128"
	}
	return ""
}

// wideLit spells n, reduced modulo 2^128, as a constant of kind: a
// macro that a static initializer may hold.
func wideLit(kind string, n *big.Int) string {
	m := new(big.Int).And(n, new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 128), big.NewInt(1)))
	lo := new(big.Int).And(m, new(big.Int).SetUint64(^uint64(0)))
	hi := new(big.Int).Rsh(m, 64)
	mac := "DX_U128_LIT"
	if kind == "i128" {
		mac = "DX_I128_LIT"
	}
	return fmt.Sprintf("%s(%sULL, %sULL)", mac, hi, lo)
}

// wideZero is 0 of kind.
func wideZero(kind string) string { return wideLit(kind, new(big.Int)) }

// wideConv converts v from an integer or float type to another where
// either is 128 bits wide, keeping the low bits of an integer (the
// checks are the caller's) and truncating a float, as C converts.
func wideConv(fb, tb *types.Basic, v string) string {
	fk, tk := wideKind(fb), wideKind(tb)
	switch {
	case fk != "" && tk != "":
		if fk == tk {
			return v
		}
		return fmt.Sprintf("dx_%s_of_%s(%s)", tk, fk, v)
	case fk != "" && tb.IsFloat():
		if tb.Kind == types.F32 {
			return fmt.Sprintf("dx_%s_to_f32(%s)", fk, v)
		}
		return fmt.Sprintf("((dx_%s)dx_%s_to_f64(%s))", tb.Name, fk, v)
	case fk != "" && tb.Kind == types.Bool:
		return fmt.Sprintf("((dx_%s_lo(%s) | dx_%s_hi(%s)) != 0)", fk, v, fk, v)
	case fk != "":
		// To a narrower integer: its low word, then C's conversion.
		return fmt.Sprintf("((%s)dx_%s_lo(%s))", cBasic(tb), fk, v)
	case fb.IsFloat():
		if fb.Kind == types.F32 {
			return fmt.Sprintf("dx_%s_of_f32(%s)", tk, v)
		}
		return fmt.Sprintf("dx_%s_of_f64((double)(%s))", tk, v)
	case fb.IsUnsigned() || fb.Kind == types.Bool || fb.Kind == types.Rune:
		return fmt.Sprintf("dx_%s_of_u64((uint64_t)(%s))", tk, v)
	}
	return fmt.Sprintf("dx_%s_of_i64((int64_t)(%s))", tk, v)
}

// cBasic is the C type of a basic type, as cType spells it.
func cBasic(b *types.Basic) string { return "dx_" + b.Name }

// intRange is the smallest and largest value of an integer type of bits
// bits.
func intRange(bits int, signed bool) (lo, hi *big.Int) {
	one := big.NewInt(1)
	if signed {
		hi = new(big.Int).Sub(new(big.Int).Lsh(one, uint(bits-1)), one)
		return new(big.Int).Neg(new(big.Int).Add(hi, one)), hi
	}
	return new(big.Int), new(big.Int).Sub(new(big.Int).Lsh(one, uint(bits)), one)
}

// wideConvMode is convExprMode where the source or the target is a
// 128-bit integer: the checks are made in the 128-bit type's own terms,
// against its constants. msg is the trapping conversion's message.
func (g *Gen) wideConvMode(fb, tb *types.Basic, ct, v, mode, msg string) string {
	fk, tk := wideKind(fb), wideKind(tb)
	tbits, tsigned, _ := intLimits(tb)
	tlo, thi := intRange(tbits, tsigned)
	// The target's bounds as values of the target.
	bound := func(n *big.Int) string {
		if tk != "" {
			return wideLit(tk, n)
		}
		return fmt.Sprintf("((%s)%s)", ct, cInt(n))
	}
	if fb.IsFloat() {
		var flo, fhi string
		if tsigned {
			flo, fhi = "-"+pow2(tbits-1), pow2(tbits-1)
		} else {
			flo, fhi = "0.0", pow2(tbits)
		}
		conv := wideConv(types.Typ[types.F64], tb, "v_")
		if mode == "saturate" {
			return fmt.Sprintf("({ dx_f64 v_ = %s; v_ != v_ ? %s : v_ <= %s ? %s : v_ >= %s ? %s : %s; })", toF64(fb, v), bound(new(big.Int)), flo, bound(tlo), fhi, bound(thi), conv)
		}
		return fmt.Sprintf("({ dx_f64 v_ = (dx_f64)(%s); if (!(v_ >= %s && v_ < %s)) dx_panic(%s); %s; })", v, flo, fhi, msg, conv)
	}
	if mode == "truncate" {
		return wideConv(fb, tb, v)
	}
	fbits, fsigned, _ := intLimits(fb)
	fits := (tsigned && fsigned && fbits <= tbits) || (tsigned && !fsigned && fbits < tbits) || (!tsigned && !fsigned && fbits <= tbits)
	if fits {
		return wideConv(fb, tb, v)
	}
	// below and above say that v_, of the source's type, is outside the
	// target's range; either may be "" when it cannot be.
	var below, above string
	switch {
	case fk != "" && tk != "":
		// i128 and u128 differ by the top bit alone.
		if fsigned {
			below = "dx_i128_neg(v_)"
		} else {
			above = "dx_i128_neg(dx_i128_of_u128(v_))"
		}
	case fk != "":
		if fsigned {
			below = fmt.Sprintf("dx_%s_cmp(v_, %s) < 0", fk, wideLit(fk, tlo))
		}
		above = fmt.Sprintf("dx_%s_cmp(v_, %s) > 0", fk, wideLit(fk, thi))
	default:
		// A signed source to u128: only the sign.
		below = "v_ < 0"
	}
	conv := wideConv(fb, tb, "v_")
	if mode == "saturate" {
		r := conv
		if above != "" {
			r = fmt.Sprintf("%s ? %s : %s", above, bound(thi), r)
		}
		if below != "" {
			r = fmt.Sprintf("%s ? %s : %s", below, bound(tlo), r)
		}
		return fmt.Sprintf("({ %s v_ = (%s); %s; })", cBasic(fb), v, r)
	}
	var conds []string
	for _, c := range []string{below, above} {
		if c != "" {
			conds = append(conds, c)
		}
	}
	return fmt.Sprintf("({ %s v_ = (%s); if (%s) dx_panic(%s); %s; })", cBasic(fb), v, strings.Join(conds, " || "), msg, conv)
}

// typedBounds are the minimum and maximum of t, an integer type of bits
// bits whose C type is ct, as values of t.
func (g *Gen) typedBounds(t types.Type, ct string, bits int, signed bool) (lo, hi string) {
	if k := wideKind(t); k != "" {
		l, h := intRange(bits, signed)
		return wideLit(k, l), wideLit(k, h)
	}
	lo, hi = intBounds(bits, signed)
	return fmt.Sprintf("((%s)%s)", ct, lo), fmt.Sprintf("((%s)%s)", ct, hi)
}

// widePatLit is a literal pattern's value, negated when it is written
// with a minus, as a constant of the 128-bit type t.
func (g *Gen) widePatLit(p *ast.LitPat, t types.Type) string {
	n, ok := new(big.Int).SetString(p.Lit.Lit, 0)
	if !ok {
		g.unsupported("the pattern " + p.Lit.Lit)
		return wideZero(wideKind(t))
	}
	if p.Neg {
		n.Neg(n)
	}
	return wideLit(wideKind(t), n)
}
