package checker

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Bit-field structs (docs/layout.md, step 2): @bits(uN) struct T is
// one integer, its fields bit ranges placed from bit 0 up in the order
// written, their widths adding up to the integer's. A field is a bool,
// a width (u1 to u127, i2 to i127, which is no type and is read as the
// smallest standard integer that holds it), a fixed-width integer, a
// payload-free enum of a power of two variants, or another @bits
// struct. `_` fields are gaps: kept, never named. T.from_bits(raw) and
// v.bits() convert both ways; every pattern of bits is a value.

// bitsDecl is a @bits struct whose fields have their types and wait
// for their widths, which an enum's variants or another @bits struct
// decide once every type has its fields.
type bitsDecl struct {
	d     *ast.StructDecl
	types []types.Type // what each field reads as; nil where it is a width
	done  bool
	busy  bool
	bad   bool // a field or the backing was refused: the widths say nothing
}

// bitsWidth parses a width written as a type, u40 or i12: no standard
// type, only a field of a @bits struct.
func bitsWidth(t ast.Type) (width int, signed, ok bool) {
	nt, isNamed := t.(*ast.NamedType)
	if !isNamed || len(nt.Path) != 1 || len(nt.Args) != 0 || nt.Unit != nil {
		return 0, false, false
	}
	name := nt.Path[0]
	if len(name) < 2 || (name[0] != 'u' && name[0] != 'i') {
		return 0, false, false
	}
	n, err := strconv.Atoi(name[1:])
	if err != nil || name[1] == '+' || name[1] == '-' || (name[1] == '0' && len(name) > 2) {
		return 0, false, false
	}
	switch n {
	case 8, 16, 32, 64, 128:
		return 0, false, false // a standard type
	}
	return n, name[0] == 'i', true
}

// widthReads is the standard integer a width is read as.
func widthReads(width int, signed bool) *types.Basic {
	kinds := []types.BasicKind{types.U8, types.U16, types.U32, types.U64, types.U128}
	if signed {
		kinds = []types.BasicKind{types.I8, types.I16, types.I32, types.I64, types.I128}
	}
	for i, bits := range []int{8, 16, 32, 64, 128} {
		if width <= bits {
			return types.Typ[kinds[i]]
		}
	}
	return types.Typ[kinds[4]]
}

// checkWidthType refuses a width written where a type is: u40 is the
// width of a field of a @bits struct, and nowhere else a type.
func (c *Checker) checkWidthType(t *ast.NamedType) bool {
	w, signed, ok := bitsWidth(t)
	if !ok || w > 128 {
		return false
	}
	c.chapterf(chapterLayout, t.At, "%s is a field width, written only as the type of a field of a @bits struct, and is no type: write %s, the standard integer that holds it", t.Path[0], widthReads(w, signed))
	return true
}

// resolveBitsStruct gives a @bits struct its type: the underlying
// struct of one field, the word, and the fields a program names, whose
// widths are decided by finishBits.
func (c *Checker) resolveBitsStruct(p *pkg, d *ast.StructDecl, n *types.Named, scope *types.Scope) {
	a := attrOf(d.Attrs, "bits")
	backing := types.Typ[types.U64]
	pend := &bitsDecl{d: d}
	if b := bitsBackingArg(a); b != nil {
		backing = b
	} else {
		pend.bad = true
		c.chapterf(chapterLayout, a.At, "@bits takes the integer the struct is: @bits(u8), @bits(u16), @bits(u32), @bits(u64) or @bits(u128)")
	}
	for _, other := range []string{"c", "packed", "align", "arena"} {
		if o := attrOf(d.Attrs, other); o != nil {
			c.chapterf(chapterLayout, o.At, "@%s says nothing of a @bits struct, which is its integer and has C's representation of it; remove @%s", other, other)
		}
	}
	if len(d.TypeParams) > 0 {
		c.chapterf(chapterLayout, d.TypeParams[0].At, "a @bits struct cannot be generic: its layout is decided where it is declared; remove [%s]", d.TypeParams[0].Name)
	}
	bl := &types.BitsLayout{Backing: backing}
	seen := map[string]bool{}
	for _, f := range d.Fields {
		if f.Name != "_" && seen[f.Name] {
			c.chapterf(chapterLayout, f.At, "field %s is declared twice in %s", f.Name, d.Name)
		}
		seen[f.Name] = true
		if f.Mut {
			c.chapterf(chapterLayout, f.At, "field %s is declared mut, which only a field of an @arena struct may be; remove the mut", f.Name)
		}
		for _, fa := range f.Attrs {
			if fa.Name == "tag" {
				c.chapterf(chapterLayout, fa.At, "@tag is read by reflective code, which a @bits struct has none of: its fields are bits, read by name; remove it")
			}
		}
		bf := &types.BitField{Name: f.Name, Pub: f.Pub || f.Name == "_"}
		var ft types.Type
		if w, signed, ok := bitsWidth(f.Type); ok {
			bf.Width, bf.Signed = w, signed
			if w < 1 || w > 127 || (signed && w < 2) {
				c.chapterf(chapterLayout, f.Type.Pos(), "%s is no width: a field of a @bits struct is u1 to u127 or i2 to i127 bits wide, or a standard integer", f.Type.(*ast.NamedType).Path[0])
				bf.Width, pend.bad = 1, true
			}
			bf.Type = widthReads(bf.Width, signed)
		} else {
			ft = c.typeOf(f.Type, scope)
			bf.Type = ft
		}
		pend.types = append(pend.types, ft)
		bl.Fields = append(bl.Fields, bf)
	}
	n.Bits = bl
	n.SetUnderlying(&types.Struct{Fields: []*types.Field{{Name: types.BitsWord, Type: backing}}})
	if c.bitsDecls == nil {
		c.bitsDecls = map[*types.Named]*bitsDecl{}
	}
	c.bitsDecls[n] = pend
}

