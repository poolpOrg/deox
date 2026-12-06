package checker

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Wire structs (docs/layout.md, step 4): @wire(be|le) struct T has a
// byte form, its fields in declaration order with no padding, each
// wider than a byte in the struct's order or in the one @be or @le
// before it says. In memory it is an ordinary struct. The compiler
// derives T.wire_size, T.get(xs, at) and T.read(s, at), which return
// None when fewer than T.wire_size bytes follow at, and v.put(xs, at)
// and v.push(sb), which write the byte form; the backends generate
// their bodies, each with one length check.

// wireDecl is a @wire struct waiting for its byte form, which a field
// of another @wire struct decides once every type has its fields.
type wireDecl struct {
	d    *ast.StructDecl
	done bool
	busy bool
}

// resolveWire makes a resolved struct a @wire one: its byte order, and
// the functions derived for it, whose signatures need only the type.
// The fields are placed by finishWire.
func (c *Checker) resolveWire(p *pkg, d *ast.StructDecl, n *types.Named) {
	a := attrOf(d.Attrs, "wire")
	wl := &types.WireLayout{Derived: map[string]*types.Func{}}
	switch {
	case len(a.Args) == 0:
	case len(a.Args) == 1 && isIdent(a.Args[0], "be"):
		wl.Order = types.WireBE
	case len(a.Args) == 1 && isIdent(a.Args[0], "le"):
		wl.Order = types.WireLE
	default:
		c.chapterf(chapterLayout, a.At, "@wire takes the byte order of the struct's fields: @wire(be), @wire(le), or @wire alone when every field is a byte wide")
	}
	for _, other := range []string{"c", "packed", "align", "arena", "bits"} {
		if o := attrOf(d.Attrs, other); o != nil {
			c.chapterf(chapterLayout, o.At, "@%s says nothing of a @wire struct, whose byte form is its fields one after the other with no padding, and which is an ordinary struct in memory; remove @%s", other, other)
		}
	}
	if len(d.TypeParams) > 0 {
		c.chapterf(chapterLayout, d.TypeParams[0].At, "a @wire struct cannot be generic: its byte form is decided where it is declared; remove [%s]", d.TypeParams[0].Name)
	}
	for _, f := range d.Fields {
		if f.Name == "_" {
			c.chapterf(chapterLayout, f.At, "a field of a @wire struct is named, a gap too: write reserved: [n]u8 for bytes the format reserves")
		}
	}
	n.Wire = wl
	if c.wireDecls == nil {
		c.wireDecls = map[*types.Named]*wireDecl{}
	}
	c.wireDecls[n] = &wireDecl{d: d}

	opt := c.optionType.Instantiate([]types.Type{n})
	size := types.Typ[types.Size]
	bytes := &types.Slice{Elem: types.Typ[types.U8]}
	sb := types.Typ[types.String]
	recv := &types.Param{Name: "self", Mode: ast.Borrow, Type: n}
	derive := func(name string, sig *types.Signature, effects ...string) {
		decl := &ast.FuncDecl{At: a.At, Name: name, Pub: d.Pub}
		for _, e := range append([]string{"builtin"}, effects...) {
			decl.Attrs = append(decl.Attrs, &ast.Attr{At: a.At, Name: e})
		}
		fn := types.NewFunc(name, a.At, sig)
		fn.Decl, fn.Pkg, fn.Pub, fn.Builtin, fn.Recv = decl, p.Package, d.Pub, true, n
		wl.Derived[name] = fn
		if sig.Recv != nil {
			n.AddMethod(fn)
		} else {
			n.AddAssocFunc(fn)
		}
	}
	derive("get", &types.Signature{Params: []*types.Param{{Name: "xs", Type: bytes}, {Name: "at", Type: size}}, Result: opt}, "noalloc", "noblock", "nopanic")
	derive("read", &types.Signature{Params: []*types.Param{{Name: "s", Type: types.Typ[types.String]}, {Name: "at", Type: size}}, Result: opt}, "noalloc", "noblock", "nopanic")
	derive("put", &types.Signature{Recv: recv, Params: []*types.Param{{Name: "xs", Mode: ast.Mut, Type: bytes}, {Name: "at", Type: size}}}, "noalloc", "noblock")
	derive("push", &types.Signature{Recv: recv, Params: []*types.Param{{Name: "sb", Mode: ast.Mut, Type: sb}}}, "noblock")
}

func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

// wireDerivedError refuses a function or a method declared under the
// name of one derived for a @wire struct.
func (c *Checker) wireDerivedError(n *types.Named, d *ast.FuncDecl) bool {
	if n.Wire == nil || n.Wire.Derived[d.Name] == nil {
		return false
	}
	c.chapterf(chapterLayout, d.At, "%s is a @wire struct, and %s.get, %s.read, put and push are derived for it; name this function otherwise", n, n, n)
	return true
}

