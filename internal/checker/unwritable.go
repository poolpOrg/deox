package checker

import (
	"fmt"
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/types"
)

// What a refusal advises is something the writer can write (#2232): a
// literal of a struct whose fields its package keeps to itself, the
// literal a prelude collection is written with, and what makes == or <
// work on a type that no method can be given.

// collLitAdvice is the refusal of a struct literal of a prelude List,
// Set or Map, Set[int]{}: each is written with the literal of SPEC
// §4.2, which it says. "" when t is none of the three.
func (c *Checker) collLitAdvice(t types.Type) string {
	kind := c.collKindOf(t)
	if kind == "" {
		return ""
	}
	if _, isStruct := types.Underlying(t).(*types.Struct); isStruct && c.sameOwner(t) {
		// The prelude's own Set[T]{ m: ... }.
		return ""
	}
	var args []string
	for _, a := range t.(*types.Named).Args {
		args = append(args, a.String())
	}
	elems := "[" + strings.Join(args, ", ") + "]"
	switch kind {
	case "list":
		return fmt.Sprintf("%s{...} is not how a list is written: an empty list is %s[], with its elements in the brackets (SPEC §4.2)", t, elems)
	case "set":
		return fmt.Sprintf("%s{...} is not how a set is written: an empty set is %s{}, with its elements in the braces (SPEC §4.2)", t, elems)
	}
	return fmt.Sprintf("%s{...} is not how a map is written: an empty map is %s{}, with its entries in the braces (SPEC §4.2)", t, elems)
}

// hiddenFields reports whether n is a struct of another package that
// keeps a field to itself, so that no literal of it can be written
// here.
func (c *Checker) hiddenFields(n *types.Named) bool {
	if n == nil || n.Obj == nil || n.Obj.Pkg == nil || c.sameOwner(n) {
		return false
	}
	st, ok := n.Underlying().(*types.Struct)
	if !ok {
		return false
	}
	for _, f := range st.Fields {
		if !f.Pub {
			return true
		}
	}
	return false
}

// makersOf names the exported functions of n's package that return an
// n, as a caller writes them: heap(...), or pkg.name(...) outside the
// prelude; at most three.
func makersOf(n *types.Named) []string {
	pkg := n.Obj.Pkg
	if pkg == nil || pkg.Scope == nil {
		return nil
	}
	var out []string
	for name, obj := range pkg.Scope.Names() {
		f, ok := obj.(*types.Func)
		if !ok || !f.Pub || f.Recv != nil || f.Sig == nil {
			continue
		}
		if r, ok := f.Sig.Result.(*types.Named); ok && r.Origin() == n.Origin() {
			if pkg.Name == "prelude" {
				out = append(out, name+"(...)")
			} else {
				out = append(out, pkg.Name+"."+name+"(...)")
			}
		}
	}
	sort.Strings(out)
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}

// makeAdvice says how to get an n whose fields are not the writer's:
// its empty value when it has one, else the functions that make one,
// else what its package offers.
func (c *Checker) makeAdvice(n *types.Named, withDefault bool) string {
	if withDefault && c.hasDefault(n) && c.droppedDefault(n) == "" {
		// As the call T() takes it: a type with a drop has no default
		// value, which nobody wrote (main's review of #2241).
		return fmt.Sprintf("%s() is an empty one", n)
	}
	if m := makersOf(n); len(m) > 0 {
		return "make one with " + strings.Join(m, " or ")
	}
	return fmt.Sprintf("make one with what package %s offers", n.Obj.Pkg.Name)
}

// hiddenLit is the refusal of a literal of n, a struct whose fields
// another package keeps.
func (c *Checker) hiddenLit(n *types.Named) string {
	return fmt.Sprintf("%s has fields that are not exported, so only package %s writes a literal of it; %s", n, n.Obj.Pkg.Name, c.makeAdvice(n, true))
}

// noMethodCompare says why no method can give t == or an order (SPEC
// §11.6), and what is compared instead; "" when one can. method is the
// method as the refusal names it, "an equals(other) -> bool".
func (c *Checker) noMethodCompare(t types.Type, marker, method string) string {
	what, name := "==", "equals"
	if marker == "ordered" {
		what, name = "order", "compare"
	}
	switch tt := t.(type) {
	case *types.Ref:
		return fmt.Sprintf("a handle has no %s, and none can be given to it: compare a field you give each object, as handles are not compared by identity (SPEC §11.6)", what)
	case *types.Signature:
		return fmt.Sprintf("a function value has no %s, and none can be given to it: compare what each computes, or a name kept beside it (SPEC §11.6)", what)
	case *types.Chan:
		return fmt.Sprintf("a channel has no %s, and none can be given to it (SPEC §11.6)", what)
	case *types.Named:
		if _, ok := tt.Underlying().(*types.Interface); ok {
			return fmt.Sprintf("an interface value has no %s, even when the types it holds have %s(): compare what a method of it gives (SPEC §11.6)", what, name)
		}
		if tt.Obj != nil && tt.Obj.Pkg != nil && !c.sameOwner(tt) {
			return fmt.Sprintf("%s is declared in package %s, which alone can give it %s method", t, tt.Obj.Pkg.Name, method)
		}
	}
	return ""
}
