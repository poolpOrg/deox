package checker

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// Generic code is compiled once for each type it is used with (§8.1),
// so a generic function that calls itself, or a cycle of them, with a
// type argument larger than the one it was given (polymorphic
// recursion, `fn f[T](x: T) { f((x, 1)) }`) asks for an instance with
// T, then (T, int), then ((T, int), int), and never stops. SPEC §11.21
// makes it an error at the call that does it.
//
// It is decided over the package's calls, once every body is checked,
// without instantiating anything, as Go does: each call of a generic
// function binds the callee's type parameters to types of the caller's
// own (CallInfo.Binds, and the receiver's arguments for a method of a
// generic type). Each binding is an edge from every parameter of the
// caller its type mentions to the callee's parameter, and grows when the
// type is more than the bare parameter (an associated type, T.Item,
// counts as more). A cycle of edges with one that grows is the error; a
// cycle that passes its parameters on as they are is not, nor is a type
// that grows on a call outside any cycle. A cycle runs within one
// package: imports have no cycles, so a callee in another package never
// calls back.

// instEdge is a binding at a call: the callee's parameter to gets arg,
// which mentions the caller's parameter it leaves from.
type instEdge struct {
	from, to *types.TypeParam
	arg      types.Type
	grows    bool
	call     *ast.CallExpr
	file     string
	caller   *types.Func
	callee   *types.Func
}

func (c *Checker) checkInstantiationCycles(p *pkg) {
	edges := map[*types.TypeParam][]instEdge{}
	var growing []instEdge
	for _, fd := range p.funcs {
		if fd.decl == nil || fd.decl.Body == nil {
			continue
		}
		file := fd.file
		walkChildren(fd.decl.Body, func(n any) bool {
			x, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			ci := c.info.Calls[x]
			if ci == nil || ci.Fn == nil {
				return true
			}
			for _, b := range c.callBindings(ci) {
				var from []*types.TypeParam
				mentionsParam(b.arg, func(q *types.TypeParam) bool {
					from = append(from, q)
					return false
				})
				for _, q := range from {
					_, bare := b.arg.(*types.TypeParam)
					e := instEdge{from: q, to: b.tp, arg: b.arg, grows: !bare, call: x, file: file, caller: fd.obj, callee: ci.Fn}
					edges[q] = append(edges[q], e)
					if e.grows {
						growing = append(growing, e)
					}
				}
			}
			return true
		})
	}
	reported := map[*ast.CallExpr]bool{}
	for _, e := range growing {
		if reported[e.call] {
			continue
		}
		path := instPath(edges, e.to, e.from)
		if path == nil {
			continue
		}
		reported[e.call] = true
		cycle := append([]instEdge{e}, path...)
		saved := c.file
		c.file = e.file
		what := fmt.Sprintf("%s instantiates itself", instName(e.caller))
		if e.caller != e.callee {
			what = fmt.Sprintf("%s calls %s with %s, and the calls come back to it", instName(e.caller), instName(e.callee), e.arg)
		}
		chain := instChain(cycle, e.from, 4)[1:]
		c.errorf(e.call.At, "%s with ever larger types: %s becomes %s, then ...; generic code is compiled for each type it is used with, and this asks for types without end (SPEC §11.21): keep the type arguments of the recursion, and carry what grows in a value, a List or a ref", what, e.from.Name, strings.Join(chain, ", then "))
		c.file = saved
	}
}

// instName is how the error names a generic function: deep[T], or
// Box[T].wrap for a method of a generic type.
func instName(fn *types.Func) string {
	if fn == nil {
		return "a function"
	}
	var tps []string
	if fn.Sig != nil {
		for _, tp := range fn.Sig.TypeParams {
			tps = append(tps, tp.Name)
		}
	}
	name := fn.Name()
	if len(tps) > 0 {
		name += "[" + strings.Join(tps, ", ") + "]"
	}
	if fn.Recv != nil && fn.Recv.Obj != nil {
		var rps []string
		for _, tp := range fn.Recv.Origin().TypeParams {
			rps = append(rps, tp.Name)
		}
		recv := fn.Recv.Obj.Name()
		if len(rps) > 0 {
			recv += "[" + strings.Join(rps, ", ") + "]"
		}
		name = recv + "." + name
	}
	return name
}

type instBinding struct {
	tp  *types.TypeParam
	arg types.Type
}

// callBindings are the type parameters a call binds: the callee's own,
// and for a method of a generic type its receiver type's, from the
// receiver's type.
func (c *Checker) callBindings(ci *CallInfo) []instBinding {
	var out []instBinding
	for tp, arg := range ci.Binds {
		out = append(out, instBinding{tp, arg})
	}
	if ci.Recv != nil && ci.Fn.Recv != nil {
		t := c.info.Types[ci.Recv]
		for {
			r, ok := t.(*types.Ref)
			if !ok {
				break
			}
			t = r.Elem
		}
		if n, ok := t.(*types.Named); ok && len(n.Args) > 0 {
			tps := n.Origin().TypeParams
			for i, a := range n.Args {
				if i < len(tps) {
					out = append(out, instBinding{tps[i], a})
				}
			}
		}
	}
	// In the order of the parameters, so that what is reported does not
	// depend on a map's.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].tp.Index < out[j-1].tp.Index; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// instPath is a path of edges from a to b, nil when there is none; an
// empty path when a is b.
func instPath(edges map[*types.TypeParam][]instEdge, a, b *types.TypeParam) []instEdge {
	if a == b {
		return []instEdge{}
	}
	prev := map[*types.TypeParam]instEdge{}
	seen := map[*types.TypeParam]bool{a: true}
	queue := []*types.TypeParam{a}
	for len(queue) > 0 {
		x := queue[0]
		queue = queue[1:]
		for _, e := range edges[x] {
			if seen[e.to] {
				continue
			}
			seen[e.to] = true
			prev[e.to] = e
			if e.to == b {
				var path []instEdge
				for y := b; y != a; y = prev[y].from {
					path = append([]instEdge{prev[y]}, path...)
				}
				return path
			}
			queue = append(queue, e.to)
		}
	}
	return nil
}

// instChain is the parameter q of the cycle and the types it is given
// at the next n turns: T, (T, int), ((T, int), int).
func instChain(cycle []instEdge, q *types.TypeParam, n int) []string {
	out := []string{q.Name}
	cur := types.Type(q)
	for i := 0; i < n-1; i++ {
		val := map[*types.TypeParam]types.Type{q: cur}
		for _, e := range cycle {
			from, ok := val[e.from]
			if !ok {
				from = e.from
			}
			val[e.to] = types.Subst(e.arg, map[*types.TypeParam]types.Type{e.from: from})
		}
		next, ok := val[q]
		if !ok {
			break
		}
		cur = next
		out = append(out, fmt.Sprint(cur))
	}
	return out
}
