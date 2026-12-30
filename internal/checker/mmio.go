package checker

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Register blocks (docs/layout.md, step 6): @mmio struct T is the
// register map of a device. It is never a value: volatile.at[T](addr),
// in unsafe, makes a volatile.Regs[T], and regs.f.read() and
// regs.f.write(v) are each one volatile access of the register f, at
// its width and its offset; regs.f alone is not a value, so that a
// read which pops a FIFO is seen where it happens. Each register says
// its mode, @ro, @wo or @rw, and the checker holds every access to it.

// MmioAccess is regs.f.read(), regs.f.write(v), or the same of an
// element of an array of registers, regs.f[i].
type MmioAccess struct {
	Regs  ast.Expr // the volatile.Regs[T]
	Reg   *types.MmioReg
	Index ast.Expr // nil for a register that is not an array
	Write bool
}

// mmioRef is what an operand is when it is a register, or an element
// of an array of them, on the way to its read() or write(v).
type mmioRef struct {
	regs  ast.Expr
	reg   *types.MmioReg
	index ast.Expr
	sel   ast.Expr // regs.f, for messages
}

// mmioDecl is an @mmio struct waiting for its registers to be placed.
type mmioDecl struct {
	d     *ast.StructDecl
	types []types.Type
	done  bool
}

// resolveMmio gives an @mmio struct its type: opaque, since it is never
// a value, with the register map that finishMmio places.
func (c *Checker) resolveMmio(p *pkg, d *ast.StructDecl, n *types.Named, scope *types.Scope) {
	for _, other := range []string{"c", "packed", "align", "arena", "bits", "wire"} {
		if o := attrOf(d.Attrs, other); o != nil {
			c.chapterf(chapterLayout, o.At, "@%s says nothing of an @mmio struct, which is a map of registers at their offsets and never a value; remove @%s", other, other)
		}
	}
	if a := attrOf(d.Attrs, "mmio"); a != nil && len(a.Args) > 0 {
		c.chapterf(chapterLayout, a.At, "@mmio takes nothing: the address is volatile.at's, where the device is reached")
	}
	if len(d.TypeParams) > 0 {
		c.chapterf(chapterLayout, d.TypeParams[0].At, "an @mmio struct cannot be generic: its registers are decided where it is declared; remove [%s]", d.TypeParams[0].Name)
	}
	pend := &mmioDecl{d: d}
	seen := map[string]bool{}
	for _, f := range d.Fields {
		if f.Name != "_" && seen[f.Name] {
			c.chapterf(chapterLayout, f.At, "field %s is declared twice in %s", f.Name, d.Name)
		}
		seen[f.Name] = true
		for _, fa := range f.Attrs {
			if fa.Name == "tag" {
				c.chapterf(chapterLayout, fa.At, "@tag is read by reflective code, and an @mmio struct is never a value; remove it")
			}
		}
		pend.types = append(pend.types, c.typeOf(f.Type, scope))
	}
	n.Mmio = &types.MmioLayout{}
	n.SetUnderlying(&types.Opaque{Name: d.Name})
	if c.mmioDecls == nil {
		c.mmioDecls = map[*types.Named]*mmioDecl{}
	}
	c.mmioDecls[n] = pend
}

