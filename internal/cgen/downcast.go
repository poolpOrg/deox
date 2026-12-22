package cgen

import (
	"fmt"
	"hash/fnv"
	"sort"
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
	id := h.Sum64() &^ forwardBit
	if strings.HasPrefix(key, ifaceKey) {
		// A forwarding table's id: the top bit set, which no type's
		// id has, so that as? and cause() know a box to step through.
		id |= forwardBit
		if node, ok := g.fwdNodes[key]; ok {
			// In a program with node layers (#2042), the next bit says
			// which layout the layer has: set for one that is a node of
			// the collector's graph, its value one pointer further on.
			id &^= nodeBit
			if node {
				id |= nodeBit
			}
		}
	}
	if prev, ok := g.tids[id]; ok && prev != key {
		g.errorf("the types %s and %s have one type id, %#016x, and as? could not tell them apart; rename one of them", prev, key, id)
	}
	g.tids[id] = key
	return id
}

// forwardBit is set in the id of a forwarding table, and in no type's.
const forwardBit = uint64(1) << 63

// nodeBit, under forwardBit, marks a forwarding layer that is a node of
// the collector's graph (#2042): a descriptor follows its header, and
// its value is one pointer further on. Set or cleared explicitly only in
// a forwarding table's id, only in a program with node layers
// (nodeLayers), and before typeID's collision check, so two keys whose
// ids differ only by it are still caught. Every other id (a type's, a
// package's, wrap's "#wrapped", or a forwarding one in a program without
// node layers) keeps the hash's bit: only a walk that has seen
// forwardBit reads this one. The REPL's open map has node layers from
// its first input, so no id it gave out changes.
const nodeBit = uint64(1) << 62

// forwardID is the id of the forwarding tables over a box of inner's
// values (forwardKey), with nodeBit telling the layer's layout in a
// program that has node layers.
func (g *Gen) forwardID(inner *types.Named) uint64 {
	key := forwardKey(inner)
	if g.nodeLayers() {
		g.fwdNodes[key] = g.canCycle(inner)
	}
	return g.typeID(key)
}

// nodeLayers reports whether the program gives a value of an interface
// that can cycle where another interface is wanted (#2042): its
// forwarding boxes are then nodes of the collector's graph, every walk
// through a chain of layers reads each layer's layout from its id
// (layerStep), and a forwarding id carries nodeBit. A program without
// one is generated as it was.
func (g *Gen) nodeLayers() bool {
	if g.ifaces == nil {
		g.ifaces = checker.IfaceImpls(g.info)
	}
	return g.ifaces.ForwardsCycling()
}

// layerDecl is the C that declares f_, the interface value the
// forwarding layer b holds, whose table's id is t: f_->box and f_->vt
// are that value's box and table. In a program with node layers the
// value lies one pointer further on in a node layer (nodeBit, #2042);
// in any other, after the header, as it always did.
func (g *Gen) layerDecl(b, t string) string {
	if !g.nodeLayers() {
		return fmt.Sprintf("const struct { dx_hdr hdr; dx_hdr *box; const uint64_t *vt; } *f_ = (const void *)%s;", b)
	}
	return fmt.Sprintf("const struct { dx_hdr *box; const uint64_t *vt; } *f_ = (const void *)((const char *)%s + sizeof(dx_hdr) + ((%s >> 62) & 1) * sizeof(void *));", b, t)
}

// forwardKey is the canonical key of the forwarding tables over a box
// that holds a value of the interface inner: one id per inner interface,
// so that a conversion finds, in a chain of them, the one that holds
// the interface it wants (convertFn).
func forwardKey(inner *types.Named) string {
	return ifaceKey + "(" + types.KeyString(inner) + ")"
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
	fmt.Fprintf(&g.funcs, "static inline %s %s(%s const *v) {\n\tdx_hdr *b_ = v->box; uint64_t t_ = v->vt->tid;\n\t%s\n\treturn %s;\n}\n\n",
		ot, name, ic, g.findThrough("b_", "t_", id, g.optNone(opt)), g.optSome(opt, "(("+box+" *)b_)->val"))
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
	var inst *fnInst
	if g.fn != nil {
		inst = g.fn.inst
	}
	return fmt.Sprintf("%s(&%s)", g.anyDowncastFn(iface, g.subst(t), g.sitePkg(inst)), v)
}

