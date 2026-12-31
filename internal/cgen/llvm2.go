package cgen

// The LLVM backend, stage 2: enums and match, Option and Result with
// ? and the error conversions, closures and spawn through C-side
// thunks, channels and select, defers, iterator loops, tuples, slices,
// boxing into interfaces. Every crossing between IR and C keeps the
// rule of stage 1: C does the C calling convention, the IR sees
// aggregates by pointer and scalars as int64, double or pointer.

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/framesplit"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// ---------------------------------------------------------------------------
// Cleanups: variables, defers, and memory to free

type llCleanup struct {
	v      *llVar
	defer_ ast.Stmt
	armed  string // the defer's flag
	onErr  bool   // an errdefer: runs only on an exit through an error
	free   string // a pointer to free (a task's environment)
	xl     string // a slot holding a ref mut handle whose borrow is released, with xlLive its flag
	xlLive string
}

func (l *llGen) addDefer(s ast.Stmt, onErr bool) {
	var armed string
	if l.fn.inlineExits {
		// Nothing below it unwinds (leaf.go): no handler reads the
		// flag, which the optimiser keeps in a register. Clear at
		// entry, as C's is.
		armed = l.allocaPlain("i8", 1, "armed")
		fmt.Fprintf(&l.fn.entry, "\tstore i8 0, ptr %s\n", armed)
	} else {
		armed = l.alloca("i8", 1, "armed")
	}
	l.emit("store i8 1, ptr %s", armed)
	if onErr {
		l.fn.hasErrDefer = true
	}
	l.addCleanup(l.fn.scopes[len(l.fn.scopes)-1], llCleanup{defer_: s, armed: armed, onErr: onErr})
}

func (l *llGen) runCleanup(c llCleanup) {
	if l.fn.term {
		return
	}
	switch {
	case c.v != nil:
		l.dropVar(c.v)
		if c.v.wipe && !l.fn.handler {
			// The wipe of a local holding secrets (docs/secrets.md),
			// by every path out of its scope; the panic handler,
			// which reads fn.all, has no use for it.
			// A volatile memset, which LLVM never drops and inlines.
			l.declare("llvm.memset", "declare void @llvm.memset.p0.i64(ptr, i8, i64, i1)")
			l.emit("call void @llvm.memset.p0.i64(ptr %s, i8 0, i64 %d, i1 true)", c.v.ptr, l.layoutOf(c.v.t).size)
		}
	case c.defer_ != nil:
		if c.onErr && !l.fn.errExit {
			return
		}
		flag := l.tmp()
		l.emit("%s = load i8, ptr %s", flag, c.armed)
		on := l.tmp()
		l.emit("%s = icmp ne i8 %s, 0", on, flag)
		run, done := l.label("defer"), l.label("deferred")
		l.emit("br i1 %s, label %%%s, label %%%s", on, run, done)
		l.block(run)
		l.emit("store i8 0, ptr %s", c.armed)
		l.stmt(c.defer_)
		if !l.fn.term {
			l.emit("br label %%%s", done)
		}
		l.block(done)
	case c.free != "":
		free := l.allocFn("dx_free")
		l.declare(free, fmt.Sprintf("declare void @%s(ptr)", free))
		l.emit("call void @%s(ptr %s)", free, c.free)
	case c.xl != "":
		l.releaseXl(c)
	}
}

// ---------------------------------------------------------------------------
// Patterns

// shortAnd evaluates rest only when first holds, as C's && does, so a
// pattern never reads the payload of a variant that did not match.
func (l *llGen) shortAnd(first string, rest func() string) string {
	if first == "" {
		return rest()
	}
	from := l.curBlockRef()
	more, done := l.label("pat"), l.label("patdone")
	l.emit("br i1 %s, label %%%s, label %%%s", first, more, done)
	l.block(more)
	r := rest()
	if r == "" {
		r = "true"
	}
	fromMore := l.curBlockRef()
	l.emit("br label %%%s", done)
	l.block(done)
	out := l.tmp()
	l.emit("%s = phi i1 [ false, %%%s ], [ %s, %%%s ]", out, from, r, fromMore)
	return out
}

// equalsCond compares the value in memory at ptr with lit: an i1.
func (l *llGen) equalsCond(t types.Type, ptr string, lit llVal, at token.Pos) string {
	if b := basicOf(t); b != nil && (b.Kind == types.String || b.Kind == types.Bytes) {
		l.rtBridge("dxb_rt_str_eq", "int64_t dxb_rt_str_eq(const dx_string *a, const dx_string *b) { return dx_str_eq(*a, *b); }", "declare i64 @dxb_rt_str_eq(ptr, ptr)")
		r := l.tmp()
		l.emit("%s = call i64 @dxb_rt_str_eq(ptr %s, ptr %s)", r, ptr, lit.v)
		c := l.tmp()
		l.emit("%s = icmp ne i64 %s, 0", c, r)
		return c
	}
	v := llVal{t: t, v: l.load(t, ptr)}
	return l.binary(token.EQL, v, l.coerce(lit, t), t, at).v
}

// patternCond returns an i1 saying whether the value in memory at ptr
// matches p, or "" when it always does.
func (l *llGen) patternCond(p ast.Pattern, t types.Type, ptr string) string {
	switch p := p.(type) {
	case *ast.WildcardPat:
		return ""
	case *ast.AtPat:
		return l.patternCond(p.Pat, t, ptr)
	case *ast.BindPat:
		vi := l.g.info.Patterns[p]
		if vi == nil {
			return ""
		}
		return l.variantTagCond(vi, t, ptr)
	case *ast.LitPat:
		lit := l.lit(p.Lit, t)
		if p.Neg {
			lit = l.unaryNeg(lit, t)
		}
		return l.equalsCond(t, ptr, lit, p.At)
	case *ast.RangePat:
		v := llVal{t: t, v: l.load(t, ptr)}
		lo := l.lit(p.Lo.Lit, t)
		if p.Lo.Neg {
			lo = l.unaryNeg(lo, t)
		}
		hi := l.lit(p.Hi.Lit, t)
		if p.Hi.Neg {
			hi = l.unaryNeg(hi, t)
		}
		a := l.binary(token.GEQ, v, l.coerce(lo, t), t, p.At).v
		op := token.LSS
		if p.Inclusive {
			op = token.LEQ
		}
		b := l.binary(op, v, l.coerce(hi, t), t, p.At).v
		r := l.tmp()
		l.emit("%s = and i1 %s, %s", r, a, b)
		return r
	case *ast.TuplePat:
		tt := types.Underlying(t).(*types.Tuple)
		lo := l.layoutOf(t)
		cond := ""
		for i, el := range p.Elems {
			f := lo.fields[i]
			c := l.patternCond(el, l.g.subst(tt.Elems[i]), l.gep(ptr, f.off))
			cond = l.andCond(cond, c)
		}
		return cond
	case *ast.StructPat:
		cond := ""
		for _, f := range p.Fields {
			fp, ft := l.fieldPtr(t, ptr, fieldC(f.Name))
			cond = l.andCond(cond, l.patternCond(f.Pat, ft, fp))
		}
		return cond
	case *ast.VariantPat:
		if use := l.g.info.PatConsts[p]; use != nil {
			return l.equalsCond(t, ptr, l.expr(use, t), p.At)
		}
		vi := l.g.info.Patterns[p]
		if vi == nil {
			return "false"
		}
		en := l.g.subst(vi.Enum).(*types.Named)
		tag := l.variantTagCond(vi, en, ptr)
		if len(p.Args) == 0 {
			return tag
		}
		if pt, ok := l.g.optNiche(en); ok {
			// Some(x): the handle itself is the payload.
			return l.shortAnd(tag, func() string { return l.patternCond(p.Args[0], pt, ptr) })
		}
		lo := l.layoutOf(en)
		fields := lo.variants[vi.Variant.Name]
		return l.shortAnd(tag, func() string {
			cond := ""
			for i, a := range p.Args {
				fp := l.gep(ptr, lo.unionOff+fields[i].off)
				if fields[i].boxed {
					fp = l.cellRead(fp, l.g.subst(fields[i].typ))
				}
				c := l.patternCond(a, l.g.subst(fields[i].typ), fp)
				cond = l.andCond(cond, c)
			}
			return cond
		})
	case *ast.OrPat:
		cond := ""
		for _, alt := range p.Alts {
			c := l.patternCond(alt, t, ptr)
			if c == "" {
				return ""
			}
			if cond == "" {
				cond = c
				continue
			}
			r := l.tmp()
			l.emit("%s = or i1 %s, %s", r, cond, c)
			cond = r
		}
		return cond
	}
	l.errorf("the llvm backend does not support this pattern yet")
	return "false"
}

func (l *llGen) andCond(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	r := l.tmp()
	l.emit("%s = and i1 %s, %s", r, a, b)
	return r
}

func (l *llGen) unaryNeg(v llVal, t types.Type) llVal {
	if halfBasic(t) != nil {
		return l.halfNeg(l.coerce(v, t), t)
	}
	if isFloatKind(basicOf(t)) {
		r := l.tmp()
		l.emit("%s = fneg %s %s", r, l.scalar(t), v.v)
		return llVal{t: t, v: r}
	}
	return l.binary(token.SUB, llVal{t: t, v: "0"}, l.coerce(v, t), t, token.Pos{})
}

// variantTagCond tests the tag, or the handle of an Option niche.
func (l *llGen) variantTagCond(vi *checker.VariantInfo, t types.Type, ptr string) string {
	en := l.g.subst(vi.Enum).(*types.Named)
	if _, ok := l.g.optNiche(en); ok {
		h := l.tmp()
		l.emit("%s = load ptr, ptr %s", h, ptr)
		c := l.tmp()
		if vi.Variant.Name == "Some" {
			l.emit("%s = icmp ne ptr %s, null", c, h)
		} else {
			l.emit("%s = icmp eq ptr %s, null", c, h)
		}
		return c
	}
	tag := l.tmp()
	l.emit("%s = load i32, ptr %s", tag, ptr)
	c := l.tmp()
	l.emit("%s = icmp eq i32 %s, %d", c, tag, vi.Variant.Index)
	return c
}

// bindPattern declares the bindings of a pattern over the value at ptr.
// owned says the bindings take the payloads; otherwise they borrow the
// memory in place.
func (l *llGen) bindPattern(p ast.Pattern, t types.Type, ptr string, owned bool) {
	switch p := p.(type) {
	case *ast.BindPat:
		if l.g.info.Patterns[p] != nil {
			return
		}
		v := l.g.info.Defs[p]
		if v == nil {
			return
		}
		lv := &llVar{t: t}
		switch {
		case v.MutBind:
			// A binding of match mut is the place it matched.
			lv.ptr = ptr
		case l.isScalar(t):
			lv.ptr = l.allocaVar(t, v, sanitize(v.Name()))
			lv.ownsSlot = true
			l.store(t, lv.ptr, l.load(t, ptr))
			if owned && !isTrivial(t) {
				lv.owned = true
			}
		case owned:
			lv.ptr = l.allocaFor(t, sanitize(v.Name()))
			lv.ownsSlot = true
			l.memcpy(lv.ptr, ptr, t)
			lv.owned = !isTrivial(t)
			// A copy with nothing to drop that holds a secret, a select
			// arm's Option or a part of a tuple: wiped where its scope
			// ends, as a let's variable is (#1725; the C backend's
			// bindPattern, #1716).
			lv.wipe = wipesLocal(t) && !l.fn.handler
		default:
			lv.ptr = ptr
		}
		if lv.owned {
			lv.live = l.alloca("i8", 1, sanitize(v.Name())+".live")
			l.emit("store i8 1, ptr %s", lv.live)
		}
		l.fn.vars[v] = lv
		l.ctKeep(lv)
		l.dbgVar(v, lv, false)
		l.scopeAdd(lv)
	case *ast.AtPat:
		// The name takes the whole value; what the pattern beside it
		// binds reads from it and owns nothing.
		l.bindPattern(p.Bind, t, ptr, owned)
		l.bindPattern(p.Pat, t, ptr, false)
	case *ast.WildcardPat, *ast.LitPat, *ast.RangePat, *ast.OrPat:
		// Nothing binds here, so nothing takes an owned value.
		l.dropUnbound(t, ptr, owned)
	case *ast.TuplePat:
		tt := types.Underlying(t).(*types.Tuple)
		lo := l.layoutOf(t)
		for i, el := range p.Elems {
			l.bindPattern(el, l.g.subst(tt.Elems[i]), l.gep(ptr, lo.fields[i].off), owned)
		}
	case *ast.StructPat:
		for _, f := range p.Fields {
			slot, fl := l.fieldSlot(t, ptr, fieldC(f.Name))
			l.bindPattern(f.Pat, l.g.subst(fl.typ), l.boxedBindPtr(f.Pat, slot, fl, owned), owned)
		}
	case *ast.VariantPat:
		vi := l.g.info.Patterns[p]
		if vi == nil {
			return
		}
		en := l.g.subst(vi.Enum).(*types.Named)
		if pt, ok := l.g.optNiche(en); ok {
			if vi.Variant.Name == "Some" && len(p.Args) == 1 {
				l.bindPattern(p.Args[0], pt, ptr, owned)
			}
			return
		}
		lo := l.layoutOf(en)
		fields := lo.variants[vi.Variant.Name]
		for i, a := range p.Args {
			slot := l.gep(ptr, lo.unionOff+fields[i].off)
			l.bindPattern(a, l.g.subst(fields[i].typ), l.boxedBindPtr(a, slot, fields[i], owned), owned)
		}
	}
}

// dropUnbound drops the part of an owned subject at ptr that no binding
// took.
func (l *llGen) dropUnbound(t types.Type, ptr string, owned bool) {
	if !owned || isTrivial(t) {
		return
	}
	if fn := l.dropBridge(t); fn != "" {
		l.emit("call void @%s(ptr %s)", fn, ptr)
	}
}

// ---------------------------------------------------------------------------
// Match, if let, while let

