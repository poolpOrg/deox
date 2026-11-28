package checker

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Checked effects (docs/effects.md): a promise, written as an attribute
// on a function, that holds for the function and for everything it
// reaches. @noblock is the one checked so far: nothing reached parks
// the task. Within a package the effect is inferred over the call
// graph, so that only the functions that promise it are held to it;
// across packages only what is written counts, and a builtin or a C
// function keeps the effect only when its declaration says so.

// Effect is a set of effects a function keeps.
type Effect uint8

const (
	// NoBlock says that nothing the function reaches parks the task.
	NoBlock Effect = 1 << iota
)

// effectAttrs are the attributes of docs/effects.md, with the step of
// the sketch that checks each; 0 for one checked now.
var effectAttrs = map[string]int{
	"noblock":  0,
	"noalloc":  2,
	"nopanic":  3,
	"realtime": 4,
}

// effectSource is one operation that breaks an effect, where it is
// written: what it does, and what to write instead.
type effectSource struct {
	pos  token.Pos
	what string
	fix  string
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
	fd      *funcDecl
	edges   []effectEdge
	sources []effectSource
	noblock bool
}

type effectsPass struct {
	c     *Checker
	p     *pkg
	funcs map[*types.Func]*effectFunc
	drops map[types.Type][]*types.Func
}

// checkEffects infers the effects of the package's functions once their
// bodies are checked, records them in Info.Effects, and refuses each
// function whose attribute promises what its reach does not keep.
func (c *Checker) checkEffects(p *pkg) {
	e := &effectsPass{c: c, p: p, funcs: map[*types.Func]*effectFunc{}, drops: map[types.Type][]*types.Func{}}
	var order []*effectFunc
	for _, fd := range append(append([]*funcDecl{}, p.funcs...), p.defaults...) {
		if fd.obj == nil || fd.decl == nil {
			continue
		}
		c.file = fd.file
		c.checkEffectAttrs(fd.decl.Attrs)
		if fd.decl.Body == nil {
			// A builtin, a C function: its declaration is trusted.
			if hasAttr(fd.decl.Attrs, "noblock") {
				c.info.Effects[fd.obj] |= NoBlock
			}
			continue
		}
		ef := &effectFunc{fd: fd, noblock: true}
		e.funcs[fd.obj] = ef
		order = append(order, ef)
		e.collect(ef)
	}
	// The greatest fixed point: every function keeps the effect until
	// one of its own operations or one of its callees shows it does
	// not, so that functions that call each other keep it together.
	for changed := true; changed; {
		changed = false
		for _, ef := range order {
			if !ef.noblock {
				continue
			}
			if len(ef.sources) > 0 {
				ef.noblock = false
				changed = true
				continue
			}
			for _, edge := range ef.edges {
				if callee := e.funcs[edge.fn]; callee != nil && !callee.noblock {
					ef.noblock = false
					changed = true
					break
				}
			}
		}
	}
	for _, ef := range order {
		if ef.noblock {
			c.info.Effects[ef.fd.obj] |= NoBlock
		}
		if hasAttr(ef.fd.decl.Attrs, "noblock") && !ef.noblock {
			e.report(ef)
		}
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
			c.errorf(a.At, "@%s takes nothing: remove the parentheses", a.Name)
		}
		if step > 0 {
			c.errorf(a.At, "@%s is not checked yet (docs/effects.md, step %d): remove it until it is", a.Name, step)
		}
	}
}