// sitePkg is the package whose code an as? in the function inst is:
// the function's, an instance of a generic one included.
func (g *Gen) sitePkg(inst *fnInst) *types.Package {
	if inst != nil && inst.fn != nil {
		return inst.fn.Pkg
	}
	return g.pkg
}

// anyDowncastFn is downcastFn for a concrete T and ifaceDowncastFn for
// an interface, asked by code of the package pkg.
func (g *Gen) anyDowncastFn(iface *types.Named, t types.Type, pkg *types.Package) string {
	if j, ok := dynamicIfaceOf(t); ok {
		return g.ifaceDowncastFn(iface, j, pkg)
	}
	return g.downcastFn(iface, t)
}

// pkgID is the id a finder is told the asking package by: the hash of
// its path, as a type id is of a type's key, from a key no type has.
func (g *Gen) pkgID(pkg *types.Package) uint64 {
	path := ""
	if pkg != nil {
		path = pkg.Path
	}
	return g.typeID("#package(" + path + ")")
}

// hasFinders is whether the program has an x as? J for an interface J
// (checker.Info.DowncastIfaces): its method tables then have a finder,
// the slot after tid, and a program with none has tables as before,
// byte for byte.
func (g *Gen) hasFinders() bool { return len(g.info.DowncastIfaces) > 0 }

// finderFn is the finder of the tables of the concrete type t, or NULL
// when t implements none of the program's downcast interfaces: from an
// interface's type id, and the id of the package whose code asks, to
// t's table for that interface; NULL for one t does not implement. Its
// cases are the J of every x as? J in the program that t implements,
// so every unit that makes t's tables makes the same finder, whichever
// is linked. A t with a @secret field is found only by code of the one
// package as? t is allowed in (SPEC §3.8), its own: that case compares
// the package's id, and code of another package is answered NULL, so
// that its as? J is None, as its as? T would be refused.
func (g *Gen) finderFn(t types.Type) string {
	key := "fi:" + g.typeKey(t)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	js := make([]*types.Named, 0, len(g.info.DowncastIfaces))
	for j := range g.info.DowncastIfaces {
		js = append(js, j)
	}
	sort.Slice(js, func(a, b int) bool { return types.KeyString(js[a]) < types.KeyString(js[b]) })
	// The one package a @secret t may be read in, when t has one: its
	// own, provided every secret it holds is that package's.
	var own *types.Package
	if n, ok := t.(*types.Named); ok && n.Obj != nil {
		own = n.Obj.Pkg
	}
	if own != nil && checker.SecretDowncast(t, own) != "" {
		own = nil
	}
	type found struct {
		j    *types.Named
		only *types.Package // nil: any package
	}
	var cases []found
	for _, j := range js {
		if g.info.Implements == nil || !g.info.Implements(t, j) {
			continue
		}
		secret := false
		for p := range g.info.DowncastIfaces[j] {
			if checker.SecretDowncast(t, p) != "" {
				secret = true
			}
		}
		switch {
		case !secret:
			cases = append(cases, found{j, nil})
		case own != nil && g.info.DowncastIfaces[j][own]:
			cases = append(cases, found{j, own})
		}
	}
	if len(cases) == 0 {
		g.helpers[key] = "NULL"
		return "NULL"
	}
	// Named before the tables are made: t's table for each J has this
	// finder too.
	name := g.uniqueName("dxi_" + g.mangle(t))
	g.helpers[key] = name
	fmt.Fprintf(&g.protos, "static const void *%s(uint64_t j, uint64_t pkg);\n", name)
	var lines []string
	for _, c := range cases {
		table := "&" + g.vtable(c.j, t)
		if c.only != nil {
			table = fmt.Sprintf("pkg == %s ? (const void *)%s : NULL", g.tidC(g.pkgID(c.only)), table)
		}
		lines = append(lines, fmt.Sprintf("\tcase %s: return %s;\n", g.tidC(g.typeID(types.KeyString(c.j))), table))
	}
	fmt.Fprintf(&g.funcs, "static const void *%s(uint64_t j, uint64_t pkg) {\n\t(void)pkg;\n\tswitch (j) {\n%s\t}\n\treturn NULL;\n}\n\n", name, strings.Join(lines, ""))
	return name
}