// subject evaluates a match subject into memory: its place when it has
// one, else a temporary; owned says the bindings take the payloads.
func (l *llGen) subject(e ast.Expr, own bool) (ptr string, owned bool, t types.Type) {
	if l.g.own != nil {
		// A tag test's subject (opt == None) is the LLVM backend's
		// alone: the C backend reads the tag without a subject.
		what := "subject"
		if l.tagTest {
			// Read and cleared: a subject nested in the tag test's
			// operand is a subject of its own (gpu's review).
			what = "test-subject"
			l.tagTest = false
		}
		defer func() { l.noteOwn(e, what, ownedOrLent(owned), l.typeOf(e)) }()
	}
	l.xlBinding(e)
	t = l.typeOf(e)
	if l.g.info.MatchMut[e] {
		// The subject where it lies: the bindings are addresses in it.
		return l.place(e), false, t
	}
	if l.g.info.MatchDeref[e] && l.g.info.DerefCopies[e] {
		// A shared T of a value (#608 step 12, part 3): the object is
		// copied, and the bindings own their parts of the copy.
		hv := l.expr(e, nil)
		base, st := l.derefPtr(hv.v, hv.t)
		out := l.allocaFor(st, "dcopy")
		l.emit("call void @%s(ptr %s, ptr %s)", l.copyBridge(st), out, base)
		return out, true, st
	}
	if l.g.info.MatchDeref[e] {
		ptr, st := l.handleSubject(e)
		return ptr, false, st
	}
	if l.g.info.MatchArena[e] {
		// borrow T of an @arena enum: the pointer is where it lies.
		v := l.expr(e, nil)
		return v.v, false, types.ArenaPtr(t).Elem
	}
	if l.g.valueCopy(e) && !isTrivial(t) {
		// A subject read through a shared T is copied (#608 step 12,
		// part 3): the bindings own their parts of the copy.
		own = true
	}
	if sel, ok := unparen(e).(*ast.SelectorExpr); ok && !isTrivial(t) {
		// A field of a temporary is a temporary: the bindings own its
		// payloads, and what is left of it is dropped (takeApart).
		if s := l.g.info.Selections[sel]; s != nil && s.Kind == checker.SelField && s.FromTemp {
			own = true
		}
	}
	if l.isScalar(t) {
		v := l.expr(e, nil)
		if own {
			v = l.consume(v, e)
		} else if v.tmp != nil && !isTrivial(t) && !l.g.info.Borrowed[e] {
			// A temporary subject, an Option of a handle from a call
			// say: the bindings take the payloads, as they do for a
			// temporary in memory below, instead of borrowing from a
			// value that is dropped with the statement.
			v.tmp.live = false
			own = true
		}
		p := l.allocaFor(t, "subj")
		l.store(t, p, v.v)
		return p, own && !isTrivial(t), t
	}
	switch unparen(e).(type) {
	case *ast.Ident, *ast.SelectorExpr, *ast.IndexExpr:
		if own && !isTrivial(t) {
			// The bindings take the payloads where they lie, and drop
			// them there: nothing is copied out of the variable, so
			// nothing is left of it to wipe (moveWiped).
			v := l.expr(e, nil)
			l.fn.subject = true
			v = l.consume(v, e)
			l.fn.subject = false
			return v.v, true, t
		}
		return l.exprBase(e), false, t
	}
	v := l.expr(e, nil)
	if own && !isTrivial(t) && l.g.valueCopy(e) {
		l.noteOwn(e, "copy", "copied", t)
		// A subject the checker copies (Info.ValueCopies), read through
		// a shared T: List.get's Option of an element, say, whose payload
		// borrows the list. The bindings own their parts of a copy of
		// their own, as the C backend's genExpr makes it, and the
		// temporary, if any, is dropped where it would be, owning its
		// payload or not. Taken as the subject itself, the bindings were
		// the list's element, which their drop freed and the box's drop
		// freed again (#2013), and which the arm may let go of, its owner
		// moved into a cycle a collection then frees (#2014). The copy is
		// made whatever the temporary is: consume hands a temporary over
		// uncopied, which is wrong where its payload borrows (the rename
		// lane's form).
		out := l.allocaFor(t, "vc")
		l.emit("call void @%s(ptr %s, ptr %s)", l.copyBridge(t), out, v.v)
		return out, true, t
	}
	owned = !isTrivial(t) && !l.g.info.Borrowed[e]
	if owned && v.tmp != nil {
		v.tmp.live = false   // the bindings take the payloads
		v.tmp.adopted = true // and read the memory for the match
	}
	if v.tmp == nil && !v.place {
		owned = false
	}
	return v.v, owned, t
}

func (l *llGen) matchExpr(x *ast.MatchExpr, want types.Type) llVal {
	rt := l.g.typeOf(x)
	if want != nil && !isUntypedT(rt) {
		rt = want
	}
	l.pushScope()
	subj, owned, st := l.subject(x.Subject, x.Own)
	hasValue := !isUnit(rt) && !isNeverT(rt)
	res := ""
	if hasValue {
		res = l.allocaFor(rt, "mv")
	}
	// A match whose value is a borrow copies bits, consuming nothing.
	l.markBorrowRes(res, l.g.info.Borrowed[x])
	l.noteResult(x, rt)
	done := l.label("endmatch")
	anyOpen := false
	for i, arm := range x.Arms {
		next := l.label("arm")
		body := l.label("armbody")
		l.pushScope()
		c := l.patternCond(arm.Pattern, st, subj)
		if c == "" {
			l.emit("br label %%%s", body)
		} else {
			l.emit("br i1 %s, label %%%s, label %%%s", c, body, next)
		}
		l.block(body)
		if arm.Guard != nil {
			// The guard reads the bindings where the subject lies; they
			// take what they bind only once it holds (SPEC §2.9).
			l.bindPattern(arm.Pattern, st, subj, false)
			l.pushTemps()
			g := l.cond(arm.Guard)
			l.flushTemps()
			l.popTemps()
			held, fail := l.label("guardok"), l.label("guardno")
			l.emit("br i1 %s, label %%%s, label %%%s", g, held, fail)
			l.block(fail)
			l.dropScope(l.fn.scopes[len(l.fn.scopes)-1])
			l.emit("br label %%%s", next)
			l.block(held)
			if owned {
				l.bindPattern(arm.Pattern, st, subj, true)
			}
		} else {
			l.bindPattern(arm.Pattern, st, subj, owned)
		}
		l.armValue(arm.Body, rt, res)
		if !l.fn.term {
			l.popScope()
			l.emit("br label %%%s", done)
			anyOpen = true
		} else {
			l.fn.scopes = l.fn.scopes[:len(l.fn.scopes)-1]
		}
		l.block(next)
		if i == len(x.Arms)-1 {
			// The checker proved the arms exhaustive: a value no arm
			// matches is a corrupt one, from unsafe code or C's memory,
			// and stops there, as the C backend's __builtin_trap does,
			// rather than run whatever follows.
			l.declare("llvm.trap", "declare void @llvm.trap() cold noreturn nounwind")
			l.emit("call void @llvm.trap()")
			l.emit("unreachable")
		}
	}
	l.block(done)
	if !anyOpen {
		l.fn.term = true
		l.fn.dead = true
	}
	// The subject's scope: a borrow it held ends here.
	if l.fn.term {
		l.fn.scopes = l.fn.scopes[:len(l.fn.scopes)-1]
	} else {
		l.popScope()
	}
	if !hasValue {
		return llVal{t: rt, v: "undef"}
	}
	out := llVal{t: rt, v: l.load(rt, res)}
	out.tmp = l.resultTemp(rt, res)
	if l.g.info.Borrowed[x] {
		out.place = true
	}
	return out
}

// armValue evaluates an arm's body into res.
func (l *llGen) armValue(body ast.Expr, rt types.Type, res string) {
	if be, ok := body.(*ast.BlockExpr); ok {
		l.blockValue(be.Block, rt, res)
		return
	}
	l.pushTemps()
	v := l.expr(body, rt)
	if res != "" && !l.fn.term && !isNeverT(v.t) {
		l.storeResult(rt, res, v, body)
	}
	l.flushTemps()
	l.popTemps()
}

// blockValue runs a block whose last expression statement is its value.
func (l *llGen) blockValue(b *ast.Block, rt types.Type, res string) {
	l.pushScope()
	stmts := b.Stmts
	if res != "" && len(stmts) > 0 {
		if es, ok := stmts[len(stmts)-1].(*ast.ExprStmt); ok {
			l.stmts(stmts[:len(stmts)-1])
			if !l.fn.term {
				l.dbgAt(es.Pos())
				l.coverStmt(es)
				l.pushTemps()
				v := l.expr(es.X, rt)
				if !l.fn.term && !isNeverT(v.t) {
					l.storeResult(rt, res, v, es.X)
				}
				l.flushTemps()
				l.popTemps()
			}
			stmts = nil
		}
	}
	l.stmts(stmts)
	if l.fn.term {
		l.fn.scopes = l.fn.scopes[:len(l.fn.scopes)-1]
	} else {
		l.popScope()
	}
}

// storeValue puts a value into memory of type rt, taking ownership of
// an aggregate and boxing into an interface where the checker allowed it.
func (l *llGen) storeValue(rt types.Type, dst string, v llVal, e ast.Expr) {
	v = l.coerceTo(v, rt, e)
	if !isTrivial(rt) {
		// A handle is a scalar that is owned all the same.
		v = l.consume(v, e)
	}
	if l.isScalar(rt) {
		l.store(rt, dst, l.coerce(v, rt).v)
		return
	}
	l.memcpy(dst, v.v, rt)
}

// resultTemp is the temporary for the result slot of an if, a match or
// a block: dropped with the statement, and when the result may be a
// borrow, only if the branch taken stored a value of its own.
func (l *llGen) resultTemp(rt types.Type, res string) *llTemp {
	if l.isScalar(rt) || isTrivial(rt) {
		return nil
	}
	tmp := l.newTemp(rt, res)
	if flag := l.fn.borrowRes[res]; flag != "" {
		tmp.cond = flag
	}
	return tmp
}

// markBorrowRes records that the result slot res receives a borrow.
func (l *llGen) markBorrowRes(res string, borrowed bool) {
	if !borrowed || res == "" {
		// The slot may be one an earlier statement gave back, whose
		// result was a borrow: this one is not.
		delete(l.fn.borrowRes, res)
		return
	}
	if l.fn.borrowRes == nil {
		l.fn.borrowRes = map[string]string{}
	}
	flag := l.alloca("i8", 1, "resown")
	l.emit("store i8 0, ptr %s", flag)
	l.fn.borrowRes[res] = flag
}

// storeResult puts the value of a branch into its result slot: bits
// only when the result is a borrow, ownership otherwise.
func (l *llGen) storeResult(rt types.Type, res string, v llVal, e ast.Expr) {
	if flag := l.fn.borrowRes[res]; flag != "" {
		// A value boxed into an interface value on the way is owned by
		// the result like one the branch made.
		owns := (!l.g.info.Borrowed[e] || l.g.boxes(v.t, rt) || l.g.valueCopy(e)) && !isTrivial(rt)
		if !isTrivial(rt) {
			l.noteOwn(e, "branch", ownedOrLent(owns), l.typeOf(e))
		}
		if owns {
			// This branch made the value: the result owns it.
			l.storeValue(rt, res, v, e)
			l.emit("store i8 1, ptr %s", flag)
			return
		}
		v = l.coerceTo(v, rt, e)
		if l.isScalar(rt) {
			l.store(rt, res, l.coerce(v, rt).v)
			return
		}
		l.memcpy(res, v.v, rt)
		return
	}
	l.storeValue(rt, res, v, e)
}

func (l *llGen) ifLet(s *ast.IfStmt) {
	l.pushScope()
	subj, owned, st := l.subject(s.Cond, s.Own)
	c := l.patternCond(s.Let, st, subj)
	l.keepTemps()
	then, els, done := l.label("iflet"), l.label("ifnot"), l.label("endiflet")
	// An owned subject the pattern did not match is dropped on the
	// else path, which then exists even without an else.
	unmatched := owned && !isTrivial(st)
	if s.Else == nil && !unmatched {
		els = done
	}
	if c == "" {
		l.emit("br label %%%s", then)
	} else {
		l.emit("br i1 %s, label %%%s, label %%%s", c, then, els)
	}
	l.block(then)
	l.pushScope()
	l.bindPattern(s.Let, st, subj, owned)
	l.stmts(s.Then.Stmts)
	if !l.fn.term {
		l.popScope()
		l.emit("br label %%%s", done)
	} else {
		l.fn.scopes = l.fn.scopes[:len(l.fn.scopes)-1]
	}
	if s.Else != nil || unmatched {
		l.block(els)
		l.dropUnbound(st, subj, owned)
		switch el := s.Else.(type) {
		case *ast.Block:
			l.blockStmt(el)
		case *ast.IfStmt:
			l.pushScope()
			l.stmt(el)
			if l.fn.term {
				l.fn.scopes = l.fn.scopes[:len(l.fn.scopes)-1]
			} else {
				l.popScope()
			}
		}
		if !l.fn.term {
			l.emit("br label %%%s", done)
		}
	}
	l.block(done)
	l.popScope()
}

func (l *llGen) whileLet(s *ast.WhileStmt) {
	head, body, done := l.label("whilelet"), l.label("wlbody"), l.label("endwhilelet")
	l.emit("br label %%%s", head)
	l.block(head)
	l.pushScope()
	subj, owned, st := l.subject(s.Cond, s.Own)
	c := l.patternCond(s.Let, st, subj)
	l.keepTemps()
	switch {
	case c == "":
		l.emit("br label %%%s", body)
	case owned && !isTrivial(st):
		// Nothing binds the subject that ends the loop.
		not := l.label("wlnot")
		l.emit("br i1 %s, label %%%s, label %%%s", c, body, not)
		l.block(not)
		l.dropUnbound(st, subj, owned)
		l.emit("br label %%%s", done)
	default:
		// The subject that ends the loop lets go of what it holds.
		not := l.label("wlnot")
		l.emit("br i1 %s, label %%%s, label %%%s", c, body, not)
		l.block(not)
		l.dropScope(l.fn.scopes[len(l.fn.scopes)-1])
		l.emit("br label %%%s", done)
	}
	l.block(body)
	l.pushScope()
	l.bindPattern(s.Let, st, subj, owned)
	// A jump leaves the binding scope and the subject scope.
	l.fn.loops = append(l.fn.loops, llLoop{brk: done, cont: head, depth: len(l.fn.scopes) - 2, label: s.Label, temps: len(l.fn.outer)})
	l.stmts(s.Body.Stmts)
	l.fn.loops = l.fn.loops[:len(l.fn.loops)-1]
	if !l.fn.term {
		l.popScope()
		l.popScope()
		l.emit("br label %%%s", head)
	} else {
		l.fn.scopes = l.fn.scopes[:len(l.fn.scopes)-2]
	}
	l.block(done)
}

// ---------------------------------------------------------------------------
// Variants, Option and Result

// variantValue builds an enum value from its variant and arguments.
func (l *llGen) variantValue(vi *checker.VariantInfo, args []ast.Expr, pos token.Pos) llVal {
	en := l.g.subst(vi.Enum).(*types.Named)
	if pt, ok := l.g.optNiche(en); ok {
		if vi.Variant.Name != "Some" {
			return llVal{t: en, v: "null"}
		}
		// Taken as any operand is: a copy when the source stays (a
		// capture a closure keeps, Info.ValueCopies), whose count is
		// this Option's. The Option is a temporary like the tagged
		// one below: dropped with the statement unless a consumer
		// takes it, as the C backend's compound literal is.
		v := l.consume(l.expr(args[0], pt), args[0])
		h := l.coerce(v, pt).v
		if types.IsRecordNiche(pt) {
			// A handle that is a struct of one pointer, in memory: the
			// Option is that pointer (#1687).
			p := l.tmp()
			l.emit("%s = load ptr, ptr %s", p, h)
			h = p
		}
		return l.scalarResult(en, h, false)
	}
	lo := l.layoutOf(en)
	p := l.allocaFor(en, "var")
	// Every byte set, as the C backend's compound literal sets them:
	// the bytes a variant does not use (None's, or a short variant's)
	// would otherwise be what the slot last held, stale bytes, a key's
	// among them, that an assignment of the value then copies into
	// storage a drop has just wiped.
	l.memzero(p, en)
	l.storeTag(en, vi.Variant.Index, p)
	fields := lo.variants[vi.Variant.Name]
	leaves, mark := laterLeaves(args), len(l.fn.holds)
	var cells []func()
	for i, a := range args {
		ft := l.g.subst(fields[i].typ)
		v := l.expr(a, ft)
		if fields[i].boxed {
			// Into a cell of its own (boxed_llvm.go); held as it is,
			// and put in its cell once every operand is in.
			tmp := l.allocaFor(ft, "boxv")
			l.holdingStore(leaves[i], ft, tmp, v, a)
			slot := l.gep(p, lo.unionOff+fields[i].off)
			if leaves[i] {
				cells = append(cells, func() { l.cellStore(slot, tmp, ft) })
			} else {
				l.cellStore(slot, tmp, ft)
			}
			continue
		}
		l.holdingStore(leaves[i], ft, l.gep(p, lo.unionOff+fields[i].off), v, a)
	}
	l.releaseHolds(mark)
	for _, c := range cells {
		c()
	}
	return llVal{t: en, v: p, tmp: l.newTemp(en, p)}
}

