package checker

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// A generic type whose fields hold it, or a cycle of types, at a type
// argument larger than its own (`struct H[T] { s: Option[shared
// H[List[T]]] }`) has an instance for T, then List[T], then
// List[List[T]], and never stops: each walk that follows a type through
// its fields (copyable, a drop, a layout) meets a new instance at every
// level (#1986). SPEC §11.21 makes it an error at the field, as it does
// for a generic function that calls itself so (instcycle.go), by the
// same rule over the declarations alone: each type argument of a
// generic type of the package named in a field is an edge from every
// parameter of the declaring type it mentions to the named type's
// parameter, and grows when it is more than the bare parameter. A cycle
// with an edge that grows is the error. A cycle runs within one
// package: imports have no cycles.
//
// It runs once the package's types are resolved, before anything walks
// them: the field that grows is then given the invalid type, and every
// instance made so far is made again from the origin, so that no later
// pass meets the expansion.

// tyEdge is a type argument written in a field: the parameter to of
// the type named there gets arg, which mentions the declaring type's
// parameter from.
type tyEdge struct {
	from, to *types.TypeParam
	arg      types.Type
	grows    bool
	owner    *types.Named
	field    *types.Field
	at       token.Pos
	file     string
	what     string // the field, `s` or `Variant.0`
}

func (c *Checker) checkExpandingTypes(p *pkg) {
	edges := map[*types.TypeParam][]tyEdge{}
	var growing []tyEdge
	add := func(n *types.Named, f *types.Field, af *ast.Field, what, file string) {
		ownParams := map[*types.TypeParam]bool{}
		for _, tp := range n.TypeParams {
			ownParams[tp] = true
		}
		namedIn(f.Type, func(m *types.Named) {
			o := m.Origin()
			if o.Obj == nil || o.Obj.Pkg != p.Package || len(m.Args) == 0 {
				return
			}
			for i, arg := range m.Args {
				if i >= len(o.TypeParams) {
					break
				}
				_, bare := arg.(*types.TypeParam)
				mentionsParam(arg, func(q *types.TypeParam) bool {
					if ownParams[q] {
						e := tyEdge{from: q, to: o.TypeParams[i], arg: arg, grows: !bare, owner: n, field: f, at: af.At, file: file, what: what}
						edges[q] = append(edges[q], e)
						if e.grows {
							growing = append(growing, e)
						}
					}
					return false
				})
			}
		})
	}
	for _, f := range p.files {
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.StructDecl:
				n := c.namedOf(p, d.Name)
				if n == nil || len(n.TypeParams) == 0 || n.Origin() != n {
					continue
				}
				st, ok := n.Underlying().(*types.Struct)
				if !ok || len(st.Fields) != len(d.Fields) {
					continue
				}
				for i, af := range d.Fields {
					add(n, st.Fields[i], af, af.Name, f.Name)
				}
			case *ast.EnumDecl:
				n := c.namedOf(p, d.Name)
				if n == nil || len(n.TypeParams) == 0 || n.Origin() != n {
					continue
				}
				en, ok := n.Underlying().(*types.Enum)
				if !ok || len(en.Variants) != len(d.Variants) {
					continue
				}
				for vi, av := range d.Variants {
					v := en.Variants[vi]
					if len(v.Fields) != len(av.Fields) {
						continue
					}
					for i, af := range av.Fields {
						name := af.Name
						if name == "" {
							name = fmt.Sprint(i)
						}
						add(n, v.Fields[i], af, av.Name+"."+name, f.Name)
					}
				}
			}
		}
	}
	reported := map[*types.Field]bool{}
	var cut []*types.Named
	for _, e := range growing {
		if reported[e.field] {
			continue
		}
		path := tyPath(edges, e.to, e.from)
		if path == nil {
			continue
		}
		reported[e.field] = true
		cycle := append([]tyEdge{e}, path...)
		var asIns []instEdge
		for _, x := range cycle {
			asIns = append(asIns, instEdge{from: x.from, to: x.to, arg: x.arg})
		}
		chain := instChain(asIns, e.from, 4)[1:]
		if len(cycle) == 1 {
			// One field round: the argument as written, with the
			// parameter replaced by the type before, so that T.Item
			// shows as T.Item.Item, which Subst keeps as T.Item.
			chain = tyChain(e.arg.String(), e.from.Name, 3)
		}
		what := fmt.Sprintf("%s holds itself", tyName(e.owner))
		if len(path) > 0 {
			var through []string
			for _, x := range path {
				through = append(through, tyName(x.owner))
			}
			what = fmt.Sprintf("%s holds itself, through %s,", tyName(e.owner), strings.Join(through, " and "))
		}
		saved := c.file
		c.file = e.file
		c.errorf(e.at, "%s with ever larger types: its field %s makes %s become %s, then ...; a generic type is laid out for each type it is used with, and this asks for types without end (SPEC §11.21): keep the type arguments of the recursion, and carry what grows in a field of its own", what, e.what, e.from.Name, strings.Join(chain, ", then "))
		c.file = saved
		e.field.Type = types.Typ[types.Invalid]
		cut = append(cut, e.owner)
	}
	for _, n := range cut {
		n.ForgetInstances()
	}
}

// tyPath is a path of edges from a to b, nil when there is none; an
// empty path when a is b.
func tyPath(edges map[*types.TypeParam][]tyEdge, a, b *types.TypeParam) []tyEdge {
	if a == b {
		return []tyEdge{}
	}
	prev := map[*types.TypeParam]tyEdge{}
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
				var path []tyEdge
				for y := b; y != a; y = prev[y].from {
					path = append([]tyEdge{prev[y]}, path...)
				}
				return path
			}
			queue = append(queue, e.to)
		}
	}
	return nil
}

// tyName is how the error names a generic type: H[T].
func tyName(n *types.Named) string {
	var tps []string
	for _, tp := range n.TypeParams {
		tps = append(tps, tp.Name)
	}
	return n.Obj.Name() + "[" + strings.Join(tps, ", ") + "]"
}

// namedIn calls in for each named type written in t, outermost first,
// with its arguments' own after it. It does not look through a named
// type's fields: only what t writes.
func namedIn(t types.Type, in func(*types.Named)) {
	switch x := t.(type) {
	case *types.Named:
		in(x)
		for _, a := range x.Args {
			namedIn(a, in)
		}
	case *types.Slice:
		namedIn(x.Elem, in)
	case *types.Array:
		namedIn(x.Elem, in)
	case *types.Ref:
		namedIn(x.Elem, in)
	case *types.Chan:
		namedIn(x.Elem, in)
	case *types.Ptr:
		namedIn(x.Elem, in)
	case *types.Tuple:
		for _, e := range x.Elems {
			namedIn(e, in)
		}
	case *types.Signature:
		for _, p := range x.Params {
			namedIn(p.Type, in)
		}
		if x.Result != nil {
			namedIn(x.Result, in)
		}
	}
}

// tyChain is the n types a parameter named name takes round a cycle of
// one field that gives it arg: List[T], List[List[T]], ...
func tyChain(arg, name string, n int) []string {
	word := regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`)
	var out []string
	cur := name
	for i := 0; i < n; i++ {
		cur = word.ReplaceAllLiteralString(arg, cur)
		out = append(out, cur)
	}
	return out
}