// ifaceDowncastFn is the C function both backends call for x as? J, J
// an interface (SPEC §3.1): through the forwarding boxes, a layer that
// holds a J gives it; at the value first given, its table's finder
// gives the type's table for J, or NULL. The J is a borrow, as as? T's
// T is: the box's bits with that table, which nothing counts, so a lent
// value gives a lent J and a kept J is a copy, counted as any copy of
// an interface value is.
func (g *Gen) ifaceDowncastFn(iface, j *types.Named, pkg *types.Package) string {
	pid := g.pkgID(pkg)
	key := fmt.Sprintf("dj:%s:%s:%x", g.typeKey(iface), g.typeKey(j), pid)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxdj_" + g.mangle(iface) + "_" + g.mangle(j))
	g.helpers[key] = name
	opt := g.optionType.Instantiate([]types.Type{j})
	ot, ic, jc := g.cType(opt), g.cType(iface), g.cType(j)
	fmt.Fprintf(&g.protos, "static inline %s %s(%s const *v);\n", ot, name, ic)
	fmt.Fprintf(&g.funcs, `static inline %s %s(%s const *v) {
	dx_hdr *b_ = v->box; const uint64_t *t_ = (const uint64_t *)v->vt;
	while (*t_ >> 63) {
		%s
		if (*t_ == %s) return %s;
		b_ = f_->box; t_ = f_->vt;
	}
	const void *(*find)(uint64_t, uint64_t) = ((const struct { uint64_t tid; const void *(*find)(uint64_t, uint64_t); } *)t_)->find;
	const void *vt_ = find ? find(%s, %s) : NULL;
	if (!vt_) return %s;
	return %s;
}

`, ot, name, ic, g.layerDecl("b_", "*t_"), g.tidC(g.forwardID(j)), g.optSome(opt, "*(const "+jc+" *)&f_->box"),
		g.tidC(g.typeID(types.KeyString(j))), g.tidC(pid), g.optNone(opt), g.optSome(opt, "("+jc+"){ b_, vt_ }"))
	return name
}

// downcast is x as? T on the LLVM backend: the C function the C backend
// calls, through a bridge, so that both read the table alike. The
// result borrows the box's value, as a borrowed call result does.
func (l *llGen) downcast(t types.Type, x ast.Expr) llVal {
	l.g.checkDowncastInstance(t, l.fn.inst)
	iface := l.g.subst(l.typeOf(x)).(*types.Named)
	t = l.g.subst(t)
	opt := l.g.optionType.Instantiate([]types.Type{t})
	key := "dc:" + l.g.typeKey(iface) + ":" + l.g.typeKey(t)
	pkg := l.g.sitePkg(l.fn.inst)
	if _, ok := dynamicIfaceOf(t); ok {
		// as? J tells the finder which package asks (finderFn).
		key += fmt.Sprintf(":%x", l.g.pkgID(pkg))
	}
	name, ok := l.bridges[key]
	if !ok {
		l.bridgeN++
		name = fmt.Sprintf("dxb_dc%d", l.bridgeN)
		l.bridges[key] = name
		fmt.Fprintf(&l.g.funcs, "void %s(%s *out, %s const *v) { *out = %s(v); }\n", name, l.g.cType(opt), l.g.cType(iface), l.g.anyDowncastFn(iface, t, pkg))
		l.declare(name, fmt.Sprintf("declare void @%s(ptr, ptr)", name))
	}
	v := l.expr(x, iface)
	out := l.allocaFor(opt, "dc")
	l.emit("call void @%s(ptr %s, ptr %s)", name, out, v.v)
	return llVal{t: opt, v: out, place: true}
}

