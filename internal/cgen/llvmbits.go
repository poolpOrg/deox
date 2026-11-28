package cgen

import (
	"fmt"
	"math/big"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// Bit-field structs in the IR (docs/layout.md, step 2), as in C
// (bits.go): the selection of a field locates the word, which is
// loaded, shifted and masked, and a write replaces the field's bits
// of the word in place.

// llMask is a width's mask at bit 0, as a decimal literal.
func llMask(width int) string {
	m := new(big.Int).Lsh(big.NewInt(1), uint(width))
	return m.Sub(m, big.NewInt(1)).String()
}

// llNotMask is the word with a field's bits clear, as a decimal
// literal of an iN.
func llNotMask(bits, off, width int) string {
	all := new(big.Int).Lsh(big.NewInt(1), uint(bits))
	all.Sub(all, big.NewInt(1))
	m := new(big.Int).Lsh(big.NewInt(1), uint(width))
	m.Sub(m, big.NewInt(1))
	m.Lsh(m, uint(off))
	r := new(big.Int).Xor(all, m)
	// An iN literal is read in two's complement: write the top half as
	// negative.
	if r.Bit(bits-1) == 1 {
		r.Sub(r, new(big.Int).Lsh(big.NewInt(1), uint(bits)))
	}
	return r.String()
}

// bitsRead reads a field out of word, an SSA value of the backing
// type.
func (l *llGen) bitsRead(bl *types.BitsLayout, bf *types.BitField, word string) llVal {
	n := types.BitsBacking(bl.Backing)
	wt := fmt.Sprintf("i%d", n)
	rt := l.g.subst(bf.Type)
	if bf.Signed {
		hi := l.tmp()
		l.emit("%s = shl %s %s, %d", hi, wt, word, n-bf.Offset-bf.Width)
		v := l.tmp()
		l.emit("%s = ashr %s %s, %d", v, wt, hi, n-bf.Width)
		return llVal{t: rt, v: l.bitsNarrow(v, n, rt)}
	}
	sh := word
	if bf.Offset > 0 {
		sh = l.tmp()
		l.emit("%s = lshr %s %s, %d", sh, wt, word, bf.Offset)
	}
	bits := sh
	if bf.Offset+bf.Width < n {
		bits = l.tmp()
		l.emit("%s = and %s %s, %s", bits, wt, sh, llMask(bf.Width))
	}
	if inner := types.BitsOf(rt); inner != nil {
		p := l.allocaFor(rt, "bf")
		v := l.bitsNarrow(bits, n, inner.Backing)
		l.emit("store %s %s, ptr %s", l.mem(inner.Backing), v, p)
		return llVal{t: rt, v: p}
	}
	switch u := types.Underlying(rt).(type) {
	case *types.Enum:
		p := l.allocaFor(rt, "bf")
		v := l.bitsNarrow(bits, n, types.Typ[types.U32])
		l.emit("store i32 %s, ptr %s", v, p)
		return llVal{t: rt, v: p}
	case *types.Basic:
		if u.Kind == types.Bool {
			b := l.tmp()
			l.emit("%s = icmp ne %s %s, 0", b, wt, bits)
			return llVal{t: rt, v: b}
		}
	}
	return llVal{t: rt, v: l.bitsNarrow(bits, n, rt)}
}

// bitsNarrow converts v, an iN, to the integer type t, which is no
// wider.
func (l *llGen) bitsNarrow(v string, n int, t types.Type) string {
	to := intBits(basicOf(t))
	if to >= n {
		return v
	}
	r := l.tmp()
	l.emit("%s = trunc i%d %s to i%d", r, n, v, to)
	return r
}

// bitsValue turns v, a value written to a field, into the field's bits
// at bit 0 of an iN. A number that does not fit the width traps.
func (l *llGen) bitsValue(bl *types.BitsLayout, bf *types.BitField, v llVal, owner types.Type) string {
	n := types.BitsBacking(bl.Backing)
	wt := fmt.Sprintf("i%d", n)
	rt := l.g.subst(bf.Type)
	widen := func(x string, from int) string {
		if from >= n {
			return x
		}
		r := l.tmp()
		l.emit("%s = zext i%d %s to %s", r, from, x, wt)
		return r
	}
	if inner := types.BitsOf(rt); inner != nil {
		m := types.BitsBacking(inner.Backing)
		x := l.tmp()
		l.emit("%s = load i%d, ptr %s", x, m, v.v)
		return widen(x, m)
	}
	switch u := types.Underlying(rt).(type) {
	case *types.Enum:
		x := l.tmp()
		l.emit("%s = load i32, ptr %s", x, v.v)
		if n < 32 {
			r := l.tmp()
			l.emit("%s = trunc i32 %s to %s", r, x, wt)
			return r
		}
		return widen(x, 32)
	case *types.Basic:
		if u.Kind == types.Bool {
			return widen(v.v, 1)
		}
		r := intBits(u)
		it := fmt.Sprintf("i%d", r)
		if bf.Width < r {
			msg := fmt.Sprintf("field %s of %s is %d bits: value out of range", bf.Name, owner, bf.Width)
			bad := l.tmp()
			if bf.Signed {
				lo, hi := new(big.Int).Neg(new(big.Int).Lsh(big.NewInt(1), uint(bf.Width-1))), llMask(bf.Width-1)
				below, above := l.tmp(), l.tmp()
				l.emit("%s = icmp slt %s %s, %s", below, it, v.v, lo)
				l.emit("%s = icmp sgt %s %s, %s", above, it, v.v, hi)
				l.emit("%s = or i1 %s, %s", bad, below, above)
			} else {
				l.emit("%s = icmp ugt %s %s, %s", bad, it, v.v, llMask(bf.Width))
			}
			l.check(bad, msg)
		}
		x := widen(v.v, r)
		m := l.tmp()
		l.emit("%s = and %s %s, %s", m, wt, x, llMask(bf.Width))
		return m
	}
	l.errorf("internal: a field of %s is %s", owner, rt)
	return "0"
}

// bitsInsert is word with the bits of a field replaced by bits.
func (l *llGen) bitsInsert(bl *types.BitsLayout, bf *types.BitField, word, bits string) string {
	n := types.BitsBacking(bl.Backing)
	wt := fmt.Sprintf("i%d", n)
	kept := l.tmp()
	l.emit("%s = and %s %s, %s", kept, wt, word, llNotMask(n, bf.Offset, bf.Width))
	sh := bits
	if bf.Offset > 0 {
		sh = l.tmp()
		l.emit("%s = shl %s %s, %d", sh, wt, bits, bf.Offset)
	}
	r := l.tmp()
	l.emit("%s = or %s %s, %s", r, wt, kept, sh)
	return r
}

// bitsAssign is s.f = v on a field of a @bits struct: the value to the
// end, then the word located once, loaded, changed and stored.
func (l *llGen) bitsAssign(s *ast.AssignStmt, sel *checker.Selection) {
	bl := l.g.bitsOfRecv(sel.Recv)
	rt := l.g.subst(sel.Bits.Type)
	val := l.coerceTo(l.expr(s.RHS, rt), rt, s.RHS)
	if l.isScalar(rt) {
		val = l.coerce(val, rt)
	}
	bits := l.bitsValue(bl, sel.Bits, val, l.g.bitsOwner(sel.Recv))
	ptr := l.place(s.LHS)
	word := l.load(bl.Backing, ptr)
	l.store(bl.Backing, ptr, l.bitsInsert(bl, sel.Bits, word, bits))
}

// bitsLit is T{ f: v, ... }: the values in the order written, each
// placed in a word that starts at zero.
func (l *llGen) bitsLit(x *ast.StructLit, t types.Type) llVal {
	bl := types.BitsOf(t)
	word := "0"
	for _, fi := range x.Fields {
		bf := bl.Field(fi.Name)
		if bf == nil {
			continue
		}
		rt := l.g.subst(bf.Type)
		v := l.coerceTo(l.expr(fi.Value, rt), rt, fi.Value)
		if l.isScalar(rt) {
			v = l.coerce(v, rt)
		}
		bits := l.bitsValue(bl, bf, v, t)
		if bf.Offset > 0 {
			sh := l.tmp()
			l.emit("%s = shl i%d %s, %d", sh, types.BitsBacking(bl.Backing), bits, bf.Offset)
			bits = sh
		}
		w := l.tmp()
		l.emit("%s = or i%d %s, %s", w, types.BitsBacking(bl.Backing), word, bits)
		word = w
	}
	p := l.allocaFor(t, "lit")
	l.store(bl.Backing, p, word)
	return llVal{t: t, v: p, tmp: l.newTemp(t, p)}
}

// bitsOp is T.from_bits(raw) and v.bits().
func (l *llGen) bitsOp(x *ast.CallExpr, ci *checker.CallInfo) llVal {
	t := l.g.subst(ci.ConvType)
	if ci.Conv == "bits" {
		return l.coerce(l.expr(ci.Args[0], t), t) // the selection of the word
	}
	bl := types.BitsOf(t)
	raw := l.coerce(l.coerceTo(l.expr(ci.Args[0], bl.Backing), bl.Backing, ci.Args[0]), bl.Backing)
	p := l.allocaFor(t, "bits")
	l.store(bl.Backing, p, raw.v)
	return llVal{t: t, v: p, tmp: l.newTemp(t, p)}
}

// floatBits is T.to_bits(x) or T.from_bits(u): the same bits, read as
// the other type. A 16-bit float is its bits already.
func (l *llGen) floatBits(arg ast.Expr, to types.Type) llVal {
	from := l.typeOf(arg)
	v := l.coerce(l.expr(arg, from), from)
	ft, tt := l.scalar(from), l.scalar(to)
	if ft == tt {
		return llVal{t: to, v: v.v}
	}
	r := l.tmp()
	l.emit("%s = bitcast %s %s to %s", r, ft, v.v, tt)
	return llVal{t: to, v: r}
}