// bitsBackingArg is the backing type of @bits(uN), or nil.
func bitsBackingArg(a *ast.Attr) *types.Basic {
	if a == nil || len(a.Args) != 1 {
		return nil
	}
	id, ok := a.Args[0].(*ast.Ident)
	if !ok {
		return nil
	}
	switch id.Name {
	case "u8":
		return types.Typ[types.U8]
	case "u16":
		return types.Typ[types.U16]
	case "u32":
		return types.Typ[types.U32]
	case "u64":
		return types.Typ[types.U64]
	case "u128":
		return types.Typ[types.U128]
	}
	return nil
}

// bitsOf returns the layout of a @bits struct with every width
// decided, or nil for any other type.
func (c *Checker) bitsOf(t types.Type) *types.BitsLayout {
	n, ok := t.(*types.Named)
	if !ok || n.Origin().Bits == nil {
		return nil
	}
	c.finishBits(n.Origin())
	return n.Origin().Bits
}

// finishBits decides the width of each field of a @bits struct that
// is a type, places the fields from bit 0 up, and checks that they
// fill the integer exactly.
func (c *Checker) finishBits(n *types.Named) {
	pend := c.bitsDecls[n]
	if pend == nil || pend.done || pend.busy {
		return
	}
	pend.busy = true
	defer func() { pend.busy, pend.done = false, true }()
	d, bl := pend.d, n.Bits
	at := 0
	for i, bf := range bl.Fields {
		f := d.Fields[i]
		if ft := pend.types[i]; ft != nil {
			var ok bool
			bf.Width, bf.Signed, ok = c.bitsFieldWidth(n, f, ft)
			pend.bad = pend.bad || !ok
		}
		bf.Offset = at
		at += bf.Width
	}
	total := types.BitsBacking(bl.Backing)
	if at == total || pend.bad {
		return
	}
	var parts []string
	for _, bf := range bl.Fields {
		parts = append(parts, fmt.Sprintf("%s %d", bf.Name, bf.Width))
	}
	list := strings.Join(parts, ", ")
	if at < total {
		left := fmt.Sprintf("the %d bits left", total-at)
		if total-at == 1 {
			left = "the bit left"
		}
		c.chapterf(chapterLayout, d.At, "the fields of %s take %d bits, and @bits(%s) is %d (%s): name %s, a field _: u%d at the end for bits that are reserved, or correct a width", d.Name, at, bl.Backing, total, list, left, total-at)
		return
	}
	c.chapterf(chapterLayout, d.At, "the fields of %s take %d bits, %d more than the %d of @bits(%s) (%s): narrow a field, or declare @bits of a wider integer", d.Name, at, at-total, total, bl.Backing, list)
}

