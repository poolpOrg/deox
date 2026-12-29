package checker

import (
	"fmt"
	"path/filepath"

	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Inferred bounds (SPEC §3.1, docs: #608 step 14). A function or a
// method that is not pub writes its type parameters bare, and the
// compiler infers each marker bound from what the body does with the
// parameter. The body is checked as any other; where a check fails
// because a parameter being inferred lacks a marker (a copy asks
// copyable, == equatable, a Set's element hashable and equatable, +
// ring, a task's capture shareable...), the error carries that need.
// The needs are learned as bounds, and the body is checked again with
// them, until it asks for nothing new: what is left are its own
// errors. A call is then checked against the bounds learned, as
// against bounds written, the message naming the line of the body that
// asks for each.
//
// Only the markers are inferred: a method called on a T still asks
// for an interface bound, written. A pub declaration states its
// bounds; a private type has those its fields ask inferred
// (typebounds.go), and a method that asks more narrows the method.

// need is a marker a type parameter being inferred lacks, for the
// check an error reports; via is the bound of a callee that asked for
// it, when the error is a call's.
type need struct {
	tp     *types.TypeParam
	marker string
	via    *types.TypeParam
}

// needs is an error's list of needs; a pointer, so Error stays
// comparable.
type needs []need

// boundOrigin is where a body asks for a marker it was inferred to
// need: the error the bare parameter met there, and the callee's
// parameter that asked for it, if the body passed it on; viaFn is the
// callee, where via is its receiver type's parameter, whose bound is
// that method's where.
type boundOrigin struct {
	file  string
	pos   token.Pos
	via   *types.TypeParam
	viaFn *types.Func
	// field is set for a bound a private type's field asks, via the
	// parameter of the private type the field holds (typebounds.go).
	field bool
}

// ownedParam is a type parameter whose bounds are inferred, and the
// declaration that does.
type ownedParam struct {
	fd *funcDecl
	p  *pkg
	// recv is set for a parameter of a method's receiver type: what is
	// learned narrows the method, as a where would, not the type.
	recv bool
}

// inferState is the checker's state for inferred bounds.
type inferState struct {
	// owners are the type parameters of the package's non-pub generic
	// functions and methods, by parameter, for the functions' own; a
	// receiver type's parameters are the method's to infer only while
	// it is checked (active).
	owners map[*types.TypeParam]ownedParam
	// active are the parameters being inferred now: those of the
	// bodies being checked, innermost last.
	active map[*types.TypeParam]ownedParam
	// pub are the own type parameters of the pub function whose body is
	// checked now: a marker it lacks is not learned but written, by the
	// fix of the error (pubbounds.go).
	pub map[*types.TypeParam]bool
	// origins says where each learned bound was asked for.
	origins map[*types.TypeParam]map[string]*boundOrigin
	// typeOwners names the private generic type whose parameter it is,
	// for a parameter whose bounds its fields ask (typebounds.go).
	typeOwners map[*types.TypeParam]string
	// checkedLog lists the bodies checked, in order: a body checked
	// again with what it was found to need undoes the bodies its first
	// check reached.
	checkedLog []*funcDecl
	// valueLog lists the package-level values a body's check reached
	// before their pass did and checked there (ensureValue), in order.
	// What such a check said and recorded is undone with the body's,
	// so the value is checked again: by the body when it reaches it
	// again, or by its own pass.
	valueLog []*valueDecl
	// recursive are the calls of a body that was being checked when
	// the call was reached, whose bounds were not all known then; they
	// are checked once every body is.
	recursive []recursiveCall
}

type recursiveCall struct {
	tp   *types.TypeParam
	arg  types.Type
	pos  token.Pos
	file string
}

func (c *Checker) inferInit() {
	if c.infer.owners == nil {
		c.infer.owners = map[*types.TypeParam]ownedParam{}
		c.infer.active = map[*types.TypeParam]ownedParam{}
		c.infer.origins = map[*types.TypeParam]map[string]*boundOrigin{}
	}
}

// collectInferred records the type parameters of p's non-pub generic
// functions, whose bounds are inferred.
func (c *Checker) collectInferred(p *pkg) {
	c.inferInit()
	for _, fd := range p.funcs {
		if fd.decl.Pub || fd.obj.Sig == nil {
			continue
		}
		for _, tp := range c.ownParams(fd) {
			c.infer.owners[tp] = ownedParam{fd: fd, p: p}
		}
	}
}

// ownParams are fd's own type parameters that can be inferred: not a
// receiver type's, not a constant's, not a unit's.
func (c *Checker) ownParams(fd *funcDecl) []*types.TypeParam {
	var out []*types.TypeParam
	for _, tp := range fd.obj.Sig.TypeParams {
		if tp.Unit != nil || tp.IsConst() || c.ofReceiverType(fd.obj, tp) {
			continue
		}
		out = append(out, tp)
	}
	return out
}

func (c *Checker) ofReceiverType(fn *types.Func, tp *types.TypeParam) bool {
	if fn.Recv == nil {
		return false
	}
	for _, r := range fn.Recv.Origin().TypeParams {
		if r == tp {
			return true
		}
	}
	return false
}

// inferredParams are the parameters whose bounds fd's body infers: its
// own, and, for a non-pub method, its receiver type's.
func (c *Checker) inferredParams(p *pkg, fd *funcDecl) map[*types.TypeParam]ownedParam {
	if fd.decl.Pub || fd.obj.Sig == nil || c.infer.owners == nil {
		return nil
	}
	out := map[*types.TypeParam]ownedParam{}
	for _, tp := range c.ownParams(fd) {
		out[tp] = ownedParam{fd: fd, p: p}
	}
	fn := fd.obj
	if fn.Recv != nil && fn.Sig.Recv != nil && !conditionalExempt[fn.Name()] {
		for _, tp := range fn.Recv.Origin().TypeParams {
			if tp.Unit == nil && !tp.IsConst() {
				out[tp] = ownedParam{fd: fd, p: p, recv: true}
			}
		}
	}
	return out
}

// checkBody checks fd's body, learning the bounds of the parameters it
// infers until it asks for nothing new.
func (c *Checker) checkBody(p *pkg, fd *funcDecl) {
	defer c.pubBounds(fd, len(c.errors))()
	c.inferInit()
	c.infer.checkedLog = append(c.infer.checkedLog, fd)
	params := c.inferredParams(p, fd)
	if len(params) == 0 && !c.infersModes(fd) && !hasFuncLit(fd.decl) && c.cfg.recheck == nil && !c.liesQualify(fd) {
		c.checkBodyOnce(p, fd)
		return
	}
	saved := c.infer.active
	c.infer.active = map[*types.TypeParam]ownedParam{}
	for k, v := range saved {
		c.infer.active[k] = v
	}
	for k, v := range params {
		c.infer.active[k] = v
	}
	defer func() { c.infer.active = saved }()
	var first []string
	probed := false
	for {
		m := c.markState()
		c.checkBodyOnce(p, fd)
		// The modes first: an error that makes a parameter kept asks
		// nothing more of the parameter's type (learnModes).
		learned := c.learnModes(fd, m.errors)
		// A result the body lends asks nothing of its type: the round
		// that learns it is checked again before any bound it asked,
		// T: copyable for a copy, is learned (lies.go, part 5).
		if c.learnLie(fd) {
			learned = true
		} else {
			if c.learn(fd, params, m.errors) {
				learned = true
			}
			if c.unkeepValues(fd) {
				learned = true
			}
		}
		if !learned {
			if c.cfg.recheck == nil {
				return
			}
			// A test's probe: the body is checked once more with
			// nothing new learned, and must record what it did.
			if probed {
				c.cfg.recheck(fd, first, c.probeOf(fd, m))
				return
			}
			probed, first = true, c.probeOf(fd, m)
		}
		c.rollback(m, fd)
	}
}

// probeOf is what a check of fd's body left, from the mark m on: its
// marks in Info and its errors.
func (c *Checker) probeOf(fd *funcDecl, m stateMark) []string {
	out := c.marksOf(fd.decl.Body)
	for _, e := range c.errors[m.errors:] {
		// The body's own: a declaration it reached first, a
		// package-level value, says its errors where it is checked,
		// which a second check of the body need not be (probe.go).
		if b := fd.decl.Body; b != nil && (e.File != fd.file || e.Pos.Line < fd.decl.At.Line || e.Pos.Line > b.End.Line) {
			continue
		}
		out = append(out, fmt.Sprintf("error %s: %s", e.Pos, e.Msg))
	}
	return out
}

// stateMark is how far the checker's lists reached before a body's
// check, to undo it.
type stateMark struct {
	errors, warnings, literals, fnPtrConvs, fieldArgs, pending, checked, recursive, values int
}

func (c *Checker) markState() stateMark {
	return stateMark{
		errors:     len(c.errors),
		warnings:   len(c.info.Warnings),
		literals:   len(c.literals),
		fnPtrConvs: len(c.fnPtrConvs),
		fieldArgs:  len(c.fieldArgs),
		pending:    len(c.pendingBounds),
		checked:    len(c.infer.checkedLog),
		values:     len(c.infer.valueLog),
		recursive:  len(c.infer.recursive),
	}
}

// rollback undoes a check of fd's body: what it recorded, and the
// bodies it checked on the way, which are checked again when reached,
// with what they learned kept.
func (c *Checker) rollback(m stateMark, fd *funcDecl) {
	c.errors = c.errors[:m.errors]
	c.unfailLengths(m.errors)
	c.clearMarks(fd.decl.Body)
	c.info.Warnings = c.info.Warnings[:m.warnings]
	c.literals = c.literals[:m.literals]
	c.fnPtrConvs = c.fnPtrConvs[:m.fnPtrConvs]
	c.fieldArgs = c.fieldArgs[:m.fieldArgs]
	c.pendingBounds = c.pendingBounds[:m.pending]
	c.infer.recursive = c.infer.recursive[:m.recursive]
	for _, other := range c.infer.checkedLog[m.checked:] {
		if other != fd {
			other.checked = false
			c.clearMarks(other.decl.Body)
		}
	}
	for _, vd := range c.infer.valueLog[m.values:] {
		vd.checked = false
	}
	c.infer.valueLog = c.infer.valueLog[:m.values]
	c.infer.checkedLog = c.infer.checkedLog[:m.checked]
	c.infer.checkedLog = append(c.infer.checkedLog, fd)
}

// learn adds to the parameters of params the markers the errors from
// index from on ask of them, and reports whether any is new.
func (c *Checker) learn(fd *funcDecl, params map[*types.TypeParam]ownedParam, from int) bool {
	learned := false
	for _, e := range c.errors[from:] {
		if e.needs == nil {
			continue
		}
		for _, n := range *e.needs {
			op, ok := params[n.tp]
			if !ok || c.hasLearned(fd, op, n.tp, n.marker) {
				continue
			}
			bound := c.markerType(n.marker)
			if op.recv {
				fd.obj.RecvWhere = append(fd.obj.RecvWhere, types.RecvBound{Param: n.tp, Bounds: []types.Type{bound}})
			} else {
				n.tp.Bounds = append(n.tp.Bounds, bound)
			}
			if c.infer.origins[n.tp] == nil {
				c.infer.origins[n.tp] = map[string]*boundOrigin{}
			}
			if op.recv {
				// The receiver type's parameter is every method's: its
				// origins are this method's, kept under its name.
				c.recvOrigins(fd)[recvKey(n.tp, n.marker)] = &boundOrigin{file: e.File, pos: e.Pos, via: n.via}
			} else {
				c.infer.origins[n.tp][n.marker] = &boundOrigin{file: e.File, pos: e.Pos, via: n.via}
			}
			c.info.Asked[fd.obj] = append(c.info.Asked[fd.obj], AskedBound{Param: n.tp.Name, Marker: n.marker, Recv: op.recv, File: e.File, Line: e.Pos.Line})
			learned = true
		}
	}
	return learned
}

func recvKey(tp *types.TypeParam, marker string) string { return tp.Name + ":" + marker }

// recvOrigins are the origins of a method's bounds on its receiver
// type's parameters.
func (c *Checker) recvOrigins(fd *funcDecl) map[string]*boundOrigin {
	if c.recvLearned == nil {
		c.recvLearned = map[*types.Func]map[string]*boundOrigin{}
	}
	m := c.recvLearned[fd.obj]
	if m == nil {
		m = map[string]*boundOrigin{}
		c.recvLearned[fd.obj] = m
	}
	return m
}

// hasLearned reports whether tp already has marker for fd's body: as a
// bound, its own or a where's.
func (c *Checker) hasLearned(fd *funcDecl, op ownedParam, tp *types.TypeParam, marker string) bool {
	if hasMarkerBound(tp, marker) {
		return true
	}
	if op.recv {
		for _, rb := range fd.obj.RecvWhere {
			if rb.Param != tp {
				continue
			}
			for _, b := range rb.Bounds {
				if n, ok := b.(*types.Named); ok {
					if it, ok := n.Underlying().(*types.Interface); ok && types.MarkerImplies(it.Marker, marker) {
						return true
					}
				}
			}
		}
	}
	return false
}

// markerType is the marker interface of that name.
func (c *Checker) markerType(marker string) types.Type {
	return c.universe.LookupLocal(marker).(*types.TypeName).Type
}

// needf reports an error that a check of a value of type t failed for
// lack of marker; when t holds parameters being inferred, the error
// carries the need, which the body's check learns.
func (c *Checker) needf(t types.Type, marker string, pos token.Pos, format string, args ...any) {
	c.errorf(pos, format, args...)
	c.attachNeeds(t, []string{marker}, nil)
}

// needsCopy marks the last error, met because a value of type t was
// kept or used again where only a value may be, as asking copyable of
// the parameters being inferred that t holds (#608 step 14): a bare T
// is not known to be a value, and a body that keeps or reuses one says
// that it is, as a call of .copy() does. Once learned, T is a value in
// the body and the use is a copy.
func (c *Checker) needsCopy(t types.Type) {
	if t == nil {
		return
	}
	c.attachNeeds(t, []string{"copyable"}, nil)
}

// needsBare marks the last error as asking marker of t, when t is a
// bare parameter being inferred (#608 step 14): -x, x += y and T.zero()
// ask ring of T itself, and nothing of a []T or an Option[T].
func (c *Checker) needsBare(t types.Type, marker string) {
	if tp, ok := t.(*types.TypeParam); ok {
		c.attachNeeds(tp, []string{marker}, nil)
	}
}

// needsLiteral marks the last error, met because a constant was
// assigned, returned or passed as want, or stood beside a want in an
// operator (x * 2), as asking a bound of want when it is a bare
// parameter being inferred (#608 step 14): an integer constant asks
// numeric, a float one floating.
func (c *Checker) needsLiteral(op *operand, want types.Type) {
	if op == nil || !op.isUntyped() {
		return
	}
	b, ok := op.typ.(*types.Basic)
	if !ok || len(b.Unit) > 0 {
		return
	}
	switch b.Kind {
	case types.UntypedInt:
		c.needsBare(want, "numeric")
	case types.UntypedFloat:
		c.needsBare(want, "floating")
	}
}

// needsConversion marks the last error, met converting from to to, as
// asking numeric of whichever of the two is a bare parameter being
// inferred, when the other is a number or a parameter too: x as T and
// T as f64 convert a number (#608 step 14).
func (c *Checker) needsConversion(to, from types.Type) {
	var tps []*types.TypeParam
	for _, pair := range [][2]types.Type{{to, from}, {from, to}} {
		tp, ok := pair[0].(*types.TypeParam)
		if !ok {
			continue
		}
		if _, other := pair[1].(*types.TypeParam); other || types.IsNumeric(pair[1]) {
			tps = append(tps, tp)
		}
	}
	for _, tp := range tps {
		c.attachAsks(tp, []string{"numeric"})
	}
	if len(c.infer.active) == 0 || len(c.errors) == 0 || len(tps) == 0 {
		return
	}
	var ns needs
	for _, tp := range tps {
		if _, ok := c.infer.active[tp]; ok {
			ns = append(ns, need{tp: tp, marker: "numeric"})
		}
	}
	if len(ns) > 0 {
		c.errors[len(c.errors)-1].needs = &ns
	}
}

// attachNeeds marks the last error as asking markers of every
// parameter being inferred that t holds.
func (c *Checker) attachNeeds(t types.Type, markers []string, via *types.TypeParam) {
	c.attachAsks(t, markers)
	if len(c.infer.active) == 0 || len(c.errors) == 0 {
		return
	}
	var ns needs
	for tp := range c.infer.active {
		if !holdsParam(t, tp) {
			continue
		}
		for _, m := range markers {
			ns = append(ns, need{tp: tp, marker: m, via: via})
		}
	}
	if len(ns) > 0 {
		c.errors[len(c.errors)-1].needs = &ns
	}
}

// holdsParam reports whether t holds the parameter tp.
func holdsParam(t types.Type, tp *types.TypeParam) bool {
	return mentionsParam(t, func(x *types.TypeParam) bool { return x == tp })
}

// ensureOwner checks the body of the declaration that infers tp's
// bounds before a call is checked against them; false when that body
// is being checked, a recursion, whose call is checked once every body
// is.
func (c *Checker) ensureOwner(tp *types.TypeParam, arg types.Type, pos token.Pos) bool {
	op, ok := c.infer.owners[tp]
	if !ok {
		return true
	}
	if op.fd.checking {
		if _, own := c.infer.active[tp]; own && types.Identical(arg, tp) {
			return true // the parameter passed on to itself
		}
		c.infer.recursive = append(c.infer.recursive, recursiveCall{tp: tp, arg: arg, pos: pos, file: c.file})
		return false
	}
	c.inferBody(op.p, op.fd)
	return true
}

// ensureMethod checks the body of a non-pub method before a call of it
// is checked against the bounds it infers on its receiver's type.
func (c *Checker) ensureMethod(f *types.Func) {
	fd, p := c.funcDeclOf(f)
	c.noteRef(f)
	if fd != nil && fd.checking {
		c.staleLie(fd)
	}
	if c.infer.owners == nil {
		return
	}
	if fd == nil || fd.decl.Pub || fd.checking {
		return
	}
	c.inferBody(p, fd)
}

// checkRecursive checks the calls made while their callee's body was
// being checked, now that every body is, and learns again from what
// they find, until nothing changes.
func (c *Checker) checkRecursive() {
	for round := 0; len(c.infer.recursive) > 0 && round < 16; round++ {
		calls := c.infer.recursive
		c.infer.recursive = nil
		redo := map[*funcDecl]*pkg{}
		for _, rc := range calls {
			savedFile, savedActive := c.file, c.infer.active
			c.file = rc.file
			// A parameter of the caller is inferred still: a need of it
			// is learned, and its body checked again.
			c.infer.active = map[*types.TypeParam]ownedParam{}
			for tp, op := range c.infer.owners {
				if holdsParam(rc.arg, tp) {
					c.infer.active[tp] = op
				}
			}
			n := len(c.errors)
			c.checkTypeArg(rc.tp, rc.arg, rc.pos)
			kept := c.errors[:n]
			for _, e := range c.errors[n:] {
				learnedOne := false
				if e.needs != nil {
					for _, nd := range *e.needs {
						op := c.infer.active[nd.tp]
						if op.fd != nil && !c.hasLearned(op.fd, op, nd.tp, nd.marker) {
							nd.tp.Bounds = append(nd.tp.Bounds, c.markerType(nd.marker))
							if c.infer.origins[nd.tp] == nil {
								c.infer.origins[nd.tp] = map[string]*boundOrigin{}
							}
							c.infer.origins[nd.tp][nd.marker] = &boundOrigin{file: e.File, pos: e.Pos, via: nd.via}
							redo[op.fd] = op.p
							learnedOne = true
						}
					}
				}
				if !learnedOne {
					kept = append(kept, e)
				}
			}
			c.errors = kept
			c.file, c.infer.active = savedFile, savedActive
		}
		for fd, p := range redo {
			// Its errors from the first check go; the check again
			// brings back those it still has.
			c.dropErrorsOf(fd)
			fd.checked = false
			c.inferBody(p, fd)
		}
	}
}

// dropErrorsOf removes the errors reported in fd's body.
func (c *Checker) dropErrorsOf(fd *funcDecl) {
	lo, hi := fd.decl.At.Offset, fd.decl.Body.End.Offset
	kept := c.errors[:0]
	for _, e := range c.errors {
		if e.File == fd.file && e.Pos.Offset >= lo && e.Pos.Offset <= hi {
			continue
		}
		kept = append(kept, e)
	}
	c.errors = kept
}

// askedAt says where the declaration that infers tp's bounds asks for
// marker: "" when the bound is written.
func (c *Checker) askedAt(tp *types.TypeParam, marker string) string {
	o := c.infer.origins[tp][marker]
	if o == nil {
		return ""
	}
	if name, ok := c.infer.typeOwners[tp]; ok {
		return fmt.Sprintf("%s asks %s: %s at %s%s", name, tp.Name, marker, o.where(), c.through(o, marker))
	}
	op, ok := c.infer.owners[tp]
	if !ok {
		return ""
	}
	return fmt.Sprintf("%s asks %s: %s at %s%s", op.fd.obj.Name(), tp.Name, marker, o.where(), c.through(o, marker))
}

// askedAtRecv is askedAt for a method's bound on its receiver type's
// parameter.
func (c *Checker) askedAtRecv(f *types.Func, tp *types.TypeParam, marker string) string {
	o := c.recvLearned[f][recvKey(tp, marker)]
	if o == nil {
		return ""
	}
	return fmt.Sprintf("its body asks %s: %s at %s%s", tp.Name, marker, o.where(), c.through(o, marker))
}

// through names the callee a learned bound came from, and where that
// callee asks for it.
func (c *Checker) through(o *boundOrigin, marker string) string {
	if o.via == nil {
		return ""
	}
	op, ok := c.infer.owners[o.via]
	if !ok {
		if name, isType := c.infer.typeOwners[o.via]; isType && o.field {
			// A field of another private type, B[T], whose own field
			// asks (typebounds.go).
			if inner := c.infer.origins[o.via][marker]; inner != nil {
				return fmt.Sprintf(", holding it in %s, which asks it at %s", name, inner.where())
			}
			return fmt.Sprintf(", holding it in %s", name)
		}
		if o.viaFn == nil || o.viaFn.Recv == nil {
			return ""
		}
		// A method's where, learned (infereffects.go).
		name := o.viaFn.Recv.Obj.Name() + "." + o.viaFn.Name()
		if inner := c.recvLearned[o.viaFn][recvKey(o.via, marker)]; inner != nil {
			return fmt.Sprintf(", passing it to %s, which asks it at %s", name, inner.where())
		}
		return fmt.Sprintf(", passing it to %s", name)
	}
	if inner := c.infer.origins[o.via][marker]; inner != nil {
		return fmt.Sprintf(", passing it to %s, which asks it at %s", op.fd.obj.Name(), inner.where())
	}
	return fmt.Sprintf(", passing it to %s", op.fd.obj.Name())
}

func (o *boundOrigin) where() string {
	return fmt.Sprintf("%s:%d", filepath.Base(o.file), o.pos.Line)
}

// arithMarker is the bound an arithmetic operator asks of a parameter:
// field for /, and ring for the others, which a number meets too.
func arithMarker(op token.Kind) string {
	if op == token.QUO {
		return "field"
	}
	return "ring"
}

// learnFromSignatures learns the bounds the errors from index from on
// ask of the parameters of non-pub generic functions, reported while
// their signatures were checked, and drops those errors.
func (c *Checker) learnFromSignatures(from int) {
	kept := c.errors[:from]
	for _, e := range c.errors[from:] {
		if e.needs == nil {
			kept = append(kept, e)
			continue
		}
		all := true
		for _, n := range *e.needs {
			op, ok := c.infer.owners[n.tp]
			if !ok {
				all = false
				continue
			}
			if !c.hasLearned(op.fd, op, n.tp, n.marker) {
				n.tp.Bounds = append(n.tp.Bounds, c.markerType(n.marker))
				if c.infer.origins[n.tp] == nil {
					c.infer.origins[n.tp] = map[string]*boundOrigin{}
				}
				c.infer.origins[n.tp][n.marker] = &boundOrigin{file: e.File, pos: e.Pos, via: n.via}
				// Said with what the body asks: deox doc and the hover
				// read Info.Asked, and a bound a parameter's type asks is
				// as much the function's as one its body does. Recv stays
				// false: owners are a function's own parameters, and a
				// receiver type's is refused in a signature, not learned
				// (were it learned, it would take learn()'s RecvWhere
				// branch and Recv: op.recv here too).
				if op.fd != nil && op.fd.obj != nil {
					c.info.Asked[op.fd.obj] = append(c.info.Asked[op.fd.obj], AskedBound{Param: n.tp.Name, Marker: n.marker, Sig: true, File: e.File, Line: e.Pos.Line})
				}
			}
		}
		if !all {
			kept = append(kept, e)
		}
	}
	c.errors = kept
}