// wireOf returns the byte form of a @wire struct with every field
// placed, or nil for any other type.
func (c *Checker) wireOf(t types.Type) *types.WireLayout {
	n, ok := t.(*types.Named)
	if !ok || n.Origin().Wire == nil {
		return nil
	}
	c.finishWire(n.Origin())
	return n.Origin().Wire
}

// finishWire places the fields of a @wire struct one after the other,
// refusing a type that has no byte form and a word whose order nothing
// says.
func (c *Checker) finishWire(n *types.Named) {
	pend := c.wireDecls[n]
	if pend == nil || pend.done || pend.busy {
		return
	}
	pend.busy = true
	defer func() { pend.busy, pend.done = false, true }()
	wl, d := n.Wire, pend.d
	st, ok := n.Underlying().(*types.Struct)
	if !ok {
		return
	}
	var at int64
	for i, f := range st.Fields {
		df := d.Fields[i]
		wf := &types.WireField{Name: f.Name, Type: f.Type, Offset: at, Order: wl.Order}
		if !c.wireField(n, df, f.Type) {
			wf.Size = 1
		} else {
			wf.Size = types.WireSize(f.Type)
		}
		be, le := attrOf(df.Attrs, "be"), attrOf(df.Attrs, "le")
		switch {
		case be != nil && le != nil:
			c.chapterf(chapterLayout, le.At, "field %s is said to be both @be and @le; keep one", f.Name)
		case be != nil || le != nil:
			o := be
			wf.Order = types.WireBE
			if le != nil {
				o, wf.Order = le, types.WireLE
			}
			switch {
			case types.WireOf(wireElem(f.Type)) != nil:
				c.chapterf(chapterLayout, o.At, "field %s is the @wire struct %s, whose fields have the order it declares; remove @%s", f.Name, wireElem(f.Type), o.Name)
			case wireWord(f.Type) <= 1:
				c.chapterf(chapterLayout, o.At, "field %s is %s, whose bytes have no order; remove @%s", f.Name, f.Type, o.Name)
			case len(o.Args) > 0:
				c.chapterf(chapterLayout, o.At, "@%s takes nothing; remove the arguments", o.Name)
			}
		case wl.Order == types.WireNone && wireWord(f.Type) > 1:
			c.chapterf(chapterLayout, df.Type.Pos(), "field %s of %s is %s, %d bytes in an order the struct does not say: write @wire(be) or @wire(le) struct %s, or @be or @le before the field", f.Name, d.Name, f.Type, wireWord(f.Type), d.Name)
		}
		wl.Fields = append(wl.Fields, wf)
		at += wf.Size
	}
	wl.Size = at
}

// wireElem is the element an array holds, through every dimension, or
// t itself.
func wireElem(t types.Type) types.Type {
	for {
		a, ok := types.Underlying(t).(*types.Array)
		if !ok {
			return t
		}
		t = a.Elem
	}
}

// wireWord is the width in bytes of the words of a field of a @wire
// struct whose order the struct decides: 0 for another @wire struct,
// which decides its own.
func wireWord(t types.Type) int64 {
	e := wireElem(t)
	if types.WireOf(e) != nil {
		return 0
	}
	return types.WireSize(e)
}

// wireField refuses a field of a @wire struct whose type has no byte
// form.
func (c *Checker) wireField(n *types.Named, f *ast.Field, ft types.Type) bool {
	what := fmt.Sprintf("field %s of the @wire struct %s is %s", f.Name, n.Obj.Name(), ft)
	kinds := "a field of a @wire struct is a fixed-width integer (u8 to u64, i8 to i64), f32 or f64, a @bits struct, another @wire struct, or an array of these"
	if ft == types.Typ[types.Invalid] {
		return false
	}
	e := wireElem(ft)
	if inner := c.wireOf(e); inner != nil {
		if pd := c.wireDecls[e.(*types.Named).Origin()]; pd != nil && pd.busy {
			c.chapterf(chapterLayout, f.Type.Pos(), "%s, which holds %s: a @wire struct cannot hold itself", what, n.Obj.Name())
			return false
		}
		return true
	}
	if bl := c.bitsOf(e); bl != nil {
		if bl.Backing.Kind == types.U128 {
			c.chapterf(chapterLayout, f.Type.Pos(), "%s, a @bits(u128) struct, and a word of a format is at most 64 bits: split it into two @bits(u64) fields", what)
			return false
		}
		return true
	}
	if b, ok := types.Underlying(e).(*types.Basic); ok {
		switch b.Kind {
		case types.U8, types.I8, types.U16, types.I16, types.U32, types.I32, types.U64, types.I64, types.F32, types.F64:
			if len(b.Unit) > 0 {
				break
			}
			return true
		case types.Bool:
			c.chapterf(chapterLayout, f.Type.Pos(), "%s, whose byte read from the wire could be neither 0 nor 1: write u8, and compare it with 0", what)
			return false
		case types.Int, types.Offset:
			c.chapterf(chapterLayout, f.Type.Pos(), "%s, an ordinary number and never a format's field: write i64, or the width the format gives, such as i32", what)
			return false
		case types.Uint, types.Size:
			c.chapterf(chapterLayout, f.Type.Pos(), "%s, an ordinary number and never a format's field: write u64, or the width the format gives, such as u32", what)
			return false
		case types.Float:
			c.chapterf(chapterLayout, f.Type.Pos(), "%s, an ordinary number and never a format's field: write f64, or the width the format gives, such as f32", what)
			return false
		case types.U128, types.I128:
			c.chapterf(chapterLayout, f.Type.Pos(), "%s, and a word of a format is at most 64 bits: write two u64 fields, or [16]u8", what)
			return false
		}
	}
	if !types.IsTrivial(e) {
		c.chapterf(chapterLayout, f.Type.Pos(), "%s, which owns memory, and a byte form holds only bits: %s", what, kinds)
		return false
	}
	c.chapterf(chapterLayout, f.Type.Pos(), "%s: %s", what, kinds)
	return false
}