// bitsFieldWidth is the width of a field of a @bits struct written as
// a type, and whether it is read sign-extended; it refuses a type that
// is not one a field of bits may be.
func (c *Checker) bitsFieldWidth(n *types.Named, f *ast.Field, ft types.Type) (width int, signed, ok bool) {
	what := fmt.Sprintf("field %s of the @bits struct %s is %s", f.Name, n.Obj.Name(), ft)
	kinds := "a field of a @bits struct is a bool, a width (u1 to u127, i2 to i127), a fixed-width integer, a payload-free enum of a power of two variants, or another @bits struct"
	if ft == types.Typ[types.Invalid] {
		return 1, false, false
	}
	if inner := c.bitsOf(ft); inner != nil {
		if c.bitsDecls[ft.(*types.Named).Origin()] != nil && c.bitsDecls[ft.(*types.Named).Origin()].busy {
			c.chapterf(chapterLayout, f.Type.Pos(), "%s, which holds %s: a @bits struct cannot hold itself", what, n.Obj.Name())
			return 1, false, false
		}
		return types.BitsBacking(inner.Backing), false, true
	}
	switch u := types.Underlying(ft).(type) {
	case *types.Basic:
		switch u.Kind {
		case types.Bool:
			return 1, false, false
		case types.U8, types.I8:
			return 8, u.Kind == types.I8, true
		case types.U16, types.I16:
			return 16, u.Kind == types.I16, true
		case types.U32, types.I32:
			return 32, u.Kind == types.I32, true
		case types.U64, types.I64:
			return 64, u.Kind == types.I64, true
		case types.U128, types.I128:
			return 128, u.Kind == types.I128, true
		case types.Int, types.Offset:
			c.chapterf(chapterLayout, f.Type.Pos(), "%s, a number of this machine's choosing, and a field of bits has a width of its own: write i64, or a width such as i32", what)
			return 64, true, false
		case types.Uint, types.Size:
			c.chapterf(chapterLayout, f.Type.Pos(), "%s, a number of this machine's choosing, and a field of bits has a width of its own: write u64, or a width such as u32", what)
			return 64, false, false
		}
	case *types.Enum:
		for _, v := range u.Variants {
			if len(v.Fields) > 0 {
				c.chapterf(chapterLayout, f.Type.Pos(), "%s, whose variant %s carries a payload: %s", what, v.Name, kinds)
				return 1, false, false
			}
		}
		count := len(u.Variants)
		w := 0
		for 1<<uint(w) < count {
			w++
		}
		if count < 2 || 1<<uint(w) != count {
			c.chapterf(chapterLayout, f.Type.Pos(), "%s, which has %d variants: every pattern of a field's bits is a value, so an enum there has a power of two variants, 2, 4, 8 and so on. Add variants up to %d, or store the ordinal in a field _: u%d and convert it with %s.from_ordinal", what, count, 1<<uint(w), w, ft)
			return max(w, 1), false, false
		}
		return w, false, true
	}
	c.chapterf(chapterLayout, f.Type.Pos(), "%s: %s", what, kinds)
	return 1, false, false
}

// bitsLit checks T{ name: value, ... } for a @bits struct: every field
// but the `_` ones named once, each value checked as a write of it.
func (c *Checker) bitsLit(e *ast.StructLit, n *types.Named, bl *types.BitsLayout) *operand {
	seen := map[string]bool{}
	for _, fi := range e.Fields {
		bf := bl.Field(fi.Name)
		if fi.Name == "_" {
			c.chapterf(chapterLayout, fi.At, "_ is a gap in %s, zero in a literal; remove it, or write %s.from_bits(raw) for every bit", n, n)
			c.expr(fi.Value, nil)
			continue
		}
		if bf == nil {
			c.chapterf(chapterLayout, fi.At, "%s has no field %s", n, fi.Name)
			c.expr(fi.Value, nil)
			continue
		}
		if seen[fi.Name] {
			c.chapterf(chapterLayout, fi.At, "field %s is given twice", fi.Name)
		}
		seen[fi.Name] = true
		if !bf.Pub && !c.sameOwner(n) {
			c.chapterf(chapterLayout, fi.At, "field %s of %s is not exported and cannot be set outside its package", fi.Name, n)
		}
		op := c.valueExpr(fi.Value, bf.Type, "field "+fi.Name)
		if op.mode == invalid {
			continue
		}
		c.fixOpen(op, bf.Type)
		c.assignTo(op, bf.Type, "field "+fi.Name, op.pos)
		c.checkBitsConst(fi.Value, bf, n)
		c.consume(op, "initialize field "+fi.Name)
	}
	for _, bf := range bl.Fields {
		if !bf.Gap() && !seen[bf.Name] {
			c.chapterf(chapterLayout, e.At, "missing field %s in %s literal; every field must be given, and the _ ones are zero", bf.Name, n)
		}
	}
	c.info.StructLits[e] = n
	return &operand{mode: value, typ: n, pos: e.At}
}

// checkBitsConst refuses a constant written to a width it does not
// fit: a write is a narrowing conversion (SPEC §4.4), which a constant
// cannot pass.
func (c *Checker) checkBitsConst(e ast.Expr, bf *types.BitField, n types.Type) {
	b, ok := bf.Type.(*types.Basic)
	if !ok || !b.IsInteger() {
		return
	}
	v, st := c.fold(e, false, b)
	if st != folded {
		return
	}
	lo, hi := bitsRange(bf)
	if v.i.Cmp(lo) < 0 || v.i.Cmp(hi) > 0 {
		c.chapterf(chapterLayout, e.Pos(), "the constant %s does not fit in field %s of %s, which is %d bits and holds %s to %s; keep the low bits with x & %s, or widen the field", v.i, bf.Name, n, bf.Width, lo, hi, hi)
	}
}