// tryExpr is postfix ?: the payload, or a return of the error.
func (l *llGen) tryExpr(x *ast.TryExpr) llVal {
	xv := l.expr(x.X, nil)
	xt, ok := xv.t.(*types.Named)
	if !ok {
		l.errorf("%s: the llvm backend cannot propagate from %s", x.At, xv.t)
		return llVal{t: types.Typ[types.Invalid], v: "undef"}
	}
	if _, niche := l.g.optNiche(xt); niche {
		return l.tryNiche(x, xv, xt)
	}
	isOption := xt.Origin() == l.g.optionType
	rt, ok := l.fn.retT.(*types.Named)
	if !ok {
		l.errorf("%s: ? in a function that returns %s", x.At, l.fn.retT)
		return llVal{t: types.Typ[types.Invalid], v: "undef"}
	}
	lo := l.layoutOf(xt)
	tag := l.tmp()
	l.emit("%s = load i32, ptr %s", tag, xv.v)
	// What goes on: Some, as the prelude declares it, or Ok.
	good := 0
	if isOption {
		good = l.g.optTag("Some")
	}
	bad := l.tmp()
	l.emit("%s = icmp ne i32 %s, %d", bad, tag, good)
	fail, okb := l.label("tryfail"), l.label("tryok")
	moved := !l.g.info.Borrowed[x.X] && !isTrivial(xv.t)
	if in := l.g.subst(xt.Args[0]); !isTrivial(in) {
		l.noteOwn(x, "try", ownedOrLent(moved), in)
	}
	if moved {
		// The payload moves out of the temporary or the variable, on
		// either path: the shell is not dropped.
		xv = l.consume(xv, x.X)
	}
	l.emit("br i1 %s, label %%%s, label %%%s", bad, fail, okb)
	l.block(fail)
	// The return value: None, or Err with the converted error.
	rv := l.allocaFor(rt, "trymore")
	if _, rniche := l.g.optNiche(rt); rniche {
		l.emit("store ptr null, ptr %s", rv)
	} else {
		// None, as the prelude declares it, or Err.
		bad := 1
		if rt.Origin() == l.g.optionType {
			bad = l.g.optTag("None")
		}
		l.storeTag(rt, bad, rv)
		if !isOption {
			rlo := l.layoutOf(rt)
			errSlot := l.gep(rv, rlo.unionOff+rlo.variants["Err"][0].off)
			errT := l.g.subst(rt.Args[1])
			fromT := l.g.subst(xt.Args[1])
			src := l.gep(xv.v, lo.unionOff+lo.variants["Err"][0].off)
			if !moved && !isTrivial(fromT) {
				// A borrowed Result: its error stays with its owner, and
				// what propagates is a copy of it (#2021).
				l.noteOwn(x, "try-err", "copied", fromT)
				cp := l.allocaFor(fromT, "errcp")
				l.emit("call void @%s(ptr %s, ptr %s)", l.copyBridge(fromT), cp, src)
				src = cp
			}
			conv := l.g.info.Conversions[x]
			switch {
			case conv == nil || conv.Kind == checker.ConvNone:
				l.storeValue(errT, errSlot, llVal{t: fromT, v: l.load(fromT, src), place: true}, nil)
			case conv.Kind == checker.ConvLift:
				en := errT.(*types.Named)
				elo := l.layoutOf(en)
				v := conv.Variant
				l.storeTag(en, v.Index, errSlot)
				f := elo.variants[v.Name][0]
				l.storeValue(l.g.subst(f.typ), l.gep(errSlot, elo.unionOff+f.off), llVal{t: fromT, v: l.load(fromT, src), place: true}, nil)
			case conv.Kind == checker.ConvBox:
				l.emit("call void @%s(ptr %s, ptr %s)", l.boxBridge(errT.(*types.Named), fromT), errSlot, l.valuePtr(fromT, src))
			}
		}
	}
	l.fn.errExit = true // a ? that propagates is an exit through an error
	l.emitReturn(rv, rt)
	l.fn.errExit = false
	l.block(okb)
	inner := l.g.subst(xt.Args[0])
	payload := l.gep(xv.v, lo.unionOff+lo.variants[map[bool]string{true: "Some", false: "Ok"}[isOption]][0].off)
	if l.isScalar(inner) {
		return llVal{t: inner, v: l.load(inner, payload)}
	}
	if !moved {
		return llVal{t: inner, v: payload, place: true}
	}
	// The payload moves out into memory of its own; the shell is not
	// dropped.
	got := l.allocaFor(inner, "got")
	l.memcpy(got, payload, inner)
	return llVal{t: inner, v: got, tmp: l.newTemp(inner, got)}
}

// valuePtr returns a pointer to a value of type t held at ptr: the
// pointer itself for aggregates, since the memory is the value.
func (l *llGen) valuePtr(t types.Type, ptr string) string { return ptr }

// ---------------------------------------------------------------------------
// Interfaces

// coerceTo boxes a concrete value into an interface when the wanted type
// is one.
func (l *llGen) coerceTo(v llVal, want types.Type, e ast.Expr) llVal {
	tn, ok := want.(*types.Named)
	if !ok {
		return v
	}
	if _, isIface := tn.Underlying().(*types.Interface); !isIface {
		return v
	}
	if fn, ok := v.t.(*types.Named); ok && fn.Origin() == tn.Origin() {
		return v
	}
	if isNeverT(v.t) || v.t == nil {
		return v
	}
	if e != nil {
		v = l.consume(v, e)
	}
	out := l.allocaFor(tn, "box")
	var in string
	if l.isScalar(v.t) {
		in = l.allocaFor(v.t, "boxin")
		l.store(v.t, in, v.v)
	} else {
		in = v.v
	}
	l.emit("call void @%s(ptr %s, ptr %s)", l.boxBridge(tn, v.t), out, in)
	return llVal{t: tn, v: out, tmp: l.newTemp(tn, out)}
}

// lendTo is coerceTo where the value is borrowed: the interface value
// borrows it too, through a box in this function's frame that nothing
// counts or drops (SPEC §3.1), and the value stays its owner's.
func (l *llGen) lendTo(v llVal, want types.Type) llVal {
	tn, ok := want.(*types.Named)
	if !ok {
		return v
	}
	if _, isIface := tn.Underlying().(*types.Interface); !isIface {
		return v
	}
	if fn, ok := v.t.(*types.Named); ok && fn.Origin() == tn.Origin() {
		return v
	}
	if isNeverT(v.t) || v.t == nil {
		return v
	}
	// The box as C lays it out: the header, the descriptor of a cycle
	// candidate, the value. The bridge asserts the size.
	lo := l.layoutOf(v.t)
	off := l.hdrSize()
	if l.g.canCycle(v.t) {
		off += l.ptrBytes()
	}
	align := max(l.memberAlign(v.t), l.ptrBytes())
	size := roundUp(roundUp(off, align)+lo.size, align)
	box := l.allocaPlain(fmt.Sprintf("[%d x i8]", size), align, "lent")
	out := l.allocaPlain(fmt.Sprintf("[%d x i8]", l.layoutOf(tn).size), l.layoutOf(tn).align, "lentv")
	var in string
	if l.isScalar(v.t) {
		in = l.allocaFor(v.t, "boxin")
		l.store(v.t, in, l.coerce(v, v.t).v)
	} else {
		in = v.v
	}
	key := "lend:" + l.g.typeKey(tn) + ":" + l.g.typeKey(v.t)
	name, ok := l.bridges[key]
	if !ok {
		l.bridgeN++
		name = fmt.Sprintf("dxb_lend%d", l.bridgeN)
		l.bridges[key] = name
		bx := l.g.boxName(v.t)
		if from, ok := dynamicIfaceOf(v.t); ok {
			// From another interface: the C backend's lending (#1345).
			fmt.Fprintf(&l.g.funcs, "void %s(%s *out, %s *b, %s const *in) { _Static_assert(sizeof(%s) == %d, \"lent box\"); *out = %s(b, *in); }\n",
				name, l.g.cType(tn), bx, l.g.cType(v.t), bx, size, l.g.lendFn(tn, from))
		} else {
			vt := l.g.vtable(tn, v.t)
			fmt.Fprintf(&l.g.funcs, "void %s(%s *out, %s *b, %s const *in) { _Static_assert(sizeof(%s) == %d, \"lent box\"); dx_hdr_init(&b->hdr); b->hdr.flags = DX_LENT; b->val = *in; *out = (%s){ &b->hdr, &%s }; }\n",
				name, l.g.cType(tn), bx, l.g.cType(v.t), bx, size, l.g.cType(tn), vt)
		}
		l.declare(name, fmt.Sprintf("declare void @%s(ptr, ptr, ptr)", name))
	}
	l.emit("call void @%s(ptr %s, ptr %s, ptr %s)", name, out, box, in)
	return llVal{t: tn, v: out}
}

// boxBridge wraps boxInto: out gets the interface value over a copy of
// the concrete value at in, which the box now owns.
func (l *llGen) boxBridge(iface *types.Named, concrete types.Type) string {
	key := "box:" + l.g.typeKey(iface) + ":" + l.g.typeKey(concrete)
	if name, ok := l.bridges[key]; ok {
		return name
	}
	l.bridgeN++
	name := fmt.Sprintf("dxb_box%d", l.bridgeN)
	l.bridges[key] = name
	if from, ok := dynamicIfaceOf(concrete); ok {
		// From another interface: the C backend's conversion (#1345).
		fmt.Fprintf(&l.g.funcs, "void %s(%s *out, %s const *in) { *out = %s(*in); }\n", name, l.g.cType(iface), l.g.cType(concrete), l.g.convertFn(iface, from))
		l.declare(name, fmt.Sprintf("declare void @%s(ptr, ptr)", name))
		return name
	}
	box := l.g.boxName(concrete)
	vt := l.g.vtable(iface, concrete)
	if table, enum := l.g.staticBoxes(iface, concrete); table != "" {
		// A value with no data: one of its type's immortal boxes, as
		// the C backend's boxInto picks it (#1476).
		at := "0"
		if enum {
			at = "in->tag"
		}
		fmt.Fprintf(&l.g.funcs, "void %s(%s *out, %s const *in) { (void)in; *out = (%s){ &%s[%s].hdr, &%s }; }\n",
			name, l.g.cType(iface), l.g.cType(concrete), l.g.cType(iface), table, at, vt)
		l.declare(name, fmt.Sprintf("declare void @%s(ptr, ptr)", name))
		return name
	}
	desc := ""
	if l.g.canCycle(concrete) {
		// A candidate box, as the C backend's boxInto makes it (#2010).
		desc = fmt.Sprintf(" b->desc = &%s;", l.g.ifaceDesc(concrete))
	}
	fmt.Fprintf(&l.g.funcs, "void %s(%s *out, %s const *in) { %s *b = (%s *)dx_box_raw(sizeof *b);%s b->val = *in; *out = (%s){ &b->hdr, &%s }; }\n",
		name, l.g.cType(iface), l.g.cType(concrete), box, box, desc, l.g.cType(iface), vt)
	l.declare(name, fmt.Sprintf("declare void @%s(ptr, ptr)", name))
	return name
}

// dynCall calls a method through an interface value, in C.
func (l *llGen) dynCall(x *ast.CallExpr, ci *checker.CallInfo) llVal {
	iface, ok := l.typeOf(ci.Recv).(*types.Named)
	if !ok {
		l.errorf("%s: the llvm backend cannot dispatch on %s", x.At, l.typeOf(ci.Recv))
		return llVal{t: types.Typ[types.Invalid], v: "undef"}
	}
	sel := x.Fun.(*ast.SelectorExpr)
	sig := ci.Sig
	if l.simpleABI(sig) {
		return l.dynDirect(x, ci, iface, sel.Sel, sig)
	}
	key := "dyn:" + l.g.typeKey(iface) + ":" + sel.Sel
	name, ok := l.bridges[key]
	var irParams []string
	irRet := "void"
	// Build the bridge: the receiver by pointer, then the parameters as
	// a bridge takes them.
	var cParams, cArgs []string
	cParams = append(cParams, fmt.Sprintf("%s const *self", l.g.cType(iface)))
	cRet := "void"
	if sig.Result != nil && !isUnit(sig.Result) {
		if l.isScalar(sig.Result) {
			cRet, irRet = l.bridgeScalar(sig.Result)
		} else {
			cParams = append([]string{fmt.Sprintf("%s *out", l.g.cType(sig.Result))}, cParams...)
		}
	}
	for i, p := range sig.Params {
		pn := fmt.Sprintf("a%d", i)
		ct := l.g.cType(p.Type)
		switch {
		case p.Mode == ast.Mut:
			cParams = append(cParams, fmt.Sprintf("%s *%s", ct, pn))
			cArgs = append(cArgs, pn)
		case !l.isScalar(p.Type):
			cParams = append(cParams, fmt.Sprintf("%s const *%s", ct, pn))
			cArgs = append(cArgs, "*"+pn)
		default:
			cT, _ := l.bridgeScalar(p.Type)
			cParams = append(cParams, fmt.Sprintf("%s %s", cT, pn))
			cArgs = append(cArgs, l.fromBridge(p.Type, pn))
		}
	}
	if !ok {
		l.bridgeN++
		name = fmt.Sprintf("dxb_dyn%d_%s", l.bridgeN, sanitize(sel.Sel))
		l.bridges[key] = name
		call := fmt.Sprintf("self->vt->%s(%s)", fieldC(sel.Sel), strings.Join(append([]string{"self->box"}, cArgs...), ", "))
		var body string
		switch {
		case sig.Result == nil || isUnit(sig.Result):
			body = call + ";"
		case l.isScalar(sig.Result):
			body = "return " + l.toBridge(sig.Result, cRet, call) + ";"
		default:
			body = "*out = " + call + ";"
		}
		fmt.Fprintf(&l.g.funcs, "%s %s(%s) { %s }\n", cRet, name, strings.Join(cParams, ", "), body)
		for _, cp := range cParams {
			switch {
			case strings.HasPrefix(cp, "double "):
				irParams = append(irParams, "double")
			case strings.HasPrefix(cp, "int64_t ") || strings.HasPrefix(cp, "uint64_t "):
				irParams = append(irParams, "i64")
			default:
				irParams = append(irParams, "ptr")
			}
		}
		l.declare(name, fmt.Sprintf("declare %s @%s(%s)", irRet, name, strings.Join(irParams, ", ")))
	}
	// Arguments.
	var args []string
	hasAgg := sig.Result != nil && !isUnit(sig.Result) && !l.isScalar(sig.Result)
	var out string
	if hasAgg {
		out = l.allocaFor(sig.Result, "dyn")
		args = append(args, "ptr "+out)
	}
	args = append(args, "ptr "+l.dynRecv(ci, sig))
	vals := make([]string, len(sig.Params))
	leaves, mark := laterLeaves(ci.Args[:len(sig.Params)]), len(l.fn.holds)
	for _, i := range writtenOrder(ci.Args[:len(sig.Params)]) {
		// A call among the argument's own operands sets and clears the
		// flag for its arguments: this argument's flag is put back.
		saved := l.fn.holdArg
		l.fn.holdArg = leaves[i]
		vals[i] = l.bridgeArg(sig.Params[i], ci.Args[i])
		l.fn.holdArg = saved
	}
	l.releaseHolds(mark)
	args = append(args, vals...)
	l.xlExclBegin(x)
	switch {
	case hasAgg:
		l.emit("call void @%s(%s)", name, strings.Join(args, ", "))
		// The result's slot as a direct call's (resultVal): one that
		// holds a secret and has nothing to drop is wiped where the
		// statement ends, so that a result passed straight on as an
		// argument, c.check(c.words(b), b), leaves nothing (#1725).
		return l.resultVal(sig.Result, out, false)
	case sig.Result != nil && !isUnit(sig.Result):
		r := l.tmp()
		l.emit("%s = call %s @%s(%s)", r, irRet, name, strings.Join(args, ", "))
		return l.scalarResult(sig.Result, l.narrow(r, irRet, sig.Result).v, sig.ResultBorrow)
	}
	l.emit("call void @%s(%s)", name, strings.Join(args, ", "))
	return llVal{t: types.Unit, v: "undef"}
}