// finishMmio places the registers of an @mmio struct one after the
// other, as written, and checks each one's type, mode and alignment.
func (c *Checker) finishMmio(n *types.Named) {
	pend := c.mmioDecls[n]
	if pend == nil || pend.done {
		return
	}
	pend.done = true
	d, m := pend.d, n.Mmio
	var at int64
	for i, f := range d.Fields {
		ft := pend.types[i]
		var modes []*ast.Attr
		for _, name := range []string{"ro", "wo", "rw"} {
			if a := attrOf(f.Attrs, name); a != nil {
				modes = append(modes, a)
			}
		}
		size := c.mmioFieldSize(n, f, ft)
		if f.Name == "_" {
			for _, a := range modes {
				c.chapterf(chapterLayout, a.At, "_ is a gap between registers, which is never read or written; remove @%s", a.Name)
			}
			at += size
			continue
		}
		switch {
		case len(modes) == 0:
			c.chapterf(chapterLayout, f.At, "register %s of %s says nothing of how it is reached: write @ro, @wo or @rw before it, as the device's manual says, since a register map is where a guess is costly", f.Name, d.Name)
		case len(modes) > 1:
			c.chapterf(chapterLayout, modes[1].At, "register %s is said to be both @%s and @%s; keep one", f.Name, modes[0].Name, modes[1].Name)
		}
		r := &types.MmioReg{Name: f.Name, Type: ft, Offset: at, At: f.At}
		if len(modes) > 0 {
			r.Mode, r.At = modes[0].Name, modes[0].At
			for _, a := range modes {
				if len(a.Args) > 0 {
					c.chapterf(chapterLayout, a.At, "@%s takes nothing; remove the arguments", a.Name)
				}
			}
		}
		if arr, ok := types.Underlying(ft).(*types.Array); ok {
			r.Type, r.Len = arr.Elem, arr.Len
		}
		r.Width = types.WireSize(r.Type)
		if r.Width > 0 && size > 0 && at%r.Width != 0 {
			c.chapterf(chapterLayout, f.At, "register %s of %s is %d bytes wide and lies at offset %d, which is not a multiple of %d: one access of its width cannot reach it there; correct the gaps before it", f.Name, d.Name, r.Width, at, r.Width)
		}
		m.Regs = append(m.Regs, r)
		at += size
	}
	m.Size = at
}

// mmioFieldSize is the size of a field of an @mmio struct, refusing a
// type a register cannot be: 0 when it was refused.
func (c *Checker) mmioFieldSize(n *types.Named, f *ast.Field, ft types.Type) int64 {
	if ft == types.Typ[types.Invalid] {
		return 0
	}
	what := fmt.Sprintf("register %s of the @mmio struct %s is %s", f.Name, n.Obj.Name(), ft)
	e := wireElem(ft)
	if bl := c.bitsOf(e); bl != nil {
		if bl.Backing.Kind == types.U128 {
			c.chapterf(chapterLayout, f.Type.Pos(), "%s, a @bits(u128) struct, and one access moves at most 64 bits: split it into two @bits(u64) registers", what)
			return 0
		}
		return types.WireSize(ft)
	}
	if b, ok := types.Underlying(e).(*types.Basic); ok {
		switch b.Kind {
		case types.U8, types.U16, types.U32, types.U64:
			return types.WireSize(ft)
		case types.I8, types.I16, types.I32, types.I64:
			if f.Name == "_" {
				return types.WireSize(ft)
			}
			c.chapterf(chapterLayout, f.Type.Pos(), "%s, and a register holds bits, not a signed number: write u%d, or a @bits struct of its fields, and convert what is read", what, types.WireSize(e)*8)
			return 0
		}
	}
	c.chapterf(chapterLayout, f.Type.Pos(), "%s: a register is an unsigned integer of 8 to 64 bits, a @bits struct, or an array of these", what)
	return 0
}

// checkMmioSizeOffset holds @size(n) on an @mmio struct and @offset(n)
// on its registers to the map.
func (c *Checker) checkMmioSizeOffset(d *ast.StructDecl, n *types.Named, size *ast.Attr) {
	m := n.Mmio
	figures := func() string {
		var parts []string
		for _, r := range m.Regs {
			parts = append(parts, fmt.Sprintf("%s %#x", r.Name, r.Offset))
		}
		if len(parts) == 0 {
			return "it has no registers"
		}
		return "its registers are at " + strings.Join(parts, ", ")
	}
	if size != nil {
		if want, ok := attrInt(size); !ok {
			c.chapterf(chapterLayout, size.At, "@size takes a size in bytes, an integer literal: @size(%#x)", m.Size)
		} else if want != m.Size {
			c.chapterf(chapterLayout, size.At, "%s is %#x bytes of registers, and @size(%#x) says %#x; %s: correct a gap, or @size", d.Name, m.Size, want, want, figures())
		}
	}
	ri := 0
	for _, f := range d.Fields {
		a := attrOf(f.Attrs, "offset")
		if f.Name == "_" {
			if a != nil {
				c.chapterf(chapterLayout, a.At, "@offset states where a register is, and _ is a gap; state the offset of the register after it")
			}
			continue
		}
		if ri >= len(m.Regs) {
			break
		}
		r := m.Regs[ri]
		ri++
		if a == nil {
			continue
		}
		if want, ok := attrInt(a); !ok {
			c.chapterf(chapterLayout, a.At, "@offset takes an offset in bytes, an integer literal: @offset(%#x)", r.Offset)
		} else if want != r.Offset {
			c.chapterf(chapterLayout, a.At, "register %s of %s is at offset %#x, and @offset(%#x) says %#x; %s: correct the gap before it, or @offset", f.Name, d.Name, r.Offset, want, want, figures())
		}
	}
}

