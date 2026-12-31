package checker

import (
	"fmt"
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// @nopanic (docs/effects.md): nothing the function reaches can panic.
// No check of SPEC §2.6 is turned off. What @noalloc refuses is refused
// (running out of memory is a panic), and so is every operation whose
// check the source does not prove: +, - and * on integers unless the
// result is a constant, a negation, a division, a remainder or a shift
// not in Info.SafeOps, a conversion that may not fit, an index not in
// Info.InBounds, a slice, a map read by key, a borrow through a ref mut
// handle, a send. Recursion is refused because the stack check it
// needs can panic, but for a function that calls itself under
// @bound(n), whose n frames the stack's bound counts. The backends
// emit what a @nopanic function reaches without a stack check
// (Info.NoPanicCalls), a generic one per instance.

// trap records an operation that may panic.
func (ef *effectFunc) trap(pos token.Pos, what, fix string) {
	ef.sources = append(ef.sources, effectSource{pos: pos, breaks: NoPanic | Realtime, what: what, fix: fix})
}

// traps walks a function's body for the checks that may fail.
func (e *effectsPass) traps(ef *effectFunc) {
	c := e.c
	walkChildren(ef.body(), func(n any) bool {
		switch x := n.(type) {
		case *ast.BinaryExpr:
			if c.info.OpCalls[x] == nil && c.info.Consts[x] == nil {
				e.arith(ef, x, x.Op, x.X, x.Y, c.info.Types[x.X])
			}
		case *ast.AssignStmt:
			op, ok := map[token.Kind]token.Kind{
				token.ADD_ASSIGN: token.ADD, token.SUB_ASSIGN: token.SUB, token.MUL_ASSIGN: token.MUL,
				token.QUO_ASSIGN: token.QUO, token.REM_ASSIGN: token.REM, token.SHL_ASSIGN: token.SHL, token.SHR_ASSIGN: token.SHR,
			}[x.Op]
			if !ok {
				break
			}
			if call := c.info.StrAppends[x]; call != nil {
				// s += t on a string is the call s.push(t).
				e.trapCall(ef, call)
				break
			}
			if repl := c.info.OpAssigns[x]; repl != nil {
				// v += w on a vector is v = v + w, whose operator
				// stands in no source of its own.
				if bin, isBin := repl.RHS.(*ast.BinaryExpr); isBin && c.info.OpCalls[bin] == nil {
					e.arith(ef, x, op, x.LHS, x.RHS, c.placeType(x.LHS))
				}
				break
			}
			e.arith(ef, x, op, x.LHS, x.RHS, c.placeType(x.LHS))
		case *ast.UnaryExpr:
			if x.Op == token.SUB && c.info.OpCalls[x] == nil && c.info.Consts[x] == nil {
				if b := intBasic(c.info.Types[x]); b != nil && !b.IsUnsigned() {
					t := c.info.Types[x]
					ef.trap(x.At, fmt.Sprintf("negates %s, which overflows on %s.min", operandText(x.X), t),
						fmt.Sprintf("write %s.wrapping_sub(0, %s)", t, operandText(x.X)))
				}
			}
		case *ast.CallExpr:
			e.trapCall(ef, x)
		case *ast.IndexExpr:
			e.trapIndex(ef, x)
		case *ast.SendStmt:
			ef.trap(x.At, "sends on a channel, which panics if it is closed", "send from a function that is not @nopanic")
		case *ast.SelectorExpr:
			if sel := c.info.Selections[x]; sel != nil && sel.Kind == SelField && sel.Derefs > 0 && isRefMut(sel.Recv) {
				ef.trap(x.At, fmt.Sprintf("reaches %s through a shared handle, whose borrow count panics on a conflict", exprString(x)),
					"pass the value to a mut parameter, and reach it there")
			}
		}
		return true
	})
}

// placeType is the type of an assignment's target, which Info.Types
// may not hold for a variable.
func (c *Checker) placeType(e ast.Expr) types.Type {
	if t := c.info.Types[e]; t != nil {
		return t
	}
	if id, ok := unparenExpr(e).(*ast.Ident); ok {
		if v, ok := c.info.Uses[id].(*types.Var); ok {
			return v.Type
		}
	}
	return nil
}

// isRefMut reports whether t is a ref mut handle.
func isRefMut(t types.Type) bool {
	r, ok := t.(*types.Ref)
	return ok && r.Mut
}

// operandText is an operand as an error shows it: a name or a literal,
// or what it is.
func operandText(e ast.Expr) string {
	switch x := unparenExpr(e).(type) {
	case *ast.Ident, *ast.SelectorExpr, *ast.BasicLit:
		return exprString(x)
	}
	return "the operand"
}

// arith records what an integer operator, or its assignment form, at n
// may trap on: an overflow of +, - or *, a division, a remainder or a
// shift the bounds pass did not prove (Info.SafeOps).
func (e *effectsPass) arith(ef *effectFunc, n ast.Node, op token.Kind, x, y ast.Expr, t types.Type) {
	b := intBasic(t)
	if b == nil {
		return
	}
	a, d := operandText(x), operandText(y)
	name := map[token.Kind]string{token.ADD: "add", token.SUB: "sub", token.MUL: "mul"}[op]
	switch op {
	case token.ADD, token.SUB, token.MUL:
		ef.trap(n.Pos(), fmt.Sprintf("computes %s %s %s, which may overflow", a, op, d),
			fmt.Sprintf("write %s.wrapping_%s(%s, %s), or %s.checked_%s(%s, %s) and say what happens on None", t, name, a, d, t, name, a, d))
	case token.QUO, token.REM:
		if e.c.info.SafeOps[n] {
			return
		}
		if op == token.QUO && !b.IsUnsigned() {
			ef.trap(n.Pos(), fmt.Sprintf("divides %s by %s, which traps when %s is zero, or -1 and %s is %s.min", a, d, d, a, t),
				fmt.Sprintf("write if %s < 1 { return } before it", d))
			return
		}
		ef.trap(n.Pos(), fmt.Sprintf("divides %s by %s, which traps when %s is zero", a, d, d),
			fmt.Sprintf("write if %s == 0 { return } before it", d))
	case token.SHL, token.SHR:
		if e.c.info.SafeOps[n] {
			return
		}
		w := intWidth(b)
		ef.trap(n.Pos(), fmt.Sprintf("shifts %s by %s, which traps unless %s is below %d", a, d, d, w),
			fmt.Sprintf("mask the count, %s %s (%s & %d), or test %s < %d before it", a, op, d, w-1, d, w))
	}
}

// trapCall records a conversion that may not fit, and a call of a
// generic function.
func (e *effectsPass) trapCall(ef *effectFunc, x *ast.CallExpr) {
	c := e.c
	ci := c.info.Calls[x]
	if ci == nil {
		return
	}
	if missing := c.info.CpuTests[x]; missing != 0 && ci.Fn != nil {
		names := CpuNames(missing)
		under := make([]string, len(names))
		for i, n := range names {
			under[i] = "cpu." + n + "()"
		}
		ef.trap(x.At, fmt.Sprintf("calls %s, which tests the CPU first and panics if it lacks %s", ci.Fn.Name(), strings.Join(names, " or ")),
			fmt.Sprintf("call it under if %s { }", strings.Join(under, " && ")))
	}
	switch ci.Kind {
	case CallConversion:
		if ci.Conv != "" || len(ci.Args) != 1 || c.info.Consts[ci.Args[0]] != nil {
			return
		}
		from, to := c.info.Types[ci.Args[0]], ci.ConvType
		if !convMayTrap(from, to) || c.info.SafeOps[x] {
			return
		}
		fix := fmt.Sprintf("write %s.truncate(%s) or %s.saturate(%s)", to, operandText(ci.Args[0]), to, operandText(ci.Args[0]))
		if fb, ok := types.Underlying(from).(*types.Basic); ok && fb.IsFloat() {
			fix = fmt.Sprintf("write %s.saturate(%s)", to, operandText(ci.Args[0]))
		}
		ef.trap(x.At, fmt.Sprintf("converts %s to %s, which traps when it does not fit", operandText(ci.Args[0]), to), fix)
	}
	if ci.Derefs > 0 && ci.Recv != nil && isRefMut(c.info.Types[ci.Recv]) {
		ef.trap(x.At, fmt.Sprintf("calls a method through the shared handle %s, whose borrow count panics on a conflict", exprString(ci.Recv)),
			"pass the value to a mut parameter, and call it there")
	}
}

// convMayTrap reports whether converting a value of from to to may
// trap (SPEC §11.11): an integer narrowed, a float made an integer, an
// integer made a rune.
func convMayTrap(from, to types.Type) bool {
	fb, ok1 := types.Underlying(from).(*types.Basic)
	tb, ok2 := types.Underlying(to).(*types.Basic)
	if !ok1 || !ok2 {
		return false
	}
	switch {
	case tb.IsFloat(), fb.Kind == types.Bool:
		return false
	case fb.IsFloat():
		return tb.IsInteger() || tb.Kind == types.Rune
	case tb.Kind == types.Rune:
		return fb.Kind != types.U8 && fb.Kind != types.Rune
	case !tb.IsInteger():
		return false
	}
	fw, tw := intWidth(fb), intWidth(tb)
	fs := fb.IsInteger() && !fb.IsUnsigned()
	if fb.Kind == types.Rune {
		fw, fs = 21, false // 0 to 0x10FFFF
	} else if !fb.IsInteger() {
		return false
	}
	ts := !tb.IsUnsigned()
	switch {
	case fs && ts, !fs && !ts:
		return tw < fw
	case !fs && ts:
		return tw <= fw
	}
	return true // signed to unsigned: a negative value
}

// trapIndex records an index the bounds pass did not prove, a slice,
// and a read of a map by key.
func (e *effectsPass) trapIndex(ef *effectFunc, x *ast.IndexExpr) {
	c := e.c
	if len(x.Index) != 1 {
		return
	}
	if _, isType := x.Index[0].(*ast.TypeExpr); isType {
		return
	}
	if c.info.OpCalls[x] != nil || c.info.IndexMuts[x] != nil {
		return // a call of index(), followed as a call
	}
	base := operandText(x.X)
	switch u := types.Underlying(c.info.Types[x.X]).(type) {
	case *types.Opaque:
		switch u.Name {
		case "Map":
			if c.info.MapStores[x] == nil {
				ef.trap(x.At, fmt.Sprintf("reads %s by key, which panics when the key is missing", base), fmt.Sprintf("write %s.get(k) and say what happens on None", base))
			}
			return
		case "List":
		default:
			return
		}
	case *types.Array, *types.Slice:
	case *types.Basic:
		if u.Kind != types.String && u.Kind != types.Bytes {
			return
		}
	default:
		return
	}
	if r, isRange := unparenExpr(x.Index[0]).(*ast.RangeExpr); isRange {
		if r.Lo != nil || r.Hi != nil {
			ef.trap(x.At, fmt.Sprintf("slices %s, and the bounds of a slice are checked", base), fmt.Sprintf("index %s in a loop over its range instead", base))
		}
		return
	}
	if c.info.InBounds[x] {
		return
	}
	i := operandText(x.Index[0])
	guard := fmt.Sprintf("%s >= %s.len()", i, base)
	if !isUnsigned(c.info.Types[x.Index[0]]) {
		// An int may be below zero as well as past the end.
		guard = fmt.Sprintf("%s < 0 || %s", i, guard)
	}
	ef.trap(x.At, fmt.Sprintf("indexes %s with %s, which the checker cannot prove in range", base, i),
		fmt.Sprintf("loop over 0..%s.len(), or write if %s { return } before it", base, guard))
}

// recursion refuses @nopanic to every function on a cycle of calls:
// each call that leads back to the caller is a source.
func (e *effectsPass) recursion(order []*effectFunc) {
	// Tarjan's strongly connected components over the package's edges.
	index := map[*effectFunc]int{}
	low := map[*effectFunc]int{}
	onStack := map[*effectFunc]bool{}
	comp := map[*effectFunc]int{}
	var stack []*effectFunc
	next, ncomp := 0, 0
	var visit func(ef *effectFunc)
	visit = func(ef *effectFunc) {
		index[ef], low[ef] = next, next
		next++
		stack = append(stack, ef)
		onStack[ef] = true
		for _, edge := range ef.edges {
			w := e.funcs[edge.fn]
			if w == nil {
				continue
			}
			if _, seen := index[w]; !seen {
				visit(w)
				low[ef] = min(low[ef], low[w])
			} else if onStack[w] {
				low[ef] = min(low[ef], index[w])
			}
		}
		if low[ef] == index[ef] {
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				onStack[w] = false
				comp[w] = ncomp
				if w == ef {
					break
				}
			}
			ncomp++
		}
	}
	for _, ef := range order {
		if _, seen := index[ef]; !seen {
			visit(ef)
		}
	}
	for _, ef := range order {
		for _, edge := range ef.edges {
			w := e.funcs[edge.fn]
			if w == nil || comp[w] != comp[ef] {
				continue
			}
			if w == ef {
				if _, ok := Bound(e.c.info, ef.fd.decl.Attrs); ok && ef.lit == nil {
					// @bound(n): n frames at most, which the
					// stack's bound counts (cgen/nopanic.go).
					continue
				}
				ef.trap(edge.pos, "calls itself, and recursion needs a stack check, which can panic", "bound its depth with @bound(n), or write the recursion as a loop")
				continue
			}
			what := fmt.Sprintf("%s, which calls %s back", fmt.Sprintf(edge.verb, e.name(w.fd.obj)), e.name(ef.fd.obj))
			ef.trap(edge.pos, what+", and recursion needs a stack check, which can panic", "write the recursion as a loop, or as one function that calls itself under @bound(n)")
		}
	}
}

