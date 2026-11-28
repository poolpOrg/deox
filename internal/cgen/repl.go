package cgen

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// REPL names the functions of an input of `deox repl` (docs/repl.md)
// whose bodies the generator writes itself. The session gives each
// input a function of its own, Input, whose parameters are the values
// of the earlier inputs it can see; it ends by calling Next with the
// values the next input will see, and Next hands their addresses to the
// host, which runs the next input inside it. So each input's frame is
// nested in the one before, as the session's blocks are, and its values
// live until it returns: when the session ends, or when the input fails.
type REPL struct {
	Input *types.Func // fn(values...) -> Result[(), Error]
	Next  *types.Func // fn(values...) -> bool: false when the session ends
	Show  *types.Func // fn[T](v: T): sends the text of v to the host
}

// GenerateInput returns the C unit of one input: the whole program,
// every function static, and dx_repl_enter, which the host calls with
// the addresses of Input's parameters. Its result is 0 when the input
// ran and the session ended inside it, 1 when it failed through an
// error, which it prints as main would.
func GenerateInput(info *checker.Info, r REPL) (string, error) {
	g := newGen(info)
	g.repl = &r
	g.pre.WriteString("typedef struct dx_unit_ { char _; } dx_unit_;\n")
	inst := g.instance(r.Input, nil)
	g.emitGlobals()
	// What the entry writes is generated first, with the rest.
	rt := g.cType(inst.sig.Result)
	drop := g.dropStmt(inst.sig.Result, "r")
	g.drain()
	if len(g.errs) > 0 {
		return "", &Error{strings.Join(g.errs, "\n")}
	}
	var out strings.Builder
	g.writeUnit(&out)
	out.WriteString("\nint dx_repl_enter(void **slots) {\n\t(void)slots;\n\tstatic int ready;\n\tif (!ready) {\n\t\tready = 1;\n")
	var inits strings.Builder
	g.callInits(&inits)
	out.WriteString(strings.ReplaceAll(inits.String(), "\t", "\t\t"))
	out.WriteString("\t}\n")
	var args []string
	for i, p := range inst.sig.Params {
		ct := g.cType(p.Type)
		if p.Mode == ast.Mut || g.byPtr(inst, p) {
			args = append(args, fmt.Sprintf("(%s *)slots[%d]", ct, i))
		} else {
			args = append(args, fmt.Sprintf("*(%s *)slots[%d]", ct, i))
		}
	}
	fmt.Fprintf(&out, "\t%s r = %s(%s);\n\tif (r.tag == 1) {\n", rt, inst.name, strings.Join(args, ", "))
	out.WriteString("\t\tdx_string m = r.u.v_Err._0.vt->m_message(r.u.v_Err._0.box);\n\t\tfflush(stdout);\n\t\tfprintf(stderr, \"error: %.*s\\n\", (int)m.len, dx_str_data(m));\n\t\tdx_str_drop(m);\n")
	fmt.Fprintf(&out, "\t\t%s\n\t\treturn 1;\n\t}\n\treturn 0;\n}\n", drop)
	return out.String(), nil
}

// emitREPLFunc writes the body of Next or Show, and reports whether
// inst is one of them.
func (g *Gen) emitREPLFunc(inst *fnInst) bool {
	if g.repl == nil || (inst.fn != g.repl.Next && inst.fn != g.repl.Show) {
		return false
	}
	fs := newFnState(inst)
	saved := g.fn
	g.fn = fs
	// Where each parameter is: its address for Next, its value for Show.
	var addrs, vals []string
	for _, p := range inst.sig.Params {
		name := "p_" + sanitize(p.Name)
		if p.Mode == ast.Mut || g.byPtr(inst, p) {
			addrs, vals = append(addrs, "(void *)"+name), append(vals, "(*"+name+")")
		} else {
			addrs, vals = append(addrs, "(void *)&"+name), append(vals, name)
		}
	}
	if inst.fn == g.repl.Next {
		if len(addrs) == 0 {
			addrs = []string{"NULL"}
		}
		g.w("void *slots[] = { %s };", strings.Join(addrs, ", "))
		g.w("return dx_repl_wait(slots);")
		fmt.Fprintf(&g.pre, "dx_bool dx_repl_wait(void **slots);\n")
	} else {
		g.w("dx_sb sb_ = dx_sb_new();")
		g.pushShown("sb_", inst.sig.Params[0].Type, vals[0], 0)
		g.w("dx_string s_ = dx_sb_into_string(&sb_);")
		g.w("dx_repl_show(s_);")
		g.w("dx_str_drop(s_);")
		fmt.Fprintf(&g.pre, "void dx_repl_show(dx_string s);\nvoid dx_sb_push_quoted(dx_sb *sb, dx_string s);\n")
	}
	g.fn = saved
	fs.noCheck = true
	g.funcs.WriteString(g.assemble(g.signatureC(inst), fs, inst.name))
	return true
}

// How much of a value the session shows: nested values to this depth,
// and of a list or an array this many items, then `...`.
const (
	showDepth = 4
	showItems = 20
)