// markMmioRecv notes that x is the receiver of read() or write(v), so
// that a register selected there is not refused as a value.
func (c *Checker) markMmioRecv(x ast.Expr) {
	if c.mmioRecv == nil {
		c.mmioRecv = map[ast.Expr]bool{}
	}
	r := unparenExpr(x)
	c.mmioRecv[r] = true
	if ix, ok := r.(*ast.IndexExpr); ok {
		c.mmioRecv[unparenExpr(ix.X)] = true
	}
}

// mmioSelector is regs.f where regs is a volatile.Regs[T]: the register
// f, an operand only as the receiver of read() or write(v). It returns
// nil when f names no register of T.
func (c *Checker) mmioSelector(e *ast.SelectorExpr, x *operand, dev *types.Named) *operand {
	r := dev.Mmio.Reg(e.Sel)
	if r == nil {
		return nil
	}
	recv := c.mmioRecv[e]
	delete(c.mmioRecv, e)
	if !recv {
		c.chapterf(chapterLayout, e.At, "%s is a register of %s and not a value: read it with %s.read() and write it with %s.write(v), each one access of the device", exprString(e), dev.Obj.Name(), exprString(e), exprString(e))
		return c.invalidOp(e.At)
	}
	c.info.Selections[e] = &Selection{Kind: SelField, Recv: x.typ}
	t := r.Type
	if r.Len > 0 {
		t = &types.Array{Elem: r.Type, Len: r.Len}
	}
	c.info.Types[e] = t
	return &operand{mode: value, typ: t, pos: e.At, mmio: &mmioRef{regs: e.X, reg: r, sel: e}}
}

// mmioIndex is regs.f[i] of an array of registers.
func (c *Checker) mmioIndex(e *ast.IndexExpr, x *operand) *operand {
	ref := x.mmio
	delete(c.mmioRecv, e)
	if ref.reg.Len == 0 {
		c.chapterf(chapterLayout, e.At, "%s is one register, not an array of them; remove the index", exprString(ref.sel))
		return c.invalidOp(e.At)
	}
	if len(e.Index) != 1 {
		c.chapterf(chapterLayout, e.At, "an array of registers takes one index")
		return c.invalidOp(e.At)
	}
	if _, ok := e.Index[0].(*ast.RangeExpr); ok {
		c.chapterf(chapterLayout, e.At, "%s is an array of registers, each reached on its own: index one, %s[i]", exprString(ref.sel), exprString(ref.sel))
		return c.invalidOp(e.At)
	}
	sizeT := types.Typ[types.Size]
	ix := c.valueExpr(e.Index[0], sizeT, "index")
	if ix.mode == invalid {
		return ix
	}
	if !types.IsInteger(ix.typ) {
		c.chapterf(chapterLayout, ix.pos, "an index is an integer, and this is %s", ix.typ)
		return c.invalidOp(e.At)
	}
	c.fixOpen(ix, sizeT)
	if v, st := c.fold(e.Index[0], false, nil); st == folded && (v.i.Sign() < 0 || v.i.Int64() >= ref.reg.Len) {
		c.chapterf(chapterLayout, e.Index[0].Pos(), "%s has %d registers, and %s is past the last", exprString(ref.sel), ref.reg.Len, v.i)
	}
	c.info.Types[e] = ref.reg.Type
	out := *ref
	out.index = e.Index[0]
	return &operand{mode: value, typ: ref.reg.Type, pos: e.At, mmio: &out}
}