// noPanicReach records in Info.NoPanicCalls each function with a body
// that a @nopanic function of the package reaches, with what it calls:
// the backends emit them without a stack check, and bound their stack.
func (e *effectsPass) noPanicReach(order []*effectFunc) {
	var queue []*effectFunc
	seen := map[*effectFunc]bool{}
	for _, ef := range order {
		if DeclaredEffects(ef.fd.decl.Attrs)&NoPanic != 0 && ef.keeps&NoPanic != 0 {
			seen[ef] = true
			queue = append(queue, ef)
		}
	}
	for len(queue) > 0 {
		ef := queue[0]
		queue = queue[1:]
		callees := []*types.Func{}
		have := map[*types.Func]bool{}
		for _, edge := range ef.edges {
			if !have[edge.fn] {
				have[edge.fn] = true
				callees = append(callees, edge.fn)
			}
			if w := e.funcs[edge.fn]; w != nil && !seen[w] {
				seen[w] = true
				queue = append(queue, w)
			}
		}
		for _, fn := range ef.outside {
			if !have[fn] {
				have[fn] = true
				callees = append(callees, fn)
			}
		}
		e.c.info.NoPanicCalls[ef.fd.obj] = callees
	}
	e.boundReach(seen)
}

// boundReach adds to the reach the type's own method that an instance
// of a @nopanic generic function calls through a bound (#2418). Each
// is called directly, per instance, and was emitted as an ordinary
// function, entered at its stack check, which can panic: CheckedReach
// stopped the build at one that was not a leaf, and the instance's
// bound did not count it. The method joins the generic's callees, of
// every instance alike, so that the bound takes the largest of them,
// and the set, with what it calls in its turn. A generic call in the
// body is followed with its type arguments made of the caller's. The
// method of a type of another package joins only when that package
// put it in the set already: its calls are that package's to read.
func (e *effectsPass) boundReach(seen map[*effectFunc]bool) {
	done := map[string]bool{}
	joined := false
	var resolve func(fn *types.Func, binds map[*types.TypeParam]types.Type)
	resolve = func(fn *types.Func, binds map[*types.TypeParam]types.Type) {
		if fn == nil || fn.Decl == nil || fn.Decl.Body == nil {
			return
		}
		if _, inSet := e.c.info.NoPanicCalls[fn]; !inSet {
			return
		}
		key := fmt.Sprintf("%p", fn) + bindsKey(binds)
		if done[key] {
			return
		}
		done[key] = true
		walkChildren(fn.Decl.Body, func(n any) bool {
			x, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			ci := e.c.info.Calls[x]
			if ci == nil {
				return true
			}
			if m := e.boundMethod(x, ci, binds); m != nil && e.joinReach(fn, m, seen) {
				joined = true
			}
			if ci.Fn != nil {
				sub := e.recvBinds(ci, binds)
				for tp, t := range ci.Binds {
					sub[tp] = types.Subst(t, binds)
				}
				if len(sub) > 0 {
					resolve(ci.Fn, sub)
				}
			}
			return true
		})
	}
	// Until a pass joins nothing: a method that joins may bring into the
	// set, through its own calls, a generic whose instantiation an
	// earlier pass met while it was outside and passed by (rename's
	// review). A resolved instance is not walked again (done). It ends:
	// a pass repeats only when joinReach added a method to a function's
	// callees that was not there, and both are drawn from the program's
	// finite functions, so the pairs run out.
	for pass := true; pass; {
		joined = false
		for _, g := range e.generic {
			binds := e.recvBinds(g.ci, nil)
			for tp, t := range g.ci.Binds {
				binds[tp] = t
			}
			resolve(g.ci.Fn, binds)
		}
		pass = joined
	}
}

