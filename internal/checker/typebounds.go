package checker

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// The bounds of a private generic type (SPEC §3.1, #608 step 14, Q3,
// decided 2026-12-28 as A1). A struct, an enum or a `type` declaration
// that is not pub has the markers its fields ask inferred: a field
// whose type is an instance of a generic type, Map[K, V] or another
// private type's B[T], asks of the parameters it holds the markers of
// the instantiated type's parameters, as checkTypeArg asks them where a
// bound is written; they are learned on the parameter, so every use of
// it in the declaration and every instance sees them. A chain, A[T]
// holding a B[T] whose own field asks, is followed to a fixed point.
// A marker written where the fields ask it is an error whose fix
// removes it; a marker they do not ask stays written, and says which
// instances the type has. A method that asks more is narrowed as
// before (RecvWhere).

// privType is a private generic type of the package being resolved,
// with the AST of its parameters and the places its fields' types are
// written.
type privType struct {
	n      *types.Named
	name   string
	file   string
	atps   []*ast.TypeParam
	tps    []*types.TypeParam
	fields []privField
}

// privField is a field of a private type, a variant's payload or the
// type a `type` declaration names: what it is called in a message, its
// type, and where its type is written.
type privField struct {
	what string
	typ  types.Type
	pos  token.Pos
}

// typeAsk is a marker a private type's field asks of one of its
// parameters: the field, and the parameter of the type it instantiates
// that asks it, when that type is private too.
type typeAsk struct {
	tp     *types.TypeParam
	marker string
	field  privField
	via    *types.TypeParam
	file   string
}

// privateTypes are p's generic types that are not pub, in the half of
// the package being resolved.
func (c *Checker) privateTypes(p *pkg, late bool) []*privType {
	var out []*privType
	for _, f := range p.files {
		if c.deferredFile(p, f.Name) != late {
			continue
		}
		for _, d := range f.Decls {
			if p.redeclared[d] {
				continue
			}
			var pt *privType
			switch d := d.(type) {
			case *ast.StructDecl:
				if d.Pub || len(d.TypeParams) == 0 {
					continue
				}
				n := c.namedOf(p, d.Name)
				if n == nil {
					continue
				}
				st, ok := n.Underlying().(*types.Struct)
				if !ok || len(st.Fields) != len(d.Fields) {
					continue
				}
				pt = &privType{n: n, name: d.Name, file: f.Name, atps: d.TypeParams}
				for i, fd := range d.Fields {
					pt.fields = append(pt.fields, privField{what: "its field " + fd.Name, typ: st.Fields[i].Type, pos: fd.Type.Pos()})
				}
			case *ast.EnumDecl:
				if d.Pub || len(d.TypeParams) == 0 {
					continue
				}
				n := c.namedOf(p, d.Name)
				if n == nil {
					continue
				}
				en, ok := n.Underlying().(*types.Enum)
				if !ok || len(en.Variants) != len(d.Variants) {
					continue
				}
				pt = &privType{n: n, name: d.Name, file: f.Name, atps: d.TypeParams}
				for i, v := range d.Variants {
					if len(en.Variants[i].Fields) != len(v.Fields) {
						continue
					}
					for j, fd := range v.Fields {
						pt.fields = append(pt.fields, privField{what: "its variant " + v.Name, typ: en.Variants[i].Fields[j].Type, pos: fd.Type.Pos()})
					}
				}
			case *ast.TypeDecl:
				if d.Pub || len(d.TypeParams) == 0 || d.Type == nil {
					continue
				}
				n := c.namedOf(p, d.Name)
				if n == nil {
					continue
				}
				u := declaredOver(n)
				if u == nil {
					continue
				}
				pt = &privType{n: n, name: d.Name, file: f.Name, atps: d.TypeParams}
				pt.fields = append(pt.fields, privField{what: "the type it names", typ: u, pos: d.Type.Pos()})
			default:
				continue
			}
			if len(pt.atps) != len(pt.n.TypeParams) {
				continue
			}
			for _, tp := range pt.n.TypeParams {
				if tp.Unit == nil && !tp.IsConst() {
					pt.tps = append(pt.tps, tp)
				}
			}
			if len(pt.tps) > 0 {
				out = append(out, pt)
			}
		}
	}
	return out
}

