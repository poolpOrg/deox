package cgen

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// Bit-field structs (docs/layout.md, step 2). A @bits struct is the C
// struct of its word, struct { uintN_t m_bits; }, and a field is a
// shift and a mask of the word: C's own bit-fields are not used, since
// their order is the ABI's. The selection of a field selects the word
// (checker.Selection.Bits), so locating it, through a variable, an
// element, a handle or a raw pointer, is what locating any field is,
// and only the read and the write of the bits are here.

// signedOf is the signed integer type of a backing type's width.
func signedOf(b *types.Basic) *types.Basic {
	switch b.Kind {
	case types.U8:
		return types.Typ[types.I8]
	case types.U16:
		return types.Typ[types.I16]
	case types.U32:
		return types.Typ[types.I32]
	case types.U128:
		return types.Typ[types.I128]
	}
	return types.Typ[types.I64]
}

// bitsMaskC is a width's mask at bit 0, in the backing type.
func (g *Gen) bitsMaskC(backing *types.Basic, width int) string {
	if k := wideKind(backing); k != "" {
		_, hi := intRange(width, false)
		return wideLit(k, hi)
	}
	w := g.cType(backing)
	return fmt.Sprintf("((%s)~(%s)0 >> %d)", w, w, types.BitsBacking(backing)-width)
}

// bitsReadC reads a field out of word, a value of the backing type.
func (g *Gen) bitsReadC(bl *types.BitsLayout, bf *types.BitField, word string) string {
	if wideKind(bl.Backing) != "" {
		return g.bitsReadWide(bl, bf, word)
	}
	w := g.cType(bl.Backing)
	bits := fmt.Sprintf("(((%s)(%s) >> %d) & %s)", w, word, bf.Offset, g.bitsMaskC(bl.Backing, bf.Width))
	rt := g.subst(bf.Type)
	if inner := types.BitsOf(rt); inner != nil {
		return fmt.Sprintf("((%s){ .%s = (%s)%s })", g.cType(rt), fieldC(types.BitsWord), g.cType(inner.Backing), bits)
	}
	switch u := types.Underlying(rt).(type) {
	case *types.Enum:
		return fmt.Sprintf("((%s){ .tag = (uint32_t)%s })", g.cType(rt), bits)
	case *types.Basic:
		if u.Kind == types.Bool {
			return fmt.Sprintf("(%s != 0)", bits)
		}
		if bf.Signed {
			// Up to the top of the word, then down again, arithmetic.
			b := types.BitsBacking(bl.Backing)
			v := fmt.Sprintf("((%s)((%s)(%s) << %d) >> %d)", g.cType(signedOf(bl.Backing)), w, word, b-bf.Offset-bf.Width, b-bf.Width)
			if wideKind(u) != "" {
				return wideConv(signedOf(bl.Backing), u, v)
			}
			return fmt.Sprintf("((%s)%s)", g.cType(rt), v)
		}
		if wideKind(u) != "" {
			return wideConv(bl.Backing, u, bits)
		}
	}
	return fmt.Sprintf("((%s)%s)", g.cType(rt), bits)
}

// bitsReadWide is bitsReadC for a u128 word.
func (g *Gen) bitsReadWide(bl *types.BitsLayout, bf *types.BitField, word string) string {
	bits := fmt.Sprintf("dx_u128_and(dx_u128_lsr(%s, %d), %s)", word, bf.Offset, g.bitsMaskC(bl.Backing, bf.Width))
	rt := g.subst(bf.Type)
	if inner := types.BitsOf(rt); inner != nil {
		return fmt.Sprintf("((%s){ .%s = %s })", g.cType(rt), fieldC(types.BitsWord), wideConv(bl.Backing, inner.Backing, bits))
	}
	switch u := types.Underlying(rt).(type) {
	case *types.Enum:
		return fmt.Sprintf("((%s){ .tag = (uint32_t)dx_u128_lo(%s) })", g.cType(rt), bits)
	case *types.Basic:
		if u.Kind == types.Bool {
			return fmt.Sprintf("(dx_u128_cmp(%s, %s) != 0)", bits, wideZero("u128"))
		}
		if bf.Signed {
			b := types.BitsBacking(bl.Backing)
			v := fmt.Sprintf("dx_i128_asr(dx_i128_of_u128(dx_u128_lsl(%s, %d)), %d)", word, b-bf.Offset-bf.Width, b-bf.Width)
			return wideConv(types.Typ[types.I128], u, v)
		}
		return wideConv(bl.Backing, u, bits)
	}
	return bits
}