// collect walks a function's body for the calls it makes and the
// operations that park. A closure written in the body is part of its
// reach, whether or not the body calls it; what a spawn starts runs on
// another task and is not.
func (e *effectsPass) collect(ef *effectFunc) {
	c := e.c
	spawned := map[ast.Expr]bool{}
	walkChildren(ef.fd.decl.Body, func(n any) bool {
		switch x := n.(type) {
		case *ast.SpawnStmt:
			spawned[unparenExpr(x.Call)] = true
		case *ast.CallExpr:
			if spawned[x] {
				return true
			}
			e.call(ef, x)
		case *ast.UnaryExpr:
			if x.Op == token.LARROW {
				ef.sources = append(ef.sources, effectSource{x.At, "receives from a channel, and a receive may park the task", "receive in a select with a default arm"})
			}
		case *ast.SendStmt:
			ef.sources = append(ef.sources, effectSource{x.At, "sends on a channel, and a send may park the task", "send in a select with a default arm"})
		case *ast.SelectStmt:
			hasDefault := false
			for _, cs := range x.Cases {
				hasDefault = hasDefault || cs.Default
			}
			if !hasDefault {
				ef.sources = append(ef.sources, effectSource{x.At, "selects with no default arm, which parks the task until a case is ready", "add a default arm"})
			}
		case *ast.ForStmt:
			if it := c.info.Iters[x]; it != nil {
				switch {
				case it.Kind == IterChan:
					ef.sources = append(ef.sources, effectSource{x.At, "ranges over a channel, and each receive may park the task", "receive in a select with a default arm"})
				case it.Kind == IterNext && it.NextFn != nil:
					e.callee(ef, x.Iter.Pos(), it.NextFn, "calls %s for each round")
				}
			}
		}
		// A value the function owns is dropped at the end of its scope,
		// and its type's drop is a call the source does not show: a
		// variable it declares or takes by own, and the result of a
		// call or a literal, which is a temporary when nothing binds it.
		var owned types.Type
		var at token.Pos
		switch x := n.(type) {
		case *ast.CallExpr, *ast.StructLit, *ast.ArrayLit, *ast.TupleLit:
			if t := c.info.Types[x.(ast.Expr)]; t != nil {
				owned, at = t, x.(ast.Expr).Pos()
			}
		}
		if node, ok := n.(ast.Node); ok {
			if v := c.info.Defs[node]; v != nil && (!v.IsParam || v.Mode == ast.Own) {
				owned, at = v.Type, v.Pos()
			}
		}
		if owned != nil {
			for _, d := range e.dropsOf(owned) {
				e.callee(ef, at, d, fmt.Sprintf("drops a %s, which calls %%s", owned))
			}
		}
		return true
	})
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
		ef.sources = append(ef.sources, effectSource{x.At, "calls a function value, whose effects are not known", "call a named function (a function value with a declared effect is docs/effects.md step 6)"})
		return
	case CallFunc, CallMethod:
	default:
		return
	}
	if ci.Sig != nil {
		for i, a := range ci.Args {
			if a == nil && i < len(ci.Sig.Params) && ci.Sig.Params[i].Default != nil {
				e.callee(ef, x.At, ci.Sig.Params[i].Default, "evaluates the default of %s")
			}
		}
	}
	switch {
	case ci.Static != nil:
		ef.sources = append(ef.sources, effectSource{x.At, fmt.Sprintf("calls %s.%s on a type parameter, whose effects are not declared", ci.Static.Of, ci.Static.Name), "call a named function (effects on bounds are docs/effects.md step 6)"})
	case ci.Dynamic:
		name := "a method"
		if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
			name = sel.Sel
		}
		ef.sources = append(ef.sources, effectSource{x.At, fmt.Sprintf("calls %s through an interface or a bound, whose effects are not declared", name), "call a named function (effects on interface methods are docs/effects.md step 6)"})
	case ci.Fn != nil:
		e.callee(ef, x.At, ci.Fn, "calls %s")
	}
}

// callee adds a call of fn: an edge when fn is a function of this
// package with a body, whose effects are inferred; otherwise a source
// unless fn's declaration keeps the effect. verb says how the call
// comes about, with %s for the callee's name.
func (e *effectsPass) callee(ef *effectFunc, pos token.Pos, fn *types.Func, verb string) {
	if fn.Decl == nil {
		return
	}
	name := e.name(fn)
	if fn.Pkg == e.p.Package && fn.Decl.Body != nil {
		ef.edges = append(ef.edges, effectEdge{pos, fn, verb})
		return
	}
	if hasAttr(fn.Decl.Attrs, "noblock") {
		return
	}
	called := fmt.Sprintf(verb, name)
	var what, fix string
	switch {
	case fn.Builtin:
		what = fmt.Sprintf("%s, a builtin that is not declared @noblock", called)
		fix = "use what the runtime declares @noblock"
	case fn.Extern != "":
		what = fmt.Sprintf("%s, a C function that is not declared @noblock", called)
		fix = "declare it @noblock if it never waits (docs/effects.md step 7)"
	default:
		pkg := "this package"
		if fn.Pkg != nil {
			pkg = "package " + fn.Pkg.Name
		}
		what = fmt.Sprintf("%s, which is not declared @noblock (%s)", called, pkg)
		fix = "declare it there"
	}
	ef.sources = append(ef.sources, effectSource{pos, what, fix})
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

// report says why an annotated function does not keep the effect: the
// shortest chain of calls from it to an operation that breaks it, at
// that operation, with the fix.
func (e *effectsPass) report(ef *effectFunc) {
	type step struct {
		ef   *effectFunc
		from *step
		pos  token.Pos // the call that reached ef
		verb string    // how it did
	}
	start := &step{ef: ef}
	queue := []*step{start}
	visited := map[*effectFunc]bool{ef: true}
	for len(queue) > 0 {
		s := queue[0]
		queue = queue[1:]
		if len(s.ef.sources) > 0 {
			src := s.ef.sources[0]
			var chain []string
			for t := s; t.from != nil; t = t.from {
				chain = append([]string{fmt.Sprintf(t.verb, e.name(t.ef.fd.obj)) + fmt.Sprintf(" (line %d)", t.pos.Line)}, chain...)
			}
			var sb strings.Builder
			fmt.Fprintf(&sb, "%s is @noblock, but it ", e.name(ef.fd.obj))
			for _, link := range chain {
				sb.WriteString(link + ", which ")
			}
			fmt.Fprintf(&sb, "%s; %s, or remove @noblock", src.what, src.fix)
			e.c.file = s.ef.fd.file
			e.c.errorf(src.pos, "%s", sb.String())
			return
		}
		for _, edge := range s.ef.edges {
			callee := e.funcs[edge.fn]
			if callee == nil || callee.noblock || visited[callee] {
				continue
			}
			visited[callee] = true
			queue = append(queue, &step{ef: callee, from: s, pos: edge.pos, verb: edge.verb})
		}
	}
	// Not reached: a function that keeps nothing has a source somewhere
	// below it. Say so plainly rather than nothing at all.
	e.c.file = ef.fd.file
	e.c.errorf(ef.fd.decl.At, "%s is @noblock, but something it reaches may park the task", e.name(ef.fd.obj))
}
