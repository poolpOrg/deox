package checker

import "github.com/poolpOrg/deox/internal/types"

// IfaceImpls is the checked program's map from each interface to the
// concrete types it boxes into it anywhere (Info.IfaceBoxes), which
// types.CanCycle reads (#2010): a struct that holds an interface value is
// a cycle candidate when one of them can reach back to it. A value of a
// type parameter boxed into an interface counts as each type the
// parameter is bound to anywhere in the program, by a call or a type's
// instance: more than the instances that box it, never fewer. A generic
// function is never a value on its own (the checker asks for a closure
// around it), so its binds are always a call's, in Info.Calls. Made from
// the Info of a whole checked program, once code generation asks; it is
// not recorded, so a body recheck (TestRecheckRecordsTheSame) has
// nothing more to compare. The REPL, whose program grows by input while
// earlier values stay, does not use it: its map is open
// (types.OpenIfaceImpls).
func IfaceImpls(info *Info) *types.IfaceImpls {
	binds := map[*types.TypeParam]map[types.Type]bool{}
	bind := func(tp *types.TypeParam, t types.Type) {
		if binds[tp] == nil {
			binds[tp] = map[types.Type]bool{}
		}
		binds[tp][t] = true
	}
	for _, ci := range info.Calls {
		if ci == nil {
			continue
		}
		for tp, t := range ci.Binds {
			bind(tp, t)
		}
	}
	for _, t := range info.Types {
		n, ok := t.(*types.Named)
		if !ok || len(n.Args) == 0 {
			continue
		}
		o := n.Origin()
		for i, tp := range o.TypeParams {
			if i < len(n.Args) {
				bind(tp, n.Args[i])
			}
		}
	}
	m := map[*types.Named][]types.Type{}
	seen := map[*types.Named]map[string]bool{}
	add := func(iface *types.Named, t types.Type) {
		o := iface.Origin()
		if seen[o] == nil {
			seen[o] = map[string]bool{}
		}
		k := types.KeyString(t)
		if seen[o][k] {
			return
		}
		seen[o][k] = true
		m[o] = append(m[o], t)
	}
	for e, iface := range info.IfaceBoxes {
		t := info.Types[e]
		if t == nil || iface == nil {
			continue
		}
		for _, c := range concretes(t, binds) {
			add(iface, c)
		}
	}
	return types.NewIfaceImpls(m)
}

// concretes is t with each type parameter in it replaced by each type it
// is bound to, transitively, as far as a few rounds go: a binding that
// is itself a type parameter is followed, a cycle of them ends.
func concretes(t types.Type, binds map[*types.TypeParam]map[types.Type]bool) []types.Type {
	out := []types.Type{t}
	for round := 0; round < 4; round++ {
		var next []types.Type
		changed := false
		for _, u := range out {
			tps := typeParamsIn(u, map[types.Type]bool{})
			if len(tps) == 0 {
				next = append(next, u)
				continue
			}
			changed = true
			tp := tps[0]
			for b := range binds[tp] {
				next = append(next, types.Subst(u, map[*types.TypeParam]types.Type{tp: b}))
			}
		}
		out = next
		if !changed {
			break
		}
	}
	return out
}

// typeParamsIn is the type parameters t mentions.
func typeParamsIn(t types.Type, seen map[types.Type]bool) []*types.TypeParam {
	if t == nil || seen[t] {
		return nil
	}
	seen[t] = true
	switch x := t.(type) {
	case *types.TypeParam:
		return []*types.TypeParam{x}
	case *types.Ref:
		return typeParamsIn(x.Elem, seen)
	case *types.Tuple:
		var out []*types.TypeParam
		for _, e := range x.Elems {
			out = append(out, typeParamsIn(e, seen)...)
		}
		return out
	case *types.Array:
		return typeParamsIn(x.Elem, seen)
	case *types.Named:
		var out []*types.TypeParam
		for _, a := range x.Args {
			out = append(out, typeParamsIn(a, seen)...)
		}
		return out
	}
	return nil
}