// ifaceKey begins the canonical key of every forwarding table, the box
// of an interface value given where another interface is wanted
// (forwardKey). A forwarding box is the counted box of the interface it
// holds: its header and then the value, or, when that interface can
// cycle, a node of the collector's graph with a descriptor between them
// (#2042), which the walks read from the layer's id (nodeBit,
// layerDecl). No deox type's key begins with '#'.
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
	// A layer whose value can cycle is a node of the collector's graph
	// (#2042), laid out and ended as a candidate interface box is.
	node := g.canCycle(inner)
	var sb strings.Builder
	dropName := name + "_drop"
	if node {
		fmt.Fprintf(&sb, "static void %s(dx_hdr *h) { dx_cbox_zero(h); }\n", dropName)
	} else {
		fmt.Fprintf(&sb, "static void %s(dx_hdr *h) { %s *b = (%s *)h; %s dx_box_free(&b->hdr); }\n", dropName, box, box, g.dropStmt(inner, "b->val"))
	}
	entries := []string{g.tidC(g.forwardID(inner))}
	if g.hasFinders() {
		// No finder: as? J steps through a forwarding box to the value
		// it holds, whose table has one (ifaceDowncastFn).
		entries = append(entries, "NULL")
	}
	entries = append(entries, dropName)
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
		// What the wrapper drops after the call, a parameter iface keeps
		// that inner's method only borrows and the value an own method
		// took out of the box when inner's only borrows, waits in a
		// frame the panic handler reaches, as in the concrete tables.
		type waiting struct {
			t    types.Type
			name string // the frame's field
			init string // what it is set from
		}
		var params, args []string
		var waits []waiting
		for i, p := range m.Sig.Params {
			params = append(params, fmt.Sprintf("%s a%d", g.paramCType(p), i))
			arg := fmt.Sprintf("a%d", i)
			if i < len(im.Sig.Params) && p.Mode == ast.Own && im.Sig.Params[i].Mode != ast.Own && !isTrivial(g.subst(p.Type)) {
				waits = append(waits, waiting{g.subst(p.Type), arg, arg})
				arg = "f_." + arg
			}
			args = append(args, arg)
		}
		takes := m.Sig.Recv != nil && m.Sig.Recv.Mode == ast.Own
		innerTakes := im.Sig.Recv != nil && im.Sig.Recv.Mode == ast.Own
		fmt.Fprintf(&sb, "static %s %s(dx_hdr *h%s) { %s *b = (%s *)h; ", g.resultCType(m.Sig), wrapper, prefixComma(params), box, box)
		v := "b->val"
		if takes {
			// The value taken out, then the layer ended: freed at once,
			// or, a node (#2042), by the collection that holds it if it is
			// a root, never counted in (dx_box_raw), so not counted out.
			// Only the end differs; the call reads v_, never the box
			// (asm's and values' review: a node's branch read b->val after
			// its end, and dropped no v_ a borrowing method left).
			end := "dx_box_free"
			if node {
				end = "dx_box_dead_raw"
			}
			fmt.Fprintf(&sb, "%s v_ = b->val; %s(&b->hdr); ", innerC, end)
			v = "v_"
			if !innerTakes {
				// inner's method only borrows: the value given up is
				// dropped once it returns.
				waits = append(waits, waiting{inner, "self", "v_"})
				v = "f_.self"
			}
		} else if m.Sig.Recv != nil && m.Sig.Recv.Mode == ast.Mut {
			// The caller made this box its own (uniqueFn); the value it
			// holds is an interface value whose box copies may still
			// share, a clone of this box having copied it by its count:
			// it is made its own too before it is changed (#1497, step 3).
			fmt.Fprintf(&sb, "if (__builtin_expect(!dx_iface_alone(b->val.box), 0)) %s(&b->val); ", g.uniqueFn(inner))
		}
		call := fmt.Sprintf("%s.vt->%s(%s)", v, fieldC(m.Name), strings.Join(append([]string{v + ".box"}, args...), ", "))
		if len(waits) == 0 {
			if m.Sig.Result != nil {
				fmt.Fprintf(&sb, "return %s; }\n", call)
			} else {
				fmt.Fprintf(&sb, "%s; }\n", call)
			}
			entries = append(entries, wrapper)
			continue
		}
		frameT, unwind := wrapper+"_fr", wrapper+"_unwind"
		var fields, inits, drops, unwinds []string
		for _, w := range waits {
			fields = append(fields, fmt.Sprintf("%s %s;", g.cType(w.t), w.name))
			inits = append(inits, w.init)
			drops = append(drops, g.dropStmt(w.t, "f_."+w.name))
			unwinds = append(unwinds, g.dropStmt(w.t, "f->"+w.name))
		}
		fmt.Fprintf(&g.typeDefs, "struct %s { %s };\n", frameT, strings.Join(fields, " "))
		fmt.Fprintf(&g.protos, "static void %s(void *p);\n", unwind)
		fmt.Fprintf(&g.funcs, "static void %s(void *p) { struct %s *f = p; %s }\n", unwind, frameT, strings.Join(unwinds, " "))
		fmt.Fprintf(&sb, "struct %s f_ = { %s }; dx_pad pad_ = { %s, &f_, NULL }; DX_PAD_PUSH(&pad_); ", frameT, strings.Join(inits, ", "), unwind)
		if m.Sig.Result != nil {
			fmt.Fprintf(&sb, "%s r_ = %s; DX_PAD_POP(); %s return r_; }\n", g.resultCType(m.Sig), call, strings.Join(drops, " "))
		} else {
			fmt.Fprintf(&sb, "%s; DX_PAD_POP(); %s }\n", call, strings.Join(drops, " "))
		}
		entries = append(entries, wrapper)
	}
	if types.IsCopyable(inner) {
		cloneName := name + "_clone"
		fmt.Fprintf(&sb, "static dx_hdr *%s(dx_hdr *h) { %s *b = (%s *)h; %s *n = (%s *)dx_box_raw(sizeof *n);%s n->val = %s(&b->val); return &n->hdr; }\n", cloneName, box, box, box, box, g.descInit("n", inner), g.copyFn(inner))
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
	if g.cyclingIface(iface) {
		if node {
			// The layer itself, a node with a count of its own: its
			// descriptor traces the value it holds (#2042). Not traced
			// through: convertFn gives a layer's value out counted once
			// more, so one layer can have more than one holder.
			traceName, releaseName := name+"_trace", name+"_release"
			fmt.Fprintf(&sb, "static void %s(dx_hdr *h, void (*visit)(dx_hdr *, void *), void *ctx) { if (!(h->flags & DX_LENT)) visit(h, ctx); }\n", traceName)
			fmt.Fprintf(&sb, "static void %s(dx_hdr *h) { if (!(h->flags & DX_LENT)) dx_cbox_release(h); }\n", releaseName)
			entries = append(entries, traceName, releaseName)
		} else {
			entries = append(entries, "NULL", "NULL")
		}
	}
	fmt.Fprintf(&sb, "static const struct %s_vt %s = { %s };\n", ifaceC, name, strings.Join(entries, ", "))
	// findThrough reads such a box as a header and then the value: a
	// change to an interface box's layout breaks the build, not as?.
	if !g.nodeLayers() {
		fmt.Fprintf(&sb, "_Static_assert(offsetof(%s, val) == sizeof(dx_hdr), \"an interface box is a header and then its value (findThrough)\");\n\n", box)
	} else {
		// The walks read a layer's value where its id's nodeBit says
		// (layerDecl): the layout and the bit asserted to agree.
		n := 0
		if node {
			n = 1
		}
		fmt.Fprintf(&sb, "_Static_assert(offsetof(%s, val) == sizeof(dx_hdr) + %d * sizeof(void *), \"a forwarding layer's value where its id's node bit says (layerDecl)\");\n", box, n)
		fmt.Fprintf(&sb, "_Static_assert(((%s >> 62) & 1) == %d && (%s >> 63) == 1, \"a forwarding layer's id: the forward bit, and the node bit its layout's\");\n\n", g.tidC(g.forwardID(inner)), n, g.tidC(g.forwardID(inner)))
	}
	g.funcs.WriteString(sb.String())
	fmt.Fprintf(&g.protos, "static const struct %s_vt %s;\n", ifaceC, name)
}

