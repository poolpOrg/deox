package cgen

import (
	"fmt"

	"github.com/poolpOrg/deox/internal/types"
)

// Option[T] over a handle type (ref, ref mut, weak, chan) or a borrow of
// an arena's value (borrow T, never NULL) is a nullable
// pointer: the handle itself for Some and NULL for None, so an optional
// handle costs one word rather than a tag plus padding plus the pointer.
// Every place that builds, tests or opens an Option goes through these
// helpers; the struct with a tag remains for every other payload.

// optNiche returns the payload type when t is an Option represented as a
// nullable pointer.
func (g *Gen) optNiche(t types.Type) (types.Type, bool) {
	n, ok := t.(*types.Named)
	if !ok || g.optionType == nil || n.Origin() != g.optionType || len(n.Args) != 1 {
		return nil, false
	}
	switch n.Args[0].(type) {
	case *types.Ref, *types.Weak, *types.Chan:
		return n.Args[0], true
	case *types.Ptr:
		if types.ArenaPtr(n.Args[0]) != nil {
			return n.Args[0], true
		}
	}
	return nil, false
}

// optSome builds an Option holding val.
// optTag is the tag of Option's variant of that name, Some or None, as
// the prelude declares it: what a C unit names DX_OPT_SOME and
// DX_OPT_NONE (writeUnit), and what the LLVM backend stores, so that no
// generator depends on the order of the variants.
func (g *Gen) optTag(name string) int {
	if g.optionType != nil {
		if e, ok := g.optionType.Underlying().(*types.Enum); ok {
			for _, v := range e.Variants {
				if v.Name == name {
					return v.Index
				}
			}
		}
	}
	// No prelude (a unit of a test): the declaration's order.
	return map[string]int{"Some": 0, "None": 1}[name]
}

func (g *Gen) optSome(t types.Type, val string) string {
	if _, ok := g.optNiche(t); ok {
		return "(" + val + ")"
	}
	return fmt.Sprintf("(%s){ .tag = DX_OPT_SOME, .u.v_Some = { ._0 = %s } }", g.cType(t), val)
}

// optNone builds an empty Option.
func (g *Gen) optNone(t types.Type) string {
	if _, ok := g.optNiche(t); ok {
		return fmt.Sprintf("((%s)NULL)", g.cType(t))
	}
	return fmt.Sprintf("(%s){ .tag = DX_OPT_NONE }", g.cType(t))
}

// optIsSome and optIsNone are C conditions on the Option at expr.
func (g *Gen) optIsSome(t types.Type, expr string) string {
	if _, ok := g.optNiche(t); ok {
		return fmt.Sprintf("(%s != NULL)", expr)
	}
	return fmt.Sprintf("(%s.tag == DX_OPT_SOME)", expr)
}

func (g *Gen) optIsNone(t types.Type, expr string) string {
	if _, ok := g.optNiche(t); ok {
		return fmt.Sprintf("(%s == NULL)", expr)
	}
	return fmt.Sprintf("(%s.tag == DX_OPT_NONE)", expr)
}

// optPayload is the place holding the payload of the Option at expr,
// valid only when it is Some.
func (g *Gen) optPayload(t types.Type, expr string) string {
	if _, ok := g.optNiche(t); ok {
		return expr
	}
	return expr + ".u.v_Some._0"
}

// optSetSome and optSetNone are C statements storing into the Option
// place o.
func (g *Gen) optSetSome(t types.Type, o, val string) string {
	if _, ok := g.optNiche(t); ok {
		return fmt.Sprintf("%s = %s;", o, val)
	}
	return fmt.Sprintf("%s.tag = DX_OPT_SOME; %s.u.v_Some._0 = %s;", o, o, val)
}

func (g *Gen) optSetNone(t types.Type, o string) string {
	if _, ok := g.optNiche(t); ok {
		return fmt.Sprintf("%s = NULL;", o)
	}
	return fmt.Sprintf("%s.tag = DX_OPT_NONE;", o)
}
