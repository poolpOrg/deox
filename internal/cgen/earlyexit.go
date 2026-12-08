package cgen

import (
	"reflect"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// mayLeave reports whether evaluating e may leave the statement it is in
// before e has a value: a ?, an `or` whose fallback returns, breaks or
// continues, or a return, break or continue in a block e holds. A
// closure's body is not looked into: it leaves the closure, not e. It
// may say yes where e cannot leave (a break of a loop inside e): that
// costs a flag, not a leak.
func mayLeave(e ast.Expr) bool {
	found := false
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		if found || !v.IsValid() {
			return
		}
		switch v.Kind() {
		case reflect.Interface, reflect.Pointer:
			if v.IsNil() {
				return
			}
			switch v.Interface().(type) {
			case *ast.FuncLit:
				return
			case *ast.TryExpr, *ast.ControlExpr, *ast.ReturnStmt, *ast.BreakStmt, *ast.ContinueStmt:
				found = true
				return
			}
			walk(v.Elem())
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				if v.Type().Field(i).IsExported() {
					walk(v.Field(i))
				}
			}
		case reflect.Slice:
			for i := 0; i < v.Len(); i++ {
				walk(v.Index(i))
			}
		}
	}
	walk(reflect.ValueOf(e))
	return found
}

// inOrderMoved is inOrder for operands some of which the value being
// built takes: an aggregate's elements, a variant's fields, the
// arguments of own parameters. movedT(i) is the type operand i is taken
// as (its C value is gen(i), coerced to it), or nil for one that is not
// taken. A moved operand is owned by nothing
// until the value is built, so an operand after it that leaves the
// statement early (mayLeave) would leave it undropped: `Ok((s, r?))`
// with r an Err leaked s. Such an operand is held in a temporary the
// statement drops on an early exit, under a flag that is cleared once
// every operand has been evaluated, where the value being built takes
// it: dropped once on either path.
func (g *Gen) inOrderMoved(exprs []ast.Expr, movedT func(i int) types.Type, gen func(i int) string) []string {
	order := writtenOrder(exprs)
	// Which operands are held is the LLVM backend's decision too, from
	// the same function.
	leaves := laterLeaves(exprs)
	var held []*cvar
	vals := make([]string, len(exprs))
	for k, i := range order {
		var after []ast.Expr
		for _, j := range order[k+1:] {
			after = append(after, exprs[j])
		}
		v := g.pin(gen(i), exprs[i], after...)
		if leaves[i] && exprs[i] != nil {
			if t := movedT(i); t != nil && !isTrivial(t) && !isUnit(t) && !isNever(t) && v != "" {
				name := g.tmp("mv")
				flag := name + "_l"
				g.w("%s %s = %s; _Bool %s = 1;", g.cType(t), name, v, flag)
				cv := &cvar{name: name, typ: t, owned: true, cond: flag}
				g.fn.temps = append(g.fn.temps, cv)
				held = append(held, cv)
				v = name
			}
		}
		vals[i] = v
	}
	for _, cv := range held {
		g.release(cv)
	}
	return vals
}

// release clears the flag of cv, a temporary held for the early exits of
// the operands after it, and takes it off the statement's temporaries:
// those exits are behind, and the value being built has taken what it
// holds; nothing after needs to see it (an `or` that moves its
// temporaries to slots before its test, say).
func (g *Gen) release(cv *cvar) {
	g.w("%s = 0;", cv.cond)
	for i, t := range g.fn.temps {
		if t == cv {
			g.fn.temps = append(g.fn.temps[:i:i], g.fn.temps[i+1:]...)
			return
		}
	}
}

// laterLeaves says, for each of exprs, whether an operand written after
// it may leave the statement early (mayLeave).
func laterLeaves(exprs []ast.Expr) []bool {
	order := writtenOrder(exprs)
	leaves := make([]bool, len(exprs))
	later := false
	for k := len(order) - 1; k >= 0; k-- {
		leaves[order[k]] = later
		if e := exprs[order[k]]; e != nil && mayLeave(e) {
			later = true
		}
	}
	return leaves
}

// holdingStore is storeValue of an operand into a value being built,
// whose consumption is held when on (inOrderMoved's reason, for the
// LLVM backend).
func (l *llGen) holdingStore(on bool, t types.Type, dst string, v llVal, e ast.Expr) {
	// A value boxed into an interface is taken by the box first: only
	// the box is held, which drops what it took (once, not twice).
	v = l.coerceTo(v, t, e)
	saved := l.fn.holdOn
	l.fn.holdOn = on
	l.storeValue(t, dst, v, e)
	l.fn.holdOn = saved
}

// consumeHeld is consume of an argument an own parameter takes, held
// when an argument after it may leave early (holdArg).
func (l *llGen) consumeHeld(v llVal, e ast.Expr) llVal {
	saved := l.fn.holdOn
	l.fn.holdOn = l.fn.holdArg
	v = l.consume(v, e)
	l.fn.holdOn = saved
	return v
}

// hold keeps v, just taken into a value being built, on the statement's
// temporaries under a flag set now: an early exit before the value is
// built drops it, once.
func (l *llGen) hold(v llVal) {
	ptr := v.v
	if l.isScalar(v.t) {
		ptr = l.allocaFor(v.t, "held")
		l.store(v.t, ptr, v.v)
	}
	flag := l.allocaPlain("i8", 1, "heldf")
	l.emit("store i8 1, ptr %s", flag)
	t := &llTemp{ptr: ptr, t: v.t, live: true, cond: flag, adopted: true}
	l.fn.temps = append(l.fn.temps, t)
	l.fn.holds = append(l.fn.holds, t)
}

// releaseHolds clears the flags held since mark, the value being built
// now taking what they held, and takes their temporaries off the list.
func (l *llGen) releaseHolds(mark int) {
	for _, h := range l.fn.holds[mark:] {
		// Its flag now, which a path may have renamed (pathTemps).
		l.emit("store i8 0, ptr %s", h.cond)
		for i, t := range l.fn.temps {
			if t == h {
				l.fn.temps = append(l.fn.temps[:i:i], l.fn.temps[i+1:]...)
				break
			}
		}
	}
	l.fn.holds = l.fn.holds[:mark]
}
