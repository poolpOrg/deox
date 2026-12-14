package cgen

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/types"
)

// Derived formatting (SPEC §3, #608 step 13): a struct, an enum, a
// tuple, an array, a slice, a List, a Set or a Map whose parts format,
// and bytes, format without a format() method of their own:
//
//	Point{x: 1, y: 2}   Circle(1)   Dot   (1, "a")   [1, 2]   {1, 2}   {"a": 1}
//
// The type's name is written without its type arguments, and a part is
// written as its literal is: a string or a rune in quotes, bytes in
// hex. A part with a format() or message() method of its own is the
// text that method gives. Both backends call the same helpers, the LLVM
// one through a bridge (llvm.go, fstringInto).

// derivesFormat reports whether a value of type t formats through a
// helper of fmtFn rather than as a number, a string or a method's text.
func (g *Gen) derivesFormat(t types.Type) bool {
	switch x := t.(type) {
	case *types.Tuple, *types.Array, *types.Slice:
		return true
	case *types.Basic:
		return x.Kind == types.Bytes
	case *types.Named:
		if x.Method("format") != nil || x.Method("message") != nil {
			return false
		}
		switch u := x.Underlying().(type) {
		case *types.Struct, *types.Enum, *types.Tuple, *types.Array:
			return true
		case *types.Basic:
			return u.Kind == types.Bytes
		case *types.Opaque:
			return (u.Name == "List" && len(x.Args) == 1) || (u.Name == "Map" && len(x.Args) == 2)
		}
	}
	return false
}

// fmtFn returns a helper `void f(dx_sb *sb, T const *v)` that appends the
// derived format of a value of type t, one derivesFormat accepts.
func (g *Gen) fmtFn(t types.Type) string {
	key := "fmt:" + g.typeKey(t)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxh_fmt_" + g.mangle(t))
	g.helpers[key] = name
	ct := g.cType(t)
	fmt.Fprintf(&g.protos, "static void %s(dx_sb *sb, %s const *v);\n", name, ct)
	var sb strings.Builder
	fmt.Fprintf(&sb, "static void %s(dx_sb *sb, %s const *v) {\n", name, ct)
	g.fmtBody(&sb, t)
	sb.WriteString("}\n\n")
	g.funcs.WriteString(sb.String())
	return name
}

// fmtBody writes the statements of t's helper, which reads *v.
func (g *Gen) fmtBody(sb *strings.Builder, t types.Type) {
	lit := func(s string) {
		if s != "" {
			fmt.Fprintf(sb, "\tdx_sb_push_cstr(sb, %s);\n", cString(s))
		}
	}
	part := func(pt types.Type, val string) {
		sb.WriteString("\t" + g.pushQuoted("sb", pt, val) + "\n")
	}
	// elems writes n parts, separated, from the expression of the i-th.
	loop := func(open, close, n string, elem types.Type, at string) {
		lit(open)
		fmt.Fprintf(sb, "\tfor (dx_size i_ = 0; i_ < (dx_size)(%s); i_++) {\n\t\tif (i_ > 0) dx_sb_push_cstr(sb, \", \");\n\t\t%s\n\t}\n", n, g.pushQuoted("sb", elem, at))
		lit(close)
	}
	switch x := t.(type) {
	case *types.Basic:
		sb.WriteString("\tdx_sb_push_hex(sb, *v);\n")
		return
	case *types.Tuple:
		lit("(")
		for i, e := range x.Elems {
			if i > 0 {
				lit(", ")
			}
			part(e, fmt.Sprintf("v->_%d", i))
		}
		lit(")")
		return
	case *types.Array:
		loop("[", "]", fmt.Sprint(x.Len), x.Elem, "v->a[i_]")
		return
	case *types.Slice:
		loop("[", "]", "v->len", x.Elem, "v->ptr[i_]")
		return
	case *types.Named:
		if g.isPreludeSet(x) {
			// A Set keeps its members as the keys of a map.
			fmt.Fprintf(sb, "\tdx_sb_push_cstr(sb, \"{\");\n\tbool first_ = true;\n\tfor (dx_size i_ = 0; i_ < v->m_m.cap; i_++) {\n\t\tif (!v->m_m.used[i_]) continue;\n\t\tif (!first_) dx_sb_push_cstr(sb, \", \");\n\t\tfirst_ = false;\n\t\t%s\n\t}\n\tdx_sb_push_cstr(sb, \"}\");\n", g.pushQuoted("sb", g.subst(x.Args[0]), "v->m_m.ents[i_].key"))
			return
		}
		switch u := x.Underlying().(type) {
		case *types.Basic:
			sb.WriteString("\tdx_sb_push_hex(sb, *v);\n")
		case *types.Opaque:
			if u.Name == "List" {
				loop("[", "]", "v->len", g.subst(x.Args[0]), "v->items[i_]")
				return
			}
			// A Map, in the order of its table.
			fmt.Fprintf(sb, "\tdx_sb_push_cstr(sb, \"{\");\n\tbool first_ = true;\n\tfor (dx_size i_ = 0; i_ < v->cap; i_++) {\n\t\tif (!v->used[i_]) continue;\n\t\tif (!first_) dx_sb_push_cstr(sb, \", \");\n\t\tfirst_ = false;\n\t\t%s\n\t\tdx_sb_push_cstr(sb, \": \");\n\t\t%s\n\t}\n\tdx_sb_push_cstr(sb, \"}\");\n",
				g.pushQuoted("sb", g.subst(x.Args[0]), "v->ents[i_].key"), g.pushQuoted("sb", g.subst(x.Args[1]), "v->ents[i_].val"))
		case *types.Struct:
			lit(x.Obj.Name() + "{")
			for i, f := range u.Fields {
				if i > 0 {
					lit(", ")
				}
				lit(f.Name + ": ")
				part(f.Type, g.fieldRead(x, f.Type, "v->"+fieldC(f.Name)))
			}
			lit("}")
		case *types.Enum:
			if pt, ok := g.optNiche(x); ok {
				fmt.Fprintf(sb, "\tif %s { dx_sb_push_cstr(sb, \"None\"); return; }\n\tdx_sb_push_cstr(sb, \"Some(\");\n\t%s\n\tdx_sb_push_cstr(sb, \")\");\n", g.optIsNone(x, "(*v)"), g.pushQuoted("sb", pt, "(*v)"))
				return
			}
			sb.WriteString("\tswitch (v->tag) {\n")
			for _, vr := range u.Variants {
				fmt.Fprintf(sb, "\tcase %d:\n", vr.Index)
				named := len(vr.Fields) > 0 && vr.Fields[0].Name != ""
				open, close := "(", ")"
				if named {
					open, close = "{", "}"
				}
				if len(vr.Fields) == 0 {
					open, close = "", ""
				}
				lit(vr.Name + open)
				for i, f := range vr.Fields {
					if i > 0 {
						lit(", ")
					}
					if named {
						lit(f.Name + ": ")
					}
					part(f.Type, g.fieldRead(x, f.Type, fmt.Sprintf("v->u.%s.%s", variantC(vr.Name), fieldName(f, i))))
				}
				lit(close)
				sb.WriteString("\t\tbreak;\n")
			}
			sb.WriteString("\tdefault: break;\n\t}\n")
		case *types.Tuple, *types.Array:
			g.fmtBody(sb, u)
		}
	}
}

