package cgen

import (
	"fmt"
	"hash/fnv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// Type ids (SPEC §3.1): every method table begins with the id of the
// type its box holds, a 64-bit FNV-1a hash of the type's canonical key
// (types.KeyString: the package path, the name and the type arguments,
// units erased as they are in the tables' names). x as? T compares it
// with T's: the same in every unit, on both backends, on every target
// and in every build of the same sources. Deox code cannot write a
// table, so no deox value forges one.

// tidDomain prefixes every key hashed, so that a type id is never the
// hash of some other use of the same string.
const tidDomain = "deox type id\x00"

// typeID is the id of the type whose canonical key is key, recorded in
// the program's set: two different keys with one id are refused, the
// program's own collision, found here since every table of the program
// is made by its one generation.
func (g *Gen) typeID(key string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(tidDomain))
	h.Write([]byte(key))
	id := h.Sum64()
	if prev, ok := g.tids[id]; ok && prev != key {
		g.errorf("the types %s and %s have one type id, %#016x, and as? could not tell them apart; rename one of them", prev, key, id)
	}
	g.tids[id] = key
	return id
}

// tidC is a type id as a C constant.
func (g *Gen) tidC(id uint64) string {
	return fmt.Sprintf("0x%016xull", id)
}

// wrappedKey is the canonical key of every box wrap makes, whatever
// the error it wraps: they have one layout, a message and the cause
// (wrapBody), so e.cause() tells them by one compare. No deox type has
// it, since a type's key never begins with '#'.
const wrappedKey = "#wrapped"

// downcastFn is the C function both backends call for x as? T: it
// compares the table's type id with T's and gives the Option[T] that
// borrows the box's value (the value's bits, which nothing counts or
// drops: the box keeps them), or None. One per interface and type, in
// the unit that asks.
func (g *Gen) downcastFn(iface *types.Named, t types.Type) string {
	key := "dc:" + g.typeKey(iface) + ":" + g.typeKey(t)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxdc_" + g.mangle(iface) + "_" + g.mangle(t))
	g.helpers[key] = name
	opt := g.optionType.Instantiate([]types.Type{t})
	ot, ic, box := g.cType(opt), g.cType(iface), g.boxName(t)
	id := g.tidC(g.typeID(types.KeyString(t)))
	fmt.Fprintf(&g.protos, "static inline %s %s(%s const *v);\n", ot, name, ic)
	// Through any forwarding boxes first (#1345): the value first given
	// is what the id names.
	fmt.Fprintf(&g.funcs, "static inline %s %s(%s const *v) {\n\tdx_hdr *b_ = v->box; uint64_t t_ = v->vt->tid;\n\t%s\n\tif (t_ != %s) return %s;\n\treturn %s;\n}\n\n",
		ot, name, ic, g.throughForwards("b_", "t_"), id, g.optNone(opt), g.optSome(opt, "(("+box+" *)b_)->val"))
	return name
}

// checkDowncastInstance refuses, in the instance being generated, a T the
// checker could not see concrete: one that carries units, or has a
// @secret field and is read outside its package (SPEC §3.8). The
// checker refuses what calls make (checkDowncastInstances); this is
// every other way an instance is made, a generic type boxed into an
// interface whose table names the method, or a generic function's
// instance made by another's.
func (g *Gen) checkDowncastInstance(t types.Type, inst *fnInst) {
	if inst == nil || inst.fn == nil {
		return
	}
	where := inst.fn.Name()
	if types.UnitKeyString(t) != types.KeyString(t) {
		g.errorf("as? %s in %s: %s carries units, and a box keeps none", t, where, t)
	}
	if why := checker.SecretDowncast(t, inst.fn.Pkg); why != "" {
		g.errorf("as? %s in %s, in its instance for %s: %s; a value with @secret fields is read out of a box only in its own package (SPEC §3.8)", t, where, t, why)
	}
}