// recvBinds is what a method call's receiver binds: the type arguments
// of a generic type's value, Holder[Counter] for h.go_(), to its
// declaration's type parameters, which the method's body names, made of
// binds where they are the caller's own. Empty for any other call.
func (e *effectsPass) recvBinds(ci *CallInfo, binds map[*types.TypeParam]types.Type) map[*types.TypeParam]types.Type {
	out := map[*types.TypeParam]types.Type{}
	if ci.Kind != CallMethod || ci.Recv == nil {
		return out
	}
	t := e.c.info.Types[ci.Recv]
	for {
		if r, ok := t.(*types.Ref); ok {
			t = r.Elem
			continue
		}
		break
	}
	n, ok := t.(*types.Named)
	if !ok {
		return out
	}
	for i, tp := range n.Origin().TypeParams {
		if i < len(n.Args) {
			out[tp] = types.Subst(n.Args[i], binds)
		}
	}
	return out
}

// boundMethod is the type's own method a call through a type
// parameter's bound reaches under binds, or nil.
func (e *effectsPass) boundMethod(x *ast.CallExpr, ci *CallInfo, binds map[*types.TypeParam]types.Type) *types.Func {
	var recv types.Type
	var name string
	switch {
	case ci.Static != nil:
		recv, name = ci.Static.Of, ci.Static.Name
	case ci.Dynamic && ci.Recv != nil:
		recv = e.c.info.Types[ci.Recv]
		if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
			name = sel.Sel
		}
	default:
		return nil
	}
	for {
		if r, ok := recv.(*types.Ref); ok {
			recv = r.Elem
			continue
		}
		break
	}
	if _, onParam := recv.(*types.TypeParam); !onParam || name == "" {
		return nil
	}
	t := types.Subst(recv, binds)
	for {
		if r, ok := t.(*types.Ref); ok {
			t = r.Elem
			continue
		}
		break
	}
	n, ok := t.(*types.Named)
	if !ok {
		return nil
	}
	return n.Method(name)
}

