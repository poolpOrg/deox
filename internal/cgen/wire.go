package cgen

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/types"
)

// The functions derived for a @wire struct (docs/layout.md): T.get,
// T.read, v.put and v.push, generated as C beside the derived
// equality and called by the LLVM backend as it calls any builtin.
// Each checks its length once; every load and store after it is an
// unaligned one of the runtime (dx_load_u16_be and its kin), swapped
// where the order is not the target's.

// emitWire writes the body of a function derived for a @wire struct.
func (g *Gen) emitWire(inst *fnInst, wl *types.WireLayout) {
	sig := inst.sig
	t := types.Type(inst.fn.Recv)
	var sb strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&sb, "\t"+format+"\n", args...) }
	n := wl.Size
	switch inst.fn.Name() {
	case "get", "read":
		data, length := "p_xs.ptr", "p_xs.len"
		if inst.fn.Name() == "read" {
			data, length = "(const uint8_t *)dx_str_data(p_s)", "p_s.len"
		}
		w("if ((uint64_t)p_at > (uint64_t)%s || (uint64_t)(%s - p_at) < %d) return %s;", length, length, n, g.optNone(sig.Result))
		w("const uint8_t *b_ = %s + p_at;", data)
		w("%s v_;", g.cType(t))
		g.wireFields(&sb, wl, "b_", "", "v_", true, 0)
		w("return %s;", g.optSome(sig.Result, "v_"))
	case "put", "push":
		self := "self"
		if g.byPtr(inst, sig.Recv) {
			self = "(*self)"
		}
		if inst.fn.Name() == "put" {
			w("dx_span_bounds(p_at, %d, p_xs->len);", n)
			w("uint8_t *b_ = p_xs->ptr + p_at;")
		} else {
			if n == 0 {
				break
			}
			if isStringParam(sig.Params[0]) {
				w("uint8_t *b_ = (uint8_t *)dx_str_room(p_sb, %d);", n)
			} else {
				w("dx_sb_reserve(&p_sb->sb, %d);", n)
				w("uint8_t *b_ = (uint8_t *)p_sb->sb.data + p_sb->sb.len;")
			}
		}
		g.wireFields(&sb, wl, "b_", "", self, false, 0)
		if inst.fn.Name() == "push" && n != 0 {
			if isStringParam(sig.Params[0]) {
				w("dx_str_grew(p_sb, %d);", n)
			} else {
				w("p_sb->sb.len += %d;", n)
			}
		}
	}
	fmt.Fprintf(&g.funcs, "%s {\n%s}\n\n", g.signatureC(inst), sb.String())
}

// wireFields reads (load) or writes the fields of a @wire struct whose
// byte form starts at b + off, from or into the struct v.
func (g *Gen) wireFields(sb *strings.Builder, wl *types.WireLayout, b, off, v string, load bool, depth int) {
	for _, f := range wl.Fields {
		g.wireValue(sb, f.Type, f.Order, b, wireOff(off, f.Offset), v+"."+fieldC(f.Name), load, depth)
	}
}

// wireOff is the offset off + n, as C: off is empty for 0, a number,
// or an expression of the indices of the arrays around it.
func wireOff(off string, n int64) string {
	if off == "" {
		return strconv.FormatInt(n, 10)
	}
	if m, err := strconv.ParseInt(off, 10, 64); err == nil {
		return strconv.FormatInt(m+n, 10)
	}
	if n == 0 {
		return off
	}
	return fmt.Sprintf("%s + %d", off, n)
}

// wireValue reads or writes one value of type t at b + off, in order.
func (g *Gen) wireValue(sb *strings.Builder, t types.Type, order types.WireOrder, b, off, v string, load bool, depth int) {
	indent := strings.Repeat("\t", depth+1)
	if wl := types.WireOf(t); wl != nil {
		g.wireFields(sb, wl, b, off, v, load, depth)
		return
	}
	if bl := types.BitsOf(t); bl != nil {
		g.wireWord(sb, bl.Backing, order, b, off, v+"."+fieldC(types.BitsWord), load, indent)
		return
	}
	if a, ok := types.Underlying(t).(*types.Array); ok {
		size := types.WireSize(a.Elem)
		if types.WireSize(t) == 0 {
			return
		}
		if eb, ok := types.Underlying(a.Elem).(*types.Basic); ok && size == 1 && (eb.Kind == types.U8 || eb.Kind == types.I8) {
			if load {
				fmt.Fprintf(sb, "%smemcpy(%s.a, %s + %s, %d);\n", indent, v, b, off, a.Len)
			} else {
				fmt.Fprintf(sb, "%smemcpy(%s + %s, %s.a, %d);\n", indent, b, off, v, a.Len)
			}
			return
		}
		i := fmt.Sprintf("i%d_", depth)
		fmt.Fprintf(sb, "%sfor (dx_size %s = 0; %s < %d; %s++) {\n", indent, i, i, a.Len, i)
		g.wireValue(sb, a.Elem, order, b, wireOff(off, 0)+" + "+i+fmt.Sprintf(" * %d", size), fmt.Sprintf("%s.a[%s]", v, i), load, depth+1)
		fmt.Fprintf(sb, "%s}\n", indent)
		return
	}
	g.wireWord(sb, types.Underlying(t).(*types.Basic), order, b, off, v, load, indent)
}

// wireWord reads or writes one number at b + off.
func (g *Gen) wireWord(sb *strings.Builder, k *types.Basic, order types.WireOrder, b, off, v string, load bool, indent string) {
	ct := g.cType(k)
	size := types.WireSize(k)
	if size == 1 {
		if load {
			fmt.Fprintf(sb, "%s%s = (%s)%s[%s];\n", indent, v, ct, b, off)
		} else {
			fmt.Fprintf(sb, "%s%s[%s] = (uint8_t)%s;\n", indent, b, off, v)
		}
		return
	}
	word := fmt.Sprintf("u%d_%s", size*8, order)
	ut := fmt.Sprintf("uint%d_t", size*8)
	if k.IsFloat() {
		if load {
			fmt.Fprintf(sb, "%s{ %s w_ = dx_load_%s(%s + %s); memcpy(&%s, &w_, %d); }\n", indent, ut, word, b, off, v, size)
		} else {
			fmt.Fprintf(sb, "%s{ %s w_; memcpy(&w_, &%s, %d); dx_store_%s(%s + %s, w_); }\n", indent, ut, v, size, word, b, off)
		}
		return
	}
	if load {
		fmt.Fprintf(sb, "%s%s = (%s)dx_load_%s(%s + %s);\n", indent, v, ct, word, b, off)
	} else {
		fmt.Fprintf(sb, "%sdx_store_%s(%s + %s, (%s)%s);\n", indent, word, b, off, ut, v)
	}
}