// genDowncast is the C of x as? T: x is read where it is, not moved.
func (g *Gen) genDowncast(t types.Type, x ast.Expr) string {
	if g.fn != nil {
		g.checkDowncastInstance(t, g.fn.inst)
	}
	iface := g.subst(g.typeOf(x)).(*types.Named)
	v := g.tmp("dc")
	g.w("%s %s = %s;", g.cType(iface), v, g.genExpr(x, false))
	return fmt.Sprintf("%s(&%s)", g.downcastFn(iface, t), v)
}

// downcast is x as? T on the LLVM backend: the C function the C backend
// calls, through a bridge, so that both read the table alike. The
// result borrows the box's value, as a borrowed call result does.
func (l *llGen) downcast(t types.Type, x ast.Expr) llVal {
	l.g.checkDowncastInstance(t, l.fn.inst)
	iface := l.g.subst(l.typeOf(x)).(*types.Named)
	opt := l.g.optionType.Instantiate([]types.Type{t})
	key := "dc:" + l.g.typeKey(iface) + ":" + l.g.typeKey(t)
	name, ok := l.bridges[key]
	if !ok {
		l.bridgeN++
		name = fmt.Sprintf("dxb_dc%d", l.bridgeN)
		l.bridges[key] = name
		fmt.Fprintf(&l.g.funcs, "void %s(%s *out, %s const *v) { *out = %s(v); }\n", name, l.g.cType(opt), l.g.cType(iface), l.g.downcastFn(iface, t))
		l.declare(name, fmt.Sprintf("declare void @%s(ptr, ptr)", name))
	}
	v := l.expr(x, iface)
	out := l.allocaFor(opt, "dc")
	l.emit("call void @%s(ptr %s, ptr %s)", name, out, v.v)
	return llVal{t: opt, v: out, place: true}
}

// ifaceKey is the canonical key of every forwarding table, the box of
// an interface value given where another interface is wanted: one id
// for all of them, as wrap's boxes have one, since an interface box has
// one layout whatever the interface (CanCycle of an interface is false,
// so no descriptor follows the header). No deox type has the key.
const ifaceKey = "#iface"

// dynamicIfaceOf is t as an interface whose values are boxes with a
// table, when it is one (not a marker).
func dynamicIfaceOf(t types.Type) (*types.Named, bool) {
	n, ok := t.(*types.Named)
	if !ok {
		return nil, false
	}
	it, ok := n.Underlying().(*types.Interface)
	if !ok || it.Marker != "" {
		return nil, false
	}
	return n, true
}