// frozenGet is f.get() on a sync.Frozen: the address of the value in
// its box, through a C bridge that knows the box's layout on the
// target, as a place the call's result borrows (#1618).
func (l *llGen) frozenGet(ci *checker.CallInfo) llVal {
	ft := l.typeOf(ci.Recv)
	vt := mutexElem(ft)
	key := "frozenget:" + l.g.typeKey(ft)
	name, ok := l.bridges[key]
	if !ok {
		name = "dxb_frozen_val_" + l.g.mangle(ft)
		l.bridges[key] = name
		ct := l.g.cType(ft)
		fmt.Fprintf(&l.g.funcs, "void *%s(%s const *f) { return &f->p->val; }\n", name, ct)
		l.declare(name, fmt.Sprintf("declare ptr @%s(ptr)", name))
	}
	base := l.exprBase(ci.Recv)
	p := l.tmp()
	l.emit("%s = call ptr @%s(ptr %s)", p, name, base)
	if l.isScalar(vt) {
		// A scalar is a value, not a place: loaded, as a payload is.
		return llVal{t: vt, v: l.load(vt, p)}
	}
	return llVal{t: vt, v: p, place: true}
}

// ifaceUnique gives the interface value at base a box of its own
// before a mut method changes it (#1497, step 3): a box neither shared,
// frozen nor lent, held once, is tested here (dx_iface_alone), and only
// another calls the helper, which clones it (uniqueFn).
func (l *llGen) ifaceUnique(iface *types.Named, base string) {
	fn := l.g.uniqueFn(iface)
	l.declare(fn, fmt.Sprintf("declare void @%s(ptr)", fn))
	ip := l.intptr()
	box := l.tmp()
	l.emit("%s = load ptr, ptr %s", box, base)
	fp := l.tmp()
	l.emit("%s = getelementptr inbounds i8, ptr %s, i64 %d", fp, box, l.g.info.Target.PointerBits()/8)
	fl := l.tmp()
	l.emit("%s = load i16, ptr %s", fl, fp)
	fm := l.tmp()
	l.emit("%s = and i16 %s, 67", fm, fl) // DX_SHARED | DX_IMMORTAL | DX_LENT
	plainFlags := l.tmp()
	l.emit("%s = icmp eq i16 %s, 0", plainFlags, fm)
	plain, slow, done := l.label("iuplain"), l.label("iuslow"), l.label("iudone")
	l.emit("br i1 %s, label %%%s, label %%%s", plainFlags, plain, slow)
	l.block(plain)
	c := l.tmp()
	l.emit("%s = load %s, ptr %s", c, ip, box)
	one := l.tmp()
	l.emit("%s = icmp eq %s %s, 1", one, ip, c)
	l.emit("br i1 %s, label %%%s, label %%%s", one, done, slow)
	l.block(slow)
	l.emit("call void @%s(ptr %s)", fn, base)
	l.emit("br label %%%s", done)
	l.block(done)
}

// dynRecv is the interface value a dynamic call is made on, by
// address. A method the interface gives the value to (`fn close(own)`)
// takes it out of its box, which the table's entry frees (vtable): the
// interface value is given up here, and nothing of it is dropped.
func (l *llGen) dynRecv(ci *checker.CallInfo, sig *types.Signature) string {
	if sig.Recv != nil && sig.Recv.Mode == ast.Mut {
		// The method changes what the value boxes, which copies may
		// share: the value takes a box of its own where it lies first
		// (#1497, step 3), as genIfaceCall does for C.
		if iface, ok := l.typeOf(ci.Recv).(*types.Named); ok {
			switch unparen(ci.Recv).(type) {
			case *ast.Ident, *ast.IndexExpr, *ast.SelectorExpr:
				base := l.place(ci.Recv)
				l.ifaceUnique(iface, base)
				return base
			}
			// A temporary: a call's result (a copy among them), an
			// if's, a match's or a block's value. A value of its own
			// all the same, which takes a box of its own where the
			// statement holds it, and drops it with the change.
			if !l.g.info.Borrowed[ci.Recv] {
				base := l.exprBase(ci.Recv)
				l.ifaceUnique(iface, base)
				return base
			}
		}
	}
	if sig.Recv == nil || sig.Recv.Mode != ast.Own {
		return l.exprBase(ci.Recv)
	}
	v := l.expr(ci.Recv, nil)
	return l.consume(v, ci.Recv).v
}

// bridgeArg renders an argument as a bridge takes it.
func (l *llGen) bridgeArg(p *types.Param, e ast.Expr) string {
	pt := l.g.subst(p.Type)
	switch {
	case p.Mode == ast.Mut:
		return "ptr " + l.place(stripAnd(e))
	case !l.isScalar(pt):
		if p.Mode == ast.Own {
			l.g.offerDepth++ // a handle the callee keeps (noteMoved)
		}
		v := l.expr(e, pt)
		if p.Mode == ast.Own {
			v = l.consumeHeld(l.coerceTo(v, pt, e), e)
			l.g.offerDepth--
		} else {
			v = l.lendTo(v, pt)
		}
		return "ptr " + v.v
	}
	own := p.Mode == ast.Own && !isTrivial(pt)
	if own {
		l.g.offerDepth++
	}
	v := l.expr(e, pt)
	if own {
		// A handle is a scalar that is owned all the same: the callee
		// takes it, and the statement must not drop it as well.
		v = l.consumeHeld(v, e)
		l.g.offerDepth--
	}
	v = l.coerce(v, pt)
	_, irT := l.bridgeScalar(pt)
	return irT + " " + l.widen(v, irT)
}

// widen converts a scalar to the bridge's register type.
func (l *llGen) widen(v llVal, irT string) string {
	from := l.scalar(v.t)
	if from == irT {
		return v.v
	}
	w := l.tmp()
	switch {
	case from == "i1":
		l.emit("%s = zext i1 %s to i64", w, v.v)
	case from == "float":
		l.emit("%s = fpext float %s to double", w, v.v)
	default:
		if b := basicOf(v.t); b != nil && isSignedKind(b) {
			l.emit("%s = sext %s %s to i64", w, from, v.v)
		} else {
			l.emit("%s = zext %s %s to i64", w, from, v.v)
		}
	}
	return w
}

// narrow converts a bridge's register result back to the scalar type.
func (l *llGen) narrow(r, irT string, t types.Type) llVal {
	want := l.scalar(t)
	if want == irT {
		return llVal{t: t, v: r}
	}
	n := l.tmp()
	switch {
	case want == "i1":
		l.emit("%s = icmp ne i64 %s, 0", n, r)
	case want == "float":
		l.emit("%s = fptrunc double %s to float", n, r)
	default:
		l.emit("%s = trunc i64 %s to %s", n, r, want)
	}
	return llVal{t: t, v: n}
}

// ---------------------------------------------------------------------------
// Closures and tasks

// envLayout lays out a C environment struct of the given field types
// and emits its definition and assertions in the C unit.
func (l *llGen) envLayout(name string, typs []types.Type) *llLayout {
	var fs []struct {
		name string
		t    types.Type
	}
	for i, t := range typs {
		fs = append(fs, struct {
			name string
			t    types.Type
		}{fmt.Sprintf("c%d", i), t})
	}
	lo := &llLayout{}
	var off, align int64 = 0, 1
	var def strings.Builder
	fmt.Fprintf(&def, "struct %s {", name)
	for _, f := range fs {
		fl := l.layoutOf(f.t)
		fa := l.memberAlign(f.t)
		off = roundUp(off, fa)
		lo.fields = append(lo.fields, llField{name: f.name, off: off, typ: f.t})
		off += fl.size
		if fa > align {
			align = fa
		}
		fmt.Fprintf(&def, " %s %s;", l.g.cType(f.t), f.name)
	}
	if len(fs) == 0 {
		off, align = 1, 1
		def.WriteString(" char _;")
	}
	def.WriteString(" };\n")
	lo.size, lo.align = roundUp(off, align), align
	l.g.typeDefs.WriteString(def.String())
	var sb strings.Builder
	fmt.Fprintf(&sb, "_Static_assert(sizeof(struct %s) == %d, \"llvm layout: %s\");\n", name, lo.size, name)
	for _, f := range lo.fields {
		fmt.Fprintf(&sb, "_Static_assert(offsetof(struct %s, %s) == %d, \"llvm layout: %s.%s\");\n", name, f.name, f.off, name, f.name)
	}
	l.g.funcs.WriteString(sb.String())
	return lo
}

type llCapture struct {
	v   *types.Var
	src *llVar
	t   types.Type
	off int64
	ref bool // the environment points at the variable (ClosureInfo.ByRef)
}

// captures collects the closure's captured variables and their sources.
func (l *llGen) captures(vars []*types.Var) ([]llCapture, []types.Type) {
	var caps []llCapture
	var typs []types.Type
	for _, v := range vars {
		src := l.fn.vars[v]
		if src == nil {
			l.errorf("internal: captured variable %s has no local", v.Name())
			continue
		}
		t := l.g.subst(v.Type)
		caps = append(caps, llCapture{v: v, src: src, t: t})
		typs = append(typs, t)
	}
	return caps, typs
}

// fillEnv copies the captures into an environment; move says the
// sources give their values up.
func (l *llGen) fillEnv(lit ast.Node, env string, lo *llLayout, caps []llCapture, move bool, byRef bool, copies map[*types.Var]bool) {
	for i := range caps {
		caps[i].off = lo.fields[i].off
		c := caps[i]
		dst := l.gep(env, c.off)
		if byRef || c.ref {
			// A closure that does not escape points at every capture
			// (byRef), where the C backend copies its captures' bits:
			// both read the variable as it is, recorded as "bits" but
			// for ClosureInfo.ByRef; a capture the checker copies that
			// it points at is recorded apart.
			how := "bits"
			switch {
			case c.ref:
				how = "ref"
			case copies[c.v]:
				how = "pointed-at"
			}
			l.noteOwn(lit, "capture "+c.v.Name(), how, c.t)
			l.emit("store ptr %s, ptr %s", c.src.ptr, dst)
			continue
		}
		if copies[c.v] {
			// A value: the closure's own copy, and the variable stays.
			l.noteOwn(lit, "capture "+c.v.Name(), "copied", c.t)
			l.emit("call void @%s(ptr %s, ptr %s)", l.copyBridge(c.t), dst, c.src.ptr)
			continue
		}
		l.noteOwn(lit, "capture "+c.v.Name(), "bits", c.t)
		if l.isScalar(c.t) {
			l.store(c.t, dst, l.load(c.t, c.src.ptr))
		} else {
			l.memcpy(dst, c.src.ptr, c.t)
		}
		if move && c.src.owned && !c.v.Borrowed {
			l.emit("store i8 0, ptr %s", c.src.live)
			if !l.isScalar(c.t) && wipesMoveSource(c.t) && !l.fn.handler {
				// Moved into the environment: the variable it left is
				// wiped, as a moved place is (moveWiped; #1725).
				l.moveWipe(c.src.ptr, l.layoutOf(c.t).size)
			}
		}
	}
}