// findThrough is C that looks for the type id want in the interface
// value whose box and table's id are box and tid, stepping through
// forwarding boxes to the value they hold, however many deep: what as?
// and cause() read is the box of the value first given, whatever
// interfaces it was passed on as. The wanted id is tested first, so a
// hit on a value never converted is one compare; a miss returns none.
// On a hit, box is the box that holds the value.
func (g *Gen) findThrough(box, tid, want, none string) string {
	return fmt.Sprintf("for (;;) { if (%s == %s) break; if (!(%s >> 63)) return %s; %s %s = f_->box; %s = *f_->vt; }",
		tid, want, tid, none, g.layerDecl(box, tid), box, tid)
}

// convertFn is the C function that converts an owned value of the
// interface from into the interface to (#1345). Through a chain of
// forwarding boxes, a layer that already holds a to value gives it,
// its box counted once more, not copied: the value given is dropped
// right after, so what the layer held keeps the one owner it had, a
// resource included (#1497); converting
// back and forth between interfaces does not nest a box per conversion,
// and a chain holds each interface once at most. Otherwise the value
// goes into a forwarding box of its own. An owned chain holds no lent
// layer: a lent value is copied into a box of its own before it is
// kept (forwardTable's clone copies the inner value), so the layer
// given here, counted once more, outlives no frame.
func (g *Gen) convertFn(to, from *types.Named) string {
	key := "cv:" + g.typeKey(to) + ":" + g.typeKey(from)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxcv_" + g.mangle(to) + "_" + g.mangle(from))
	g.helpers[key] = name
	toC, fromC := g.cType(to), g.cType(from)
	box, vt := g.boxName(from), g.vtable(to, from)
	fmt.Fprintf(&g.protos, "static %s %s(%s in);\n", toC, name, fromC)
	fmt.Fprintf(&g.funcs, `static %s %s(%s in) {
	dx_hdr *b_ = in.box; uint64_t t_ = in.vt->tid;
	while (t_ >> 63) {
		%s
		if (t_ == %s) { %s r_ = *(const %s *)&f_->box; dx_inc(r_.box); %s return r_; }
		b_ = f_->box; t_ = *f_->vt;
	}
	%s *n_ = (%s *)dx_box_raw(sizeof *n_);%s n_->val = in;
	return (%s){ &n_->hdr, &%s };
}

`, toC, name, fromC, g.layerDecl("b_", "t_"), g.tidC(g.forwardID(to)), toC, toC, g.dropStmt(from, "in"), box, box, g.descInit("n_", from), toC, vt)
	return name
}