// mmioMethod is regs.f.read or regs.f.write, checked against f's mode.
func (c *Checker) mmioMethod(e *ast.SelectorExpr, x *operand) *operand {
	ref := x.mmio
	r := ref.reg
	name := exprString(ref.sel)
	if r.Len > 0 && ref.index == nil {
		c.chapterf(chapterLayout, e.At, "%s is an array of %d registers: index the one to reach, %s[i].%s(...)", name, r.Len, name, e.Sel)
		return c.invalidOp(e.At)
	}
	switch {
	case e.Sel == "write" && r.Mode == "ro":
		c.chapterf(chapterLayout, e.At, "%s is read-only (@ro at %s), so it has read() and no write(); a register that is written is declared @wo or @rw", name, r.At)
		return c.invalidOp(e.At)
	case e.Sel == "read" && r.Mode == "wo":
		c.chapterf(chapterLayout, e.At, "%s is write-only (@wo at %s), so it has write(v) and no read(); a register that is read is declared @ro or @rw", name, r.At)
		return c.invalidOp(e.At)
	}
	return &operand{mode: convfn, typ: r.Type, conv: "mmio_" + e.Sel, recv: x, pos: e.At}
}

// mmioCall checks regs.f.read() and regs.f.write(v).
func (c *Checker) mmioCall(callee *operand, e *ast.CallExpr) *operand {
	ref := callee.recv.mmio
	acc := &MmioAccess{Regs: ref.regs, Reg: ref.reg, Index: ref.index, Write: callee.conv == "mmio_write"}
	name := exprString(ref.sel)
	if !acc.Write {
		if len(e.Args) != 0 {
			c.chapterf(chapterLayout, e.At, "%s.read() takes nothing: it is one load of the register", name)
			for _, a := range e.Args {
				c.expr(a.Value, nil)
			}
		}
		c.info.Calls[e] = &CallInfo{Kind: CallMmio, Mmio: acc, ConvType: ref.reg.Type}
		return &operand{mode: value, typ: ref.reg.Type, pos: e.At}
	}
	if len(e.Args) != 1 || e.Args[0].Name != "" {
		c.chapterf(chapterLayout, e.At, "%s.write takes the value to store, one %s: %s.write(v)", name, ref.reg.Type, name)
		for _, a := range e.Args {
			c.expr(a.Value, nil)
		}
		return c.invalidOp(e.At)
	}
	v := c.valueExpr(e.Args[0].Value, ref.reg.Type, "value")
	if v.mode == invalid {
		return v
	}
	c.fixOpen(v, ref.reg.Type)
	c.assignTo(v, ref.reg.Type, name+".write", v.pos)
	c.info.Calls[e] = &CallInfo{Kind: CallMmio, Mmio: acc, ConvType: ref.reg.Type, Args: []ast.Expr{e.Args[0].Value}}
	return &operand{mode: novalue, typ: types.Unit, pos: e.At, isUnit: true}
}

// checkMmioAt checks volatile.at[T](addr): T is an @mmio struct, and
// the call, the claim that such a device is at addr, is in unsafe.
func (c *Checker) checkMmioAt(fn *types.Func, binds map[*types.TypeParam]types.Type, at token.Pos) {
	if fn == nil || fn.Pkg == nil || fn.Pkg.Path != "volatile" || fn.Name() != "at" || fn.Recv != nil || len(fn.Sig.TypeParams) != 1 {
		return
	}
	t := binds[fn.Sig.TypeParams[0]]
	if t == nil {
		return
	}
	if _, open := t.(*types.TypeParam); !open && types.MmioOf(t) == nil {
		c.chapterf(chapterLayout, at, "volatile.at reaches the registers of a device, and %s is not an @mmio struct, a map of them: declare @mmio struct %s with a mode on each register", t, t)
		return
	}
	if c.fn.unsafe == 0 {
		c.chapterf(chapterLayout, at, "volatile.at[%s] claims that a device of this shape is mapped at the address, which nothing can check: call it in unsafe, once, unsafe { volatile.at[%s](addr) }", t, t)
	}
}

// checkFromRaw checks ffi.from_raw[T](addr): the claim that addr is a
// record into_raw made for a ref mut T, which nothing can check, is in
// unsafe (docs/gui.md).
func (c *Checker) checkFromRaw(fn *types.Func, binds map[*types.TypeParam]types.Type, at token.Pos) {
	if fn == nil || fn.Pkg == nil || fn.Pkg.Path != "ffi" || fn.Name() != "from_raw" || fn.Recv != nil || len(fn.Sig.TypeParams) != 1 {
		return
	}
	if c.fn.unsafe == 0 {
		t := binds[fn.Sig.TypeParams[0]]
		c.chapterf(chapterLayout, at, "ffi.from_raw[%s] claims that the address is what ffi.into_raw gave for a shared %s, which nothing can check: call it in unsafe, unsafe { ffi.from_raw[%s](addr) }, or keep the value with ffi.Handle, which checks", t, t, t)
	}
}

