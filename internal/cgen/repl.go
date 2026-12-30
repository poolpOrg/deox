package cgen

import (
	"fmt"
	"sort"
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
// Next takes the values its input declared and drops, at the end, those
// no later input took (emitREPLNext).
type REPL struct {
	Input *types.Func // fn(values...) -> Result[(), Error]
	Next  *types.Func // fn(values...) -> bool: false when the session ends
	Show  *types.Func // fn[T](v: T): sends the text of v to the host

	// Types names the session's types that were redefined, and how
	// often: a function is reached through its slot only by a unit
	// whose types are laid out as its own (replSlot).
	Types string
}

// GenerateInput returns the C unit of one input: the whole program,
// every function static, and dx_repl_enter, which the host calls with
// the addresses of Input's parameters. Its result is 0 when the input
// ran and the session ended inside it, 1 when it failed through an
// error, which it prints as main would.
func GenerateInput(info *checker.Info, r REPL) (string, error) {
	g := newGen(info)
	g.repl = &r
	// A later input may box anything into an interface, and the values
	// of earlier ones stay: the session's map is the widest one, set
	// before anything is generated (#2010).
	if g.ifaces != nil {
		panic("cgen: the interface map was read before the REPL's was set")
	}
	g.ifaces = types.OpenIfaceImpls()
	g.pre.WriteString("typedef struct dx_unit_ { char _; } dx_unit_;\n")
	// The slots the host entered the input with, which Next passes on
	// for the values of earlier inputs (emitREPLNext).
	g.pre.WriteString("static void **dx_repl_in_;\nvoid dx_repl_take(void *p);\n")
	g.pre.WriteString("void *dx_repl_global(const char *key, size_t size);\nint dx_repl_package(const char *path);\n")
	inst := g.instance(r.Input, nil)
	// Every function of the session is in every unit, so that loading
	// the unit after a redefinition sets the function's slot, which
	// earlier units' values reach (replSlot). A generic one is in the
	// units that use it.
	var fns []*types.Func
	for _, fn := range info.Funcs {
		if fn == nil || fn.Pkg != g.main || fn.Builtin || fn.Extern != "" || fn.Decl == nil || fn.Decl.Body == nil ||
			fn == r.Input || fn == r.Next || fn == r.Show || g.isProgramMain(fn) || len(fn.Sig.TypeParams) > 0 ||
			fn.Recv != nil && len(fn.Recv.Origin().TypeParams) > 0 {
			continue
		}
		fns = append(fns, fn)
	}
	sort.Slice(fns, func(i, j int) bool { return fns[i].Pos().Offset < fns[j].Pos().Offset })
	for _, fn := range fns {
		g.instance(fn, nil)
	}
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
	out.WriteString("\nint dx_repl_enter(void **slots) {\n\t(void)slots;\n\tdx_repl_in_ = slots;\n\tstatic int ready;\n\tif (!ready) {\n\t\tready = 1;\n")
	var inits strings.Builder
	// The unit's functions are the session's newest: an earlier unit's
	// copy calls them, through the slot, from here on.
	for _, sl := range g.replSlots {
		fmt.Fprintf(&out, "\t\t%s__slot = dx_repl_slot(%q);\n\t\t*%s__slot = (void *)%s;\n", sl.name, sl.key, sl.name, sl.name)
	}
	// The imported packages' values are the session's (replGlobal):
	// the unit points at them, and runs a package's initialiser only
	// when it is the first unit of the session to load the package.
	for _, gl := range g.replGlobals {
		fmt.Fprintf(&out, "\t\t%s = dx_repl_global(%q, sizeof *%s);\n", gl.ptr, gl.key, gl.ptr)
	}
	for _, p := range g.replPkgs {
		fmt.Fprintf(&out, "\t\t%s = dx_repl_package(%q);\n", replFresh(p), p.Path)
	}
	g.callInits(&inits)
	out.WriteString(strings.ReplaceAll(inits.String(), "\t", "\t\t"))
	out.WriteString("\t}\n")
	var args []string
	for i, p := range inst.sig.Params {
		ct := g.cType(p.Type)
		// A value the input takes is the input's to end: its owner's
		// frame no longer drops it (#2046).
		if p.Mode == ast.Own {
			fmt.Fprintf(&out, "\tdx_repl_take(slots[%d]);\n", i)
		}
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

// replFn is a function of the session's package in an input's unit,
// and the key of its slot.
type replFn struct{ name, key string }

// replGlobal is a package-level value of an imported package in an
// input's unit: ptr names the unit's pointer to it, and key the host's
// storage for it, the package's path, the value's name and its type.
// Each unit had a copy of its own, so that a package's state set in one
// input was not seen by the next: log.set_level, ffi's handle table and
// grad's tape counter before they became the runtime's (#2074, #2075).
// Now one storage serves the session, the host's (dx_repl_global), and
// the package's initialiser runs in the first unit to load it
// (dx_repl_package). A compiled program is as it was: a REPL unit only.
// What a value holds lives until the host exits, as a package's values
// live until the process does, and no destructor runs for it, in a
// session as in a program.
type replGlobal struct{ ptr, key string }

// replShares reports whether an input's unit keeps p's package-level
// values in the host's storage: every imported package's, in a REPL
// unit. The session's own package declares no package-level value.
func (g *Gen) replShares(p *types.Package) bool {
	return g.repl != nil && p != nil && p != g.main
}

// replFresh is the unit's flag that says it is the first of the
// session to load p, and so runs p's initialiser.
func replFresh(p *types.Package) string { return "dx_repl_fresh_" + pkgTag(p) }

// replSlot returns the prologue of a function of the session's package
// in an input's unit, or nothing for any other. Every input's unit is
// the whole program, so a closure or a method table that an earlier
// input's value holds points at that unit's copy of the function: the
// prologue makes the copy call the newest unit's instead, so that a
// redefinition reaches the values made before it (docs/repl.md, step
// 4). The host keeps the slots, by the function's C name and signature
// and the redefined types: a definition whose parameters, or the types
// they hold, are laid out otherwise is another slot, and an earlier
// copy keeps its own body. A @nopanic body has no prologue.
func (g *Gen) replSlot(inst *fnInst) string {
	if g.repl == nil || inst.fn == nil || inst.fn.Pkg != g.main || inst.fn == g.repl.Input || g.isProgramMain(inst.fn) {
		return ""
	}
	if g.replSlots == nil {
		fmt.Fprintf(&g.pre, "void **dx_repl_slot(const char *key);\n")
	}
	sig := g.signatureC(inst)
	g.replSlots = append(g.replSlots, replFn{inst.name, sig + "|" + g.repl.Types})
	fmt.Fprintf(&g.protos, "static void **%s__slot;\n", inst.name)
	var args []string
	if inst.sig.Recv != nil {
		args = append(args, "self")
	}
	for _, p := range inst.sig.Params {
		args = append(args, "p_"+sanitize(p.Name))
	}
	call := fmt.Sprintf("((__typeof__(&%s))*%s__slot)(%s)", inst.name, inst.name, strings.Join(args, ", "))
	switch {
	case isNever(inst.sig.Result):
		call += "; __builtin_unreachable();"
	case g.resultCType(inst.sig) == "void":
		call += "; return;"
	default:
		call = "return " + call + ";"
	}
	return fmt.Sprintf("\tif (%s__slot != NULL && *%s__slot != (void *)%s) { %s }\n", inst.name, inst.name, inst.name, call)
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
		g.emitREPLNext(inst, addrs)
	} else {
		g.w("dx_sb sb_ = dx_sb_new();")
		g.pushShown("sb_", inst.sig.Params[0].Type, vals[0], 0)
		g.w("dx_string s_ = dx_sb_into_string(&sb_);")
		g.w("dx_repl_show(s_);")
		g.w("dx_str_drop(s_);")
		g.pushDisplay(inst.sig.Params[0].Type, vals[0])
		fmt.Fprintf(&g.pre, "void dx_repl_show(dx_string s);\nvoid dx_sb_push_quoted(dx_sb *sb, dx_string s);\nvoid dx_repl_display(dx_string s);\nvoid dx_repl_push_field(dx_sb *sb, dx_string s);\n")
	}
	g.fn = saved
	fs.noCheck = true
	g.funcs.WriteString(g.assemble(g.signatureC(inst), fs, inst.name))
	return true
}

// emitREPLNext writes Next's body (#2046). A value the input declared
// Next takes, by own: Next's frame keeps it for the session, and drops
// it when the session ends unless a later input took it (dx_repl_take),
// the last declared first. A value of an earlier input is passed on at
// the address the input was given, which its owner's frame holds: a
// later input that takes it is then found to have taken it there.
func (g *Gen) emitREPLNext(inst *fnInst, addrs []string) {
	in := map[string]int{}
	for i, p := range g.repl.Input.Sig.Params {
		in[p.Name] = i
	}
	var live []string
	var owned []int
	for k, p := range inst.sig.Params {
		if p.Mode == ast.Own {
			live = append(live, "true")
			owned = append(owned, k)
		} else {
			live = append(live, "false")
			if i, ok := in[p.Name]; ok {
				addrs[k] = fmt.Sprintf("dx_repl_in_[%d]", i)
			}
		}
	}
	if len(addrs) == 0 {
		// Not NULL, which is the host's own wait (dx_repl_main).
		addrs = []string{"NULL"}
	}
	g.w("void *slots[] = { %s };", strings.Join(addrs, ", "))
	if len(owned) == 0 {
		g.w("return dx_repl_wait(slots);")
		fmt.Fprintf(&g.pre, "dx_bool dx_repl_wait(void **slots);\n")
		return
	}
	// The drops, the session's end's and a panic's: a pad, as for any
	// frame's values, each flag cleared before its value is dropped.
	var drops strings.Builder
	drops.WriteString("struct dx_repl_next_ { void **slots; dx_bool *live; };\n")
	drops.WriteString("static void dx_repl_next_drop_(void *p) {\n\tstruct dx_repl_next_ *f = p;\n\t(void)f;\n")
	for i := len(owned) - 1; i >= 0; i-- {
		k := owned[i]
		t := inst.sig.Params[k].Type
		if d := g.dropStmt(t, fmt.Sprintf("(*(%s *)f->slots[%d])", g.cType(t), k)); d != "" {
			fmt.Fprintf(&drops, "\tif (f->live[%d]) { f->live[%d] = false; %s }\n", k, k, d)
		}
	}
	drops.WriteString("}\n\n")
	g.funcs.WriteString(drops.String())
	g.w("dx_bool live_[] = { %s };", strings.Join(live, ", "))
	g.w("struct dx_repl_next_ f_ = { slots, live_ };")
	g.w("dx_pad pad_ = { dx_repl_next_drop_, &f_, NULL };")
	g.w("DX_PAD_PUSH(&pad_);")
	g.w("dx_repl_hold(slots, live_, %d);", len(addrs))
	g.w("dx_bool r_ = dx_repl_wait(slots);")
	g.w("dx_repl_unhold();")
	g.w("dx_repl_next_drop_(&f_);")
	g.w("DX_PAD_POP();")
	g.w("return r_;")
	fmt.Fprintf(&g.pre, "dx_bool dx_repl_wait(void **slots);\nvoid dx_repl_hold(void **slots, dx_bool *live, int n);\nvoid dx_repl_unhold(void);\n")
}

// How much of a value the session shows: nested values to this depth,
// and of a list or an array this many items, then `...`.
const (
	ShowDepth = 4
	ShowItems = 20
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
	if depth > ShowDepth {
		text("...")
		return
	}
	if types.IsSecret(t) || types.SecretLanes(t) {
		// A secret is never formatted (SPEC §4.6): the REPL shows that
		// one is there, as it does a secret field, never what it holds,
		// wherever it is held (#2261).
		text("…")
		return
	}
	items := func(n, item string) {
		i := g.tmp("i_")
		g.w("for (dx_size %s = 0; %s < %s; %s++) {", i, i, n, i)
		g.fn.indent++
		g.w("if (%s > 0) dx_sb_push_cstr(&%s, \", \");", i, sb)
		g.w("if (%s == %d) { dx_sb_push_cstr(&%s, \"...\"); break; }", i, ShowItems, sb)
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
				if f.Secret {
					// A key or a secret (SPEC §3.8): the REPL shows that
					// it is there, never what it holds.
					text("…")
					continue
				}
				g.pushShown(sb, f.Type, g.fieldRead(u, f.Type, val+"."+fieldC(f.Name)), depth+1)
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
						g.pushShown(sb, f.Type, g.fieldRead(u, f.Type, fmt.Sprintf("%s.u.%s.%s", val, variantC(v.Name), fieldName(f, i))), depth+1)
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

// pushDisplay sends, for a value of a type with the method
// mime_bundle() -> Map[string, string], the map it returns beside the
// value's text: a notebook shows it as Jupyter's display data
// (docs/plotting.md, step 4). A type without the method sends nothing.
func (g *Gen) pushDisplay(t types.Type, val string) {
	u, ok := t.(*types.Named)
	if !ok {
		return
	}
	f := u.Method("mime_bundle")
	if f == nil || f.Sig == nil || f.Sig.Recv == nil || f.Sig.Recv.Mode != ast.Borrow || len(f.Sig.Params) != 0 || len(f.Sig.TypeParams) != 0 {
		return
	}
	m, ok := f.Sig.Result.(*types.Named)
	if !ok {
		return
	}
	if _, ok := m.Underlying().(*types.Opaque); !ok || m.Obj.Name() != "Map" || len(m.Args) != 2 {
		return
	}
	for _, a := range m.Args {
		if b, ok := a.(*types.Basic); !ok || b.Kind != types.String {
			return
		}
	}
	binds := map[*types.TypeParam]types.Type{}
	for i, tp := range u.Origin().TypeParams {
		if i < len(u.Args) {
			binds[tp] = u.Args[i]
		}
	}
	inst := g.instance(f, binds)
	g.w("{")
	g.w("%s m_ = %s(%s);", g.cType(m), g.entryV(inst), val)
	g.w("dx_sb d_ = dx_sb_new();")
	g.w("for (dx_size i_ = 0; i_ < m_.cap; i_++) { if (m_.used[i_]) { dx_repl_push_field(&d_, m_.ents[i_].key); dx_repl_push_field(&d_, m_.ents[i_].val); } }")
	g.w("dx_string ds_ = dx_sb_into_string(&d_);")
	g.w("dx_repl_display(ds_);")
	g.w("dx_str_drop(ds_);")
	if d := g.dropStmt(m, "m_"); d != "" {
		g.w("%s", d)
	}
	g.w("}")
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