// checkWireSizeOffset holds @size(n) on a @wire struct and @offset(n) on
// its fields to its byte form.
func (c *Checker) checkWireSizeOffset(d *ast.StructDecl, wl *types.WireLayout, size *ast.Attr) {
	figures := func() string {
		var parts []string
		for _, f := range wl.Fields {
			parts = append(parts, fmt.Sprintf("%s %d", f.Name, f.Offset))
		}
		if len(parts) == 0 {
			return "it has no fields"
		}
		return "its fields are at " + strings.Join(parts, ", ")
	}
	if size != nil {
		if want, ok := attrInt(size); !ok {
			c.chapterf(chapterLayout, size.At, "@size takes a size in bytes, an integer literal: @size(%d)", wl.Size)
		} else if want != wl.Size {
			c.chapterf(chapterLayout, size.At, "%s is %d bytes on the wire, and @size(%d) says %d; %s: remove the field that does not belong or correct @size", d.Name, wl.Size, want, want, figures())
		}
	}
	for i, f := range d.Fields {
		a := attrOf(f.Attrs, "offset")
		if a == nil || i >= len(wl.Fields) {
			continue
		}
		if want, ok := attrInt(a); !ok {
			c.chapterf(chapterLayout, a.At, "@offset takes an offset in bytes, an integer literal: @offset(%d)", wl.Fields[i].Offset)
		} else if want != wl.Fields[i].Offset {
			c.chapterf(chapterLayout, a.At, "field %s of %s is at byte %d on the wire, and @offset(%d) says %d; %s: correct @offset, or the fields before it", f.Name, d.Name, wl.Fields[i].Offset, want, want, figures())
		}
	}
}

// checkByteOrderAttrs refuses @be and @le on a field of a struct that
// is not @wire, which has no byte form for them to order, and @ro, @wo
// and @rw on one of a struct that is not @mmio.
func (c *Checker) checkByteOrderAttrs(d *ast.StructDecl) {
	for _, f := range d.Fields {
		if hasAttr(d.Attrs, "mmio") {
			break
		}
		for _, name := range []string{"ro", "wo", "rw"} {
			if a := attrOf(f.Attrs, name); a != nil {
				c.chapterf(chapterLayout, a.At, "@%s says how a register of an @mmio struct is reached, and %s is not one: write @mmio struct %s, or remove it", name, d.Name, d.Name)
			}
		}
	}
	for _, f := range d.Fields {
		for _, name := range []string{"be", "le"} {
			if a := attrOf(f.Attrs, name); a != nil {
				c.chapterf(chapterLayout, a.At, "@%s orders the bytes of a field of a @wire struct, and %s is not one: write @wire(%s) struct %s, or remove it", name, d.Name, name, d.Name)
			}
		}
	}
}

// wireSize is T.wire_size: the size of T's byte form, the literal it
// stands for.
func (c *Checker) wireSize(n *types.Named, e *ast.SelectorExpr) *operand {
	wl := c.wireOf(n)
	t := types.Typ[types.Size]
	lit := &ast.BasicLit{At: e.At, Kind: token.INT, Lit: strconv.FormatInt(wl.Size, 10)}
	op := c.expr(lit, t)
	if op.mode == invalid {
		return op
	}
	c.recordType(op, t)
	c.info.Selections[e] = &Selection{Kind: SelConst, Recv: t, Const: lit}
	return &operand{mode: value, typ: t, pos: e.At}
}
