package cgen

import (
	"fmt"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// Registers of an @mmio struct (docs/layout.md): regs.f.read() and
// regs.f.write(v) are each one volatile access of the register's
// width, at the address volatile.at was given plus the register's
// offset, never merged, split or reordered against another: a load or
// a store through a volatile pointer in C, load volatile and store
// volatile in the IR. A @bits register is its word.

// genMmio is the C of a register's read or write.
func (g *Gen) genMmio(x *ast.CallExpr, ci *checker.CallInfo) string {
	m := ci.Mmio
	r := m.Reg
	base := g.genExpr(m.Regs, false)
	addr := fmt.Sprintf("((uint8_t *)(%s).%s + %d)", base, fieldC("base"), r.Offset)
	if m.Index != nil {
		sizeT := types.Typ[types.Size]
		i := g.tmp("ri")
		g.w("dx_size %s = %s;", i, g.coerce(g.genExpr(m.Index, false), g.typeOf(m.Index), sizeT))
		g.w("dx_bounds(%s, %d);", i, r.Len)
		addr = fmt.Sprintf("(%s + %s * %d)", addr, i, r.Width)
	}
	word := fmt.Sprintf("uint%d_t", r.Width*8)
	et := g.subst(r.Type)
	bits := types.BitsOf(et) != nil
	if !m.Write {
		load := fmt.Sprintf("(*(const volatile %s *)%s)", word, addr)
		if bits {
			return fmt.Sprintf("((%s){ .%s = %s })", g.cType(et), fieldC(types.BitsWord), load)
		}
		return fmt.Sprintf("((%s)%s)", g.cType(et), load)
	}
	p := g.tmp("rp")
	g.w("volatile %s *%s = (volatile %s *)%s;", word, p, word, addr)
	v := g.coerce(g.genExpr(ci.Args[0], true), g.typeOf(ci.Args[0]), et)
	if bits {
		v = fmt.Sprintf("(%s).%s", v, fieldC(types.BitsWord))
	}
	g.w("*%s = (%s)%s;", p, word, v)
	return ""
}

// mmio is the IR of a register's read or write.
func (l *llGen) mmio(x *ast.CallExpr, ci *checker.CallInfo) llVal {
	m := ci.Mmio
	r := m.Reg
	rt := l.typeOf(m.Regs)
	fp, _ := l.fieldPtr(rt, l.exprBase(m.Regs), fieldC("base"))
	base := l.tmp()
	l.emit("%s = load ptr, ptr %s", base, fp)
	p := l.tmp()
	l.emit("%s = getelementptr i8, ptr %s, i64 %d", p, base, r.Offset)
	if m.Index != nil {
		sizeT := types.Typ[types.Size]
		i := l.coerce(l.expr(m.Index, sizeT), sizeT).v
		bad := l.tmp()
		l.emit("%s = icmp uge i64 %s, %d", bad, i, r.Len)
		l.check(bad, "index out of range")
		q := l.tmp()
		l.emit("%s = getelementptr [%d x i8], ptr %s, i64 %s", q, r.Width, p, i)
		p = q
	}
	ity := fmt.Sprintf("i%d", r.Width*8)
	et := l.g.subst(r.Type)
	bl := types.BitsOf(et)
	if !m.Write {
		v := l.tmp()
		l.emit("%s = load volatile %s, ptr %s, align %d", v, ity, p, r.Width)
		if bl != nil {
			out := l.allocaFor(et, "reg")
			l.store(bl.Backing, out, v)
			return llVal{t: et, v: out, tmp: l.newTemp(et, out)}
		}
		return llVal{t: et, v: v}
	}
	v := l.coerce(l.coerceTo(l.expr(ci.Args[0], et), et, ci.Args[0]), et)
	word := v.v
	if bl != nil {
		word = l.load(bl.Backing, v.v)
	}
	l.emit("store volatile %s %s, ptr %s, align %d", ity, word, p, r.Width)
	return llVal{t: types.Unit, v: "undef"}
}
