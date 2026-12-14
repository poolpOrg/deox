package checker

import (
	"fmt"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// A function that is not pub has its bounds inferred from its body
// (#608 step 14), and an effect it promises is part of what the body
// asks (part 5): a @noalloc fn keep[T](x: T) that drops x asks
// T: noalloc, and a @realtime function that calls its F asks F: fn(...)
// + realtime. The effects are known only once every body is checked,
// after the other bounds are learned, so these are learned in the
// effect pass itself, before it collects what each function reaches:
// a caller's instance is then checked against them (instances).
//
// Only the function's own promise asks: a function with no effect
// attribute, called from one that has it, learns nothing from that
// caller, whose own error names the call.

// learnEffectBounds adds to the type parameters of p's non-pub generic
// functions the effect markers their effect attributes ask of them.
func (e *effectsPass) learnEffectBounds() {
	c := e.c
	learned := map[*types.TypeParam][]string{}
	for _, fd := range e.p.funcs {
		if fd.decl == nil || fd.decl.Pub || fd.decl.Body == nil || fd.obj == nil || fd.obj.Sig == nil {
			continue
		}
		markers := writtenEffectMarkers(fd)
		if len(markers) == 0 {
			continue
		}
		tps := c.ownParams(fd)
		if len(tps) == 0 {
			continue
		}
		want := DeclaredEffects(fd.decl.Attrs)
		before := e.ownSources(fd, want)
		if len(before) == 0 {
			continue
		}
		for _, tp := range tps {
			for _, m := range markers {
				if types.HasMarker(tp, m) {
					continue
				}
				bound := c.markerType(m)
				tp.Bounds = append(tp.Bounds, bound)
				after := e.ownSources(fd, want)
				gone, ok := firstGone(before, after)
				if !ok {
					tp.Bounds = tp.Bounds[:len(tp.Bounds)-1]
					continue
				}
				c.learnedEffect(fd, tp, m, gone, nil)
				learned[tp] = append(learned[tp], m)
				before = after
			}
		}
	}
	if len(learned) == 0 {
		return
	}
	// A private caller that passes its own T asks what the callee
	// asks, as it does of the other bounds.
	for changed := true; changed; {
		changed = false
		for _, ic := range c.instCalls {
			for tp, b := range ic.binds {
				btp, isParam := b.(*types.TypeParam)
				op, owned := c.infer.owners[btp]
				if !isParam || !owned || op.fd.decl.Pub {
					continue
				}
				for _, m := range learned[tp] {
					if types.HasMarker(btp, m) {
						continue
					}
					btp.Bounds = append(btp.Bounds, c.markerType(m))
					c.learnedEffectAt(op.fd, btp, m, ic.file, ic.at, tp)
					learned[btp] = append(learned[btp], m)
					changed = true
				}
			}
		}
	}
	// What the body checks of a written bound at each call, against
	// the type bound to it, is checked here for a learned one.
	seen := map[string]bool{}
	for _, ic := range c.instCalls {
		for tp, arg := range ic.binds {
			for _, m := range learned[tp] {
				why, ok := c.implements(arg, c.markerType(m).(*types.Named))
				key := fmt.Sprint(ic.file, ic.at, tp.Name, m)
				if ok || seen[key] {
					continue
				}
				seen[key] = true
				saved := c.file
				c.file = ic.file
				c.errorf(ic.at, "%s, and %s does not satisfy %s: %s", c.askedAt(tp, m), arg, m, why)
				c.file = saved
			}
		}
	}
}

// writtenEffectMarkers are the markers of the effect attributes fd
// carries, the strongest of each chain: @realtime's realtime alone.
func writtenEffectMarkers(fd *funcDecl) []string {
	attrs := fd.decl.Attrs
	switch {
	case hasAttr(attrs, "realtime"):
		return []string{"realtime"}
	}
	var out []string
	if hasAttr(attrs, "nopanic") {
		out = append(out, "nopanic")
	} else if hasAttr(attrs, "noalloc") {
		out = append(out, "noalloc")
	}
	if hasAttr(attrs, "noblock") {
		out = append(out, "noblock")
	}
	return out
}

// ownSources collects fd's body in a scratch pass and returns the
// positions of its own operations that break an effect of want; its
// callees' effects are not known yet, and are not counted.
func (e *effectsPass) ownSources(fd *funcDecl, want Effect) []token.Pos {
	scratch := &effectsPass{c: e.c, p: e.p, funcs: map[*types.Func]*effectFunc{}, drops: map[types.Type][]*types.Func{}, closures: map[*ast.FuncLit]*effectFunc{}}
	ef := &effectFunc{fd: fd, keeps: allChecked}
	saved := e.c.file
	e.c.file = fd.file
	scratch.collect(ef)
	scratch.traps(ef)
	e.c.file = saved
	var out []token.Pos
	for _, src := range ef.sources {
		if src.breaks&want != 0 {
			out = append(out, src.pos)
		}
	}
	return out
}

// firstGone is the first position of before that after no longer has.
func firstGone(before, after []token.Pos) (token.Pos, bool) {
	left := map[token.Pos]int{}
	for _, p := range after {
		left[p]++
	}
	for _, p := range before {
		if left[p] > 0 {
			left[p]--
			continue
		}
		return p, true
	}
	return token.Pos{}, false
}

// learnedEffect records marker as learned for tp, asked by the
// operation at pos of fd's body, as learn does for the other bounds;
// via is the callee's parameter it is passed to, or nil.
func (c *Checker) learnedEffect(fd *funcDecl, tp *types.TypeParam, marker string, pos token.Pos, via *types.TypeParam) {
	c.learnedEffectAt(fd, tp, marker, fd.file, pos, via)
}

func (c *Checker) learnedEffectAt(fd *funcDecl, tp *types.TypeParam, marker, file string, pos token.Pos, via *types.TypeParam) {
	c.inferInit()
	if c.infer.origins[tp] == nil {
		c.infer.origins[tp] = map[string]*boundOrigin{}
	}
	c.infer.origins[tp][marker] = &boundOrigin{file: file, pos: pos, via: via}
	c.info.Asked[fd.obj] = append(c.info.Asked[fd.obj], AskedBound{Param: tp.Name, Marker: marker, File: file, Line: pos.Line})
}