// forwardTable emits name, iface's table for a box that holds a value
// of the interface inner (#1345): each method calls inner's, through
// the table of the value in the box. The receiver's mode is iface's:
// a method that takes the value (own) takes the inner value out of the
// box, which ends here, and inner's table then takes or drops it. A
// parameter iface keeps and inner's method only borrows is dropped
// after the call, as the concrete tables do.
func (g *Gen) forwardTable(name string, iface, inner *types.Named) {
	it := iface.Underlying().(*types.Interface)
	iit := inner.Underlying().(*types.Interface)
	box := g.boxName(inner)
	ifaceC, innerC := g.cType(iface), g.cType(inner)
	var sb strings.Builder
	dropName := name + "_drop"
	fmt.Fprintf(&sb, "static void %s(dx_hdr *h) { %s *b = (%s *)h; %s dx_box_free(&b->hdr); }\n", dropName, box, box, g.dropStmt(inner, "b->val"))
	entries := []string{g.tidC(g.typeID(ifaceKey)), dropName}
	for _, m := range it.Methods {
		var im *types.Func
		for _, f := range iit.Methods {
			if f.Name == m.Name {
				im = &types.Func{Sig: f.Sig}
				break
			}
		}
		wrapper := fmt.Sprintf("%s_%s", name, sanitize(m.Name))
		if im == nil {
			g.errorf("internal: %s has no method %s for %s", inner, m.Name, iface)
			entries = append(entries, "NULL")
			continue
		}
		var params, args, drops []string
		for i, p := range m.Sig.Params {
			params = append(params, fmt.Sprintf("%s a%d", g.paramCType(p), i))
			args = append(args, fmt.Sprintf("a%d", i))
			if i < len(im.Sig.Params) && p.Mode == ast.Own && im.Sig.Params[i].Mode != ast.Own && !isTrivial(g.subst(p.Type)) {
				drops = append(drops, g.dropStmt(g.subst(p.Type), fmt.Sprintf("a%d", i)))
			}
		}
		takes := m.Sig.Recv != nil && m.Sig.Recv.Mode == ast.Own
		innerTakes := im.Sig.Recv != nil && im.Sig.Recv.Mode == ast.Own
		fmt.Fprintf(&sb, "static %s %s(dx_hdr *h%s) { %s *b = (%s *)h; ", g.resultCType(m.Sig), wrapper, prefixComma(params), box, box)
		v := "b->val"
		if takes {
			fmt.Fprintf(&sb, "%s v_ = b->val; dx_box_free(&b->hdr); ", innerC)
			v = "v_"
		}
		call := fmt.Sprintf("%s.vt->%s(%s)", v, fieldC(m.Name), strings.Join(append([]string{v + ".box"}, args...), ", "))
		if takes && !innerTakes {
			// inner's method only borrows: the value given up is
			// dropped once it returns.
			drops = append(drops, g.dropStmt(inner, "v_"))
		}
		switch {
		case len(drops) == 0 && m.Sig.Result != nil:
			fmt.Fprintf(&sb, "return %s; }\n", call)
		case len(drops) == 0:
			fmt.Fprintf(&sb, "%s; }\n", call)
		case m.Sig.Result != nil:
			fmt.Fprintf(&sb, "%s r_ = %s; %s return r_; }\n", g.resultCType(m.Sig), call, strings.Join(drops, " "))
		default:
			fmt.Fprintf(&sb, "%s; %s }\n", call, strings.Join(drops, " "))
		}
		entries = append(entries, wrapper)
	}
	if types.IsCopyable(inner) {
		cloneName := name + "_clone"
		fmt.Fprintf(&sb, "static dx_hdr *%s(dx_hdr *h) { %s *b = (%s *)h; %s *n = (%s *)dx_box_raw(sizeof *n); n->val = %s(&b->val); return &n->hdr; }\n", cloneName, box, box, box, box, g.copyFn(inner))
		entries = append(entries, cloneName)
	} else {
		entries = append(entries, "NULL")
	}
	if fn := g.shareFn(inner); fn != "" {
		shareName := name + "_share"
		fmt.Fprintf(&sb, "static void %s(dx_hdr *h) { %s *b = (%s *)h; %s(&b->val); }\n", shareName, box, box, fn)
		entries = append(entries, shareName)
	} else {
		entries = append(entries, "NULL")
	}
	fmt.Fprintf(&sb, "static const struct %s_vt %s = { %s };\n\n", ifaceC, name, strings.Join(entries, ", "))
	g.funcs.WriteString(sb.String())
	fmt.Fprintf(&g.protos, "static const struct %s_vt %s;\n", ifaceC, name)
}

// throughForwards is C that steps box and tid, the box and the table's
// type id of an interface value, through forwarding boxes to the value
// they hold, however many deep: what as? and cause() read is the box of
// the value first given, whatever interfaces it was passed on as.
func (g *Gen) throughForwards(box, tid string) string {
	return fmt.Sprintf("while (%s == %s) { const struct { dx_hdr hdr; dx_hdr *box; const uint64_t *vt; } *f_ = (const void *)%s; %s = f_->box; %s = *f_->vt; }",
		tid, g.tidC(g.typeID(ifaceKey)), box, box, tid)
}