// bitsRange is what a width field holds.
func bitsRange(bf *types.BitField) (lo, hi *big.Int) {
	one := big.NewInt(1)
	if bf.Signed {
		hi = new(big.Int).Sub(new(big.Int).Lsh(one, uint(bf.Width-1)), one)
		lo = new(big.Int).Neg(new(big.Int).Lsh(one, uint(bf.Width-1)))
		return lo, hi
	}
	return big.NewInt(0), new(big.Int).Sub(new(big.Int).Lsh(one, uint(bf.Width)), one)
}

// bitsSelection is the field of a @bits struct x.sel selects, if it
// is one.
func (c *Checker) bitsSelection(e ast.Expr) *Selection {
	sel, ok := unparenExpr(e).(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	if s := c.info.Selections[sel]; s != nil && s.Bits != nil {
		return s
	}
	return nil
}

// fromBits checks T.from_bits(raw): raw is the backing integer, and
// every pattern of it is a value.
func (c *Checker) fromBits(callee *operand, e *ast.CallExpr) *operand {
	n := callee.typ.(*types.Named)
	bl := c.bitsOf(n)
	if len(e.Args) != 1 || e.Args[0].Name != "" {
		c.chapterf(chapterLayout, e.At, "%s.from_bits takes one %s, the struct's bits", n, bl.Backing)
		for _, a := range e.Args {
			c.expr(a.Value, nil)
		}
		return c.invalidOp(e.At)
	}
	x := c.valueExpr(e.Args[0].Value, bl.Backing, "bits")
	if x.mode == invalid {
		return x
	}
	c.assignTo(x, bl.Backing, n.String()+".from_bits", x.pos)
	c.info.Calls[e] = &CallInfo{Kind: CallBitsOp, ConvType: n, Args: []ast.Expr{e.Args[0].Value}, Conv: "from_bits"}
	return &operand{mode: value, typ: n, pos: e.At}
}

// wordOf checks v.bits(): the struct's integer, `_` bits included.
func (c *Checker) wordOf(callee *operand, e *ast.CallExpr) *operand {
	bl := c.bitsOf(callee.typ)
	if len(e.Args) != 0 {
		c.chapterf(chapterLayout, e.At, "bits() takes no arguments; it is the whole %s", bl.Backing)
		for _, a := range e.Args {
			c.expr(a.Value, nil)
		}
	}
	// The callee is the selection of the word, which the backends read
	// as any field.
	c.info.Types[e.Fun] = bl.Backing
	c.info.Calls[e] = &CallInfo{Kind: CallBitsOp, ConvType: bl.Backing, Args: []ast.Expr{e.Fun}, Conv: "bits"}
	return &operand{mode: value, typ: bl.Backing, pos: e.At}
}

// bitsAddrError refuses a borrow of a field of a @bits struct, which is
// bits of an integer and has no address.
func (c *Checker) bitsAddrError(e ast.Expr, at token.Pos) bool {
	part, s := c.bitsPart(e)
	if s == nil {
		return false
	}
	c.chapterf(chapterLayout, at, "%s is bits %d to %d of a @bits struct and has no address; copy it out, let mut v = %s, change v, and assign it back", exprString(part), s.Bits.Offset, s.Bits.Offset+s.Bits.Width-1, exprString(part))
	return true
}

// bitsPart is the selection of a field of a @bits struct that e is, or
// is a part of: o.inner.f is a part of o.inner.
func (c *Checker) bitsPart(e ast.Expr) (ast.Expr, *Selection) {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
			continue
		case *ast.SelectorExpr:
			if s := c.info.Selections[x]; s != nil && s.Bits != nil {
				if inner, is := c.bitsPart(x.X); is != nil {
					return inner, is
				}
				return x, s
			}
			e = x.X
			continue
		case *ast.IndexExpr:
			e = x.X
			continue
		}
		return nil, nil
	}
}

// bitsPartAssign refuses an assignment to a part of a field of a
// @bits struct, o.inner.f = v: the field is bits of o's word, and is
// changed whole.
func (c *Checker) bitsPartAssign(s *ast.AssignStmt) bool {
	part, sel := c.bitsPart(s.LHS)
	if sel == nil || part == unparenExpr(s.LHS) {
		return false
	}
	c.chapterf(chapterLayout, s.At, "%s is bits %d to %d of a @bits struct, and is changed whole: let mut v = %s, change v, and assign %s = v", exprString(part), sel.Bits.Offset, sel.Bits.Offset+sel.Bits.Width-1, exprString(part), exprString(part))
	return true
}

// firstBitsName names a field of a @bits struct for a message.
func firstBitsName(bl *types.BitsLayout) string {
	for _, f := range bl.Fields {
		if !f.Gap() {
			return f.Name
		}
	}
	return "bits()"
}