// pushShown appends to the builder sb the text the session shows for
// the value val of type t (docs/repl.md, "Shown values"): through
// message() or format() when the type has one, numbers as an f-string
// writes them, strings quoted, and lists, arrays, tuples, structs and
// enums item by item, field by field and variant by variant. A value
// with none of these is shown as its type, <T>.
func (g *Gen) pushShown(sb string, t types.Type, val string, depth int) {
	text := func(s string) { g.w("dx_sb_push_cstr(&%s, %q);", sb, s) }
	opaque := func() { text("<" + t.String() + ">") }
	if depth > showDepth {
		text("...")
		return
	}
	items := func(n, item string) {
		i := g.tmp("i_")
		g.w("for (dx_size %s = 0; %s < %s; %s++) {", i, i, n, i)
		g.fn.indent++
		g.w("if (%s > 0) dx_sb_push_cstr(&%s, \", \");", i, sb)
		g.w("if (%s == %d) { dx_sb_push_cstr(&%s, \"...\"); break; }", i, showItems, sb)
		g.pushShown(sb, elemOf(t), strings.ReplaceAll(item, "@", i), depth+1)
		g.fn.indent--
		g.w("}")
	}
	switch u := t.(type) {
	case *types.Basic:
		switch {
		case u.Kind == types.String:
			g.w("dx_sb_push_quoted(&%s, %s);", sb, val)
		case u.Kind == types.Never || u.Kind == types.Invalid || u.IsUntyped() || u.Kind == types.Bytes:
			opaque()
		default:
			g.pushFormatted(sb, u, val)
		}
		return
	case *types.Tuple:
		text("(")
		for i, e := range u.Elems {
			if i > 0 {
				text(", ")
			}
			g.pushShown(sb, e, fmt.Sprintf("%s._%d", val, i), depth+1)
		}
		text(")")
		return
	case *types.Array:
		text("[")
		items(fmt.Sprint(u.Len), val+".a[@]")
		text("]")
		return
	case *types.Slice:
		text("[")
		items(val+".len", val+".ptr[@]")
		text("]")
		return
	case *types.Ref:
		g.pushShown(sb, u.Elem, val+"->val", depth)
		return
	case *types.Named:
		if it, ok := u.Underlying().(*types.Interface); ok {
			if it.Lookup("message") != nil {
				g.pushFormatted(sb, u, val)
			} else {
				opaque()
			}
			return
		}
		if g.pushMethodText(sb, u, val) {
			return
		}
		if u.Origin() == g.listType && len(u.Args) == 1 {
			text("[")
			items(val+".len", val+".items[@]")
			text("]")
			return
		}
		if elem, niche := g.optNiche(u); niche {
			g.w("if (%s) {", g.optIsSome(u, val))
			text("Some(")
			g.pushShown(sb, elem, val, depth+1)
			text(")")
			g.w("} else {")
			text("None")
			g.w("}")
			return
		}
		switch x := u.Underlying().(type) {
		case *types.Basic:
			g.pushShown(sb, x, val, depth)
			return
		case *types.Struct:
			if u.Origin().Bits != nil {
				break
			}
			text(u.Obj.Name() + "{")
			for i, f := range x.Fields {
				if i > 0 {
					text(", ")
				}
				text(f.Name + ": ")
				g.pushShown(sb, f.Type, val+"."+fieldC(f.Name), depth+1)
			}
			text("}")
			return
		case *types.Enum:
			if u.Origin() != g.optionType && u.Origin() != g.resultType {
				text(u.Obj.Name() + ".")
			}
			g.w("switch (%s.tag) {", val)
			for _, v := range x.Variants {
				g.w("case %d:", v.Index)
				g.fn.indent++
				text(v.Name)
				if len(v.Fields) > 0 {
					text("(")
					for i, f := range v.Fields {
						if i > 0 {
							text(", ")
						}
						if f.Name != "" {
							text(f.Name + ": ")
						}
						g.pushShown(sb, f.Type, fmt.Sprintf("%s.u.%s.%s", val, variantC(v.Name), fieldName(f, i)), depth+1)
					}
					text(")")
				}
				g.w("break;")
				g.fn.indent--
			}
			g.w("}")
			return
		}
	}
	opaque()
}

// pushMethodText shows a value of a type with its own message() or
// format(), and reports whether it has one.
func (g *Gen) pushMethodText(sb string, u *types.Named, val string) bool {
	for _, name := range []string{"message", "format"} {
		f := u.Method(name)
		if f == nil || f.Sig == nil || f.Sig.Recv == nil || f.Sig.Recv.Mode != ast.Borrow || len(f.Sig.Params) != 0 || len(f.Sig.TypeParams) != 0 {
			continue
		}
		if b, ok := f.Sig.Result.(*types.Basic); !ok || b.Kind != types.String {
			continue
		}
		binds := map[*types.TypeParam]types.Type{}
		for i, tp := range u.Origin().TypeParams {
			if i < len(u.Args) {
				binds[tp] = u.Args[i]
			}
		}
		inst := g.instance(f, binds)
		g.w("{ dx_string m_ = %s(%s); dx_sb_push_str(&%s, m_); dx_str_drop(m_); }", g.entryV(inst), val, sb)
		return true
	}
	return false
}

// elemOf is the item type of a list, an array or a slice.
func elemOf(t types.Type) types.Type {
	switch u := t.(type) {
	case *types.Array:
		return u.Elem
	case *types.Slice:
		return u.Elem
	case *types.Named:
		if len(u.Args) == 1 {
			return u.Args[0]
		}
	}
	return t
}