// pushQuoted returns a C statement appending a part of a derived format,
// the lvalue val of type t: a string or a rune quoted, bytes in hex, a
// value with format() or message() as that text, what derives its
// format through its own helper, anything else as an f-string formats
// it.
func (g *Gen) pushQuoted(sb string, t types.Type, val string) string {
	switch u := t.(type) {
	case *types.Basic:
		switch {
		case u.Kind == types.String:
			return fmt.Sprintf("dx_sb_push_quoted(%s, %s);", sb, val)
		case u.Kind == types.Rune:
			return fmt.Sprintf("dx_sb_push_quoted_rune(%s, %s);", sb, val)
		}
	case *types.Ref:
		return g.pushQuoted(sb, u.Elem, val+"->val")
	case *types.Named:
		if b, ok := u.Underlying().(*types.Basic); ok && u.Method("format") == nil && u.Method("message") == nil && b.Kind != types.Bytes {
			return g.pushQuoted(sb, b, val)
		}
	}
	if g.derivesFormat(t) {
		return fmt.Sprintf("%s(%s, &%s);", g.fmtFn(t), sb, val)
	}
	// A number, a bool, or a method's text: what an f-string writes
	// (pushFormatted).
	switch u := types.Underlying(t).(type) {
	case *types.Basic:
		switch {
		case u.Kind == types.Bool:
			return fmt.Sprintf("dx_sb_push_bool(%s, %s);", sb, val)
		case u.IsFloat():
			return fmt.Sprintf("dx_sb_push_f64(%s, %s);", sb, toF64(u, val))
		case u.Kind == types.U128:
			return fmt.Sprintf("dx_sb_push_u128(%s, %s);", sb, val)
		case u.Kind == types.I128:
			return fmt.Sprintf("dx_sb_push_i128(%s, %s);", sb, val)
		case u.IsUnsigned():
			return fmt.Sprintf("dx_sb_push_uint(%s, (dx_uint)%s);", sb, val)
		case u.IsInteger():
			return fmt.Sprintf("dx_sb_push_int(%s, (dx_int)%s);", sb, val)
		}
	case *types.Interface:
		for _, m := range []string{"message", "format"} {
			if u.Lookup(m) != nil {
				return fmt.Sprintf("{ dx_string m_ = %s.vt->%s(%s.box); dx_sb_push_str(%s, m_); dx_str_drop(m_); }", val, fieldC(m), val, sb)
			}
		}
	}
	if n, ok := t.(*types.Named); ok {
		for _, name := range []string{"format", "message"} {
			if f := n.Method(name); f != nil {
				inst := g.methodInstance(n, name, f, nil)
				return fmt.Sprintf("{ dx_string m_ = %s(%s); dx_sb_push_str(%s, m_); dx_str_drop(m_); }", g.entryV(inst), val, sb)
			}
		}
	}
	g.unsupported("formatting " + t.String())
	return ""
}

// isPreludeSet reports whether n is the prelude's Set[T], which formats
// as its members.
func (g *Gen) isPreludeSet(n *types.Named) bool {
	return n.Obj != nil && n.Obj.Name() == "Set" && n.Obj.Pkg != nil && n.Obj.Pkg.Name == "prelude" && len(n.Args) == 1
}