// bitsValueC turns v, a value written to a field, into the field's
// bits at bit 0, in the backing type. A number that does not fit the
// width traps, as a narrowing conversion does (SPEC §4.4).
func (g *Gen) bitsValueC(bl *types.BitsLayout, bf *types.BitField, v string, owner types.Type) string {
	w := g.cType(bl.Backing)
	rt := g.subst(bf.Type)
	wide := wideKind(bl.Backing) != ""
	if inner := types.BitsOf(rt); inner != nil {
		if wide || wideKind(inner.Backing) != "" {
			return wideConv(inner.Backing, bl.Backing, fmt.Sprintf("(%s).%s", v, fieldC(types.BitsWord)))
		}
		return fmt.Sprintf("((%s)(%s).%s)", w, v, fieldC(types.BitsWord))
	}
	switch u := types.Underlying(rt).(type) {
	case *types.Enum:
		if wide {
			return fmt.Sprintf("dx_u128_of_u64((%s).tag)", v)
		}
		return fmt.Sprintf("((%s)(%s).tag)", w, v)
	case *types.Basic:
		if u.Kind == types.Bool {
			if wide {
				return fmt.Sprintf("dx_u128_of_u64(%s)", v)
			}
			return fmt.Sprintf("((%s)(%s))", w, v)
		}
		t := g.tmp("bv")
		g.w("%s %s = %s;", g.cType(rt), t, v)
		if k := wideKind(u); k != "" || wide {
			if bits, signed, _ := intLimits(u); bf.Width < bits {
				msg := g.stringLit(fmt.Sprintf("field %s of %s is %d bits: value out of range", bf.Name, owner, bf.Width))
				lo, hi := intRange(bf.Width, bf.Signed)
				var conds []string
				if k != "" {
					if bf.Signed {
						conds = append(conds, fmt.Sprintf("dx_%s_cmp(%s, %s) < 0", k, t, wideLit(k, lo)))
					}
					conds = append(conds, fmt.Sprintf("dx_%s_cmp(%s, %s) > 0", k, t, wideLit(k, hi)))
				} else {
					if bf.Signed {
						conds = append(conds, fmt.Sprintf("%s < %s", t, cInt(lo)))
					} else if signed {
						conds = append(conds, fmt.Sprintf("%s < 0", t))
					}
					conds = append(conds, fmt.Sprintf("%s > %s", t, cInt(hi)))
				}
				g.w("if (%s) dx_panic(%s);", strings.Join(conds, " || "), msg)
			}
			bits := wideConv(u, bl.Backing, t)
			if wide {
				return fmt.Sprintf("dx_u128_and(%s, %s)", bits, g.bitsMaskC(bl.Backing, bf.Width))
			}
			return fmt.Sprintf("(%s & %s)", bits, g.bitsMaskC(bl.Backing, bf.Width))
		}
		if bits, _, _ := intLimits(u); bf.Width < bits {
			msg := g.stringLit(fmt.Sprintf("field %s of %s is %d bits: value out of range", bf.Name, owner, bf.Width))
			r := g.cType(rt)
			if bf.Signed {
				g.w("if (%s < -((%s)1 << %d) || %s > (((%s)1 << %d) - 1)) dx_panic(%s);", t, r, bf.Width-1, t, r, bf.Width-1, msg)
			} else {
				g.w("if (%s > (((%s)1 << %d) - 1)) dx_panic(%s);", t, r, bf.Width, msg)
			}
		}
		return fmt.Sprintf("((%s)(%s) & %s)", w, t, g.bitsMaskC(bl.Backing, bf.Width))
	}
	return fmt.Sprintf("((%s)(%s))", w, v)
}

// genBitsAssign is s.f = v on a field of a @bits struct: the value to
// the end, then the word located once and its bits replaced.
func (g *Gen) genBitsAssign(s *ast.AssignStmt, sel *checker.Selection) {
	rt := g.subst(sel.Bits.Type)
	r := g.tmp("r")
	g.w("%s %s = %s;", g.cType(rt), r, g.coerce(g.genExpr(s.RHS, true), g.typeOf(s.RHS), rt))
	g.storeBits(s.LHS, sel, r)
}