// lendFn is convertFn for a value lent, not given: a layer that holds a
// to value gives its bits, a borrow like the value lent; otherwise the
// caller's box, a local of its frame, lends it (lendInto).
func (g *Gen) lendFn(to, from *types.Named) string {
	key := "lv:" + g.typeKey(to) + ":" + g.typeKey(from)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxlv_" + g.mangle(to) + "_" + g.mangle(from))
	g.helpers[key] = name
	toC, fromC := g.cType(to), g.cType(from)
	box, vt := g.boxName(from), g.vtable(to, from)
	fmt.Fprintf(&g.protos, "static %s %s(%s *bx, %s in);\n", toC, name, box, fromC)
	fmt.Fprintf(&g.funcs, `static %s %s(%s *bx, %s in) {
	dx_hdr *b_ = in.box; uint64_t t_ = in.vt->tid;
	while (t_ >> 63) {
		%s
		if (t_ == %s) return *(const %s *)&f_->box;
		b_ = f_->box; t_ = *f_->vt;
	}
	dx_hdr_init(&bx->hdr); bx->hdr.flags = DX_LENT; bx->val = in;
	return (%s){ &bx->hdr, &%s };
}

`, toC, name, box, fromC, g.layerDecl("b_", "t_"), g.tidC(g.forwardID(to)), toC, toC, vt)
	return name
}