// closureValue builds a closure: a C thunk with the C convention that
// calls the IR body with the bridge convention, an environment, and the
// drop of the environment when it escapes.
func (l *llGen) closureValue(lit *ast.FuncLit) llVal {
	ci := l.g.info.Closures[lit]
	if ci == nil {
		l.errorf("%s: the llvm backend cannot resolve this closure", lit.At)
		return llVal{t: types.Typ[types.Invalid], v: "undef"}
	}
	sig := types.Subst(ci.Sig, l.g.currentBinds()).(*types.Signature)
	l.g.thunkN++
	n := l.g.thunkN
	envName := fmt.Sprintf("dxc_env%d", n)
	cThunk := fmt.Sprintf("dxc_c%d", n)
	irBody := fmt.Sprintf("dxc_fnll%d", n)
	l.lastClosureBody = irBody
	caps, typs := l.captures(ci.Captures)
	for i, t := range typs {
		// A closure the callee cannot keep captures by borrow: the
		// environment points at the variables (SPEC §2.9). So does a
		// task of a scope at what it borrows from the with's frame.
		if _, ref := ci.ByRef[caps[i].v]; ref || !ci.Escapes {
			caps[i].ref = true
			typs[i] = &types.Ptr{Elem: t}
		}
	}
	lo := l.envLayout(envName, typs)
	var env string
	switch {
	case len(caps) == 0:
		// No environment: the value is plain (types.Signature.Plain),
		// copied as a struct and shared between tasks.
		env = "null"
	case ci.Escapes:
		// Allocate or panic "out of memory" (#1594), on every runtime.
		malloc := "dx_xmalloc_ext"
		l.declare(malloc, fmt.Sprintf("declare noalias ptr @%s(%s)", malloc, l.intptr()))
		env = l.tmp()
		l.emit("%s = call ptr @%s(%s %d)", env, malloc, l.intptr(), lo.size)
	default:
		env = l.alloca(fmt.Sprintf("[%d x i8]", lo.size), lo.align, "env")
	}
	l.fillEnv(lit, env, lo, caps, ci.Escapes, !ci.Escapes, ci.Copies)
	if ci.Task && ci.Escapes {
		// The body of a task of a scope: what it captures crosses.
		for i, c := range caps {
			fn := l.g.shareFn(c.t)
			switch {
			case fn == "":
			case c.ref:
				// Borrowed from the with's frame: what it reads crosses.
				l.emit("call void @%s(ptr %s)", l.shareBridge(c.t, fn), c.src.ptr)
			default:
				l.emit("call void @%s(ptr %s)", l.shareBridge(c.t, fn), l.gep(env, lo.fields[i].off))
			}
		}
	}
	desc := "null"
	if ci.Escapes && len(caps) > 0 {
		dropName := envName + "_drop"
		var d strings.Builder
		fmt.Fprintf(&d, "void %s(void *p) { struct %s *env = p;", dropName, envName)
		for i, c := range caps {
			if c.ref {
				// What a task changed in the with's frame was made by
				// it: marked shared before its scope's wait returns.
				if fn := l.g.shareFn(c.t); fn != "" && ci.ByRef[c.v] {
					fmt.Fprintf(&d, " %s(env->c%d);", fn, i)
				}
				continue
			}
			if !c.v.Borrowed || ci.Copies[c.v] {
				if ds := l.g.dropStmt(c.t, fmt.Sprintf("env->c%d", i)); ds != "" {
					d.WriteString(" " + ds)
				}
			}
		}
		if llCapsHoldSecret(caps) {
			// As the C backend's (#1618).
			d.WriteString(" dx_rt_wipe(env, sizeof *env);")
		}
		d.WriteString(" free(env); }\n")
		l.g.funcs.WriteString(d.String())
		// The value's third word, the environment's descriptor (#1995),
		// defined beside its drop in the C unit, as the C backend's; hidden,
		// as an IR function is (DX_IR_FN): the program's own, never another
		// module's, reached PC-relative.
		// With the collector's trace and shallow drop when a capture it
		// owns can be part of a cycle.
		var names []string
		var ts []types.Type
		for i, c := range caps {
			if c.ref || (c.v.Borrowed && !ci.Copies[c.v]) {
				continue
			}
			names = append(names, fmt.Sprintf("c%d", i))
			ts = append(ts, c.t)
		}
		trace, shallow := l.g.envCollector(envName, names, ts, llCapsHoldSecret(caps), "static ")
		descName := envName + "_desc"
		words := 3
		if ci.Shares {
			// A closure that may cross tasks: its descriptor carries the
			// share (#2222), as the C backend's.
			share := l.g.envShare(envName, envPtrs(names), ts, true, "static ")
			fmt.Fprintf(&l.g.funcs, "DX_IR_FN const dx_fn_desc_shared %s = { { %s, %s, %s }, %s };\n", descName, dropName, trace, shallow, share)
			words = 4
		} else {
			fmt.Fprintf(&l.g.funcs, "DX_IR_FN const dx_fn_desc %s = { %s, %s, %s };\n", descName, dropName, trace, shallow)
		}
		// Its words as they are (values' review of #2136): only its
		// address is taken, but a pass that read through it would see
		// the descriptor's size.
		l.declare(descName, fmt.Sprintf("@%s = external hidden constant [%d x ptr]", descName, words))
		desc = "@" + descName
	}
	// The C thunk and the IR body; one that holds a secret marks, and
	// the thunk, what the value points at, scrubs (#1699).
	var captured []types.Type
	for _, c := range caps {
		captured = append(captured, c.t)
	}
	scrub := l.g.closureScrubs(lit, sig, captured)
	l.closureScrub = scrub
	l.emitClosureBody(irBody, sig, lit, caps, lo, false, !ci.Escapes, nil)
	l.closureScrub = false
	l.emitCThunk(cThunk, irBody, sig, scrub)
	l.declare(cThunk, fmt.Sprintf("declare void @%s()", cThunk))
	p := l.allocaFor(sig, "closure")
	l.emit("store ptr %s, ptr %s", env, p)
	l.emit("store ptr @%s, ptr %s", cThunk, l.gep(p, l.ptrBytes()))
	l.emit("store ptr %s, ptr %s", desc, l.gep(p, 2*l.ptrBytes()))
	return llVal{t: sig, v: p, tmp: l.newTemp(sig, p)}
}

// emitCThunk writes the C function a closure value points at: it takes
// the C convention and calls the IR body with the bridge convention.
func (l *llGen) emitCThunk(cThunk, irBody string, sig *types.Signature, scrub bool) {
	var protoParams, thunkParams, args []string
	protoParams = append(protoParams, "void *env")
	thunkParams = append(thunkParams, "void *env")
	args = append(args, "env")
	hasAgg := sig.Result != nil && !isUnit(sig.Result) && !l.isScalar(sig.Result)
	if hasAgg {
		protoParams = append([]string{fmt.Sprintf("%s *out", l.g.cType(sig.Result))}, protoParams...)
	}
	for i, p := range sig.Params {
		ct := l.g.cType(p.Type)
		pn := fmt.Sprintf("a%d", i)
		thunkParams = append(thunkParams, fmt.Sprintf("%s %s", l.g.paramCType(p), pn))
		switch {
		case p.Mode == ast.Mut:
			protoParams = append(protoParams, fmt.Sprintf("%s *%s", ct, pn))
			args = append(args, pn)
		case !l.isScalar(p.Type):
			protoParams = append(protoParams, fmt.Sprintf("%s *%s", ct, pn))
			args = append(args, "&"+pn)
		default:
			cT, _ := l.bridgeScalar(p.Type)
			protoParams = append(protoParams, fmt.Sprintf("%s %s", cT, pn))
			args = append(args, l.toBridge(p.Type, cT, pn))
		}
	}
	cRet := l.g.resultCType(sig)
	protoRet := "void"
	if sig.Result != nil && !isUnit(sig.Result) && l.isScalar(sig.Result) {
		protoRet, _ = l.bridgeScalar(sig.Result)
	}
	if isUnit(sig.Result) {
		cRet = l.g.cType(sig.Result)
	}
	fmt.Fprintf(&l.g.protos, "DX_IR_FN %s %s(%s);\n", protoRet, irBody, strings.Join(protoParams, ", "))
	var body string
	switch {
	case scrub:
		// The scrubbing entry around the body (closureScrubs).
		var sb strings.Builder
		switch {
		case hasAgg:
			fmt.Fprintf(&sb, "%s r;\n", cRet)
			heldScrubCall(&sb, irBody, strings.Join(append([]string{"&r"}, args...), ", "), "void", "\treturn r;\n")
		case sig.Result != nil && isUnit(sig.Result):
			heldScrubCall(&sb, irBody, strings.Join(args, ", "), "void", fmt.Sprintf("\treturn (%s){0};\n", cRet))
		case sig.Result != nil && isNeverT(sig.Result):
			heldScrubCall(&sb, irBody, strings.Join(args, ", "), "", "")
		case sig.Result != nil:
			var r strings.Builder
			heldScrubCall(&r, irBody, strings.Join(args, ", "), protoRet, "")
			// The body's bridge scalar, converted where it is returned.
			text := r.String()
			text = strings.ReplaceAll(text, "\treturn r_;\n", "\treturn "+l.fromBridge(sig.Result, "r_")+";\n")
			sb.WriteString(text)
		default:
			heldScrubCall(&sb, irBody, strings.Join(args, ", "), "void", "")
		}
		fmt.Fprintf(&l.g.funcs, "__attribute__((noinline)) %s %s(%s) {\n%s}\n", cRet, cThunk, strings.Join(thunkParams, ", "), sb.String())
		return
	case hasAgg:
		body = fmt.Sprintf("%s r; %s(%s); return r;", cRet, irBody, strings.Join(append([]string{"&r"}, args...), ", "))
	// The link folds the body into this entry, whose calls are then
	// its own: the entry keeps its frame under the body's last call as
	// the body would (DX_NO_SIBCALL, mayPark; #2187's review).
	case sig.Result != nil && isUnit(sig.Result):
		body = fmt.Sprintf("%s(%s); DX_NO_SIBCALL(); return (%s){0};", irBody, strings.Join(args, ", "), cRet)
	case sig.Result != nil:
		body = "return DX_NOTAIL(" + l.fromBridge(sig.Result, fmt.Sprintf("%s(%s)", irBody, strings.Join(args, ", "))) + ");"
	default:
		body = fmt.Sprintf("%s(%s); DX_NO_SIBCALL();", irBody, strings.Join(args, ", "))
	}
	fmt.Fprintf(&l.g.funcs, "%s %s(%s) { %s }\n", cRet, cThunk, strings.Join(thunkParams, ", "), body)
}

// emitClosureBody emits the IR function of a closure or task body. For
// a task the captures are owned and the environment is freed at the end.
func (l *llGen) emitClosureBody(name string, sig *types.Signature, lit *ast.FuncLit, caps []llCapture, lo *llLayout, task bool, byRef bool, spawnCall func()) {
	outer := l.fn
	fn := l.newFn(outer.inst, nil)
	if sig != nil {
		fn.retT = sig.Result
	}
	if lit != nil && lit.Body != nil {
		fn.deferVars = l.g.deferVars(lit.Body)
	}
	l.fn = fn
	var params []string
	ret := "void"
	hasAgg := sig != nil && sig.Result != nil && !isUnit(sig.Result) && !l.isScalar(sig.Result)
	if hasAgg {
		fn.retOut = "%ret.out"
		params = append(params, "ptr %ret.out")
	} else if sig != nil && sig.Result != nil && !isUnit(sig.Result) {
		_, ret = l.bridgeScalar(sig.Result)
		fn.retIR = ret
	}
	params = append(params, "ptr %env")
	// Prologue: the stack check, but in a face, whose call's bound
	// counts it (nopanic.go).
	if lit != nil && !task && !l.closureScrub && l.g.faceLit(lit) {
		fn.noPanic = true
		// Marked as a @nopanic body is (framesplit).
		fn.body.WriteString(framesplit.NeedLineIR(l.g.closureNeed(lit, l.g.currentBinds()), 1) + "\n")
		l.npMarked++
		l.emit("br label %%start")
	} else {
		l.stackCheck("start", l.emit, l.block)
	}
	l.block("start")
	if l.closureScrub {
		// A closure that holds a secret (closureScrubs): its C thunk
		// scrubs below it.
		fn.scrub = true
		l.scrubMark()
	}
	l.emit("@PUSH@")
	l.savePtr("%env")
	l.pushScope()
	if task {
		// Freed last: the captures are dropped out of it first.
		l.addCleanup(fn.scopes[len(fn.scopes)-1], llCleanup{free: "%env"})
	}
	// Captures: borrowed in a closure, owned in a task.
	for _, cp := range caps {
		var lv *llVar
		if byRef || cp.ref {
			p := l.tmp()
			l.emit("%s = load ptr, ptr %s", p, l.gep("%env", cp.off))
			lv = &llVar{t: cp.t, ptr: p}
			l.fn.derived = append(l.fn.derived, llDerived{name: p, base: "%env", off: cp.off, load: true})
		} else {
			lv = &llVar{t: cp.t, ptr: l.gep("%env", cp.off)}
			if lv.ptr != "%env" {
				l.fn.derived = append(l.fn.derived, llDerived{name: lv.ptr, base: "%env", off: cp.off})
			}
		}
		if task && !cp.v.Borrowed && !isTrivial(cp.t) {
			lv.owned = true
			lv.live = l.alloca("i8", 1, sanitize(cp.v.Name())+".live")
			l.emit("store i8 1, ptr %s", lv.live)
		}
		fn.vars[cp.v] = lv
		l.dbgVar(cp.v, lv, false)
		l.scopeAdd(lv)
	}
	// Parameters, in the bridge convention.
	if sig != nil {
		for i, pr := range sig.Params {
			pn := "p_" + sanitize(pr.Name)
			var v *types.Var
			if lit != nil {
				v = l.g.info.Defs[lit.Params[i]]
			}
			irT := "ptr"
			if pr.Mode != ast.Mut && l.isScalar(pr.Type) {
				_, irT = l.bridgeScalar(pr.Type)
			}
			params = append(params, fmt.Sprintf("%s %%%s", irT, pn))
			if v == nil {
				continue
			}
			lv := &llVar{t: l.g.subst(v.Type)}
			switch {
			case pr.Mode == ast.Mut || !l.isScalar(lv.t):
				lv.ptr = "%" + pn
				l.savePtr(lv.ptr)
				if pr.Mode == ast.Own && !isTrivial(lv.t) {
					lv.owned = true
					lv.live = l.alloca("i8", 1, pn+".live")
					l.emit("store i8 1, ptr %s", lv.live)
				}
			default:
				lv.ptr = l.allocaVar(lv.t, v, pn)
				l.store(lv.t, lv.ptr, l.narrow("%"+pn, irT, lv.t).v)
			}
			fn.vars[v] = lv
			l.dbgVar(v, lv, true)
			l.scopeAdd(lv)
		}
	}
	switch {
	case spawnCall != nil:
		spawnCall()
	case lit != nil && lit.Expr != nil:
		moved := l.g.moved
		v := l.expr(lit.Expr, sig.Result)
		// An expression body is no statement: it polls as stmt does.
		poll := func() {
			if l.g.moved != moved && !l.fn.term {
				l.poll()
			}
		}
		if sig.Result != nil && !isUnit(sig.Result) && !l.fn.term {
			if hasAgg {
				l.storeValue(sig.Result, fn.retOut, v, lit.Expr)
				l.flushTemps()
				l.dropAllScopes(0)
				poll()
				l.ret("ret void")
			} else {
				w := l.widen(l.coerce(v, sig.Result), ret)
				l.flushTemps()
				l.dropAllScopes(0)
				poll()
				l.ret(fmt.Sprintf("ret %s %s", ret, w))
			}
			l.fn.term = true
		} else {
			l.flushTemps()
			poll()
		}
	case lit != nil:
		l.stmts(lit.Body.Stmts)
	}
	if !fn.term {
		l.popScope()
		if ret == "void" {
			l.ret("ret void")
		} else {
			l.emit("unreachable")
		}
	} else {
		fn.scopes = fn.scopes[:len(fn.scopes)-1]
		if fn.dead {
			fn.body.WriteString("\tunreachable\n")
		}
	}
	// What a closure reaches is not inferred: it may park, and keeps
	// its frame under the call it ends with (mayPark).
	fn.attrs += ` "disable-tail-calls"="true"`
	l.assemble(ret, name, params, "")
	l.fn = outer
}

// shareBridge wraps the share helper of a type sent to another task.
func (l *llGen) shareBridge(t types.Type, fn string) string {
	name := "dxb_share_" + fn
	if _, ok := l.bridges["share:"+fn]; ok {
		return name
	}
	l.bridges["share:"+fn] = name
	fmt.Fprintf(&l.g.funcs, "void %s(%s *p) { %s(p); }\n", name, l.g.cType(t), fn)
	l.declare(name, fmt.Sprintf("declare void @%s(ptr)", name))
	return name
}

