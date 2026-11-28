package cgen

import (
	"fmt"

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
	w := g.cType(backing)
	return fmt.Sprintf("((%s)~(%s)0 >> %d)", w, w, types.BitsBacking(backing)-width)
}

// bitsReadC reads a field out of word, a value of the backing type.
func (g *Gen) bitsReadC(bl *types.BitsLayout, bf *types.BitField, word string) string {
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
			return fmt.Sprintf("((%s)((%s)((%s)(%s) << %d) >> %d))", g.cType(rt), g.cType(signedOf(bl.Backing)), w, word, b-bf.Offset-bf.Width, b-bf.Width)
		}
	}
	return fmt.Sprintf("((%s)%s)", g.cType(rt), bits)
}

// bitsValueC turns v, a value written to a field, into the field's
// bits at bit 0, in the backing type. A number that does not fit the
// width traps, as a narrowing conversion does (SPEC §4.4).
func (g *Gen) bitsValueC(bl *types.BitsLayout, bf *types.BitField, v string, owner types.Type) string {
	w := g.cType(bl.Backing)
	rt := g.subst(bf.Type)
	if inner := types.BitsOf(rt); inner != nil {
		return fmt.Sprintf("((%s)(%s).%s)", w, v, fieldC(types.BitsWord))
	}
	switch u := types.Underlying(rt).(type) {
	case *types.Enum:
		return fmt.Sprintf("((%s)(%s).tag)", w, v)
	case *types.Basic:
		if u.Kind == types.Bool {
			return fmt.Sprintf("((%s)(%s))", w, v)
		}
		t := g.tmp("bv")
		g.w("%s %s = %s;", g.cType(rt), t, v)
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
	g.w("%s %s = 0;", w, word)
	for _, fi := range x.Fields {
		bf := bl.Field(fi.Name)
		if bf == nil {
			continue
		}
		rt := g.subst(bf.Type)
		v := g.tmp("f")
		g.w("%s %s = %s;", g.cType(rt), v, g.coerce(g.genExpr(fi.Value, true), g.typeOf(fi.Value), rt))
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
