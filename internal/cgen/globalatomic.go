package cgen

import (
	"fmt"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// A package-level let mut is the one place two tasks reach the same
// memory with no ordering edge between them (SPEC §11.18, #2189): each
// machine word of it is read and written with a relaxed atomic, so
// that nothing is undefined for the C compiler, which would otherwise
// keep it in a register across a loop that waits on another task's
// store. The variable's own reads and writes go through dx_gload and
// dx_gstore (deox_core.h), at the scalar where the place names one,
// p.x or a[i], so that a field or an element is one access and not a
// copy of the whole. A lend, &v for a mut parameter or a mut receiver,
// stays a plain pointer for the call: what the callee does through it
// is not atomic, and another task's store meanwhile is a data race in
// the C sense, as SPEC says.

// sharedGlobal is the package-level let mut the place e is rooted at,
// through fields and the elements of fixed arrays, or nil.
func (g *Gen) sharedGlobal(e ast.Expr) *types.Var {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return g.sharedGlobal(x.X)
	case *ast.Ident:
		// A local has no declaration among the package's values, so
		// mutGlobal is nil for it, whichever backend asks.
		v, ok := g.info.Uses[x].(*types.Var)
		if !ok || v == nil {
			return nil
		}
		return g.mutGlobal(v)
	case *ast.SelectorExpr:
		sel := g.info.Selections[x]
		if sel == nil {
			return nil
		}
		switch sel.Kind {
		case checker.SelPkgMember:
			v, ok := sel.Obj.(*types.Var)
			if !ok {
				return nil
			}
			return g.mutGlobal(v)
		case checker.SelField:
			if sel.Bits != nil || sel.Raw || sel.Derefs > 0 {
				return nil
			}
			return g.sharedGlobal(x.X)
		}
	case *ast.IndexExpr:
		if len(x.Index) != 1 || g.info.IndexMuts[x] != nil || g.info.OpCalls[x] != nil || g.info.MapStores[x] != nil {
			return nil
		}
		if _, isRange := x.Index[0].(*ast.RangeExpr); isRange {
			return nil
		}
		if _, isArray := types.Underlying(g.typeOf(x.X)).(*types.Array); !isArray {
			return nil
		}
		return g.sharedGlobal(x.X)
	}
	return nil
}

// mutGlobal is v when it is a package-level let mut the program
// writes, nil otherwise.
func (g *Gen) mutGlobal(v *types.Var) *types.Var {
	vd := g.valueDecl(v)
	if vd == nil || !vd.Mutable {
		return nil
	}
	if g.globalVar(v) == nil {
		return nil
	}
	return v
}

// sharedRead is the read of the place e, rooted at a package-level let
// mut, a word at a time.
func (g *Gen) sharedRead(e ast.Expr) string {
	t := g.subst(g.typeOf(e))
	return "DX_GLOAD(" + g.cType(t) + ", " + g.genPlace(e) + ")"
}

// sharedLayout is t's size and the chunk each of its words moves in:
// its alignment, capped at a pointer's size (deox_core.h's dx_gload).
func (l *llGen) sharedLayout(t types.Type) (size, chunk int64) {
	var align int64
	if l.isScalar(t) {
		size, align = l.scalarLayout(t)
	} else {
		lo := l.layoutOf(t)
		size, align = lo.size, lo.align
	}
	word := int64(l.g.info.Target.PointerBits() / 8)
	chunk = align
	if chunk > word {
		chunk = word
	}
	if chunk < 1 {
		chunk = 1
	}
	return size, chunk
}

// sharedCopy copies size bytes from src to dst a chunk at a time, the
// reads atomic when load is set (from the variable) and the writes
// otherwise (to it): unrolled for a few chunks, a loop for an array.
func (l *llGen) sharedCopy(dst, src string, size, chunk int64, load bool) {
	it := fmt.Sprintf("i%d", chunk*8)
	n := size / chunk
	one := func(s, d string) {
		w := l.tmp()
		if load {
			l.emit("%s = load atomic %s, ptr %s monotonic, align %d", w, it, s, chunk)
			l.emit("store %s %s, ptr %s, align %d", it, w, d, chunk)
		} else {
			l.emit("%s = load %s, ptr %s, align %d", w, it, s, chunk)
			l.emit("store atomic %s %s, ptr %s monotonic, align %d", it, w, d, chunk)
		}
	}
	if n <= 16 {
		for i := int64(0); i < n; i++ {
			one(l.gep(src, i*chunk), l.gep(dst, i*chunk))
		}
		return
	}
	idx := l.allocaPlain("i64", 8, "gi")
	l.emit("store i64 0, ptr %s", idx)
	loop, done := l.label("gcopy"), l.label("gcopied")
	l.emit("br label %%%s", loop)
	l.block(loop)
	i := l.tmp()
	l.emit("%s = load i64, ptr %s", i, idx)
	off := l.tmp()
	l.emit("%s = mul i64 %s, %d", off, i, chunk)
	s, d := l.tmp(), l.tmp()
	l.emit("%s = getelementptr inbounds i8, ptr %s, i64 %s", s, src, off)
	l.emit("%s = getelementptr inbounds i8, ptr %s, i64 %s", d, dst, off)
	one(s, d)
	next := l.tmp()
	l.emit("%s = add i64 %s, 1", next, i)
	l.emit("store i64 %s, ptr %s", next, idx)
	more := l.tmp()
	l.emit("%s = icmp ult i64 %s, %d", more, next, n)
	l.emit("br i1 %s, label %%%s, label %%%s", more, loop, done)
	l.block(done)
}

// sharedLoad reads the package-level let mut's place ptr, of type t, a
// word at a time (SPEC §11.18): one atomic load for a scalar of a word
// or less, a copy into a temporary otherwise.
func (l *llGen) sharedLoad(t types.Type, ptr string) llVal {
	size, chunk := l.sharedLayout(t)
	if l.isScalar(t) && size == chunk {
		v := l.tmp()
		l.emit("%s = load atomic %s, ptr %s monotonic, align %d", v, l.mem(t), ptr, chunk)
		if l.scalar(t) == "i1" {
			b := l.tmp()
			l.emit("%s = trunc i8 %s to i1", b, v)
			return llVal{t: t, v: b}
		}
		return llVal{t: t, v: v}
	}
	tmp := l.allocaFor(t, "gread")
	l.sharedCopy(tmp, ptr, size, chunk, true)
	return llVal{t: t, v: l.load(t, tmp)}
}

// sharedStore writes v, of type t, to the package-level let mut's place
// ptr, a word at a time.
func (l *llGen) sharedStore(t types.Type, ptr, v string) {
	size, chunk := l.sharedLayout(t)
	if l.isScalar(t) && size == chunk {
		if l.scalar(t) == "i1" {
			z := l.tmp()
			l.emit("%s = zext i1 %s to i8", z, v)
			v = z
		}
		l.emit("store atomic %s %s, ptr %s monotonic, align %d", l.mem(t), v, ptr, chunk)
		return
	}
	src := v
	if l.isScalar(t) {
		src = l.allocaFor(t, "gwrite")
		l.store(t, src, v)
	}
	l.sharedCopy(ptr, src, size, chunk, false)
}