// pointerBuiltins are ffi's builtins that make a raw pointer, convert
// one or read through one, and what each does, for the refusal of a
// call outside unsafe (SPEC §11.19, #2269): what they are given
// nothing can check.
var pointerBuiltins = map[string]string{
	"ptr_at":       "makes a raw pointer of an integer",
	"address":      "makes an integer of a raw pointer",
	"as_ptr":       "converts a raw pointer to another type",
	"as_void":      "converts a raw pointer to another type",
	"string_from":  "reads through a raw pointer",
	"from_cstring": "reads through a raw pointer",
}

// checkPointerBuiltin refuses a call of one of pointerBuiltins outside
// unsafe. In a package-level initialiser, where unsafe, a block, cannot
// be written, the value is to be made in a function (syntax's review of
// #2298).
func (c *Checker) checkPointerBuiltin(fn *types.Func, at token.Pos, qual string) {
	if fn == nil || !fn.Builtin || fn.Pkg == nil || fn.Pkg.Path != "ffi" || fn.Recv != nil || c.fn == nil || c.fn.unsafe != 0 {
		return
	}
	what, ok := pointerBuiltins[fn.Name()]
	if !ok {
		return
	}
	if c.fn.fn == nil && c.fn.outer == nil {
		c.chapterf(chapterLayout, at, "%s.%s %s, which nothing can check: call it in unsafe, which a package-level initialiser cannot hold; make the value in a function, in unsafe there (SPEC §11.19)", qual, fn.Name(), what)
		return
	}
	c.chapterf(chapterLayout, at, "%s.%s %s, which nothing can check: call it in unsafe, unsafe { %s.%s(...) } (SPEC §11.19)", qual, fn.Name(), what, qual, fn.Name())
}

// checkPointerValue refuses one of pointerBuiltins as a function value,
// in unsafe or out: a value taken inside unsafe is called outside it,
// where nothing is seen to be unsafe, and a call of the value is no call
// of the builtin by name (values's review of #2298, and the leader's).
// The generic four are no values anyway, and say so themselves.
// It reports whether it refused. qual is the name the import gives ffi
// where it is written (import f "ffi" calls it f), for the message.
func (c *Checker) checkPointerValue(fn *types.Func, at token.Pos, qual string) bool {
	if fn == nil || !fn.Builtin || fn.Pkg == nil || fn.Pkg.Path != "ffi" || fn.Recv != nil || len(fn.Sig.TypeParams) > 0 {
		return false
	}
	if _, ok := pointerBuiltins[fn.Name()]; ok {
		c.chapterf(chapterLayout, at, "%s.%s cannot be a function value: a value is called where no unsafe is seen; call %s.%s by name inside unsafe, or wrap that call in a closure (SPEC §11.19)", qual, fn.Name(), qual, fn.Name())
		return true
	}
	return false
}

// ffiQualifier is the name a reference to one of ffi's builtins is
// written with: X of X.name, under a generic call's brackets too, or
// ffi when it is written otherwise (#2331).
func ffiQualifier(e ast.Expr) string {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
			continue
		case *ast.IndexExpr:
			e = x.X
			continue
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok {
				return id.Name
			}
		}
		return "ffi"
	}
}

// checkCStrdupTarget words the refusal of ffi.c_strdup in a build for
// none, which has no C library and so no c_strdup (std/ffi/strdup.dx,
// #2269): what it copies into is the C library's calloc, for C to free
// with free(). It says whether it did.
func (c *Checker) checkCStrdupTarget(pkg *types.Package, name string, at token.Pos) bool {
	if pkg == nil || pkg.Path != "ffi" || name != "c_strdup" || !c.cfg.Target.Resolve().IsFreestanding() {
		return false
	}
	c.chapterf(chapterLayout, at, "ffi.c_strdup copies into memory from the C library's calloc, for C to free with free(), and a build for none has no C library: hand C a buffer it gives to fill, or keep the export in a file built where there is one, @build(os != \"none\") (SPEC §8.5)")
	return true
}
