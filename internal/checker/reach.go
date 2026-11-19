package checker

import (
	"fmt"

	"github.com/poolpOrg/aljunalang/internal/types"
)

// What a value can lead to (SPEC §2.9, the run-time count of a borrow
// made for one expression). A borrow read through a ref mut handle and
// handed to a call is in danger only when the code that runs while it
// is held could find another handle to the same object, and that can
// be told from types: the callee has its arguments, what they lead to,
// and the package-level values, and nothing else.

// mutReach is the set of mutable boxes a value of some type can lead
// to: one key per boxed type (boxKey), or everything when the type
// hides what it holds (an interface, a closure, a type parameter).
type mutReach struct {
	any   bool
	boxes map[string]bool
}

func (r *mutReach) has(box string) bool {
	return r != nil && (r.any || r.boxes[box])
}

func (r *mutReach) add(o *mutReach) {
	r.any = r.any || o.any
	for k := range o.boxes {
		r.boxes[k] = true
	}
}

// boxKey names the objects a `ref mut T` leads to. Every instance of a
// generic type shares one key, since a type parameter may stand for
// any of them, and every box of an unnamed type shares another.
func boxKey(elem types.Type) string {
	if n, ok := elem.(*types.Named); ok {
		return fmt.Sprintf("%p", n.Origin())
	}
	return "*"
}

// reachOf returns what a value of type t can lead to, through fields,
// payloads, elements and handles of either kind. It is computed once
// per type.
func (c *Checker) reachOf(t types.Type) *mutReach {
	if t == nil {
		return nil
	}
	if r, ok := c.reach[t]; ok {
		return r
	}
	r := &mutReach{boxes: map[string]bool{}}
	walkReach(t, r, map[types.Type]bool{})
	if c.reach == nil {
		c.reach = map[types.Type]*mutReach{}
	}
	c.reach[t] = r
	return r
}

func walkReach(t types.Type, r *mutReach, seen map[types.Type]bool) {
	if t == nil || r.any || seen[t] {
		return
	}
	seen[t] = true
	switch x := t.(type) {
	case *types.Signature:
		// A closure owns an environment that nothing describes; a named
		// function has none.
		if !x.Plain {
			r.any = true
		}
	case *types.TypeParam:
		if !x.IsConst() {
			r.any = true
		}
	case *types.AssocRef, *types.Interface:
		r.any = true
	case *types.Slice:
		walkReach(x.Elem, r, seen)
	case *types.Array:
		walkReach(x.Elem, r, seen)
	case *types.Chan:
		walkReach(x.Elem, r, seen)
	case *types.Tuple:
		for _, e := range x.Elems {
			walkReach(e, r, seen)
		}
	case *types.Ref:
		if x.Mut {
			r.boxes[boxKey(x.Elem)] = true
		}
		walkReach(x.Elem, r, seen)
	case *types.Weak:
		// upgrade() makes a handle of it.
		if x.Mut {
			r.boxes[boxKey(x.Elem)] = true
		}
		walkReach(x.Elem, r, seen)
	case *types.Named:
		for _, a := range x.Args {
			walkReach(a, r, seen)
		}
		walkReach(x.Underlying(), r, seen)
	case *types.Struct:
		for _, f := range x.Fields {
			walkReach(f.Type, r, seen)
		}
	case *types.Enum:
		for _, v := range x.Variants {
			for _, f := range v.Fields {
				walkReach(f.Type, r, seen)
			}
		}
	}
}

// reaches reports whether a value of type t can lead to a mutable box
// of the kind box.
func (c *Checker) reaches(t types.Type, box string) bool {
	return c.reachOf(t).has(box)
}

// noteGlobal records what a package-level value can lead to: every
// function can read it, whatever it is given.
func (c *Checker) noteGlobal(t types.Type) {
	if c.globalReach == nil {
		c.globalReach = &mutReach{boxes: map[string]bool{}}
	}
	c.globalReach.add(c.reachOf(t))
}
