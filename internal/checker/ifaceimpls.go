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
	// The conversions no expression of IfaceBoxes records, which the
	// code generator boxes all the same (#2042): ? into Error (ConvBox),
	// Result.wrap's cause into Error, and task's lift of an Error into a
	// scope's error type that is an interface.
	addAll := func(to, from types.Type) {
		for _, tc := range concretes(to, binds) {
			n, ok := tc.(*types.Named)
			if !ok {
				continue
			}
			if it, ok := n.Underlying().(*types.Interface); !ok || it.Marker != "" {
				continue
			}
			for _, c := range concretes(from, binds) {
				if !types.Identical(c, n) {
					add(n, c)
				}
			}
		}
	}
	for _, cv := range info.Conversions {
		if cv != nil && cv.Kind == ConvBox {
			addAll(cv.To, cv.From)
		}
	}
	for _, ci := range info.Calls {
		if ci == nil || ci.Fn == nil || ci.Sig == nil || !ci.Fn.Builtin {
			continue
		}
		switch {
		case ci.Fn.Name() == "wrap" && ci.Fn.Pkg != nil && ci.Fn.Pkg.Name == "prelude" && ci.Sig.Recv != nil && len(ci.Sig.Params) == 1:
			// prelude's Result[T, E].wrap(msg) -> Result[T, Error]: E
			// boxed into Error when it is not one already. Pinned to
			// Result, so that another builtin named wrap is not read as
			// it (syntax's review).
			recv, ok1 := ci.Sig.Recv.Type.(*types.Named)
			res, ok2 := ci.Sig.Result.(*types.Named)
			if ok1 && ok2 && recv.Origin().Obj != nil && recv.Origin().Obj.Name() == "Result" && len(recv.Args) == 2 && len(res.Args) == 2 {
				addAll(res.Args[1], recv.Args[1])
			}
		case ci.Fn.Name() == "lift" && ci.Fn.Pkg != nil && ci.Fn.Pkg.Name == "task" && len(ci.Sig.Params) == 1:
			addAll(ci.Sig.Result, ci.Sig.Params[0].Type)
		}
	}
	// as? J gives a J value over the box of any type that implements J
	// (the finder): J holds each such type the program boxes anywhere.
	// One pass is enough: the finder makes no box, so the types it can
	// give a J over are those already in m, whatever boxed them, the
	// sources above included. DowncastIfaces is keyed by the interface,
	// not by a node, so a body rechecked without its as? J leaves J
	// there: the map is then wider, which costs candidates and frees
	// nothing (syntax's review).
	if info.Implements != nil {
		var boxed []types.Type
		for _, ds := range m {
			boxed = append(boxed, ds...)
		}
		for j := range info.DowncastIfaces {
			for _, d := range boxed {
				if info.Implements(d, j) && !types.Identical(d, j) {
					add(j, d)
				}
			}
		}
	}
	fnBinds := instanceBinds(info, binds)
	return types.NewIfaceImpls(m).WithCaptures(closureCaptures(info, fnBinds), func(t types.Type) []types.Type { return concretes(t, fnBinds) })
}

// instanceBinds is binds with, besides, the arguments of every instance
// of a generic type the program's expressions name anywhere in their
// types, not only at the top: a `shared Typed[int]` binds Typed's T to
// int (values' probe of #2140). Read by the closures' map and by a type
// parameter's node in CanCycle's graph (#2142); the interface map keeps
// its own binds.
func instanceBinds(info *Info, binds map[*types.TypeParam]map[types.Type]bool) map[*types.TypeParam]map[types.Type]bool {
	out := map[*types.TypeParam]map[types.Type]bool{}
	for tp, bs := range binds {
		out[tp] = map[types.Type]bool{}
		for b := range bs {
			out[tp][b] = true
		}
	}
	seen := map[types.Type]bool{}
	var walk func(t types.Type)
	walk = func(t types.Type) {
		if t == nil || seen[t] {
			return
		}
		seen[t] = true
		switch x := t.(type) {
		case *types.Ref:
			walk(x.Elem)
		case *types.Tuple:
			for _, e := range x.Elems {
				walk(e)
			}
		case *types.Array:
			walk(x.Elem)
		case *types.Slice:
			walk(x.Elem)
		case *types.Chan:
			walk(x.Elem)
		case *types.Signature:
			for _, p := range x.Params {
				walk(p.Type)
			}
			walk(x.Result)
		case *types.Named:
			o := x.Origin()
			for i, a := range x.Args {
				if i < len(o.TypeParams) {
					tp := o.TypeParams[i]
					if out[tp] == nil {
						out[tp] = map[types.Type]bool{}
					}
					out[tp][a] = true
				}
				walk(a)
			}
		}
	}
	for _, t := range info.Types {
		walk(t)
	}
	return out
}

// closureCaptures is, for each signature by its KeyString, the types the
// program's closures of that signature own in their environments
// (#1995): an escaping closure's captures that its environment's drop
// drops, not a borrow it reads from the caller's frame nor a task's
// capture by reference. A type parameter in a capture or in the
// signature counts as each type it is bound to, as for an interface.
func closureCaptures(info *Info, binds map[*types.TypeParam]map[types.Type]bool) map[string][]types.Type {
	fns := map[string][]types.Type{}
	seen := map[string]map[string]bool{}
	for _, ci := range info.Closures {
		if ci == nil || ci.Sig == nil || !ci.Escapes || len(ci.Captures) == 0 {
			continue
		}
		var owned []types.Type
		for _, v := range ci.Captures {
			if ci.ByRef[v] || (v.Borrowed && !ci.Copies[v]) {
				continue
			}
			owned = append(owned, concretes(v.Type, binds)...)
		}
		if len(owned) == 0 {
			continue
		}
		for _, sig := range concretes(ci.Sig, binds) {
			k := types.KeyString(sig)
			if seen[k] == nil {
				seen[k] = map[string]bool{}
			}
			for _, c := range owned {
				ck := types.KeyString(c)
				if !seen[k][ck] {
					seen[k][ck] = true
					fns[k] = append(fns[k], c)
				}
			}
		}
	}
	return fns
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
	case *types.Signature:
		// A signature's parameters and result: fn(T) -> string, a
		// generic holder's field, has an instance per bind of T (#1995,
		// values' probe of #2140).
		var out []*types.TypeParam
		for _, p := range x.Params {
			out = append(out, typeParamsIn(p.Type, seen)...)
		}
		return append(out, typeParamsIn(x.Result, seen)...)
	}
	return nil
}