// callValue calls a closure value through a C bridge.
func (l *llGen) callValue(x *ast.CallExpr, ci *checker.CallInfo) llVal {
	fv := l.expr(x.Fun, nil)
	sig, ok := types.Underlying(fv.t).(*types.Signature)
	if !ok {
		l.errorf("%s: calling a value of type %s", x.At, fv.t)
		return llVal{t: types.Typ[types.Invalid], v: "undef"}
	}
	if sig.Extern != "" {
		return l.callExtern(x, ci, fv, sig)
	}
	if ci.Sig != nil {
		// The signature the checker called through, as the C backend
		// reads it: its parameter modes say which arguments move.
		if cs, ok := types.Subst(ci.Sig, l.g.currentBinds()).(*types.Signature); ok && len(cs.Params) == len(sig.Params) {
			sig = cs
		}
	}
	key := "callv:" + l.g.typeKey(sig)
	name, ok := l.bridges[key]
	hasAgg := sig.Result != nil && !isUnit(sig.Result) && !l.isScalar(sig.Result)
	irRet := "void"
	if sig.Result != nil && !isUnit(sig.Result) && l.isScalar(sig.Result) {
		_, irRet = l.bridgeScalar(sig.Result)
	}
	if !ok {
		l.bridgeN++
		name = fmt.Sprintf("dxb_call%d", l.bridgeN)
		l.bridges[key] = name
		fnT := l.g.cType(sig)
		var cParams, cArgs, irParams []string
		if hasAgg {
			cParams = append(cParams, fmt.Sprintf("%s *out", l.g.cType(sig.Result)))
			irParams = append(irParams, "ptr")
		}
		cParams = append(cParams, fmt.Sprintf("%s const *f", fnT))
		irParams = append(irParams, "ptr")
		for i, p := range sig.Params {
			pn := fmt.Sprintf("a%d", i)
			ct := l.g.cType(p.Type)
			switch {
			case p.Mode == ast.Mut:
				cParams = append(cParams, fmt.Sprintf("%s *%s", ct, pn))
				cArgs = append(cArgs, pn)
				irParams = append(irParams, "ptr")
			case !l.isScalar(p.Type):
				cParams = append(cParams, fmt.Sprintf("%s const *%s", ct, pn))
				cArgs = append(cArgs, "*"+pn)
				irParams = append(irParams, "ptr")
			default:
				cT, irT := l.bridgeScalar(p.Type)
				cParams = append(cParams, fmt.Sprintf("%s %s", cT, pn))
				cArgs = append(cArgs, l.fromBridge(p.Type, pn))
				irParams = append(irParams, irT)
			}
		}
		call := fmt.Sprintf("f->fn(%s)", strings.Join(append([]string{"f->env"}, cArgs...), ", "))
		cRet := "void"
		var body string
		switch {
		case sig.Result == nil || isUnit(sig.Result):
			body = call + ";"
		case hasAgg:
			body = "*out = " + call + ";"
		default:
			cRet, _ = l.bridgeScalar(sig.Result)
			body = "return " + l.toBridge(sig.Result, cRet, call) + ";"
		}
		fmt.Fprintf(&l.g.funcs, "%s %s(%s) { %s }\n", cRet, name, strings.Join(cParams, ", "), body)
		l.declare(name, fmt.Sprintf("declare %s @%s(%s)", irRet, name, strings.Join(irParams, ", ")))
	}
	var args []string
	var out string
	if hasAgg {
		out = l.allocaFor(sig.Result, "callv")
		args = append(args, "ptr "+out)
	}
	args = append(args, "ptr "+fv.v)
	vals := make([]string, len(sig.Params))
	leaves, mark := laterLeaves(ci.Args[:len(sig.Params)]), len(l.fn.holds)
	for _, i := range writtenOrder(ci.Args[:len(sig.Params)]) {
		// A call among the argument's own operands sets and clears the
		// flag for its arguments: this argument's flag is put back.
		saved := l.fn.holdArg
		l.fn.holdArg = leaves[i]
		vals[i] = l.bridgeArg(sig.Params[i], ci.Args[i])
		l.fn.holdArg = saved
	}
	l.releaseHolds(mark)
	args = append(args, vals...)
	l.xlExclBegin(x)
	switch {
	case hasAgg:
		l.emit("call void @%s(%s)", name, strings.Join(args, ", "))
		// The result's slot as a direct call's (resultVal): one that
		// holds a secret and has nothing to drop is wiped where the
		// statement ends, so that a result passed straight on as an
		// argument, c.check(c.words(b), b), leaves nothing (#1725).
		return l.resultVal(sig.Result, out, false)
	case sig.Result != nil && !isUnit(sig.Result):
		r := l.tmp()
		l.emit("%s = call %s @%s(%s)", r, irRet, name, strings.Join(args, ", "))
		return l.scalarResult(sig.Result, l.narrow(r, irRet, sig.Result).v, sig.ResultBorrow)
	}
	l.emit("call void @%s(%s)", name, strings.Join(args, ", "))
	return llVal{t: types.Unit, v: "undef"}
}

// callWithVals calls an instance with evaluated arguments: in IR when
// the callee is IR, through its bridge otherwise. owned[i] says the
// argument is already consumed.
func (l *llGen) callWithVals(fn *types.Func, inst *fnInst, vals []llVal, exprs []ast.Expr) llVal {
	sig := inst.sig
	var all []*types.Param
	if sig.Recv != nil {
		all = append(all, sig.Recv)
	}
	all = append(all, sig.Params...)
	rt := sig.Result
	hasResult := rt != nil && !isUnit(rt) && !isNeverT(rt)
	if fn != nil && l.g.llEligible(fn) && !l.scrubEntry(inst) {
		np := l.noPanicCall(fn)
		var args []string
		for i, p := range all {
			pt := l.g.subst(p.Type)
			v := vals[i]
			switch {
			case p.Mode == ast.Mut || !l.isScalar(pt):
				args = append(args, "ptr "+v.v)
			default:
				args = append(args, l.scalar(pt)+" "+l.coerce(v, pt).v)
			}
		}
		if hasResult && !l.isScalar(rt) {
			out := l.allocaFor(rt, "ret")
			l.emit("call void @ll_%s(%s)%s", inst.name, strings.Join(append([]string{"ptr " + out}, args...), ", "), np)
			return l.resultVal(rt, out, sig.ResultBorrow)
		}
		if hasResult {
			r := l.tmp()
			l.emit("%s = call %s @ll_%s(%s)%s", r, l.scalar(rt), inst.name, strings.Join(args, ", "), np)
			return l.scalarResult(rt, r, sig.ResultBorrow)
		}
		l.emit("call void @ll_%s(%s)%s", inst.name, strings.Join(args, ", "), np)
		if rt != nil && isNeverT(rt) {
			l.emit("unreachable")
			l.deadBlock("after.never")
		}
		return llVal{t: types.Unit, v: "undef"}
	}
	name, irParams, irRet := l.bridgeFor(inst)
	var args []string
	k := 0
	if hasResult && !l.isScalar(rt) {
		k = 1
	}
	for i, p := range all {
		pt := l.g.subst(p.Type)
		v := vals[i]
		want := irParams[i+k]
		switch {
		case p.Mode == ast.Mut || !l.isScalar(pt):
			args = append(args, "ptr "+v.v)
		default:
			args = append(args, want+" "+l.widen(l.coerce(v, pt), want))
		}
	}
	if hasResult && !l.isScalar(rt) {
		out := l.allocaFor(rt, "ret")
		l.emit("call void @%s(%s)", name, strings.Join(append([]string{"ptr " + out}, args...), ", "))
		return l.resultVal(rt, out, sig.ResultBorrow)
	}
	if hasResult {
		r := l.tmp()
		l.emit("%s = call %s @%s(%s)", r, irRet, name, strings.Join(args, ", "))
		return l.scalarResult(rt, l.narrow(r, irRet, rt).v, sig.ResultBorrow)
	}
	l.emit("call void @%s(%s)", name, strings.Join(args, ", "))
	if rt != nil && isNeverT(rt) {
		l.emit("unreachable")
		l.deadBlock("after.never")
	}
	return llVal{t: types.Unit, v: "undef"}
}

// ---------------------------------------------------------------------------
// Channels and select

func (l *llGen) chanExpr(x *ast.ChanExpr) llVal {
	ct := l.typeOf(x).(*types.Chan)
	et := l.g.subst(ct.Elem)
	key := "chan:" + l.g.typeKey(et)
	name, ok := l.bridges[key]
	if !ok {
		l.bridgeN++
		name = fmt.Sprintf("dxb_chan_new%d", l.bridgeN)
		l.bridges[key] = name
		drop := l.g.dropFn(et)
		dropArg := "NULL"
		if drop != "" {
			dropArg = "(void (*)(void *))" + drop
		}
		fmt.Fprintf(&l.g.funcs, "void *%s(int64_t cap) { return %s; }\n", name, wipingChan(et, fmt.Sprintf("dx_chan_new(sizeof(%s), (dx_size)cap, %s)", l.g.cType(et), dropArg)))
		l.declare(name, fmt.Sprintf("declare ptr @%s(i64)", name))
	}
	capV := "0"
	if x.Cap != nil {
		capV = l.coerce(l.expr(x.Cap, types.Typ[types.Size]), types.Typ[types.Size]).v
	}
	r := l.tmp()
	l.emit("%s = call ptr @%s(i64 %s)", r, name, capV)
	chT := l.typeOf(x)
	// A handle in a register: its temporary lives in memory for the drop.
	p := l.allocaFor(chT, "chan")
	l.emit("store ptr %s, ptr %s", r, p)
	return llVal{t: chT, v: r, tmp: l.newTemp(chT, p)}
}

func (l *llGen) sendStmt(s *ast.SendStmt) {
	ch := l.expr(s.Chan, nil)
	ct := types.Underlying(l.typeOf(s.Chan)).(*types.Chan)
	et := l.g.subst(ct.Elem)
	slot := l.allocaFor(et, "send")
	v := l.expr(s.Value, et)
	l.storeValue(et, slot, v, s.Value)
	if fn := l.g.shareFn(et); fn != "" {
		l.emit("call void @%s(ptr %s)", l.shareBridge(et, fn), slot)
	}
	l.declare("dx_chan_send", "declare void @dx_chan_send(ptr, ptr)")
	l.emit("call void @dx_chan_send(ptr %s, ptr %s)", ch.v, slot)
	if !l.isScalar(et) && builtinOwnByPtr(et) {
		// The value has gone into the channel's slot: the copy it was
		// sent from is wiped, as a moved place is (moveWiped), a plain
		// aggregate of secrets's too (#1725).
		l.moveWipe(slot, l.layoutOf(et).size)
	}
}

// recvExpr is <-ch: an Option of the element.
func (l *llGen) recvExpr(x *ast.UnaryExpr) llVal {
	ch := l.expr(x.X, nil)
	optT := l.g.subst(l.g.typeOf(x))
	l.rtBridge("dxb_rt_chan_recv", "int64_t dxb_rt_chan_recv(void *c, void *out) { return dx_chan_recv(c, out); }", "declare i64 @dxb_rt_chan_recv(ptr, ptr)")
	if _, niche := l.g.optNiche(optT); niche {
		slot := l.allocaFor(optT, "recv")
		ok := l.tmp()
		l.emit("%s = call i64 @dxb_rt_chan_recv(ptr %s, ptr %s)", ok, ch.v, slot)
		got := l.tmp()
		l.emit("%s = load ptr, ptr %s", got, slot)
		isOk := l.tmp()
		l.emit("%s = icmp ne i64 %s, 0", isOk, ok)
		r := l.tmp()
		l.emit("%s = select i1 %s, ptr %s, ptr null", r, isOk, got)
		p := l.allocaFor(optT, "recvopt")
		l.emit("store ptr %s, ptr %s", r, p)
		return llVal{t: optT, v: r, tmp: l.newTemp(optT, p)}
	}
	lo := l.layoutOf(optT)
	p := l.allocaFor(optT, "recv")
	payload := l.gep(p, lo.unionOff+lo.variants["Some"][0].off)
	ok := l.tmp()
	l.emit("%s = call i64 @dxb_rt_chan_recv(ptr %s, ptr %s)", ok, ch.v, payload)
	isOk := l.tmp()
	l.emit("%s = icmp ne i64 %s, 0", isOk, ok)
	tag := l.tmp()
	l.emit("%s = select i1 %s, i32 %d, i32 %d", tag, isOk, l.g.optTag("Some"), l.g.optTag("None"))
	l.storeTagV(optT, tag, p)
	tmp := l.newTemp(optT, p)
	if wipesLentCopy(optT) && !l.fn.handler {
		// The Option the runtime wrote the element into: wiped where
		// the statement ends, after its drop when it is not consumed
		// (dropTemps), unless a let adopts it as its variable, which is
		// wiped where its scope ends (#1725).
		tmp.wipe = lo.size
		if !tmp.live {
			l.fn.temps = append(l.fn.temps, tmp)
		}
	}
	return llVal{t: optT, v: p, tmp: tmp}
}

