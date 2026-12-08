package cgen

import (
	"fmt"
	"hash/fnv"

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
	fmt.Fprintf(&g.funcs, "static inline %s %s(%s const *v) {\n\tif (v->vt->tid != %s) return %s;\n\treturn %s;\n}\n\n",
		ot, name, ic, id, g.optNone(opt), g.optSome(opt, "(("+box+" *)v->box)->val"))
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