// fieldAsks learns, on the parameters of pts, the markers their fields
// ask, until nothing new is asked: the instances in each field's type
// are checked as checkTypeArg checks them, and a marker the argument
// lacks that a parameter it holds would give is added to that
// parameter's bounds. It returns what it learned, in order.
func (c *Checker) fieldAsks(pts []*privType) []typeAsk {
	owner := map[*types.TypeParam]bool{}
	for _, pt := range pts {
		for _, tp := range pt.tps {
			owner[tp] = true
		}
	}
	var out []typeAsk
	for changed := true; changed; {
		changed = false
		for _, pt := range pts {
			for _, f := range pt.fields {
				walkInstances(f.typ, func(g *types.Named) {
					orig := g.Origin()
					for i, a := range g.Args {
						if i >= len(orig.TypeParams) {
							break
						}
						if _, isConst := a.(*types.ConstValue); isConst {
							continue
						}
						gp := orig.TypeParams[i]
						for _, iface := range gp.InterfaceBounds() {
							in, ok := iface.Underlying().(*types.Interface)
							if !ok || in.Marker == "" {
								continue
							}
							if _, ok := c.implements(a, iface); ok {
								continue
							}
							for _, tp := range pt.tps {
								if !holdsParam(a, tp) || hasMarkerBound(tp, in.Marker) {
									continue
								}
								tp.Bounds = append(tp.Bounds, c.markerType(in.Marker))
								ask := typeAsk{tp: tp, marker: in.Marker, field: f, file: pt.file}
								if _, earlier := c.infer.typeOwners[gp]; owner[gp] || earlier {
									// A private type of this half, or of the
									// package's files resolved before its
									// test files.
									ask.via = gp
								}
								out = append(out, ask)
								changed = true
							}
						}
					}
				})
			}
		}
	}
	return out
}

// walkInstances calls f for each instance of a generic type in t.
func walkInstances(t types.Type, f func(*types.Named)) {
	switch x := t.(type) {
	case *types.Named:
		if len(x.Args) > 0 {
			f(x)
			for _, a := range x.Args {
				walkInstances(a, f)
			}
		}
	case *types.Slice:
		walkInstances(x.Elem, f)
	case *types.Array:
		walkInstances(x.Elem, f)
	case *types.Ref:
		walkInstances(x.Elem, f)
	case *types.Ptr:
		walkInstances(x.Elem, f)
	case *types.Chan:
		walkInstances(x.Elem, f)
	case *types.Tuple:
		for _, e := range x.Elems {
			walkInstances(e, f)
		}
	case *types.Signature:
		for _, p := range x.Params {
			walkInstances(p.Type, f)
		}
		if x.Result != nil {
			walkInstances(x.Result, f)
		}
	}
}

// inferTypeBounds infers the bounds of p's private generic types from
// their fields, before the bound checks put off while the declarations
// resolved run against them; and refuses a marker written where the
// fields ask it.
func (c *Checker) inferTypeBounds(p *pkg, late bool) {
	pts := c.privateTypes(p, late)
	if len(pts) == 0 {
		return
	}
	c.inferInit()
	saved := map[*types.TypeParam][]types.Type{}
	for _, pt := range pts {
		for _, tp := range pt.tps {
			saved[tp] = append([]types.Type(nil), tp.Bounds...)
		}
	}
	restore := func() {
		for tp, b := range saved {
			tp.Bounds = append([]types.Type(nil), b...)
		}
	}
	// A written marker is the fields' when the fields ask it with it
	// taken out, and with every other marker found to be the fields'
	// taken out too: a marker asked only through another refused one is
	// asked by nothing once that one goes. The candidates are those the
	// fields ask with each taken out alone; then all the candidates
	// still standing are taken out at once, and those the fields no
	// longer ask stay written, until none drops. So two types that hold
	// each other, A[T: hashable] holding a B[T] and B[T: hashable] an
	// A[T], with no field that asks hashable, keep both, as main does;
	// and the result is the same whatever order, and whichever files,
	// the types are declared in.
	type cand struct {
		tp *types.TypeParam
		j  int
		m  string
		at typeAsk
	}
	without := func(out []cand) {
		for x, b := range saved {
			var keep []types.Type
			for k, t := range b {
				drop := false
				for _, cd := range out {
					if cd.tp == x && cd.j == k {
						drop = true
					}
				}
				if !drop {
					keep = append(keep, t)
				}
			}
			x.Bounds = keep
		}
	}
	asked := func(asks []typeAsk, tp *types.TypeParam, m string) (typeAsk, bool) {
		for _, a := range asks {
			if a.tp == tp && types.MarkerImplies(a.marker, m) {
				return a, true
			}
		}
		return typeAsk{}, false
	}
	var cands []cand
	for _, pt := range pts {
		for _, tp := range pt.tps {
			for j, b := range saved[tp] {
				m := markerOf(b)
				if m == "" {
					continue
				}
				one := []cand{{tp: tp, j: j, m: m}}
				without(one)
				if a, ok := asked(c.fieldAsks(pts), tp, m); ok {
					one[0].at = a
					cands = append(cands, one[0])
				}
				restore()
			}
		}
	}
	for len(cands) > 0 {
		without(cands)
		asks := c.fieldAsks(pts)
		restore()
		var next []cand
		for _, cd := range cands {
			if a, ok := asked(asks, cd.tp, cd.m); ok {
				cd.at = a
				next = append(next, cd)
			}
		}
		// Each keeps the ask that stands with all of them gone, so its
		// refusal names that field, not one that asked only through
		// another refused marker.
		stable := len(next) == len(cands)
		cands = next
		if stable {
			break
		}
	}
	type refusal struct {
		markers []string
		at      typeAsk
	}
	refused := map[*types.TypeParam]*refusal{}
	for _, cd := range cands {
		r := refused[cd.tp]
		if r == nil {
			r = &refusal{at: cd.at}
			refused[cd.tp] = r
		}
		r.markers = append(r.markers, cd.m)
	}
	// What the fields ask, learned for good.
	if c.infer.typeOwners == nil {
		c.infer.typeOwners = map[*types.TypeParam]string{}
	}
	for _, pt := range pts {
		for _, tp := range pt.tps {
			c.infer.typeOwners[tp] = pt.name
		}
	}
	for _, a := range c.fieldAsks(pts) {
		if c.infer.origins[a.tp] == nil {
			c.infer.origins[a.tp] = map[string]*boundOrigin{}
		}
		c.infer.origins[a.tp][a.marker] = &boundOrigin{file: a.file, pos: a.field.pos, via: a.via, field: true}
		tn := typeOwner(pts, a.tp)
		if tn != nil {
			c.info.TypeAsked[tn] = append(c.info.TypeAsked[tn], AskedBound{Param: a.tp.Name, Marker: a.marker, File: a.file, Line: a.field.pos.Line})
		}
	}
	for _, pt := range pts {
		src := c.srcs[pt.file]
		for _, tp := range pt.tps {
			r := refused[tp]
			if r == nil {
				continue
			}
			atp := pt.atps[indexOfParam(pt, tp)]
			drop := map[string]bool{}
			for _, m := range r.markers {
				drop[m] = true
			}
			fix := boundItemFix(pt.file, atp, tp, src, func(m string) bool { return drop[m] })
			list := strings.Join(r.markers, " + ")
			saved := c.file
			c.file = pt.file
			c.fixf(atp.At, fix, "%s is not pub, so it writes no marker bound its fields ask: %s: %s is read from %s at line %d (SPEC §3.1); remove %s, or make %s pub to state it", pt.name, tp.Name, list, r.at.field.what, r.at.field.pos.Line, list, pt.name)
			c.file = saved
		}
	}
}