func (l *llGen) selectStmt(s *ast.SelectStmt) {
	hasDefault := false
	var cases []*ast.SelectCase
	for _, cs := range s.Cases {
		if cs.Default {
			hasDefault = true
			continue
		}
		cases = append(cases, cs)
	}
	// dx_sel_case: c, dir, elem and ok, each in a word of a pointer's
	// width.
	pw := l.ptrBytes()
	sc := 4 * pw
	l.rtBridge("dxb_rt_select", fmt.Sprintf("_Static_assert(sizeof(dx_sel_case) == %d && offsetof(dx_sel_case, dir) == %d && offsetof(dx_sel_case, elem) == %d && offsetof(dx_sel_case, ok) == %d, \"llvm layout: dx_sel_case\");\nint64_t dxb_rt_select(void *cases, int64_t n, int64_t has_default) { return dx_select(cases, (int)n, has_default != 0); }", sc, pw, 2*pw, 3*pw), "declare i64 @dxb_rt_select(ptr, i64, i64)")
	n := len(cases)
	if n == 0 {
		n = 1
	}
	tbl := l.alloca(fmt.Sprintf("[%d x i8]", sc*int64(n)), 8, "sel")
	l.memzero2(tbl, sc*int64(n))
	slots := make([]string, len(cases))
	for i, cs := range cases {
		entry := l.gep(tbl, sc*int64(i))
		if cs.Send != nil {
			ch := l.expr(cs.Send.Chan, nil)
			ct := types.Underlying(l.typeOf(cs.Send.Chan)).(*types.Chan)
			et := l.g.subst(ct.Elem)
			slot := l.allocaFor(et, "sv")
			if !l.isScalar(et) && wipesLentCopy(et) {
				// What it offered: wiped where the select's scope ends.
				l.scopeAdd(&llVar{t: et, ptr: slot, wipe: true})
			}
			v := l.expr(cs.Send.Value, et)
			l.storeValue(et, slot, v, cs.Send.Value)
			if fn := l.g.shareFn(et); fn != "" {
				l.emit("call void @%s(ptr %s)", l.shareBridge(et, fn), slot)
			}
			l.emit("store ptr %s, ptr %s", ch.v, entry)
			l.emit("store i32 1, ptr %s", l.gep(entry, l.ptrBytes()))
			l.emit("store ptr %s, ptr %s", slot, l.gep(entry, 2*l.ptrBytes()))
			slots[i] = slot
		} else {
			ch := l.expr(cs.Recv, nil)
			ct := types.Underlying(l.typeOf(cs.Recv)).(*types.Chan)
			et := l.g.subst(ct.Elem)
			slot := l.allocaFor(et, "rv")
			if !l.isScalar(et) && wipesLentCopy(et) {
				// The slot the runtime writes what it received into:
				// wiped where the select's scope ends (#1725).
				l.scopeAdd(&llVar{t: et, ptr: slot, wipe: true})
			}
			l.emit("store ptr %s, ptr %s", ch.v, entry)
			l.emit("store i32 0, ptr %s", l.gep(entry, l.ptrBytes()))
			l.emit("store ptr %s, ptr %s", slot, l.gep(entry, 2*l.ptrBytes()))
			slots[i] = slot
		}
	}
	chosen := l.tmp()
	hd := "0"
	if hasDefault {
		hd = "1"
	}
	l.emit("%s = call i64 @dxb_rt_select(ptr %s, i64 %d, i64 %s)", chosen, tbl, len(cases), hd)
	// The channels the cases made, <-task.done() say, live through the
	// select, and are dropped once it has chosen.
	l.flushTemps()
	// A value offered by a send case that was not the one taken went
	// nowhere: it was moved into its slot, so it is dropped from there.
	for i, cs := range cases {
		if cs.Send == nil {
			continue
		}
		et := l.g.subst(types.Underlying(l.typeOf(cs.Send.Chan)).(*types.Chan).Elem)
		if isTrivial(et) || l.dropBridge(et) == "" {
			continue
		}
		taken := l.tmp()
		l.emit("%s = icmp eq i64 %s, %d", taken, chosen, i)
		unsent, next := l.label("unsent"), l.label("sent")
		l.emit("br i1 %s, label %%%s, label %%%s", taken, next, unsent)
		l.block(unsent)
		l.dropUnbound(et, slots[i], true)
		l.emit("br label %%%s", next)
		l.block(next)
	}
	done := l.label("endselect")
	var labels []string
	for i := range cases {
		labels = append(labels, l.label(fmt.Sprintf("case%d_", i)))
	}
	dflt := done
	if hasDefault {
		dflt = l.label("seldefault")
	}
	var sw strings.Builder
	for i, lb := range labels {
		fmt.Fprintf(&sw, " i64 %d, label %%%s", i, lb)
	}
	l.emit("switch i64 %s, label %%%s [%s ]", chosen, dflt, sw.String())
	for i, cs := range cases {
		l.block(labels[i])
		l.pushScope()
		if cs.Send == nil {
			ct := types.Underlying(l.typeOf(cs.Recv)).(*types.Chan)
			et := l.g.subst(ct.Elem)
			okB := l.tmp()
			l.emit("%s = load i8, ptr %s", okB, l.gep(tbl, sc*int64(i)+3*l.ptrBytes()))
			isOk := l.tmp()
			l.emit("%s = icmp ne i8 %s, 0", isOk, okB)
			if cs.Bind != nil {
				optT := l.g.optionType.Instantiate([]types.Type{et})
				if _, niche := l.g.optNiche(optT); niche {
					o := l.allocaFor(optT, "o")
					got := l.tmp()
					l.emit("%s = load ptr, ptr %s", got, slots[i])
					r := l.tmp()
					l.emit("%s = select i1 %s, ptr %s, ptr null", r, isOk, got)
					l.emit("store ptr %s, ptr %s", r, o)
					l.bindPattern(cs.Bind, optT, o, true)
				} else {
					olo := l.layoutOf(optT)
					o := l.allocaFor(optT, "o")
					tag := l.tmp()
					l.emit("%s = select i1 %s, i32 %d, i32 %d", tag, isOk, l.g.optTag("Some"), l.g.optTag("None"))
					l.storeTagV(optT, tag, o)
					l.memcpy(l.gep(o, olo.unionOff+olo.variants["Some"][0].off), slots[i], et)
					if wipesLentCopy(optT) {
						// The Option built of the slot: wiped where the
						// arm ends (#1725).
						l.scopeAdd(&llVar{t: optT, ptr: o, wipe: true})
					}
					l.bindPattern(cs.Bind, optT, o, true)
				}
			} else if fn := l.dropBridge(et); fn != "" {
				dr, nd := l.label("seldrop"), l.label("selnodrop")
				l.emit("br i1 %s, label %%%s, label %%%s", isOk, dr, nd)
				l.block(dr)
				l.emit("call void @%s(ptr %s)", fn, slots[i])
				l.emit("br label %%%s", nd)
				l.block(nd)
			}
		}
		l.stmts(cs.Body)
		if !l.fn.term {
			l.popScope()
			l.emit("br label %%%s", done)
		} else {
			l.fn.scopes = l.fn.scopes[:len(l.fn.scopes)-1]
		}
	}
	if hasDefault {
		l.block(dflt)
		for _, cs := range s.Cases {
			if cs.Default {
				l.blockStmt(&ast.Block{Stmts: cs.Body})
			}
		}
		if !l.fn.term {
			l.emit("br label %%%s", done)
		}
	}
	l.block(done)
}

func (l *llGen) memzero2(ptr string, size int64) {
	l.declare("llvm.memset", "declare void @llvm.memset.p0.i64(ptr, i8, i64, i1)")
	l.emit("call void @llvm.memset.p0.i64(ptr align 8 %s, i8 0, i64 %d, i1 false)", ptr, size)
}

// ---------------------------------------------------------------------------
// Iterator loops

// adoptTemps hands the live temporaries of the statement so far to the
// innermost scope, which drops them when it ends, however it ends.
func (l *llGen) adoptTemps() {
	for _, t := range l.fn.temps {
		if !t.live || t.adopted || t.cond != "" {
			continue
		}
		held := &llVar{t: t.t, ptr: t.ptr, owned: true, live: l.alloca("i8", 1, "iterarg.live")}
		l.emit("store i8 1, ptr %s", held.live)
		l.scopeAdd(held)
		t.live = false
		t.adopted = true
	}
}

// forIter iterates a collection. What the loop borrows through a ref
// mut handle is held in a scope around it, from where the collection
// is located to where the loop ends, whichever way it ends.
// forCopy is the collection a for loop walks, at base: a copy of it,
// a temporary of the loop's statement, when the body changes it
// (checker.Info.ForCopies), as the C backend's forCopy.
func (l *llGen) forCopy(s *ast.ForStmt, base string) string {
	if !l.g.info.ForCopies[s] {
		return base
	}
	l.noteOwn(s, "for", "copied", l.typeOf(s.Iter))
	t := l.typeOf(s.Iter)
	out := l.allocaFor(t, "forcopy")
	l.emit("call void @%s(ptr %s, ptr %s)", l.copyBridge(t), out, base)
	l.newTemp(t, out)
	return out
}

func (l *llGen) forIter(s *ast.ForStmt, ii *checker.IterInfo) {
	l.pushScope()
	l.xlBinding(s)
	l.forIter0(s, ii)
	if l.fn.term {
		l.fn.scopes = l.fn.scopes[:len(l.fn.scopes)-1]
		return
	}
	l.popScope()
}

func (l *llGen) forIter0(s *ast.ForStmt, ii *checker.IterInfo) {
	elem := l.g.subst(ii.Elem)
	switch ii.Kind {
	case checker.IterSlice, checker.IterArray, checker.IterList:
		// A temporary that is iterated, the list a call returned, is
		// read on every turn and must be dropped by a return from the
		// body too: it belongs to a scope around the loop.
		l.pushScope()
		base := l.forCopy(s, l.exprBase(s.Iter))
		l.adoptTemps()
		it := l.typeOf(s.Iter)
		var items, length string
		switch ii.Kind {
		case checker.IterArray:
			items = base
			length = strconv.FormatInt(int64(types.Underlying(it).(*types.Array).Len), 10)
		case checker.IterSlice:
			items = l.tmp()
			l.emit("%s = load ptr, ptr %s", items, base)
			length = l.tmp()
			l.emit("%s = load i64, ptr %s", length, l.gep(base, l.lenOff()))
		case checker.IterList:
			items = l.tmp()
			l.emit("%s = load ptr, ptr %s", items, base)
			length = l.tmp()
			l.emit("%s = load i64, ptr %s", length, l.gep(base, l.lenOff()))
		}
		el := l.layoutOf(elem)
		iv := l.allocaPlain("i64", 8, "i")
		l.emit("store i64 0, ptr %s", iv)
		head, body, next, done := l.label("for"), l.label("forbody"), l.label("fornext"), l.label("endfor")
		l.emit("br label %%%s", head)
		l.block(head)
		cur := l.tmp()
		l.emit("%s = load i64, ptr %s", cur, iv)
		c := l.tmp()
		l.emit("%s = icmp ult i64 %s, %s", c, cur, length)
		l.emit("br i1 %s, label %%%s, label %%%s", c, body, done)
		l.block(body)
		l.pushScope()
		at := l.tmp()
		l.emit("%s = getelementptr inbounds [%d x i8], ptr %s, i64 %s", at, el.size, items, cur)
		if ii.Kind == checker.IterArray && l.g.sharedGlobal(s.Iter) != nil {
			// An array of a package-level let mut: each element is read
			// a word at a time into a slot of its own, as the C
			// backend's loop reads it (SPEC §11.18, #2328).
			size, chunk := l.sharedLayout(elem)
			slot := l.allocaFor(elem, "gel")
			l.sharedCopy(slot, at, size, chunk, true)
			at = slot
		}
		if ii.Enumerated {
			// for (i, x) in enumerate(xs): the index, from a slot of
			// its own so that the body never reaches the counter, then
			// the element.
			tp := s.Pattern.(*ast.TuplePat)
			ix := l.allocaPlain("i64", 8, "enum.i")
			l.emit("store i64 %s, ptr %s", cur, ix)
			l.bindPattern(tp.Elems[0], types.Typ[types.Int], ix, false)
			l.bindPattern(tp.Elems[1], elem, at, false)
		} else {
			l.bindPattern(s.Pattern, elem, at, false)
		}
		l.fn.loops = append(l.fn.loops, llLoop{brk: done, cont: next, depth: len(l.fn.scopes) - 1, label: s.Label, temps: len(l.fn.outer)})
		l.stmts(s.Body.Stmts)
		l.fn.loops = l.fn.loops[:len(l.fn.loops)-1]
		if !l.fn.term {
			l.popScope()
			l.emit("br label %%%s", next)
		} else {
			l.fn.scopes = l.fn.scopes[:len(l.fn.scopes)-1]
		}
		l.block(next)
		again := l.tmp()
		l.emit("%s = load i64, ptr %s", again, iv)
		inc := l.tmp()
		l.emit("%s = add i64 %s, 1", inc, again)
		l.emit("store i64 %s, ptr %s", inc, iv)
		l.backEdge(s, head)
		l.block(done)
		l.popScope()
	case checker.IterMap, checker.IterSet:
		l.forTable(s, ii, elem)
	case checker.IterChan:
		ch := l.expr(s.Iter, nil)
		l.rtBridge("dxb_rt_chan_recv", "int64_t dxb_rt_chan_recv(void *c, void *out) { return dx_chan_recv(c, out); }", "declare i64 @dxb_rt_chan_recv(ptr, ptr)")
		head, body, done := l.label("forchan"), l.label("chanbody"), l.label("endforchan")
		l.emit("br label %%%s", head)
		l.block(head)
		slot := l.allocaFor(elem, "v")
		ok := l.tmp()
		l.emit("%s = call i64 @dxb_rt_chan_recv(ptr %s, ptr %s)", ok, ch.v, slot)
		c := l.tmp()
		l.emit("%s = icmp ne i64 %s, 0", c, ok)
		l.emit("br i1 %s, label %%%s, label %%%s", c, body, done)
		l.block(body)
		l.pushScope()
		l.bindPattern(s.Pattern, elem, slot, true)
		l.fn.loops = append(l.fn.loops, llLoop{brk: done, cont: head, depth: len(l.fn.scopes) - 1, label: s.Label, temps: len(l.fn.outer)})
		l.stmts(s.Body.Stmts)
		l.fn.loops = l.fn.loops[:len(l.fn.loops)-1]
		if !l.fn.term {
			l.popScope()
			l.emit("br label %%%s", head)
		} else {
			l.fn.scopes = l.fn.scopes[:len(l.fn.scopes)-1]
		}
		l.block(done)
	case checker.IterNext:
		itT := l.typeOf(s.Iter)
		var itPtr string
		l.pushScope()
		if id, ok := unparen(s.Iter).(*ast.Ident); ok {
			itPtr = l.place(id)
		} else {
			v := l.expr(s.Iter, nil)
			if l.isScalar(itT) {
				// A handle the loop now owns, as its sibling below owns
				// an aggregate: taken from its temporary, which the first
				// turn's flush would otherwise drop under the loop. In a
				// slot of the frame, which the panic handler drops it
				// from (scalarResult's reason): a plain alloca is not
				// there.
				_, a := l.scalarLayout(itT)
				itPtr = l.alloca(l.mem(itT), a, "it")
				v = l.consume(v, s.Iter)
				l.store(itT, itPtr, v.v)
			} else {
				itPtr = l.allocaFor(itT, "it")
				v = l.consume(v, s.Iter)
				l.memcpy(itPtr, v.v, itT)
			}
			lv := &llVar{t: itT, ptr: itPtr, owned: !isTrivial(itT)}
			if lv.owned {
				lv.live = l.alloca("i8", 1, "it.live")
				l.emit("store i8 1, ptr %s", lv.live)
			}
			l.scopeAdd(lv)
			// What the iterator was built from, a temporary string for
			// one, is read on every turn: it belongs to the loop's
			// scope, not to the statement that the first turn ends.
			l.adoptTemps()
		}
		nextInst := l.g.methodInstance(itT, "next", ii.NextFn, nil)
		optT := l.g.subst(ii.NextSig.Result)
		head, body, done := l.label("fornext"), l.label("nextbody"), l.label("endfornext")
		l.emit("br label %%%s", head)
		l.block(head)
		// next's receiver: the iterator's own storage, or, for a ref
		// mut T iterated, the T behind the handle, held exclusively for
		// the call as a mut method call through a handle holds it.
		recv := llVal{t: itT, v: itPtr, place: true}
		held := ""
		if ii.Derefs > 0 {
			hv := l.load(itT, itPtr)
			base, elem := l.derefPtr(hv, itT)
			recv = llVal{t: elem, v: base, place: true}
			if isMutRef(itT) {
				l.emit("call void @%s(ptr %s, i32 0)", l.xlBridgeN("begin"), hv)
				held = hv
			}
		}
		o := l.callWithVals(ii.NextFn, nextInst, []llVal{recv}, nil)
		if held != "" {
			l.emit("call void @%s(ptr %s, i32 0)", l.xlBridgeN("end"), held)
		}
		var isSome, payload string
		if pt, niche := l.g.optNiche(optT); niche {
			isSome = l.tmp()
			l.emit("%s = icmp ne ptr %s, null", isSome, o.v)
			payload = l.allocaFor(pt, "elem")
			l.emit("store ptr %s, ptr %s", o.v, payload)
		} else {
			olo := l.layoutOf(optT)
			tag := l.tmp()
			l.emit("%s = load i32, ptr %s", tag, o.v)
			isSome = l.tmp()
			l.emit("%s = icmp eq i32 %s, %d", isSome, tag, l.g.optTag("Some"))
			payload = l.gep(o.v, olo.unionOff+olo.variants["Some"][0].off)
		}
		if o.tmp != nil {
			o.tmp.live = false // the binding takes the payload
			o.tmp.adopted = true
		}
		l.flushTemps()
		l.emit("br i1 %s, label %%%s, label %%%s", isSome, body, done)
		l.block(body)
		l.pushScope()
		l.bindPattern(s.Pattern, elem, payload, !ii.Borrowed)
		l.fn.loops = append(l.fn.loops, llLoop{brk: done, cont: head, depth: len(l.fn.scopes) - 1, label: s.Label, temps: len(l.fn.outer)})
		l.stmts(s.Body.Stmts)
		l.fn.loops = l.fn.loops[:len(l.fn.loops)-1]
		if !l.fn.term {
			l.popScope()
			l.emit("br label %%%s", head)
		} else {
			l.fn.scopes = l.fn.scopes[:len(l.fn.scopes)-1]
		}
		l.block(done)
		l.popScope()
	default:
		l.errorf("%s: the llvm backend does not support this loop yet", s.At)
	}
}

