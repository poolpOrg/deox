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
	// A method's receiver type's parameter learns for that method
	// alone, as a where on it: keyed by the method too.
	recv := map[recvParam][]string{}
	for _, fd := range e.p.funcs {
		if fd.decl == nil || fd.decl.Pub || fd.decl.Body == nil || fd.obj == nil || fd.obj.Sig == nil {
			continue
		}
		markers := writtenEffectMarkers(fd)
		if len(markers) == 0 {
			continue
		}
		tps := c.ownParams(fd)
		rtps := c.recvParams(fd)
		if len(tps) == 0 && len(rtps) == 0 {
			continue
		}
		want := DeclaredEffects(fd.decl.Attrs)
		before := e.ownSources(fd, want)
		if len(before) == 0 {
			continue
		}
		for _, tp := range rtps {
			for _, m := range markers {
				if hasWhereMarker(fd.obj, tp, m) {
					continue
				}
				fd.obj.RecvWhere = append(fd.obj.RecvWhere, types.RecvBound{Param: tp, Bounds: []types.Type{c.markerType(m)}})
				after := e.ownSources(fd, want)
				gone, ok := firstGone(before, after)
				if !ok {
					fd.obj.RecvWhere = fd.obj.RecvWhere[:len(fd.obj.RecvWhere)-1]
					continue
				}
				c.learnedRecvEffect(fd, tp, m, fd.file, gone, nil, nil)
				recv[recvParam{fd.obj, tp}] = append(recv[recvParam{fd.obj, tp}], m)
				before = after
			}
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
				c.learnedEffect(fd, tp, m, gone, nil, nil)
				learned[tp] = append(learned[tp], m)
				before = after
			}
		}
	}
	closures := false
	for _, ic := range c.instCalls {
		closures = closures || len(ic.closures) > 0
	}
	if len(learned) == 0 && len(recv) == 0 && !closures {
		return
	}
	asked := func(ic instCall, tp *types.TypeParam) []string {
		if ms := learned[tp]; len(ms) > 0 {
			return ms
		}
		return recv[recvParam{ic.fn, tp}]
	}
	// A private caller that passes its own T asks what the callee
	// asks, as it does of the other bounds; a private method passing
	// its receiver type's T asks it as a where of its own.
	for changed := true; changed; {
		changed = false
		for i := range c.instCalls {
			if c.learnFromClosures(&c.instCalls[i], learned) {
				changed = true
			}
		}
		for _, ic := range c.instCalls {
			for tp, b := range ic.binds {
				btp, isParam := b.(*types.TypeParam)
				if !isParam {
					continue
				}
				for _, m := range asked(ic, tp) {
					if op, owned := c.infer.owners[btp]; owned && !op.fd.decl.Pub {
						if types.HasMarker(btp, m) {
							continue
						}
						btp.Bounds = append(btp.Bounds, c.markerType(m))
						c.learnedEffectAt(op.fd, btp, m, ic.file, ic.at, tp, ic.fn)
						learned[btp] = append(learned[btp], m)
						changed = true
						continue
					}
					cfd := e.declOf(ic.caller)
					if cfd == nil || cfd.decl.Pub || !c.ofReceiverType(ic.caller, btp) || hasWhereMarker(ic.caller, btp, m) {
						continue
					}
					ic.caller.RecvWhere = append(ic.caller.RecvWhere, types.RecvBound{Param: btp, Bounds: []types.Type{c.markerType(m)}})
					c.learnedRecvEffect(cfd, btp, m, ic.file, ic.at, tp, ic.fn)
					recv[recvParam{ic.caller, btp}] = append(recv[recvParam{ic.caller, btp}], m)
					changed = true
				}
			}
		}
	}
	// What the body checks of a written bound at each call, against
	// the type bound to it, is checked here for a learned one.
	// A bare T passed on is the instance check's (instances), which
	// names the drop; a caller's where counts as its bound.
	seen := map[string]bool{}
	for _, ic := range c.instCalls {
		for tp, arg := range ic.binds {
			own := learned[tp]
			ms := own
			if len(ms) == 0 {
				ms = recv[recvParam{ic.fn, tp}]
			}
			for _, m := range ms {
				if _, bare := arg.(*types.TypeParam); bare && len(own) > 0 {
					continue
				}
				var why string
				ok := true
				withWhere(ic.caller, func() { why, ok = c.implements(arg, c.markerType(m).(*types.Named)) })
				key := fmt.Sprint(ic.file, ic.at, tp.Name, m)
				if ok || seen[key] {
					continue
				}
				seen[key] = true
				saved := c.file
				c.file = ic.file
				if len(own) > 0 {
					c.errorf(ic.at, "%s, and %s does not satisfy %s: %s", c.askedAt(tp, m), arg, m, why)
				} else {
					c.errorf(ic.at, "%s is declared only where %s: %s (%s), and %s does not satisfy %s: %s", e.name(ic.fn), tp.Name, m, c.askedAtRecv(ic.fn, tp, m), arg, m, why)
				}
				c.file = saved
			}
		}
	}
}

