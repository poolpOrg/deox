package checker

import (
	"fmt"
	"path/filepath"
	"sort"

	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// A handle to a handle, ref ref T in any nesting of ref and ref mut, is
// refused wherever it would be made (#1413): nothing is reached through
// one, since a field or a method is found through one handle (#1388,
// #1408). A written type and a ref of a value that is a handle are
// refused where they are written. A generic function or type that
// writes ref T, or ref of a value of type T, makes one in each instance
// whose T is a handle, and that instance is refused where it is made,
// naming the type argument.

// refWritten is where ref T is written for a type parameter T, and
// how: kw is the source's spelling, ref, shared or ref mut, which the
// refusal names (#2223).
type refWritten struct {
	at   token.Pos
	file string
	kw   string
	// name is the type parameter's, as written there: a caller's
	// parameter that reaches it is named beside it (syntax's review of
	// #2226).
	name string
}

// refKeyword is how a ref is spelled in the source: shared, ref mut
// (refused, but still named so), or ref.
func refKeyword(mut, shared bool) string {
	switch {
	case shared:
		return "shared"
	case mut:
		return "ref mut"
	}
	return "ref"
}

// handleArg is a type argument that is a handle, given to a generic
// type where it is written or inferred.
type handleArg struct {
	tp   *types.TypeParam
	arg  types.Type
	of   string // the type it is given to, as written: Box[ref Counter]
	at   token.Pos
	file string
}

// isHandle reports whether t is a ref or a ref mut.
func isHandle(t types.Type) bool {
	if t == nil {
		return false
	}
	_, ok := types.Underlying(t).(*types.Ref)
	return ok
}

// handleOfHandle refuses a written ref of a handle and reports whether
// it did.
func (c *Checker) handleOfHandle(ref *types.Ref, at token.Pos) bool {
	if !isHandle(ref.Elem) {
		return false
	}
	c.errorf(at, "%s is a handle to a handle, which is refused: nothing is reached through it, as a field or a method is found through one handle; write %s", ref, ref.Elem)
	return true
}

// noteRefParam records that ref T is written for the type parameter
// t, when it is one, spelled kw.
func (c *Checker) noteRefParam(t types.Type, kw string, at token.Pos) {
	tp, ok := t.(*types.TypeParam)
	if !ok || tp.Unit != nil {
		return
	}
	if c.refParams == nil {
		c.refParams = map[*types.TypeParam]refWritten{}
	}
	if _, seen := c.refParams[tp]; !seen {
		c.refParams[tp] = refWritten{at: at, file: c.file, kw: kw, name: tp.Name}
	}
}

// noteHandleArg records a handle given to a generic type as a type
// argument, and a type parameter given as one: Box[T] written in a
// generic function makes Box[ref X] in its instance with ref X for T,
// so Box's ref T is carried to that T (checkHandleInstances).
func (c *Checker) noteHandleArg(tp *types.TypeParam, arg types.Type, of func() string, at token.Pos) {
	if ap, ok := arg.(*types.TypeParam); ok {
		c.paramArgs = append(c.paramArgs, [2]*types.TypeParam{tp, ap})
		return
	}
	if !isHandle(arg) {
		return
	}
	c.handleArgs = append(c.handleArgs, handleArg{tp: tp, arg: arg, of: of(), at: at, file: c.file})
}

// checkHandleInstances refuses each instance whose type argument is a
// handle for a type parameter written as ref T. A T bound to the
// caller's own type parameter, at a call or as a generic type's type
// argument, carries the ref T to the caller's instances.
func (c *Checker) checkHandleInstances() {
	if len(c.refParams) == 0 {
		return
	}
	for changed := true; changed; {
		changed = false
		for _, pa := range c.paramArgs {
			if w, ok := c.refParams[pa[0]]; ok {
				if _, seen := c.refParams[pa[1]]; !seen {
					c.refParams[pa[1]] = w
					changed = true
				}
			}
		}
		for _, ic := range c.instCalls {
			for tp, b := range ic.binds {
				w, ok := c.refParams[tp]
				if !ok {
					continue
				}
				if bp, isParam := b.(*types.TypeParam); isParam {
					if _, seen := c.refParams[bp]; !seen {
						c.refParams[bp] = w
						changed = true
					}
				}
			}
		}
	}
	type refusal struct {
		file string
		at   token.Pos
		msg  string
	}
	var out []refusal
	seen := map[string]bool{}
	add := func(file string, at token.Pos, msg string) {
		key := fmt.Sprint(file, at)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, refusal{file, at, msg})
	}
	why := func(tp *types.TypeParam, b types.Type, w refWritten) string {
		reaches := ""
		if w.name != tp.Name {
			reaches = ", which " + tp.Name + " reaches,"
		}
		return fmt.Sprintf("has %s for %s, a handle, and the %s %s written at %s:%s%s would make a handle to a handle, which is refused: nothing is reached through it, as a field or a method is found through one handle", b, tp.Name, w.kw, w.name, filepath.Base(w.file), w.at, reaches)
	}
	for _, ic := range c.instCalls {
		// In order of the type parameters, for one message per call.
		tps := make([]*types.TypeParam, 0, len(ic.binds))
		for tp := range ic.binds {
			tps = append(tps, tp)
		}
		sort.Slice(tps, func(i, j int) bool { return tps[i].Index < tps[j].Index })
		for _, tp := range tps {
			b := ic.binds[tp]
			w, ok := c.refParams[tp]
			if !ok || !isHandle(b) {
				continue
			}
			add(ic.file, ic.at, fmt.Sprintf("this instance of %s %s", ic.fn.Name(), why(tp, b, w)))
		}
	}
	for _, ha := range c.handleArgs {
		if w, ok := c.refParams[ha.tp]; ok {
			add(ha.file, ha.at, ha.of+" "+why(ha.tp, ha.arg, w))
		}
	}
	saved := c.file
	for _, r := range out {
		// Reported in the file the instance is made in: the pass runs
		// after every file, when c.file is the last one checked.
		c.file = r.file
		c.errorf(r.at, "%s", r.msg)
	}
	c.file = saved
}