// storeBits writes r, a value of the field's type, to the field of a
// @bits struct that lhs selects.
func (g *Gen) storeBits(lhs ast.Expr, sel *checker.Selection, r string) {
	bl := g.bitsOfRecv(sel.Recv)
	bf := sel.Bits
	bits := g.bitsValueC(bl, bf, r, g.bitsOwner(sel.Recv))
	w := g.cType(bl.Backing)
	p := g.tmp("p")
	pt := w
	if g.packedPlace(lhs) {
		pt = g.unalignedC(bl.Backing)
	}
	g.w("%s *%s = &%s;", pt, p, g.genPlace(lhs))
	if wideKind(bl.Backing) != "" {
		g.w("*%s = dx_u128_or(dx_u128_and(*%s, dx_u128_not(dx_u128_lsl(%s, %d))), dx_u128_lsl(%s, %d));", p, p, g.bitsMaskC(bl.Backing, bf.Width), bf.Offset, bits, bf.Offset)
		return
	}
	g.w("*%s = (%s)((*%s & ~(%s << %d)) | (%s << %d));", p, w, p, g.bitsMaskC(bl.Backing, bf.Width), bf.Offset, bits, bf.Offset)
}

// bitsOwner is the @bits struct a selection's receiver is, through a
// handle or a pointer.
func (g *Gen) bitsOwner(recv types.Type) types.Type {
	for {
		switch x := recv.(type) {
		case *types.Ref:
			recv = x.Elem
			continue
		case *types.Ptr:
			recv = x.Elem
			continue
		}
		if p := types.ArenaPtr(recv); p != nil {
			recv = p.Elem
			continue
		}
		return g.subst(recv)
	}
}

func (g *Gen) bitsOfRecv(recv types.Type) *types.BitsLayout {
	return types.BitsOf(g.bitsOwner(recv))
}

// genBitsLit is T{ f: v, ... }: the values in the order written, each
// placed in a word that starts at zero, so the `_` bits are zero.
func (g *Gen) genBitsLit(x *ast.StructLit, n *types.Named, consume bool) string {
	bl := types.BitsOf(n)
	w := g.cType(bl.Backing)
	word := g.tmp("w")
	wide := wideKind(bl.Backing) != ""
	if wide {
		g.w("%s %s = %s;", w, word, wideZero("u128"))
	} else {
		g.w("%s %s = 0;", w, word)
	}
	for _, fi := range x.Fields {
		bf := bl.Field(fi.Name)
		if bf == nil {
			continue
		}
		rt := g.subst(bf.Type)
		v := g.tmp("f")
		g.w("%s %s = %s;", g.cType(rt), v, g.coerce(g.genExpr(fi.Value, true), g.typeOf(fi.Value), rt))
		if wide {
			g.w("%s = dx_u128_or(%s, dx_u128_lsl(%s, %d));", word, word, g.bitsValueC(bl, bf, v, n), bf.Offset)
			continue
		}
		g.w("%s |= (%s)(%s << %d);", word, w, g.bitsValueC(bl, bf, v, n), bf.Offset)
	}
	return g.ownedTemp(n, fmt.Sprintf("((%s){ .%s = %s })", g.cType(n), fieldC(types.BitsWord), word), consume)
}

// genBitsOp is T.from_bits(raw) and v.bits().
func (g *Gen) genBitsOp(x *ast.CallExpr, ci *checker.CallInfo) string {
	t := g.subst(ci.ConvType)
	if ci.Conv == "bits" {
		return g.genExpr(ci.Args[0], false) // the selection of the word
	}
	bl := types.BitsOf(t)
	v := g.coerce(g.genExpr(ci.Args[0], false), g.typeOf(ci.Args[0]), bl.Backing)
	return fmt.Sprintf("((%s){ .%s = %s })", g.cType(t), fieldC(types.BitsWord), v)
}

// bitsSel is the selection of a field of a @bits struct that e is, or
// nil.
func (g *Gen) bitsSel(e ast.Expr) *checker.Selection {
	if x, ok := unparen(e).(*ast.SelectorExpr); ok {
		if sel := g.info.Selections[x]; sel != nil && sel.Bits != nil {
			return sel
		}
	}
	return nil
}