// joinReach makes m one of fn's callees in the set and, for a method of
// this package, a member with its own callees. It reports whether it
// added anything.
func (e *effectsPass) joinReach(fn, m *types.Func, seen map[*effectFunc]bool) bool {
	if m.Decl == nil || m.Decl.Body == nil {
		return false
	}
	callees := e.c.info.NoPanicCalls[fn]
	for _, c := range callees {
		if c == m {
			return false
		}
	}
	w := e.funcs[m]
	if _, inSet := e.c.info.NoPanicCalls[m]; !inSet && w == nil {
		return false // another package's, not in its set
	}
	e.c.info.NoPanicCalls[fn] = append(callees, m)
	if w == nil || seen[w] {
		return true
	}
	seen[w] = true
	queue := []*effectFunc{w}
	for len(queue) > 0 {
		ef := queue[0]
		queue = queue[1:]
		var cs []*types.Func
		have := map[*types.Func]bool{}
		for _, edge := range ef.edges {
			if !have[edge.fn] {
				have[edge.fn] = true
				cs = append(cs, edge.fn)
			}
			if v := e.funcs[edge.fn]; v != nil && !seen[v] {
				seen[v] = true
				queue = append(queue, v)
			}
		}
		for _, f := range ef.outside {
			if !have[f] {
				have[f] = true
				cs = append(cs, f)
			}
		}
		e.c.info.NoPanicCalls[ef.fd.obj] = cs
	}
	return true
}

// bindsKey names binds in a fixed order, for a set of instances.
func bindsKey(binds map[*types.TypeParam]types.Type) string {
	keys := make([]string, 0, len(binds))
	for tp, t := range binds {
		keys = append(keys, fmt.Sprintf("%p=%s", tp, t))
	}
	sort.Strings(keys)
	return "[" + strings.Join(keys, ",") + "]"
}