// ---------------------------------------------------------------------------
// Tuples and slices

func (l *llGen) tupleLit(x *ast.TupleLit, want types.Type) llVal {
	t := l.g.subst(l.g.typeOf(x))
	if want != nil {
		if _, ok := types.Underlying(want).(*types.Tuple); ok {
			t = want
		}
	}
	tt := types.Underlying(t).(*types.Tuple)
	lo := l.layoutOf(t)
	p := l.allocaFor(t, "tup")
	if l.g.info.Borrowed[x] || l.g.info.TupleViews[x] {
		l.noteOwn(x, "tuple", "view", l.g.typeOf(x))
		// A match subject made of borrows: the bits of each element,
		// which stays where it is and is dropped by its owner. One the
		// checker copies, read through a shared T, is laid down so and
		// then copied (subject's value copy), the copy owned (#2013).
		for i, e := range x.Elems {
			et := l.g.subst(tt.Elems[i])
			v := l.coerceTo(l.expr(e, et), et, e)
			if l.isScalar(et) {
				l.store(et, l.gep(p, lo.fields[i].off), l.coerce(v, et).v)
			} else {
				l.memcpy(l.gep(p, lo.fields[i].off), v.v, et)
			}
		}
		return llVal{t: t, v: p}
	}
	leaves, mark := laterLeaves(x.Elems), len(l.fn.holds)
	for i, e := range x.Elems {
		et := l.g.subst(tt.Elems[i])
		v := l.expr(e, et)
		l.holdingStore(leaves[i], et, l.gep(p, lo.fields[i].off), v, e)
	}
	l.releaseHolds(mark)
	return llVal{t: t, v: p, tmp: l.newTemp(t, p)}
}

// sliceExpr is x[lo..hi]: a slice of a list, array or slice, or a
// substring.
func (l *llGen) sliceExpr(x *ast.IndexExpr, r *ast.RangeExpr) llVal {
	xt := l.typeOf(x.X)
	base := l.exprBase(x.X)
	sizeT := types.Typ[types.Size]
	var items, length string
	var elem types.Type
	isString := false
	switch u := types.Underlying(xt).(type) {
	case *types.Array:
		items, length, elem = base, strconv.FormatInt(int64(u.Len), 10), u.Elem
	case *types.Slice:
		items = l.tmp()
		l.emit("%s = load ptr, ptr %s", items, base)
		length = l.tmp()
		l.emit("%s = load i64, ptr %s", length, l.gep(base, l.lenOff()))
		elem = u.Elem
	case *types.Basic:
		isString = true
		length = l.tmp()
		l.emit("%s = load i64, ptr %s", length, l.gep(base, l.lenOff()+8))
	case *types.Opaque:
		if n, ok := xt.(*types.Named); ok && n.Obj.Name() == "List" {
			if l.fn.placing > 0 && l.fn.reading == 0 && l.storagePath(x.X) && l.g.changeable(x.X) && !l.g.hoistedKey(l.fn.uniq, x.X) {
				// A view to write through: the buffer is made the
				// list's own first.
				l.listMut(xt, base)
			}
			items = l.tmp()
			l.emit("%s = load ptr, ptr %s", items, base)
			length = l.tmp()
			l.emit("%s = load i64, ptr %s", length, l.gep(base, l.lenOff()))
			elem = l.g.subst(n.Args[0])
		}
	}
	if !isString && elem == nil {
		l.errorf("%s: the llvm backend cannot slice %s yet", x.At, xt)
		return llVal{t: types.Typ[types.Invalid], v: "undef"}
	}
	lo := "0"
	if r.Lo != nil {
		lo = l.coerce(l.expr(r.Lo, sizeT), sizeT).v
	}
	hi := length
	if r.Hi != nil {
		hi = l.coerce(l.expr(r.Hi, sizeT), sizeT).v
		if r.Inclusive {
			// xs[a..=b] ends after b: the addition traps where there is
			// no size after b, as the C backend's does, and never wraps
			// to an empty slice.
			hi = l.binary(token.ADD, llVal{t: sizeT, v: hi}, llVal{t: sizeT, v: "1"}, sizeT, r.At).v
		}
	}
	bad1 := l.tmp()
	l.emit("%s = icmp ugt i64 %s, %s", bad1, lo, hi)
	bad2 := l.tmp()
	l.emit("%s = icmp ugt i64 %s, %s", bad2, hi, length)
	bad := l.tmp()
	l.emit("%s = or i1 %s, %s", bad, bad1, bad2)
	l.check(bad, "slice bounds out of range"+releaseHint)
	n := l.tmp()
	l.emit("%s = sub i64 %s, %s", n, hi, lo)
	rt := l.g.subst(l.g.typeOf(x))
	p := l.allocaFor(rt, "slice")
	if isString {
		// A substring shares the buffer: same buf, offset moved, length cut.
		buf := l.tmp()
		l.emit("%s = load ptr, ptr %s", buf, base)
		off := l.tmp()
		l.emit("%s = load i64, ptr %s", off, l.gep(base, l.lenOff()))
		noff := l.tmp()
		l.emit("%s = add i64 %s, %s", noff, off, lo)
		l.emit("store ptr %s, ptr %s", buf, p)
		l.emit("store i64 %s, ptr %s", noff, l.gep(p, l.lenOff()))
		l.emit("store i64 %s, ptr %s", n, l.gep(p, l.lenOff()+8))
		return llVal{t: rt, v: p, place: true}
	}
	el := l.layoutOf(elem)
	start := l.tmp()
	l.emit("%s = getelementptr inbounds [%d x i8], ptr %s, i64 %s", start, el.size, items, lo)
	l.emit("store ptr %s, ptr %s", start, p)
	l.emit("store i64 %s, ptr %s", n, l.gep(p, l.lenOff()))
	return llVal{t: rt, v: p, place: true}
}

// ---------------------------------------------------------------------------
// Formatting through methods

// pushFormatted formats a value with a format or message method, or an
// interface's message, into the string builder.
func (l *llGen) pushFormatted(sb string, v llVal) bool {
	n, ok := v.t.(*types.Named)
	if !ok {
		return false
	}
	l.rtBridge("dxb_rt_push_str", "void dxb_rt_push_str(dx_sb *sb, const dx_string *s) { dx_sb_push_str(sb, *s); }", "declare void @dxb_rt_push_str(ptr, ptr)")
	l.rtBridge("dxb_rt_str_drop", "void dxb_rt_str_drop(const dx_string *s) { dx_str_drop(*s); }", "declare void @dxb_rt_str_drop(ptr)")
	st := types.Typ[types.String]
	if it, isIface := n.Underlying().(*types.Interface); isIface {
		if it.Lookup("message") == nil && it.Lookup("format") == nil {
			return false
		}
		m := "message"
		if it.Lookup("message") == nil {
			m = "format"
		}
		key := "msg:" + l.g.typeKey(n) + ":" + m
		name, ok := l.bridges[key]
		if !ok {
			l.bridgeN++
			name = fmt.Sprintf("dxb_msg%d", l.bridgeN)
			l.bridges[key] = name
			fmt.Fprintf(&l.g.funcs, "void %s(dx_string *out, %s const *v) { *out = v->vt->%s(v->box); }\n", name, l.g.cType(n), fieldC(m))
			l.declare(name, fmt.Sprintf("declare void @%s(ptr, ptr)", name))
		}
		out := l.allocaFor(st, "msg")
		l.emit("call void @%s(ptr %s, ptr %s)", name, out, v.v)
		l.emit("call void @dxb_rt_push_str(ptr %s, ptr %s)", sb, out)
		l.emit("call void @dxb_rt_str_drop(ptr %s)", out)
		return true
	}
	for _, name := range []string{"format", "message"} {
		if f := n.Method(name); f != nil {
			inst := l.g.methodInstance(n, name, f, nil)
			recv := llVal{t: n, v: v.v, place: true}
			r := l.callWithVals(f, inst, []llVal{recv}, nil)
			l.emit("call void @dxb_rt_push_str(ptr %s, ptr %s)", sb, r.v)
			if r.tmp != nil {
				r.tmp.live = false
			}
			l.emit("call void @dxb_rt_str_drop(ptr %s)", r.v)
			return true
		}
	}
	return false
}

// withStmt is `with a = x { }`: owned bindings dropped at the block's end.
func (l *llGen) withStmt(s *ast.WithStmt) {
	l.pushScope()
	for _, b := range s.Bindings {
		v := l.g.info.Defs[b]
		if v == nil {
			continue
		}
		want := l.g.subst(v.Type)
		val := l.expr(b.Value, want)
		l.bindLet(nil, v, want, val, b.Value)
	}
	l.stmts(s.Body.Stmts)
	if l.fn.term {
		l.fn.scopes = l.fn.scopes[:len(l.fn.scopes)-1]
	} else {
		l.popScope()
	}
}

// ifValue runs an if whose branches produce a value into res.
func (l *llGen) ifValue(s *ast.IfStmt, rt types.Type, res string) {
	if s.Let != nil {
		l.ifLetValue(s, rt, res)
		return
	}
	// The condition's temporaries end with the condition. Those of the
	// expression this if is an operand of, an argument evaluated before
	// it, live to the end of their statement (SPEC §2.9).
	l.pushTemps()
	c := l.cond(s.Cond)
	l.flushTemps()
	l.popTemps()
	then, els, done := l.label("vthen"), l.label("velse"), l.label("vendif")
	l.emit("br i1 %s, label %%%s, label %%%s", c, then, els)
	l.block(then)
	l.blockValue(s.Then, rt, res)
	if !l.fn.term {
		l.emit("br label %%%s", done)
	}
	l.block(els)
	switch el := s.Else.(type) {
	case *ast.Block:
		l.blockValue(el, rt, res)
	case *ast.IfStmt:
		l.coverStmt(el)
		l.ifValue(el, rt, res)
	}
	if !l.fn.term {
		l.emit("br label %%%s", done)
	}
	l.block(done)
}

// eqBridge wraps the equality helper of a type: 1 when equal.
func (l *llGen) eqBridge(t types.Type) string {
	fn := l.g.eqFn(t)
	name := "dxb_eq_" + fn
	if _, ok := l.bridges["eq:"+fn]; ok {
		return name
	}
	l.bridges["eq:"+fn] = name
	ct := l.g.cType(t)
	fmt.Fprintf(&l.g.funcs, "int64_t %s(%s const *a, %s const *b) { return %s(a, b); }\n", name, ct, ct, fn)
	l.declare(name, fmt.Sprintf("declare i64 @%s(ptr, ptr)", name))
	return name
}

// resultVal wraps a call's aggregate result: an owned temporary, or a
// bitwise copy of a borrow that must never be dropped.
// callResult is the result of a call of sig, checked as ci says, in
// out: owned or lent as sig says, unless the call was checked against a
// bound whose method gives it owned and this instance's returns a part
// of an argument with no count, by its body (#608 step 11, part 2b-ii),
// when it is copied here and is the caller's.
//
// It sees an aggregate result only, the one returned through out. A
// scalar one that lies, a handle such as a chan, comes back through
// scalarResult as a borrow, and the consumer that takes it owned copies
// it as it copies any borrow (#1380's review: a chan through a bound
// and through an interface, clean under ASan and LeakSanitizer on both
// backends).
func (l *llGen) callResult(x ast.Node, ci *checker.CallInfo, sig *types.Signature, rt types.Type, out string) llVal {
	if ci != nil && l.g.liesOwned(ci.Sig, sig) {
		// Unreachable today: a call through a bound is made in a generic
		// instance, which an LLVM build compiles through a C bridge, and
		// the C backend's copy is the one taken (own.go, asm's review).
		l.noteOwn(x, "result-lies", "copied", rt)
		cp := l.allocaFor(rt, "lcopy")
		l.emit("call void @%s(ptr %s, ptr %s)", l.copyBridge(rt), cp, out)
		return llVal{t: rt, v: cp, tmp: l.newTemp(rt, cp)}
	}
	return l.resultVal(rt, out, sig.ResultBorrow)
}

func (l *llGen) resultVal(rt types.Type, out string, borrowed bool) llVal {
	if borrowed {
		l.wipeLentCopy(out, rt)
		return llVal{t: rt, v: out, place: true}
	}
	tmp := l.newTemp(rt, out)
	if isTrivial(rt) && wipesLentCopy(rt) && !l.fn.handler {
		// A result that holds a secret and has nothing to drop, a
		// struct with a @secret field or an array of secrets: its slot
		// is wiped where the statement ends, once its value has gone
		// where it was going, unless a let adopts the slot as its
		// variable, which is wiped where its scope ends (#1624).
		tmp.wipe, tmp.result = l.layoutOf(rt).size, true
		l.fn.temps = append(l.fn.temps, tmp)
	}
	return llVal{t: rt, v: out, tmp: tmp}
}

// resultSlot is where a call x of sig writes its aggregate result: the
// function's own retOut when x is the value it returns (outFor) and
// the result is the same type, owned and as the call was checked, or a
// fresh alloca. The first is no temporary of the statement's: given
// says so (#1624).
func (l *llGen) resultSlot(x *ast.CallExpr, ci *checker.CallInfo, sig *types.Signature, rt types.Type) (string, bool) {
	if l.fn.outFor == nil || l.fn.outFor != ast.Expr(x) {
		return l.allocaFor(rt, "ret"), false
	}
	l.fn.outFor = nil
	if sig.ResultBorrow || (ci != nil && l.g.liesOwned(ci.Sig, sig)) || !types.Identical(l.g.subst(rt), l.g.subst(l.fn.retT)) {
		return l.allocaFor(rt, "ret"), false
	}
	return l.fn.retOut, true
}

// llCapsHoldSecret is capsHoldSecret over the LLVM backend's captures.
func llCapsHoldSecret(caps []llCapture) bool {
	for _, c := range caps {
		if !c.ref && types.StoresSecret(c.t) {
			return true
		}
	}
	return false
}

// wipeLentCopy wipes, where the innermost scope ends, memory of the
// function's own that holds a copy of a borrowed value with a secret in
// it (wipesLentCopy), which nothing drops (#1623): the Option a
// List's or a Map's get builds of the element it lends, and the result
// of an or over it. The scope's end comes after every use: a binding a
// match or an if let makes reads the copy where it lies until its
// scope ends.
func (l *llGen) wipeLentCopy(ptr string, t types.Type) {
	if !wipesLentCopy(t) || l.fn.handler {
		return
	}
	l.scopeAdd(&llVar{t: t, ptr: ptr, wipe: true})
}
