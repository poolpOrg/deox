package checker

import (
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// A slice is a view: a pointer and a length into storage that something
// else owns. Copying it is free, which is why it is trivially copyable,
// and it is a borrow all the same (SPEC §2.2): a variable that holds one
// is tracked like any borrow local, and no other type may hold one.

// isView reports whether t is a slice, or a borrow of what an arena
// made, `borrow T`, or an Option of one, which a tree's links are.
func isView(t types.Type) bool {
	if t == nil {
		return false
	}
	if _, ok := types.Underlying(t).(*types.Slice); ok {
		return true
	}
	return arenaView(t)
}

// arenaView reports whether t is `borrow T` or `Option[borrow T]`.
func arenaView(t types.Type) bool {
	if types.ArenaPtr(t) != nil {
		return true
	}
	n, ok := t.(*types.Named)
	return ok && n.Obj != nil && n.Obj.Name() == "Option" && n.Obj.Pkg != nil && n.Obj.Pkg.Name == "prelude" && len(n.Args) == 1 && types.ArenaPtr(n.Args[0]) != nil
}

// holdsView reports whether a value of type t is, or carries, a slice:
// in a tuple, an array, a handle, a channel or a type argument.
func holdsView(t types.Type) bool {
	switch x := t.(type) {
	case nil:
		return false
	case *types.Slice:
		return true
	case *types.Ptr:
		return x.Arena
	case *types.Array:
		return holdsView(x.Elem)
	case *types.Tuple:
		for _, e := range x.Elems {
			if holdsView(e) {
				return true
			}
		}
	case *types.Ref:
		return holdsView(x.Elem)
	case *types.Weak:
		return holdsView(x.Elem)
	case *types.Chan:
		return holdsView(x.Elem)
	case *types.Named:
		for _, a := range x.Args {
			if holdsView(a) {
				return true
			}
		}
		// An @arena struct holds borrows of its arena's values.
		return isView(x) || types.IsArenaType(x)
	}
	return false
}

// noViewIn reports a slice stored inside another value: what holds it
// would carry a borrow out of the scope that made it.
func (c *Checker) noViewIn(t types.Type, where string, pos token.Pos) bool {
	if !holdsView(t) {
		return true
	}
	if !holdsSlice(t) {
		c.errorf(pos, "%s holds a borrow of what an arena made and cannot be kept in %s (SPEC §2.2): only a value of the same arena may hold one, and only the arena's scope may use it (docs/arenas.md)", t, where)
		return false
	}
	c.errorf(pos, "a slice is a borrow of the storage it views and cannot be kept in %s (SPEC §2.2); keep a List or an array, or the bounds, and slice where the view is used", where)
	return false
}

// declareView registers a variable that holds a slice as a borrow local
// from its declaration, with whatever places it views so far, so that a
// later assignment has a borrow to extend.
func (c *Checker) declareView(v *types.Var, op *operand, pos token.Pos) {
	v.Borrowed = true
	var places []borrowPlace
	var root *types.Var
	if op != nil {
		places = c.placesOf(op)
		root = op.v
	}
	if len(places) > 0 {
		c.recordBorrowOf(v, root, places, pos)
		return
	}
	if c.fn.sources == nil {
		c.fn.sources = map[*types.Var][]borrowPlace{}
	}
	c.fn.sources[v] = []borrowPlace{}
	c.fn.borrows = append(c.fn.borrows, activeBorrow{holder: v, pos: pos})
}

// covers reports whether a borrow of q already holds everything a
// borrow of p would.
func (q borrowPlace) covers(p borrowPlace) bool {
	if q.root != p.root || q.depth != p.depth || (p.deep && !q.deep) || len(q.path) > len(p.path) {
		return false
	}
	for i, name := range q.path {
		if p.path[i] != name {
			return false
		}
	}
	return true
}

// reassignView checks `s = rhs` where s holds a slice. The variable goes
// on borrowing everything it was ever given, since which assignment ran
// last is not known where it is used next; so it now borrows the places
// of rhs too, until its own scope ends. A place it did not hold before
// must outlive it, and cannot be taken up inside a loop or a closure:
// code checked before this point would run again while s views it.
func (c *Checker) reassignView(v *types.Var, rhs *operand, pos token.Pos) {
	if rhs.mode != value {
		return
	}
	if rhs.tempRef || rhs.mixed {
		c.errorf(rhs.pos, "this borrows a temporary that is destroyed at the end of the statement; bind the owner to a name first, then borrow from it")
		return
	}
	old, _ := c.sourcesOf(v)
	if v.IsParam {
		// What the caller passed: the parameter may be narrowed, and
		// nothing else, since the caller goes on tracking its variable
		// as a view of what it was before the call.
		old = []borrowPlace{{root: v}}
	}
	var fresh []borrowPlace
	for _, p := range c.placesOf(rhs) {
		held := false
		for _, q := range old {
			if q.covers(p) {
				held = true
				break
			}
		}
		if !held {
			fresh = append(fresh, p)
		}
	}
	if len(fresh) == 0 {
		return
	}
	if len(rhs.derefs) > 0 {
		c.errorf(pos, "cannot make %s view %s here: it is read through a ref mut handle, and the object counts a borrow only where a variable is declared. Declare a new variable for this view", v.Name(), fresh[0])
		return
	}
	if v.IsParam {
		c.errorf(pos, "cannot make the mut parameter %s view %s: the caller's variable would go on viewing it after the call, untracked. Narrow %s itself (%s = %s[a..b]), or return the bounds", v.Name(), fresh[0], v.Name(), v.Name(), v.Name())
		return
	}
	if v.Depth < c.fn.depth {
		c.errorf(pos, "cannot make %s view %s inside a closure: the closure may run at any time, and %s is not held where %s is used around it; pass the view to the closure, or return it", v.Name(), fresh[0], fresh[0], v.Name())
		return
	}
	if c.fn.varLoop[v] < c.fn.loopDepth {
		c.errorf(pos, "cannot make %s view %s inside a loop: on the next round %s would still view it at the top of the body, where nothing holds %s yet. Give %s a view of %s where it is declared, or declare it inside the loop", v.Name(), fresh[0], v.Name(), fresh[0], v.Name(), fresh[0])
		return
	}
	for _, p := range fresh {
		if !c.outlives(p.root, v) {
			c.errorf(pos, "cannot make %s view %s: %s is declared in a block that ends before %s does; declare %s where %s is declared", v.Name(), p, p.root.Name(), v.Name(), p.root.Name(), v.Name())
			return
		}
	}
	all := append(append([]borrowPlace{}, old...), fresh...)
	for fs := c.fn; fs != nil; fs = fs.outer {
		if _, ok := fs.sources[v]; !ok {
			continue
		}
		fs.sources[v] = all
		for i := range fs.borrows {
			if fs.borrows[i].holder == v {
				fs.borrows[i].places = all
			}
		}
		break
	}
	v.Root = placesRoot(all)
}

// outlives reports whether the variable r is still alive wherever v is:
// it is a parameter, a package-level value, a variable of an enclosing
// function, or declared in the scope of v or one around it.
func (c *Checker) outlives(r, v *types.Var) bool {
	if r.IsParam || r.Pkg != nil || r.Depth < v.Depth {
		return true
	}
	s := c.fn.scope
	for s != nil && s.LookupLocal(v.Name()) != types.Object(v) {
		s = s.Parent
	}
	for ; s != nil; s = s.Parent {
		if s.LookupLocal(r.Name()) == types.Object(r) {
			return true
		}
	}
	return false
}

// placesRoot is the one variable every place leads to, for a borrow a
// function may return, or nil.
func placesRoot(places []borrowPlace) *types.Var {
	if len(places) == 0 {
		return nil
	}
	root := places[0].root
	for _, p := range places {
		if borrowRoot(p.root) != borrowRoot(root) || p.depth > 0 || p.deep {
			// Several sources, or read through a handle: not a borrow
			// of one variable, and so not one a function may return.
			return nil
		}
	}
	return root
}

// holdsSlice reports whether a value of type t is, or carries, a slice,
// as holdsView does but for the borrows of what an arena made.
func holdsSlice(t types.Type) bool {
	switch x := t.(type) {
	case *types.Slice:
		return true
	case *types.Array:
		return holdsSlice(x.Elem)
	case *types.Tuple:
		for _, e := range x.Elems {
			if holdsSlice(e) {
				return true
			}
		}
	case *types.Ref:
		return holdsSlice(x.Elem)
	case *types.Weak:
		return holdsSlice(x.Elem)
	case *types.Chan:
		return holdsSlice(x.Elem)
	case *types.Named:
		for _, a := range x.Args {
			if holdsSlice(a) {
				return true
			}
		}
		_, ok := types.Underlying(x).(*types.Slice)
		return ok
	}
	return false
}