// typeAskedVia names the private type whose parameter tp is, and the
// field that asks marker of it, for a refusal of an argument that lacks
// it: ", as Cache asks it at a.dx:7"; "" for any other parameter.
func (c *Checker) typeAskedVia(tp *types.TypeParam, marker string) string {
	name, ok := c.infer.typeOwners[tp]
	if !ok {
		return ""
	}
	o := c.infer.origins[tp][marker]
	if o == nil {
		return ""
	}
	return fmt.Sprintf(", as %s asks it at %s%s", name, o.where(), c.through(o, marker))
}

// typeOwner is the type name of the private type whose parameter tp is.
func typeOwner(pts []*privType, tp *types.TypeParam) *types.TypeName {
	for _, pt := range pts {
		for _, x := range pt.tps {
			if x == tp {
				return pt.n.Obj
			}
		}
	}
	return nil
}

// indexOfParam is tp's index among pt's declared parameters.
func indexOfParam(pt *privType, tp *types.TypeParam) int {
	for i, x := range pt.n.TypeParams {
		if x == tp {
			return i
		}
	}
	return 0
}

// boundItemFix rewrites tp's item in its declaration's brackets without
// the marker bounds drop says go, keeping the rest as written. Nil when
// the source does not read as the declaration says.
func boundItemFix(file string, atp *ast.TypeParam, tp *types.TypeParam, src []byte, drop func(string) bool) *token.Fix {
	off := atp.At.Offset
	if src == nil || off < 0 || off+len(atp.Name) > len(src) || string(src[off:off+len(atp.Name)]) != atp.Name {
		return nil
	}
	end, ok := boundListEnd(src, off)
	if !ok {
		return nil
	}
	item := string(src[off:end])
	colon := strings.Index(item, ":")
	if colon < 0 {
		return nil
	}
	parts := splitTopPlus(item[colon+1:])
	if len(parts) != len(atp.Bounds) {
		return nil
	}
	var stay []string
	for j, part := range parts {
		if j < len(tp.Bounds) {
			if m := markerOf(tp.Bounds[j]); m != "" && drop(m) {
				continue
			}
		}
		stay = append(stay, strings.TrimSpace(part))
	}
	text := atp.Name
	if len(stay) > 0 {
		text += ": " + strings.Join(stay, " + ")
	}
	return &token.Fix{Title: fmt.Sprintf("Remove the marker bounds of %s", atp.Name), Edits: []token.Edit{{File: file, Off: off, End: end, New: text}}}
}