// recvParam is a method's receiver type's parameter, for that method.
type recvParam struct {
	fn *types.Func
	tp *types.TypeParam
}

// recvParams are fd's receiver type's parameters, when fd is a method
// of a generic type.
func (c *Checker) recvParams(fd *funcDecl) []*types.TypeParam {
	var out []*types.TypeParam
	for _, tp := range fd.obj.Sig.TypeParams {
		if tp.Unit == nil && !tp.IsConst() && c.ofReceiverType(fd.obj, tp) {
			out = append(out, tp)
		}
	}
	return out
}

// hasWhereMarker reports whether tp has marker for fn's body: as its
// own bound or as one of fn's where.
func hasWhereMarker(fn *types.Func, tp *types.TypeParam, marker string) bool {
	has := false
	withWhere(fn, func() { has = types.HasMarker(tp, marker) })
	return has
}

// withWhere runs f with the receiver type's parameters of the method fn
// narrowed as its where says, as its body is checked (checkBody).
func withWhere(fn *types.Func, f func()) {
	if fn == nil || len(fn.RecvWhere) == 0 {
		f()
		return
	}
	type saved struct {
		tp     *types.TypeParam
		bounds []types.Type
	}
	var undo []saved
	for _, rb := range fn.RecvWhere {
		undo = append(undo, saved{rb.Param, rb.Param.Bounds})
		rb.Param.Bounds = append(append([]types.Type(nil), rb.Param.Bounds...), rb.Bounds...)
	}
	defer func() {
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i].tp.Bounds = undo[i].bounds
		}
	}()
	f()
}

// declOf is the declaration of the package's function fn, or nil.
func (e *effectsPass) declOf(fn *types.Func) *funcDecl {
	for _, fd := range e.p.funcs {
		if fd.obj == fn {
			return fd
		}
	}
	return nil
}

// learnedRecvEffect records marker as learned for the method fd's
// receiver type's parameter tp, as learn does for a where.
func (c *Checker) learnedRecvEffect(fd *funcDecl, tp *types.TypeParam, marker, file string, pos token.Pos, via *types.TypeParam, viaFn *types.Func) {
	c.recvOrigins(fd)[recvKey(tp, marker)] = &boundOrigin{file: file, pos: pos, via: via, viaFn: viaFn}
	c.info.Asked[fd.obj] = append(c.info.Asked[fd.obj], AskedBound{Param: tp.Name, Marker: marker, Recv: true, File: file, Line: pos.Line})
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
	withWhere(fd.obj, func() {
		scratch.collect(ef)
		scratch.traps(ef)
	})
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
func (c *Checker) learnedEffect(fd *funcDecl, tp *types.TypeParam, marker string, pos token.Pos, via *types.TypeParam, viaFn *types.Func) {
	c.learnedEffectAt(fd, tp, marker, fd.file, pos, via, viaFn)
}

func (c *Checker) learnedEffectAt(fd *funcDecl, tp *types.TypeParam, marker, file string, pos token.Pos, via *types.TypeParam, viaFn *types.Func) {
	c.inferInit()
	if c.infer.origins[tp] == nil {
		c.infer.origins[tp] = map[string]*boundOrigin{}
	}
	c.infer.origins[tp][marker] = &boundOrigin{file: file, pos: pos, via: via, viaFn: viaFn}
	c.info.Asked[fd.obj] = append(c.info.Asked[fd.obj], AskedBound{Param: tp.Name, Marker: marker, File: file, Line: pos.Line})
}

// learnFromClosures asks, of a private function's own type parameter
// that a closure passed for ic's bare T captures a value of, the effects
// T is bounded by: the callee drops the closure, and its drop drops the
// capture (#2228). It is what passing the value itself, nb(u), asks of
// U, and the instance check reads the capture against it (fnDrop). It
// says whether it learned one.
func (c *Checker) learnFromClosures(ic *instCall, learned map[*types.TypeParam][]string) bool {
	changed := false
	for _, ce := range ic.closures {
		cl := c.info.Closures[ce.lit]
		if cl == nil || !cl.Escapes {
			// One that does not outlive the call drops none of its
			// captures (fnDrop).
			continue
		}
		for _, eff := range []Effect{NoBlock, NoAlloc, NoPanic, Realtime} {
			if markerEffects(ce.tp)&eff == 0 {
				continue
			}
			m := markerNames[eff]
			for _, v := range cl.Captures {
				if cl.ByRef[v] {
					continue
				}
				mentionsParam(v.Type, func(btp *types.TypeParam) bool {
					op, owned := c.infer.owners[btp]
					if !owned || op.fd.decl.Pub || types.HasMarker(btp, m) {
						return false
					}
					btp.Bounds = append(btp.Bounds, c.markerType(m))
					c.learnedEffectAt(op.fd, btp, m, ic.file, ic.at, ce.tp, ic.fn)
					learned[btp] = append(learned[btp], m)
					changed = true
					return false
				})
			}
		}
	}
	return changed
}
