package checker

import (
	"fmt"
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Checked effects (docs/effects.md): a promise, written as an attribute
// on a function, that holds for the function and for everything it
// reaches. Four are checked: @noblock, nothing reached parks the task;
// @noalloc, nothing reached allocates or releases heap memory, the
// compiler's own allocations included; @nopanic, nothing reached can
// panic (nopanic.go); and @realtime, all three, with no count moved,
// no lock taken and no system call made, atomics allowed. Within a package
// each effect is inferred over the call graph, so that only the
// functions that promise it are held to it; across packages only what
// is written counts, and a builtin or a C function keeps an effect only
// when its declaration says so.

// Effect is a set of effects a function keeps.
type Effect uint8

const (
	// NoBlock says that nothing the function reaches parks the task.
	NoBlock Effect = 1 << iota
	// NoAlloc says that nothing the function reaches allocates or
	// releases heap memory.
	NoAlloc
	// NoPanic says that nothing the function reaches can panic: every
	// check in its reach is proven, it recurses nowhere, and it keeps
	// NoAlloc, since running out of memory is a panic.
	NoPanic
	// Realtime says that the function keeps the three others, and that
	// nothing it reaches moves a count (a copy() of a counted value; a
	// release is refused by NoAlloc), takes a lock (a select with a
	// `_` arm; Mutex's builtins are not declared @realtime) or makes
	// a system call (no builtin is declared @realtime that makes one).
	Realtime
)

// checked are the effects the pass checks, with their attributes, in
// the order an error reports them.
var checked = []struct {
	eff  Effect
	attr string
}{
	{NoBlock, "noblock"},
	{NoAlloc, "noalloc"},
	{NoPanic, "nopanic"},
	{Realtime, "realtime"},
}

// allChecked is every effect of checked.
const allChecked = NoBlock | NoAlloc | NoPanic | Realtime

// effectAttrs are the attributes of docs/effects.md, with the step of
// the sketch that checks each; 0 for one checked now.
var effectAttrs = map[string]int{
	"noblock":  0,
	"noalloc":  0,
	"nopanic":  0,
	"realtime": 0,
}

// DeclaredEffects is what a declaration's attributes promise, which
// the sanitizer of `deox test -effects` holds the function to at run
// time: @nopanic promises @noalloc too, and @realtime all three.
func DeclaredEffects(attrs []*ast.Attr) Effect {
	var e Effect
	for _, ce := range checked {
		if hasAttr(attrs, ce.attr) {
			e |= ce.eff
		}
	}
	if e&Realtime != 0 {
		e |= NoBlock | NoPanic
	}
	if e&NoPanic != 0 {
		e |= NoAlloc
	}
	return e
}

// effectSource is one operation that breaks an effect, where it is
// written: which effects it breaks, what it does, and what to write
// instead.
type effectSource struct {
	pos    token.Pos
	breaks Effect
	what   string
	fix    string
	// release marks the release of a value the function owns, or a
	// drop whose code is not known (opaqueDrop), which an error names
	// only when nothing the function does itself breaks the effect.
	release bool
}

// effectEdge is a call of another function of the package, with the
// call's position and how it comes about (verb, with %s for the
// callee), for the chain an error names.
type effectEdge struct {
	pos  token.Pos
	fn   *types.Func
	verb string
}

// effectFunc is what the pass knows of one function of the package.
type effectFunc struct {
	fd *funcDecl
	// lit is the closure this is, when it is one: its own reach, which
	// a value passed for a bounded fn parameter is held to (step 6).
	// fd is then the function it is written in.
	lit   *ast.FuncLit
	edges []effectEdge
	// outside are the functions with a body of other packages it calls.
	outside []*types.Func
	sources []effectSource
	keeps   Effect
}

type effectsPass struct {
	c     *Checker
	p     *pkg
	funcs map[*types.Func]*effectFunc
	drops map[types.Type][]*types.Func
	// closures are the package's closures, inferred as functions are;
	// insts and convs the instances and the conversions to interfaces
	// to check once the effects are known (fneffects.go).
	closures map[*ast.FuncLit]*effectFunc
	insts    []instantiation
	// generic, every call of a generic function with its type
	// arguments: noPanicReach resolves the bound calls of the
	// @nopanic ones to the type's own methods (#2418).
	generic []instantiation
	convs   []conversion
}

// body is what the function or the closure runs, as walkChildren
// takes it: a node whose children are what runs. A => closure's
// expression is wrapped, since walkChildren visits below the node it is
// given and not the node itself: `fn(i: int) -> int => xs[i]` would
// otherwise hide its index (#1650).
func (ef *effectFunc) body() any {
	if ef.lit != nil {
		if ef.lit.Body != nil {
			return ef.lit.Body
		}
		return &struct{ X ast.Expr }{ef.lit.Expr}
	}
	return ef.fd.decl.Body
}

// fileOf is the file the function or the closure is written in.
func (ef *effectFunc) fileOf() string { return ef.fd.file }

// checkEffects infers the effects of the package's functions once their
// bodies are checked, records them in Info.Effects, and refuses each
// function whose attributes promise what its reach does not keep.
func (c *Checker) checkEffects(p *pkg) {
	e := &effectsPass{c: c, p: p, funcs: map[*types.Func]*effectFunc{}, drops: map[types.Type][]*types.Func{}, closures: map[*ast.FuncLit]*effectFunc{}}
	e.learnEffectBounds()
	var order []*effectFunc
	for _, fd := range append(append([]*funcDecl{}, p.funcs...), p.defaults...) {
		if fd.obj == nil || fd.decl == nil {
			continue
		}
		c.file = fd.file
		c.info.FuncFiles[fd.obj] = fd.file
		c.checkEffectAttrs(fd.decl.Attrs)
		if fd.decl.Body == nil {
			// A builtin, a C function: its declaration is trusted.
			c.info.Effects[fd.obj] |= DeclaredEffects(fd.decl.Attrs)
			continue
		}
		ef := &effectFunc{fd: fd, keeps: allChecked}
		e.funcs[fd.obj] = ef
		order = append(order, ef)
		withWhere(fd.obj, func() {
			e.collect(ef)
			e.traps(ef)
		})
	}
	e.recursion(order)
	all := append([]*effectFunc{}, order...)
	for _, cl := range e.closures {
		all = append(all, cl)
	}
	// The greatest fixed point: every function keeps every effect until
	// one of its own operations or one of its callees shows it does
	// not, so that functions that call each other keep it together.
	for changed := true; changed; {
		changed = false
		for _, ef := range all {
			keeps := ef.keeps
			for _, src := range ef.sources {
				keeps &^= src.breaks
			}
			for _, edge := range ef.edges {
				if callee := e.funcs[edge.fn]; callee != nil {
					keeps &= callee.keeps
				}
			}
			if keeps != ef.keeps {
				ef.keeps = keeps
				changed = true
			}
		}
	}
	for _, ef := range order {
		c.info.Effects[ef.fd.obj] |= ef.keeps
		for _, ce := range checked {
			if hasAttr(ef.fd.decl.Attrs, ce.attr) && ef.keeps&ce.eff == 0 {
				e.report(ef, ce.eff, ce.attr)
			} else if _, js := c.info.JSExports[ef.fd.obj]; js && ce.eff == NoBlock && ef.keeps&NoBlock == 0 {
				// JavaScript calls an export on its own stack, which no
				// task's park can save: it is held to @noblock as if
				// it were written (docs/js.md).
				e.report(ef, ce.eff, ce.attr)
			}
		}
	}
	e.instances()
	e.conversions()
	e.fnPtrConversions()
	e.noPanicReach(order)
	for _, ef := range order {
		c.info.EffectSteps[ef.fd.obj] = ef.steps()
	}
}

// checkEffectAttrs checks the effect attributes written on a function
// or an interface method: the ones whose check is not built yet are
// refused, so that no program relies on a promise nothing holds it to.
func (c *Checker) checkEffectAttrs(attrs []*ast.Attr) {
	for _, a := range attrs {
		step, ok := effectAttrs[a.Name]
		if !ok {
			continue
		}
		if len(a.Args) > 0 {
			c.chapterf(chapterEffects, a.At, "@%s takes nothing: remove the parentheses", a.Name)
		}
		if step > 0 {
			c.chapterf(chapterEffects, a.At, "@%s is not checked yet (docs/effects.md, step %d): remove it until it is", a.Name, step)
		}
	}
}

// add records an operation that breaks the effects in breaks; what
// breaks @noalloc breaks @nopanic too, and what breaks any breaks
// @realtime.
func (ef *effectFunc) add(pos token.Pos, breaks Effect, what, fix string) {
	if breaks&NoAlloc != 0 {
		breaks |= NoPanic
	}
	if breaks != 0 {
		breaks |= Realtime
	}
	ef.sources = append(ef.sources, effectSource{pos: pos, breaks: breaks, what: what, fix: fix})
}

// release records the release of a value that may free heap memory,
// which breaks @noalloc, @nopanic and @realtime.
func (ef *effectFunc) release(pos token.Pos, what, fix string) {
	ef.sources = append(ef.sources, effectSource{pos: pos, breaks: NoAlloc | NoPanic | Realtime, what: what, fix: fix, release: true})
}

// handsOver reports whether argument i of the call is given to an own
// parameter of plain fn type, or a named type over one (#2153), of a
// function written in deox: the callee owns the function value from
// there. A builtin and a C function have
// no body that shows they do not call it at once, and a parameter of a
// type parameter's type is checked against its bound.
func handsOver(ci *CallInfo, i int) bool {
	if ci.Fn == nil || ci.Fn.Builtin || ci.Fn.Extern != "" || ci.Sig == nil || i >= len(ci.Sig.Params) {
		return false
	}
	// The parameter as declared: one of type F is not a plain fn, and
	// the mode read from the body is the declaration's, learned
	// perhaps after this call was checked (modes.go).
	p := ci.Sig.Params[i]
	if d := ci.Fn.Sig; d != nil && i < len(d.Params) {
		p = d.Params[i]
	}
	if p.Mode != ast.Own {
		return false
	}
	_, ok := types.Underlying(p.Type).(*types.Signature)
	return ok
}

// collect walks a function's body for the calls it makes, the
// operations that park and the ones that allocate or free. A closure
// written in the body is part of its reach, whether or not the body
// calls it, but for one it hands over; what a spawn starts runs on
// another task and is not.
func (e *effectsPass) collect(ef *effectFunc) {
	c := e.c
	spawned := map[ast.Expr]bool{}
	// placed are the values the function moves somewhere, which it
	// does not drop: a temporary there is not one it releases. lent
	// are the arguments to borrowed parameters, which an interface
	// value borrows without a box.
	placed := map[ast.Expr]bool{}
	lent := map[ast.Expr]bool{}
	// handed are those of placed that leave the function whole: what
	// is returned, stored, sent, put in a field or an element, or
	// given to a parameter that keeps it. The subject of a ?, an or
	// and a match is placed and not handed: the part of it the
	// function does not take is dropped here.
	handed := map[ast.Expr]bool{}
	walkChildren(ef.body(), func(n any) bool {
		switch x := n.(type) {
		case *ast.LetStmt:
			placed[unparenExpr(x.Value)] = true
		case *ast.ReturnStmt:
			placed[unparenExpr(x.Value)] = true
			handed[unparenExpr(x.Value)] = true
		case *ast.ControlExpr:
			// `return v` where an expression goes, a match arm or an
			// or's fallback, hands v over as the statement does.
			if x.Kind == token.RETURN && x.Value != nil {
				placed[unparenExpr(x.Value)] = true
				handed[unparenExpr(x.Value)] = true
			}
		case *ast.AssignStmt:
			placed[unparenExpr(x.RHS)] = true
			handed[unparenExpr(x.RHS)] = true
		case *ast.SendStmt:
			placed[unparenExpr(x.Value)] = true
			handed[unparenExpr(x.Value)] = true
		case *ast.FieldInit:
			placed[unparenExpr(x.Value)] = true
			handed[unparenExpr(x.Value)] = true
		case *ast.TryExpr:
			placed[unparenExpr(x.X)] = true
		case *ast.OrExpr:
			placed[unparenExpr(x.X)] = true
			placed[unparenExpr(x.Fallback)] = true
		case *ast.TupleLit:
			for _, el := range x.Elems {
				placed[unparenExpr(el)] = true
				handed[unparenExpr(el)] = true
			}
		case *ast.ArrayLit:
			for _, el := range x.Elems {
				placed[unparenExpr(el)] = true
				handed[unparenExpr(el)] = true
			}
		case *ast.MatchExpr:
			placed[unparenExpr(x.Subject)] = true
		case *ast.FuncLit:
			placed[unparenExpr(x.Expr)] = true
			handed[unparenExpr(x.Expr)] = true
		case *ast.CallExpr:
			if ci := c.info.Calls[x]; ci != nil {
				for i, a := range ci.Args {
					if a == nil {
						continue
					}
					switch {
					case ci.Kind == CallVariant || ci.Sig == nil || i >= len(ci.Sig.Params):
						placed[unparenExpr(a)] = true
					case ci.Sig.Params[i].Mode == ast.Own:
						placed[unparenExpr(a)] = true
						handed[unparenExpr(a)] = true
					case ci.Sig.Params[i].Mode == ast.Borrow:
						lent[unparenExpr(a)] = true
					}
				}
			}
		}
		return true
	})
	if sig := ef.fd.obj.Sig; sig != nil && ef.lit == nil {
		for i, prm := range sig.Params {
			if prm.Mode == ast.Own && mayFree(prm.Type) && i < len(ef.fd.decl.Params) {
				ef.release(ef.fd.decl.Params[i].At, fmt.Sprintf("owns a %s in %s, and dropping it may free it", prm.Type, prm.Name), "borrow it instead")
			}
			if prm.Mode != ast.Own || i >= len(ef.fd.decl.Params) {
				continue
			}
			// An own parameter the body moves nowhere is the function's
			// at its end, which drops it as it does a local: its
			// destructor is a call the source does not show. One that
			// some path moves away is not counted here.
			if v := c.info.Defs[ef.fd.decl.Params[i]]; v != nil && !c.info.MovedParams[v] {
				ef.opaque(ef.fd.decl.Params[i].At, prm.Type)
				for _, d := range e.dropsOf(prm.Type) {
					e.callee(ef, ef.fd.decl.Params[i].At, d, fmt.Sprintf("drops a %s, which calls %%s", prm.Type))
				}
			}
		}
		// So is a receiver taken by own, but the destructor's, which is
		// the drop itself.
		if d := ef.fd.decl; sig.Recv != nil && sig.Recv.Mode == ast.Own && d.Receiver != nil && d.Name != "drop" {
			if v := c.info.Defs[d.Receiver]; v != nil && !c.info.MovedParams[v] {
				ef.opaque(d.Receiver.At, sig.Recv.Type)
				for _, dr := range e.dropsOf(sig.Recv.Type) {
					e.callee(ef, d.Receiver.At, dr, fmt.Sprintf("drops a %s, which calls %%s", sig.Recv.Type))
				}
			}
		}
	}
	// A closure written as the argument of an own parameter of fn type
	// is handed over: the function that takes it owns it from there,
	// and it is not this function's reach (docs/effects.md, "A closure
	// that is handed over"). What runs during the call is what the
	// callee does, which the call below adds: a callee that calls a
	// function value it owns keeps nothing, so one that keeps an
	// effect only stores it. std/js's run is a builtin, with no body
	// to say so, and is known to run what it is given as a task.
	detached := map[*ast.FuncLit]bool{}
	walkChildren(ef.body(), func(n any) bool {
		if fl, ok := n.(*ast.FuncLit); ok && detached[fl] {
			return false
		}
		if x, ok := n.(ast.Expr); ok && c.info.ValueCopies[x] && !c.info.ValueMoves[x] {
			// A value copied where it is taken (SPEC §2.1): the copy
			// nobody wrote moves a count as a written one did.
			if t := c.info.Types[x]; t != nil && mayFree(t) && !handlesOnly(t) {
				// A handle's copy moves a count that is never atomic, and
				// is allowed (docs/shared.md, Effects); its release is
				// the drop's, refused there.
				ef.sources = append(ef.sources, effectSource{pos: x.Pos(), breaks: Realtime,
					what: fmt.Sprintf("copies a %s, which moves a count", t), fix: "borrow it instead"})
			}
		}
		switch x := n.(type) {
		case *ast.CallExpr:
			if ci := c.info.Calls[x]; ci != nil && ci.Fn != nil {
				jsRun := ci.Fn.Pkg != nil && ci.Fn.Pkg.Path == "js" && ci.Fn.Recv == nil && ci.Fn.Name() == "run"
				for i, a := range ci.Args {
					fl, ok := unparenExpr(a).(*ast.FuncLit)
					if !ok || !(jsRun || handsOver(ci, i)) {
						continue
					}
					detached[fl] = true
					// Making it is this function's all the same.
					if cl := c.info.Closures[fl]; cl != nil && cl.Escapes && len(cl.Captures) > 0 {
						ef.add(fl.At, NoAlloc, "makes a closure that outlives the call, whose captures are boxed", "capture nothing, or pass a named function")
					}
				}
			}
			if !spawned[x] {
				e.call(ef, x)
			}
			if am := c.info.ArenaMakes[x]; am != nil {
				ef.add(x.At, NoAlloc, "makes a value in an arena, which may take a new chunk", "make it before the call and pass it in")
			}
			if t := c.info.Types[x]; t != nil && !placed[x] && !c.info.Borrowed[x] && !spawned[x] && mayFree(t) {
				ef.release(x.At, fmt.Sprintf("drops the %s the call returns, and releasing it may free it", t), "keep the result, return it, or call what borrows instead")
			}
		case *ast.UnaryExpr:
			if x.Op == token.LARROW {
				ef.add(x.At, NoBlock, "receives from a channel, and a receive may park the task", "receive in a select with a `_` arm")
			}
			e.opCall(ef, x)
		case *ast.BinaryExpr:
			e.compares(ef, x)
			if !e.opCall(ef, x) && x.Op == token.ADD && isStringType(c.info.Types[x]) && c.info.Consts[x] == nil {
				ef.add(x.At, NoAlloc, "concatenates strings, which allocates the result", "write into a buffer the caller gives, with copy_within or binary's put functions")
			}
		case *ast.AssignStmt:
			if repl := c.info.OpAssigns[x]; repl != nil {
				e.opCall(ef, repl.RHS)
			}
			if call := c.info.StrAppends[x]; call != nil {
				e.call(ef, call)
			}
			t := c.info.Types[x.LHS]
			ix, isIndex := unparenExpr(x.LHS).(*ast.IndexExpr)
			switch {
			case isIndex && c.info.MapStores[ix] != nil:
				ef.add(x.At, NoAlloc, "inserts into a map, which may grow its table", "insert outside the function")
			case t == nil:
			case x.Op == token.ADD_ASSIGN && isStringType(t):
				ef.add(x.At, NoAlloc, "appends to a string with +=, which may grow it", "reserve the room first, or write into a buffer the caller gives")
			case x.Op == token.ASSIGN && mayFree(t):
				ef.release(x.At, fmt.Sprintf("replaces a %s, and releasing the old one may free it", t), "change it in place, or swap it out to the caller")
			}
			// The old value a plain assignment replaces is dropped
			// there: a field, an element, a variable, and a map's entry
			// when the key is there already, which is not known here.
			// Its destructor is a call the source does not show, as at
			// the end of a scope, and an opaque one is not known.
			if t != nil && x.Op == token.ASSIGN {
				ef.opaque(x.At, t)
				for _, d := range e.dropsOf(t) {
					e.callee(ef, x.At, d, fmt.Sprintf("replaces a %s, and dropping the old one calls %%s", t))
				}
			}
		case *ast.SendStmt:
			ef.add(x.At, NoBlock, "sends on a channel, and a send may park the task", "send in a select with a `_` arm")
		case *ast.SelectStmt:
			hasDefault := false
			for _, cs := range x.Cases {
				hasDefault = hasDefault || cs.Default
			}
			if !hasDefault {
				ef.add(x.At, NoBlock, "selects with no `_` arm, which parks the task until an arm is ready", "add a `_ =>` arm")
			} else {
				ef.sources = append(ef.sources, effectSource{pos: x.At, breaks: Realtime,
					what: "selects on channels, which takes each one's lock", fix: "share the data through an atomic"})
			}
		case *ast.ForStmt:
			if it := c.info.Iters[x]; it != nil {
				switch {
				case it.Kind == IterChan:
					ef.add(x.At, NoBlock, "ranges over a channel, and each receive may park the task", "receive in a select with a `_` arm")
				case it.Kind == IterNext && it.NextFn != nil:
					e.callee(ef, x.Iter.Pos(), it.NextFn, "calls %s for each round")
				}
				if it.Kind == IterChan || it.Kind == IterNext {
					e.unboundedLoop(ef, x)
				}
			}
		case *ast.WhileStmt, *ast.LoopStmt:
			e.unboundedLoop(ef, x.(ast.Stmt))
		case *ast.RefExpr:
			ef.add(x.At, NoAlloc, "makes a ref, which allocates its box", "make it before the call and pass it in")
		case *ast.ChanExpr:
			ef.add(x.At, NoAlloc, "makes a channel, which allocates it", "make it before the call and pass it in")
		case *ast.FString:
			for _, part := range x.Parts {
				if part.X != nil {
					ef.add(x.At, NoAlloc, "formats an f-string, which allocates the string", "format outside the function")
					break
				}
			}
		case *ast.CmdLit:
			if x.Call != nil {
				break
			}
			ef.add(x.At, NoAlloc, "builds a command literal's Pipeline, which allocates its lists", "build it outside the function")
		case *ast.CollectionLit:
			if len(x.Elems) == 0 {
				break // empty, it allocates nothing until it grows
			}
			ef.add(x.At, NoAlloc, "builds a collection literal, which allocates", "build it outside the function")
		case *ast.TryExpr:
			if cv := c.info.Conversions[x]; cv != nil && cv.Kind == ConvBox {
				ef.add(x.At, NoAlloc, fmt.Sprintf("boxes the %s into an Error on ?, which allocates the box", cv.From), "return an error enum, which ? lifts without a box")
			}
		case *ast.OrExpr:
			if cv := c.info.Conversions[x]; cv != nil && cv.Kind == ConvBox {
				ef.add(x.At, NoAlloc, fmt.Sprintf("boxes the %s into an Error, which allocates the box", cv.From), "return an error enum, which is lifted without a box")
			}
		case *ast.FuncLit:
			if ci := c.info.Closures[x]; ci != nil && ci.Escapes && len(ci.Captures) > 0 {
				ef.add(x.At, NoAlloc, "makes a closure that outlives the call, whose captures are boxed", "pass it to a parameter that only calls it, or capture nothing")
			}
			if x != ef.lit && e.closures[x] == nil {
				// Its own reach, for a bounded fn parameter it is passed
				// to (fneffects.go).
				cl := &effectFunc{fd: ef.fd, lit: x, keeps: allChecked}
				e.closures[x] = cl
				e.collect(cl)
				e.traps(cl)
			}
		}
		if x, ok := n.(ast.Expr); ok && c.info.IfaceBoxes[x] != nil {
			if t := c.info.Types[x]; t != nil {
				e.convs = append(e.convs, conversion{ef: ef, at: x.Pos(), from: t, to: c.info.IfaceBoxes[x]})
			}
			if !lent[unparenExpr(x)] {
				ef.add(x.Pos(), NoAlloc, fmt.Sprintf("moves a %s into %s, which boxes it", c.info.Types[x], c.info.IfaceBoxes[x]), "pass it to a borrowed parameter, which lends it without a box")
			}
		}
		// A value the function owns is dropped at the end of its scope,
		// and its type's drop is a call the source does not show: a
		// variable it declares or takes by own, and the result of a
		// call or a literal, which is a temporary when nothing binds it.
		var owned types.Type
		var at token.Pos
		switch x := n.(type) {
		case *ast.CallExpr, *ast.StructLit, *ast.ArrayLit, *ast.CollectionLit, *ast.TupleLit:
			// What leaves the function whole where it is made is not a
			// temporary of this function (handed): whoever it went to
			// drops it.
			if t := c.info.Types[x.(ast.Expr)]; t != nil && !handed[x.(ast.Expr)] {
				owned, at = t, x.(ast.Expr).Pos()
			}
		}
		if node, ok := n.(ast.Node); ok {
			if v := c.info.Defs[node]; v != nil && (!v.IsParam || v.Mode == ast.Own) {
				owned, at = v.Type, v.Pos()
				if !v.Borrowed && mayFree(v.Type) {
					ef.release(at, fmt.Sprintf("owns a %s in %s, and dropping it may free it", v.Type, v.Name()), "borrow it instead")
				}
			}
		}
		if owned != nil {
			ef.opaque(at, owned)
			for _, d := range e.dropsOf(owned) {
				e.callee(ef, at, d, fmt.Sprintf("drops a %s, which calls %%s", owned))
			}
		}
		return true
	})
}

// opCall adds the call an operator on a user type stands for (Info.OpCalls)
// and reports whether there was one.
func (e *effectsPass) opCall(ef *effectFunc, x ast.Expr) bool {
	call := e.c.info.OpCalls[x]
	if call == nil {
		return false
	}
	// A shift of a Simd's lanes by a count the bounds pass proved below
	// their width (Info.SafeOps) cannot trap, as the same shift of a
	// number cannot (arith): the builtin it calls has nothing else to
	// it.
	if b, ok := x.(*ast.BinaryExpr); ok && (b.Op == token.SHL || b.Op == token.SHR) && e.c.info.SafeOps[x] {
		if _, _, simd := types.SimdShape(e.c.info.Types[b.X]); simd {
			return true
		}
	}
	e.call(ef, call)
	return true
}

// isStringType reports whether t is string or bytes.
func isStringType(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && (b.Kind == types.String || b.Kind == types.Bytes)
}

// mayFree reports whether releasing a value of t may free heap memory:
// it holds a string, a handle, a list, a map, a channel, an interface
// value or a closure's environment. A type's own drop method is a call,
// which the pass follows; it does not make the type free anything.
func mayFree(t types.Type) bool { return mayFree1(t, map[*types.Named]bool{}) }

func mayFree1(t types.Type, seen map[*types.Named]bool) bool {
	switch x := t.(type) {
	case *types.TypeParam:
		// Its bound says, as T: noalloc does (fneffects.go).
		return !types.HasMarker(x, "noalloc") && !types.IsTrivial(x)
	case *types.Named:
		if seen[x] {
			return false
		}
		seen[x] = true
		return mayFree1(x.Underlying(), seen)
	case *types.Struct:
		for _, f := range x.Fields {
			if mayFree1(f.Type, seen) {
				return true
			}
		}
		return false
	case *types.Enum:
		for _, v := range x.Variants {
			for _, f := range v.Fields {
				if mayFree1(f.Type, seen) {
					return true
				}
			}
		}
		return false
	case *types.Array:
		return mayFree1(x.Elem, seen)
	case *types.Tuple:
		for _, el := range x.Elems {
			if mayFree1(el, seen) {
				return true
			}
		}
		return false
	}
	return !types.IsTrivial(t)
}

// call adds what a call reaches: an edge to a function of the package,
// or a source when the callee is one whose effects the pass cannot
// see or that does not declare the effect.
func (e *effectsPass) call(ef *effectFunc, x *ast.CallExpr) {
	ci := e.c.info.Calls[x]
	if ci == nil {
		return
	}
	switch ci.Kind {
	case CallValue:
		e.valueCall(ef, x)
		// What it passes the value to call is called during the call,
		// as what a function's call passes is (#2418: f(double) in a
		// @nopanic function did not count double at all).
		e.passes(ef, x, ci)
		for _, a := range ci.Args {
			if id, ok := unparenExpr(a).(*ast.Ident); a != nil && ok && e.c.info.Uses[id] == types.Object(ef.fd.obj) {
				// A recursion through a value whose frames the bound
				// cannot count on each level (#2418).
				ef.trap(a.Pos(), fmt.Sprintf("passes itself to %s, a function value, and the stack its call takes on each level of the recursion is not known", operandText(x.Fun)),
					"pass it to a named function, or write the recursion as a loop")
			}
		}
		return
	case CallBuiltin:
		if ci.Builtin == "copy" && ci.Recv != nil {
			if t := e.c.info.Types[ci.Recv]; t != nil && mayFree(t) {
				ef.sources = append(ef.sources, effectSource{pos: x.At, breaks: Realtime,
					what: fmt.Sprintf("copies a %s, which moves a count", t), fix: "borrow it instead"})
				ef.add(x.At, NoAlloc, fmt.Sprintf("copies a %s, which may allocate", t), "borrow it instead")
			}
		}
		return
	case CallFunc, CallMethod:
	default:
		return
	}
	if isDrop(ci.Fn) && ci.Sig != nil && len(ci.Sig.Params) == 1 {
		// drop(x) is the drop of an x, written: it does what ending a
		// value of that type does, here, and nothing of its own.
		t := ci.Sig.Params[0].Type
		if mayFree(t) {
			ef.release(x.At, fmt.Sprintf("drops a %s, and releasing it may free it", t), "leave it to whoever owns it")
		}
		ef.opaque(x.At, t)
		for _, d := range e.dropsOf(t) {
			e.callee(ef, x.At, d, fmt.Sprintf("drops a %s, which calls %%s", t))
		}
		return
	}
	if ci.Sig != nil {
		for i, a := range ci.Args {
			if a == nil && i < len(ci.Sig.Params) && ci.Sig.Params[i].Default != nil {
				e.callee(ef, x.At, ci.Sig.Params[i].Default, "evaluates the default of %s")
			}
		}
	}
	e.passes(ef, x, ci)
	if ci.Fn != nil && (len(ci.Binds) > 0 || len(e.recvBinds(ci, nil)) > 0) {
		e.generic = append(e.generic, instantiation{ef: ef, call: x, ci: ci})
	}
	if ci.Fn != nil && len(ci.Binds) > 0 {
		for tp := range ci.Binds {
			if markerEffects(tp) != 0 {
				e.insts = append(e.insts, instantiation{ef: ef, call: x, ci: ci})
				break
			}
		}
	}
	switch {
	case ci.Static != nil:
		e.staticCall(ef, x, ci.Static)
	case ci.Dynamic:
		e.dynamicCall(ef, x, ci)
	case ci.Fn != nil:
		e.callee(ef, x.At, ci.Fn, "calls %s")
	}
}

// callee adds a call of fn: an edge when fn is a function of this
// package with a body, whose effects are inferred; otherwise a source
// for each effect fn's declaration does not keep. verb says how the
// call comes about, with %s for the callee's name.
func (e *effectsPass) callee(ef *effectFunc, pos token.Pos, fn *types.Func, verb string) {
	if fn.Decl == nil {
		return
	}
	name := e.name(fn)
	if fn.Pkg == e.p.Package && fn.Decl.Body != nil {
		ef.edges = append(ef.edges, effectEdge{pos, fn, verb})
		return
	}
	if fn.Decl.Body != nil {
		ef.outside = append(ef.outside, fn)
	}
	declared := DeclaredEffects(fn.Decl.Attrs)
	called := fmt.Sprintf(verb, name)
	for _, ce := range checked {
		if declared&ce.eff != 0 {
			continue
		}
		var what, fix string
		switch {
		case ce.eff == NoAlloc && fn.Builtin && fn.Recv != nil && fn.Recv.Obj.Name() == "List" && fn.Name() == "push" && fn.Pkg != nil && fn.Pkg.Name == "prelude":
			what = fmt.Sprintf("%s, and a push may grow the list", called)
			fix = "use push_within, which never grows it"
		case ce.eff == NoPanic && fn.Builtin && fn.Recv == nil && fn.Pkg != nil && fn.Pkg.Name == "prelude" && (fn.Name() == "panic" || fn.Name() == "assert"):
			what = fmt.Sprintf("%s, which panics", called)
			fix = "say what happens instead: return an error, or test and leave"
		case ce.eff == NoPanic && !fn.Builtin && fn.Recv == nil && fn.Pkg != nil && fn.Pkg.Name == "prelude" && fn.Name() == "trapped":
			what = "uses an operator whose method is `@trap`, which panics when the method fails"
			fix = "call the method by name and handle its Result"
		case fn.Builtin:
			what = fmt.Sprintf("%s, a builtin that is not declared @%s", called, ce.attr)
			fix = fmt.Sprintf("use what the runtime declares @%s", ce.attr)
		case fn.Extern == "js":
			what = fmt.Sprintf("%s, a JavaScript function that is not declared @%s", called, ce.attr)
			fix = fmt.Sprintf("declare it @%s if it returns at once", ce.attr)
		case fn.Extern != "":
			what = fmt.Sprintf("%s, a C function that is not declared @%s", called, ce.attr)
			fix = fmt.Sprintf("declare it @%s if it keeps the promise", ce.attr)
		default:
			pkg := "this package"
			if fn.Pkg != nil {
				pkg = "package " + fn.Pkg.Name
			}
			what = fmt.Sprintf("%s, which is not declared @%s (%s)", called, ce.attr, pkg)
			fix = "declare it there"
		}
		// Each effect has its own source, so that a @nopanic function
		// is told the callee is not declared @nopanic.
		ef.sources = append(ef.sources, effectSource{pos: pos, breaks: ce.eff, what: what, fix: fix})
	}
}

// name is a function as an error names it: qualified by its package
// outside this one and the prelude, and by its type for a method.
func (e *effectsPass) name(fn *types.Func) string {
	if fn.Recv != nil {
		return fn.Recv.Obj.Name() + "." + fn.Name()
	}
	if fn.Pkg != nil && fn.Pkg != e.p.Package && fn.Pkg.Name != "prelude" {
		return fn.Pkg.Name + "." + fn.Name()
	}
	return fn.Name()
}

// An opaque drop is the drop of a value whose code the checker cannot
// see where the value ends: the value behind an interface, a
// closure's environment, a value of a type parameter. Its drop may be
// any type's, which may park, allocate, panic or take unbounded time,
// so it breaks every checked effect but those the type parameter's
// bound says its drop keeps (T: noblock). An interface or a fn type
// cannot promise anything about its drop yet (docs/effects.md).

// opaqueDrop finds the part of t whose drop is opaque, through what
// dropsOf follows: the part, how to name it, and the effects its drop
// may break. part is nil when t has none.
func opaqueDrop(t types.Type) (part types.Type, what string, breaks Effect) {
	return opaqueDrop1(t, map[types.Type]bool{})
}

func opaqueDrop1(t types.Type, seen map[types.Type]bool) (types.Type, string, Effect) {
	if seen[t] {
		return nil, "", 0
	}
	seen[t] = true
	const all = NoBlock | NoAlloc | NoPanic | Realtime
	switch x := t.(type) {
	case *types.TypeParam:
		if types.IsTrivial(x) || types.HasMarker(x, "copyable") {
			// A value: its drop frees what it holds and runs no code
			// of its own, which the release of the value counts.
			return nil, "", 0
		}
		kept := markerEffects(x)
		if kept&Realtime != 0 {
			kept = all
		}
		if all&^kept == 0 {
			return nil, "", 0
		}
		return x, fmt.Sprintf("a value of %s, whose type's drop is not known here", x), all &^ kept
	case *types.Signature:
		if x.Plain || x.Extern != "" {
			return nil, "", 0
		}
		return x, fmt.Sprintf("a %s, a closure whose environment's drop is not known here", x), all
	case *types.Named:
		if it, ok := x.Underlying().(*types.Interface); ok {
			if it.Marker != "" {
				return nil, "", 0
			}
			return x, fmt.Sprintf("a %s, an interface value whose drop is not known here", x), all
		}
		for _, a := range x.Args {
			if p, w, b := opaqueDrop1(a, seen); p != nil {
				return p, w, b
			}
		}
		switch u := x.Underlying().(type) {
		case *types.Struct:
			for _, f := range u.Fields {
				if p, w, b := opaqueDrop1(f.Type, seen); p != nil {
					return p, w, b
				}
			}
		case *types.Enum:
			for _, v := range u.Variants {
				for _, f := range v.Fields {
					if p, w, b := opaqueDrop1(f.Type, seen); p != nil {
						return p, w, b
					}
				}
			}
		case *types.Opaque:
			// The prelude's List, Map and the rest: their elements are
			// its arguments, looked into above.
		default:
			// A named handle, channel, array, tuple or function type
			// drops as what it is declared over (#2157).
			return opaqueDrop1(u, seen)
		}
	case *types.Ref:
		return opaqueDrop1(x.Elem, seen)
	case *types.Array:
		return opaqueDrop1(x.Elem, seen)
	case *types.Tuple:
		for _, el := range x.Elems {
			if p, w, b := opaqueDrop1(el, seen); p != nil {
				return p, w, b
			}
		}
	case *types.Chan:
		return opaqueDrop1(x.Elem, seen)
	}
	return nil, "", 0
}

// opaqueWhat is how a message names the opaque part of t: "a Thing, an
// interface value whose drop is not known here", or "a Bag, which
// holds a Thing, ...".
func opaqueWhat(t, part types.Type, what string) string {
	if types.Identical(t, part) {
		return what
	}
	return fmt.Sprintf("a %s, which holds %s", t, what)
}

// opaqueFix is what a message says to do about an opaque drop.
func opaqueFix(part types.Type) string {
	if tp, ok := part.(*types.TypeParam); ok {
		return fmt.Sprintf("borrow it, hand it on or bound %s by the effect", tp)
	}
	return "borrow it or hand it on"
}

// opaque records the drop of a value of t at pos when its code is not
// known: it breaks the effects opaqueDrop says. It is named after
// what the function does itself, as a release is: a cause that is seen
// says more than one that may be.
func (ef *effectFunc) opaque(pos token.Pos, t types.Type) {
	part, what, breaks := opaqueDrop(t)
	if part == nil {
		return
	}
	ef.add(pos, breaks, "drops "+opaqueWhat(t, part, what), opaqueFix(part))
	ef.sources[len(ef.sources)-1].release = true
}

// dropsOf lists the drop methods that dropping a value of t runs: its
// own, and those of what it holds, through fields, variants, lists,
// maps and the prelude's enums.
func (e *effectsPass) dropsOf(t types.Type) []*types.Func {
	if ds, ok := e.drops[t]; ok {
		return ds
	}
	e.drops[t] = nil // what a recursive type reaches is already being counted
	var out []*types.Func
	seen := map[*types.Func]bool{}
	add := func(fs []*types.Func) {
		for _, f := range fs {
			if !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
		}
	}
	switch x := t.(type) {
	case *types.Named:
		if d := x.Method("drop"); d != nil {
			add([]*types.Func{d})
		}
		for _, a := range x.Args {
			add(e.dropsOf(a))
		}
		switch u := x.Underlying().(type) {
		case *types.Struct:
			for _, f := range u.Fields {
				add(e.dropsOf(f.Type))
			}
		case *types.Enum:
			for _, v := range u.Variants {
				for _, f := range v.Fields {
					add(e.dropsOf(f.Type))
				}
			}
		case *types.Opaque, *types.Interface:
			// The prelude's List, Map and the rest, whose elements are
			// its arguments, counted above; an interface's drop is
			// opaqueDrop's.
		default:
			// A named handle, channel, array or tuple type drops as
			// what it is declared over (#2157).
			add(e.dropsOf(u))
		}
	case *types.Ref:
		add(e.dropsOf(x.Elem))
	case *types.Array:
		add(e.dropsOf(x.Elem))
	case *types.Tuple:
		for _, el := range x.Elems {
			add(e.dropsOf(el))
		}
	case *types.Chan:
		add(e.dropsOf(x.Elem))
	}
	e.drops[t] = out
	return out
}

// report says why an annotated function does not keep the effect eff,
// written @attr: the shortest chain of calls from it to an operation
// that breaks it, at that operation, with the fix.
func (e *effectsPass) report(ef *effectFunc, eff Effect, attr string) {
	type step struct {
		ef   *effectFunc
		from *step
		pos  token.Pos // the call that reached ef
		verb string    // how it did
	}
	// An operation that allocates is named before the release of a
	// value, which often follows from it, anywhere in the reach.
	for _, release := range []bool{false, true} {
		start := &step{ef: ef}
		queue := []*step{start}
		visited := map[*effectFunc]bool{ef: true}
		for len(queue) > 0 {
			s := queue[0]
			queue = queue[1:]
			for _, src := range s.ef.sources {
				if src.breaks&eff == 0 || src.release != release {
					continue
				}
				var chain []string
				for t := s; t.from != nil; t = t.from {
					chain = append([]string{fmt.Sprintf(t.verb, e.name(t.ef.fd.obj)) + fmt.Sprintf(" (line %d)", t.pos.Line)}, chain...)
				}
				var sb strings.Builder
				_, js := e.c.info.JSExports[ef.fd.obj]
				js = js && !hasAttr(ef.fd.decl.Attrs, attr)
				if js {
					fmt.Fprintf(&sb, "%s is exported to JavaScript, which calls it on a stack of its own where nothing may park, but it ", e.name(ef.fd.obj))
				} else {
					fmt.Fprintf(&sb, "%s is @%s, but it ", e.name(ef.fd.obj), attr)
				}
				for _, link := range chain {
					sb.WriteString(link + ", which ")
				}
				if js {
					fmt.Fprintf(&sb, "%s; %s, or return a js.Promise[T] of js.promise(f), whose task may park", src.what, src.fix)
				} else {
					fmt.Fprintf(&sb, "%s; %s, or remove @%s", src.what, src.fix, attr)
				}
				e.c.file = s.ef.fd.file
				e.c.chapterf(chapterEffects, src.pos, "%s", sb.String())
				return
			}
			for _, edge := range s.ef.edges {
				callee := e.funcs[edge.fn]
				if callee == nil || callee.keeps&eff != 0 || visited[callee] {
					continue
				}
				visited[callee] = true
				queue = append(queue, &step{ef: callee, from: s, pos: edge.pos, verb: edge.verb})
			}
		}
	}
	// Not reached: a function that keeps nothing has a source somewhere
	// below it. Say so plainly rather than nothing at all.
	e.c.file = ef.fd.file
	e.c.chapterf(chapterEffects, ef.fd.decl.At, "%s is @%s, but something it reaches breaks it", e.name(ef.fd.obj), attr)
}

// EffectStep is one thing a function's body does that an effect is
// judged by: an operation that breaks the effects in Breaks, saying
// what it does and what to write instead, or a call of Callee, a
// function of the same package whose own steps say what it reaches.
type EffectStep struct {
	File   string
	Pos    token.Pos
	Breaks Effect
	What   string
	Fix    string
	Callee *types.Func
	Verb   string // for a call: how it comes about, with %s for the callee
}

// steps lists what the function does, operations and calls, in the
// order of the source.
func (ef *effectFunc) steps() []EffectStep {
	var out []EffectStep
	for _, s := range ef.sources {
		out = append(out, EffectStep{File: ef.fd.file, Pos: s.pos, Breaks: s.breaks, What: s.what, Fix: s.fix})
	}
	for _, e := range ef.edges {
		out = append(out, EffectStep{File: ef.fd.file, Pos: e.pos, Callee: e.fn, Verb: e.verb})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Pos.Offset < out[j].Pos.Offset })
	return out
}

// EffectNames are the attribute names of the checked effects, strongest
// last, as deox check -why reads them.
var EffectNames = map[string]Effect{"noblock": NoBlock, "noalloc": NoAlloc, "nopanic": NoPanic, "realtime": Realtime}
