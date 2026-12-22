package cgen

// The LLVM backend, stage 3: handles. A ref or shared handle is
// a pointer to a counted box the C unit defines (dx_hdr, the cycle
// descriptor when the value can take part in a cycle, then the value);
// the IR reaches the value at an offset the C unit asserts. Reading,
// matching, calling and assigning through a handle follow the C
// backend: a borrow through a ref mut counts itself in the header's
// exclusivity field for its scope, a modification needs it to be zero.
// C function pointers are called through a bridge that reaches the C
// wrapper of the pointer type, and a function used as one is reached
// through a constant the C unit exports.

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// ---------------------------------------------------------------------------
// Boxes

// boxValOff returns the offset of the value inside the box holding an
// elem, and has the C unit check it.
func (l *llGen) boxValOff(elem types.Type) int64 {
	key := "boxoff:" + l.g.typeKey(elem)
	if s, ok := l.bridges[key]; ok {
		n, _ := strconv.ParseInt(s, 10, 64)
		return n
	}
	// dx_hdr: a count of a pointer's width and two u16, then the
	// descriptor's pointer of a cycle candidate (dx_box_desc).
	hdr := l.hdrSize()
	if l.g.canCycle(elem) {
		hdr += l.ptrBytes()
	}
	off := roundUp(hdr, l.memberAlign(elem))
	box := l.g.boxName(elem)
	l.bridges[key] = strconv.FormatInt(off, 10)
	fmt.Fprintf(&l.g.funcs, "_Static_assert(offsetof(%s, val) == %d, \"llvm layout: %s.val\");\n", box, off, box)
	return off
}

// hdrSize is sizeof(dx_hdr): a dx_count, a pointer's width, then the
// two u16 of flags and xl, aligned as the count: 16 bytes on a 64-bit
// target, 8 on a 32-bit one.
func (l *llGen) hdrSize() int64 { return roundUp(l.ptrBytes()+4, l.ptrBytes()) }

// derefPtr returns the address of the value behind a handle or raw
// pointer value h of type t, and the value's type.
func (l *llGen) derefPtr(h string, t types.Type) (string, types.Type) {
	switch x := t.(type) {
	case *types.Ref:
		elem := l.g.subst(x.Elem)
		return l.gep(h, l.boxValOff(elem)), elem
	case *types.Ptr:
		return h, l.g.subst(x.Elem)
	}
	l.errorf("internal: %s is not a handle", t)
	return h, t
}

// isMutRef reports whether t is a ref mut.
func isMutRef(t types.Type) bool {
	r, ok := t.(*types.Ref)
	return ok && r.Mut
}

// handleField returns the address and type of the field x selects
// through a handle or raw pointer. On the way to a place that is
// changed, a ref mut checks its borrows; a read checks nothing.
func (l *llGen) handleField(x *ast.SelectorExpr, sel *checker.Selection, write bool) (string, types.Type) {
	hv := l.expr(x.X, nil)
	l.xlHold(x, hv.v)
	if _, held := l.g.info.XlBorrow[x].(checker.XlOp); held && (write || l.fn.placing > 0) && l.fn.reading == 0 {
		// Passed by & and counted for the call, which checks the box
		// when it takes it (xlExclBegin).
	} else if (write || l.fn.placing > 0) && l.fn.reading == 0 && isMutRef(hv.t) {
		// The box may hold the borrows the checker counted, no other.
		l.emit("call void @%s(ptr %s, i32 %d)", l.xlBridgeN("check"), hv.v, l.g.info.XlHeld[x])
	}
	base, elem := l.derefPtr(hv.v, hv.t)
	if write {
		p, ft := l.fieldPtrW(elem, base, selFieldC(x, sel.Field))
		return p, l.g.subst(ft)
	}
	p, ft := l.fieldPtr(elem, base, selFieldC(x, sel.Field))
	return p, l.g.subst(ft)
}

// boxNewBridge returns the C function allocating a box around a value
// of elem copied from memory.
func (l *llGen) boxNewBridge(elem types.Type) string {
	key := "boxnew:" + l.g.typeKey(elem)
	if name, ok := l.bridges[key]; ok {
		return name
	}
	l.bridgeN++
	name := fmt.Sprintf("dxb_boxnew%d", l.bridgeN)
	l.bridges[key] = name
	box := l.g.boxName(elem)
	desc := ""
	if l.g.canCycle(elem) {
		desc = fmt.Sprintf(" b->desc = &%s;", l.g.boxDesc(elem))
	}
	fmt.Fprintf(&l.g.funcs, "void *%s(%s const *v) { %s *b = (%s *)dx_box_new(sizeof *b);%s b->val = *v; return b; }\n",
		name, l.g.cType(elem), box, box, desc)
	l.declare(name, fmt.Sprintf("declare ptr @%s(ptr)", name))
	return name
}

// refExpr is `ref x` or `ref mut x`: x moves into a new box.
func (l *llGen) refExpr(x *ast.RefExpr) llVal {
	rt := l.g.subst(l.g.typeOf(x))
	r, ok := rt.(*types.Ref)
	if !ok {
		l.errorf("%s: internal: ref of %s", x.At, rt)
		return llVal{t: types.Typ[types.Invalid], v: "undef"}
	}
	elem := l.g.subst(r.Elem)
	v := l.coerceTo(l.expr(x.X, elem), elem, x.X)
	v = l.consume(v, x.X)
	var src string
	if l.isScalar(elem) {
		src = l.allocaFor(elem, "boxv")
		l.store(elem, src, l.coerce(v, elem).v)
	} else {
		src = v.v
	}
	h := l.tmp()
	l.emit("%s = call ptr @%s(ptr %s)", h, l.boxNewBridge(elem), src)
	slot := l.allocaFor(rt, "ref")
	l.emit("store ptr %s, ptr %s", h, slot)
	return llVal{t: rt, v: h, tmp: l.newTemp(rt, slot)}
}

// ---------------------------------------------------------------------------
// Exclusivity through ref mut handles (SPEC §2.9)

// xlBridge returns the bridge to one of the inline exclusivity
// operations: begin, end, borrow, release or check.
func (l *llGen) xlBridge(op string) string {
	name := "dxb_rt_xl_" + op
	return l.rtBridge(name, fmt.Sprintf("void %s(void *h) { dx_xl_%s(h); }", name, op), fmt.Sprintf("declare void @%s(ptr)", name))
}

// xlCount counts a borrow in the box behind the handle h, or releases
// one, in line: what dx_xl_borrow and dx_xl_release do, where a call
// to a bridge would cost more than the count. A box held exclusively,
// or one whose count is full, traps.
func (l *llGen) xlCount(h string, up bool) {
	xl := l.ptrBytes() + 2
	l.rtBridge("dx_xl_panic", fmt.Sprintf("_Static_assert(offsetof(dx_hdr, xl) == %d && sizeof(((dx_hdr *)0)->xl) == 2 && DX_XL_EXCL == 0x8000u, \"llvm layout: dx_hdr.xl\");", xl), "declare void @dx_xl_panic() noreturn")
	p := l.gep(h, xl)
	x, y := l.tmp(), l.tmp()
	l.emit("%s = load i16, ptr %s, align 2", x, p)
	if !up {
		l.emit("%s = sub i16 %s, 1", y, x)
		l.emit("store i16 %s, ptr %s, align 2", y, p)
		return
	}
	bad := l.tmp()
	l.emit("%s = icmp ugt i16 %s, 32766", bad, x)
	trap, ok := l.label("xltrap"), l.label("xlok")
	l.emit("br i1 %s, label %%%s, label %%%s", bad, trap, ok)
	l.block(trap)
	l.emit("call void @dx_xl_panic()")
	l.emit("unreachable")
	l.block(ok)
	l.emit("%s = add i16 %s, 1", y, x)
	l.emit("store i16 %s, ptr %s, align 2", y, p)
}

// xlBridgeN is the bridge to begin, end or check with the number of
// borrows the box may hold.
func (l *llGen) xlBridgeN(op string) string {
	name := "dxb_rt_xl_" + op + "_n"
	return l.rtBridge(name, fmt.Sprintf("void %s(void *h, unsigned n) { dx_xl_%s_n(h, n); }", name, op), fmt.Sprintf("declare void @%s(ptr, i32)", name))
}

// xlHold counts a borrow in the box behind the handle h when the
// checker found that the read at node is kept as a borrow
// (Info.XlBorrow), until the scope of the binding that keeps it ends;
// the release is a cleanup of that scope.
func (l *llGen) xlHold(node ast.Expr, h string) {
	b := l.g.info.XlBorrow[node]
	if b == nil {
		return
	}
	if op, ok := b.(checker.XlOp); ok {
		l.xlHoldTemp(op, node, h)
		return
	}
	sc := l.fn.xlScope[b]
	if sc == nil {
		sc = l.fn.scopes[len(l.fn.scopes)-1]
	}
	slot := l.alloca("ptr", 8, "xl")
	l.emit("store ptr %s, ptr %s", h, slot)
	live := l.alloca("i8", 1, "xl.live")
	l.xlCount(h, true)
	l.emit("store i8 1, ptr %s", live)
	l.addCleanup(sc, llCleanup{xl: slot, xlLive: live})
}

// llXlTemp is a borrow counted for one operation: the slot holding the
// handle, the flag that says the count is up, and, for a place passed
// by &, the number of borrows the call expects when it takes the box
// exclusively, with the handler's flag for that hold (xlGuard).
type llXlTemp struct {
	slot, live string
	excl       bool
	n          int
	exLive     string
}

// xlHoldTemp counts a borrow that lasts until the operation op has been
// evaluated (xlFinish). Its slot and flag are the frame's, and the
// release is the panic handler's too: a panic in a later operand, or in
// the call, left the borrow counted otherwise, which kept the object
// from every collection after it and refused every change to it, in the
// panic's own cleanups and on a host that goes on after it (#2118).
func (l *llGen) xlHoldTemp(op checker.XlOp, node ast.Expr, h string) {
	sc := l.fn.xlScope[op]
	if sc == nil {
		sc = l.fn.scopes[len(l.fn.scopes)-1]
	}
	slot := l.alloca("ptr", 8, "xlt")
	live := l.alloca("i8", 1, "xlt.live")
	l.emit("store ptr %s, ptr %s", h, slot)
	l.xlCount(h, true)
	l.emit("store i8 1, ptr %s", live)
	c := llCleanup{xl: slot, xlLive: live}
	sc.items = append(sc.items, c)
	if !l.fn.handler {
		l.fn.all = append(l.fn.all, c)
	}
	if l.fn.xlTemps == nil {
		l.fn.xlTemps = map[checker.XlOp][]llXlTemp{}
	}
	l.fn.xlTemps[op] = append(l.fn.xlTemps[op], llXlTemp{slot: slot, live: live, excl: l.g.info.XlExcl[node], n: l.g.info.XlHeld[node]})
}

// xlExclBegin holds exclusively, for the call x about to be made, the
// boxes of the places it passes by & that were counted where they were
// located. Every argument has been evaluated by now.
func (l *llGen) xlExclBegin(x ast.Expr) {
	if l.fn.term {
		return
	}
	temps := l.fn.xlTemps[checker.XlOp{Expr: x}]
	for i := range temps {
		if t := &temps[i]; t.excl {
			h := l.tmp()
			l.emit("%s = load ptr, ptr %s", h, t.slot)
			l.emit("call void @%s(ptr %s, i32 %d)", l.xlBridgeN("begin"), h, t.n)
			t.exLive = l.xlGuardFlag(t.slot, t.n)
		}
	}
}

// xlGuard notes, for the panic handler, the exclusive hold just taken
// of the box behind the handle h, which gives back its count of
// borrows n where it ends: the handler gives it back if a panic comes
// in between, as it releases a counted borrow (#2118; the C backend's
// xlGuard). Before, a panic in the call left the box held for good.
// It returns the flag to clear where the hold ends, "" in the handler.
// Taken after the begin, which refuses a box another handle holds.
func (l *llGen) xlGuard(h string, n int) string {
	if l.fn.handler {
		return ""
	}
	slot := l.alloca("ptr", 8, "xlg")
	l.emit("store ptr %s, ptr %s", h, slot)
	return l.xlGuardFlag(slot, n)
}

// xlGuardFlag is xlGuard for a handle already in a frame slot.
func (l *llGen) xlGuardFlag(slot string, n int) string {
	if l.fn.handler {
		return ""
	}
	live := l.alloca("i8", 1, "xlg.live")
	l.emit("store i8 1, ptr %s", live)
	l.fn.all = append(l.fn.all, llCleanup{xl: slot, xlLive: live, xlExcl: true, xlN: n})
	return live
}

// noteXlGuard is xlGuard for a call's hold that its end finds by the
// handle (callWithVals' xlEnd).
func (l *llGen) noteXlGuard(h string, n int) {
	live := l.xlGuard(h, n)
	if live == "" {
		return
	}
	if l.fn.xlGuards == nil {
		l.fn.xlGuards = map[string]string{}
	}
	l.fn.xlGuards[h] = live
}

// xlUnguard is the end of a hold xlGuard noted: its flag cleared.
func (l *llGen) xlUnguard(live string) {
	if live != "" && !l.fn.term {
		l.emit("store i8 0, ptr %s", live)
	}
}

// restoreXl runs the handler's part of an exclusive hold (xlGuard):
// the box's count of borrows given back if the hold was still taken.
func (l *llGen) restoreXl(c llCleanup) {
	flag := l.tmp()
	l.emit("%s = load i8, ptr %s", flag, c.xlLive)
	on := l.tmp()
	l.emit("%s = icmp ne i8 %s, 0", on, flag)
	run, done := l.label("xlback"), l.label("xlgiven")
	l.emit("br i1 %s, label %%%s, label %%%s", on, run, done)
	l.block(run)
	l.emit("store i8 0, ptr %s", c.xlLive)
	h := l.tmp()
	l.emit("%s = load ptr, ptr %s", h, c.xl)
	l.emit("call void @%s(ptr %s, i32 %d)", l.xlBridgeN("end"), h, c.xlN)
	l.emit("br label %%%s", done)
	l.block(done)
}

// xlFinish releases the borrows counted for the operation op, now that
// it has been evaluated.
func (l *llGen) xlFinish(op checker.XlOp) {
	held := l.fn.xlTemps[op]
	if len(held) == 0 {
		return
	}
	delete(l.fn.xlTemps, op)
	if l.fn.term {
		return
	}
	for i := len(held) - 1; i >= 0; i-- {
		if t := held[i]; t.excl {
			h := l.tmp()
			l.emit("%s = load ptr, ptr %s", h, t.slot)
			l.emit("call void @%s(ptr %s, i32 %d)", l.xlBridgeN("end"), h, t.n)
			l.xlUnguard(t.exLive)
		}
	}
	for i := len(held) - 1; i >= 0; i-- {
		l.releaseXl(llCleanup{xl: held[i].slot, xlLive: held[i].live})
	}
}

// xlBinding notes the scope in which the binding b, a let, a for or
// the subject of a match, keeps its borrows.
func (l *llGen) xlBinding(b any) {
	if l.fn.xlScope == nil {
		l.fn.xlScope = map[any]*llScope{}
	}
	l.fn.xlScope[b] = l.fn.scopes[len(l.fn.scopes)-1]
}

// releaseXl runs the cleanup of a counted borrow.
func (l *llGen) releaseXl(c llCleanup) {
	flag := l.tmp()
	l.emit("%s = load i8, ptr %s", flag, c.xlLive)
	on := l.tmp()
	l.emit("%s = icmp ne i8 %s, 0", on, flag)
	run, done := l.label("xlrel"), l.label("xlreleased")
	l.emit("br i1 %s, label %%%s, label %%%s", on, run, done)
	l.block(run)
	h := l.tmp()
	l.emit("%s = load ptr, ptr %s", h, c.xl)
	l.xlCount(h, false)
	l.emit("store i8 0, ptr %s", c.xlLive)
	l.emit("br label %%%s", done)
	l.block(done)
}

// handleSubject evaluates a match subject that is a handle to an enum:
// the patterns apply to the object behind it, which a ref mut keeps
// borrowed for the scope of the match.
func (l *llGen) handleSubject(e ast.Expr) (ptr string, t types.Type) {
	hv := l.expr(e, nil)
	l.xlHold(e, hv.v)
	return l.derefPtr(hv.v, hv.t)
}

// handleRecv evaluates the receiver of a method called through a
// handle: the argument the method takes, and the ref mut handle held
// exclusively for the call when the receiver is mut.
func (l *llGen) handleRecv(recv *types.Param, e ast.Expr, call *ast.CallExpr) (arg, xl string) {
	hv := l.expr(e, nil)
	base, elem := l.derefPtr(hv.v, hv.t)
	switch recv.Mode {
	case ast.Mut:
		if isMutRef(hv.t) {
			l.emit("call void @%s(ptr %s, i32 %d)", l.xlBridgeN("begin"), hv.v, l.g.info.XlHeld[call])
			xl = hv.v
			l.noteXlGuard(hv.v, l.g.info.XlHeld[call])
		}
		return "ptr " + base, xl
	case ast.Own:
		l.errorf("%s: the llvm backend cannot move a value out of a handle", call.At)
		return "ptr " + base, ""
	}
	// A result that borrows from the object may be kept.
	l.xlHold(call, hv.v)
	if l.isScalar(elem) {
		return l.scalar(elem) + " " + l.load(elem, base), ""
	}
	return "ptr " + base, ""
}

// ---------------------------------------------------------------------------
// Options over handles: a nullable pointer

// orNiche is `x or fallback` over an Option of a handle.
func (l *llGen) orNiche(x *ast.OrExpr, xv llVal, inner types.Type) llVal {
	owned := !l.g.info.Borrowed[x.X] && !isTrivial(xv.t)
	if !isTrivial(inner) {
		l.noteOwn(x, "or", ownedOrLent(owned), inner)
	}
	if owned {
		xv = l.consume(xv, x.X)
	}
	fb := l.fallbackFlag(owned)
	res := l.allocaFor(inner, "or")
	isSome := l.tmp()
	l.emit("%s = icmp ne ptr %s, null", isSome, xv.v)
	some, els, done := l.label("some"), l.label("none"), l.label("endor")
	mark, made := l.fn.body.Len(), len(l.fn.temps)
	l.emit("br i1 %s, label %%%s, label %%%s", isSome, some, els)
	l.block(some)
	l.emit("store ptr %s, ptr %s", xv.v, res)
	l.emit("br label %%%s", done)
	l.block(els)
	fv := l.neverSafe(x.Fallback, inner)
	if !l.fn.term {
		if owned {
			fv = l.consume(fv, x.Fallback)
		} else if fv.tmp != nil {
			l.condTemp(fv.tmp, fb)
		}
		l.pathTemps(mark, made)
		l.store(inner, res, l.coerce(fv, inner).v)
		l.emit("br label %%%s", done)
	}
	l.block(done)
	out := llVal{t: inner, v: l.load(inner, res)}
	if owned {
		out.tmp = l.newTemp(inner, res)
	} else {
		out.place = true
	}
	return out
}

// fallbackFlag returns the flag of a fallback temporary when the result
// of an or is a borrow: zero on every path until the fallback is built.
func (l *llGen) fallbackFlag(owned bool) string {
	if owned {
		return ""
	}
	fb := l.alloca("i8", 1, "fb")
	l.emit("store i8 0, ptr %s", fb)
	return fb
}

// pathTemps makes the temporaries a path built, those of the list from
// made on, drop only when that path was taken: an or's fallback, which
// builds a string for a parameter that only reads it, leaves it to the
// end of the statement, which the other path reaches too. Each gets a
// flag of its own, cleared at mark, before the paths part, and set
// here. The flag is a fresh slot, since a slot given back since mark
// may have been holding something there.
func (l *llGen) pathTemps(mark, made int) {
	if made > len(l.fn.temps) {
		return
	}
	var clear strings.Builder
	for _, t := range l.fn.temps[made:] {
		if !t.live {
			continue
		}
		flag := l.freshFlag("path")
		fmt.Fprintf(&clear, "\tstore i8 0, ptr %s\n", flag)
		if t.cond == "" {
			l.emit("store i8 1, ptr %s", flag)
		} else {
			was := l.tmp()
			l.emit("%s = load i8, ptr %s", was, t.cond)
			l.emit("store i8 %s, ptr %s", was, flag)
			l.recycle(t.cond)
		}
		t.cond = flag
	}
	if clear.Len() == 0 {
		return
	}
	text := l.fn.body.String()
	l.fn.body.Reset()
	l.fn.body.WriteString(text[:mark])
	l.fn.body.WriteString(clear.String())
	l.fn.body.WriteString(text[mark:])
}

// freshFlag reserves a flag in a slot nothing has used before.
func (l *llGen) freshFlag(what string) string {
	const key = "i8/1"
	var free []string
	if l.fn.pool != nil {
		free, l.fn.pool[key] = l.fn.pool[key], nil
	}
	flag := l.alloca("i8", 1, what)
	if free != nil {
		l.fn.pool[key] = free
	}
	return flag
}

// condTemp makes a temporary built on one path only drop on that path:
// its flag is set where it was built.
func (l *llGen) condTemp(t *llTemp, flag string) {
	if t.cond != "" || flag == "" {
		return
	}
	t.cond = flag
	l.emit("store i8 1, ptr %s", flag)
}

// variadicCall calls a variadic C function: a bridge of this call's
// shape carries the fixed and the extra arguments to the thread's
// stack, each extra with the C type of its value.
func (l *llGen) variadicCall(x *ast.CallExpr, ci *checker.CallInfo, inst *fnInst, fixed []string) llVal {
	sig := inst.sig
	l.bridgeN++
	name := fmt.Sprintf("dxb_var%d", l.bridgeN)
	// The callee leads the struct, as in every carrier of a foreign
	// call: the simulator names the call by it (dx_foreign_call).
	fields, cInits := []string{" void *fp;"}, []string{"(void *)" + inst.name}
	var pass, cParams, irParams []string
	for i, p := range sig.Params {
		ct := l.g.cType(p.Type)
		fields = append(fields, fmt.Sprintf(" %s a%d;", ct, i))
		pass = append(pass, toCABI(p.Type, fmt.Sprintf("a->a%d", i)))
		cT, irT := l.bridgeScalar(p.Type)
		cParams = append(cParams, fmt.Sprintf("%s a%d", cT, i))
		irParams = append(irParams, irT)
		cInits = append(cInits, l.fromBridge(p.Type, fmt.Sprintf("a%d", i)))
	}
	extra := fixed
	for i, e := range ci.Extra {
		et := l.g.subst(l.typeOf(e))
		if b := basicOf(et); b != nil && b.IsUntyped() {
			et = types.Default(b)
		}
		v := l.coerce(l.expr(e, et), et)
		if !l.isScalar(et) {
			l.errorf("%s: the llvm backend cannot pass %s to a variadic C function", e.Pos(), et)
			continue
		}
		ct := l.g.cType(et)
		fields = append(fields, fmt.Sprintf(" %s v%d;", ct, i))
		pass = append(pass, fmt.Sprintf("a->v%d", i))
		cT, irT := l.bridgeScalar(et)
		cParams = append(cParams, fmt.Sprintf("%s v%d", cT, i))
		irParams = append(irParams, irT)
		cInits = append(cInits, fmt.Sprintf("(%s)v%d", ct, i))
		extra = append(extra, irT+" "+l.widen(v, irT))
	}
	rt := sig.Result
	hasResult := rt != nil && !isUnit(rt)
	aggregateResult := hasResult && !l.isScalar(rt)
	assign, result, cRet, irRet := "", "", "void", "void"
	if hasResult {
		fields = append(fields, fmt.Sprintf(" %s r;", l.g.cType(rt)))
		assign = "a->r = "
		if aggregateResult {
			result = " *out = a.r;"
		} else {
			cRet, irRet = l.bridgeScalar(rt)
			result = fmt.Sprintf(" return (%s)a.r;", cRet)
		}
	}
	fmt.Fprintf(&l.g.funcs, "struct %s_args {%s };\n", name, strings.Join(fields, ""))
	call := fmt.Sprintf("%s(%s)", inst.name, joinComma(pass))
	if hasResult {
		call = fromCABI(rt, call)
	}
	// Reuse the foreign boundary's thunk and carrier cleanup. In particular,
	// a secret aggregate result must leave no copy in the bridge's frame.
	l.g.funcs.WriteString(l.g.thunkC(name, name+"_args", assign+call, rt, true))
	carried := []types.Type{rt}
	for _, p := range sig.Params {
		carried = append(carried, p.Type)
	}
	for _, e := range ci.Extra {
		carried = append(carried, l.g.subst(l.typeOf(e)))
	}
	if wipe := l.g.boundaryWipes("a", nil, carried); wipe != "" {
		if hasResult && !aggregateResult {
			result = fmt.Sprintf(" %s r = %s;%s return r;", cRet, l.toBridge(rt, cRet, "a.r"), wipe)
		} else {
			result += wipe
		}
	}
	declParams := irParams
	if aggregateResult {
		cParams = append([]string{l.g.cType(rt) + " *out"}, cParams...)
		declParams = append([]string{"ptr"}, irParams...)
	}
	fmt.Fprintf(&l.g.funcs, "%s %s(%s) { struct %s_args a = { %s }; dx_foreign_call(%s_thunk, &a);%s }\n", cRet, name, joinComma(cParams), name, joinComma(cInits), name, result)
	l.declare(name, fmt.Sprintf("declare %s @%s(%s)", irRet, name, joinComma(declParams)))
	var args []string
	for i, a := range fixed {
		ty, v := splitArg(a)
		if ty != irParams[i] {
			w := l.tmp()
			if ty == "i1" {
				l.emit("%s = zext i1 %s to i64", w, v)
			} else if irParams[i] == "double" {
				l.emit("%s = fpext float %s to double", w, v)
			} else if b := basicOf(l.g.subst(sig.Params[i].Type)); b != nil && isSignedKind(b) {
				l.emit("%s = sext %s %s to i64", w, ty, v)
			} else {
				l.emit("%s = zext %s %s to i64", w, ty, v)
			}
			v = w
		}
		args = append(args, irParams[i]+" "+v)
	}
	args = append(args, extra[len(fixed):]...)
	if aggregateResult {
		out, given := l.resultSlot(x, ci, sig, rt)
		l.emit("call void @%s(%s)", name, joinComma(append([]string{"ptr " + out}, args...)))
		if given {
			return llVal{t: rt, v: out}
		}
		return l.callResult(x, ci, sig, rt, out)
	}
	if !hasResult {
		l.emit("call void @%s(%s)", name, joinComma(args))
		return llVal{t: types.Unit, v: "undef"}
	}
	r := l.tmp()
	l.emit("%s = call %s @%s(%s)", r, irRet, name, joinComma(args))
	return l.scalarResult(rt, l.narrow(r, irRet, rt).v, inst.sig.ResultBorrow)
}

// emitReturn returns the value held at ptr, dropping everything first.
func (l *llGen) emitReturn(ptr string, rt types.Type) {
	if l.isScalar(rt) {
		v := llVal{t: rt, v: l.load(rt, ptr)}
		w := l.widen(v, l.fn.retIR)
		l.dropTemps()
		l.dropPending(0)
		l.dropAllScopes(0)
		l.ret(fmt.Sprintf("ret %s %s", l.fn.retIR, w))
		return
	}
	l.dropTemps()
	l.dropPending(0)
	l.dropAllScopes(0)
	l.memcpy(l.fn.retOut, ptr, rt)
	l.ret("ret void")
}

// tryNiche is postfix ? over an Option of a handle.
func (l *llGen) tryNiche(x *ast.TryExpr, xv llVal, xt *types.Named) llVal {
	inner := l.g.subst(xt.Args[0])
	rt, ok := l.fn.retT.(*types.Named)
	if !ok {
		l.errorf("%s: ? in a function that returns %s", x.At, l.fn.retT)
		return llVal{t: types.Typ[types.Invalid], v: "undef"}
	}
	moved := !l.g.info.Borrowed[x.X] && !isTrivial(xv.t)
	if in := l.g.subst(xt.Args[0]); !isTrivial(in) {
		l.noteOwn(x, "try", ownedOrLent(moved), in)
	}
	if moved {
		xv = l.consume(xv, x.X)
	}
	bad := l.tmp()
	l.emit("%s = icmp eq ptr %s, null", bad, xv.v)
	fail, okb := l.label("tryfail"), l.label("tryok")
	l.emit("br i1 %s, label %%%s, label %%%s", bad, fail, okb)
	l.block(fail)
	rv := l.allocaFor(rt, "trynone")
	if _, rniche := l.g.optNiche(rt); rniche {
		l.emit("store ptr null, ptr %s", rv)
	} else {
		l.storeTag(rt, l.g.optTag("None"), rv)
	}
	l.emitReturn(rv, rt)
	l.block(okb)
	if types.IsRecordNiche(inner) {
		// The payload is a struct of one pointer, held in memory: a
		// slot holding the pointer is it (#1687).
		slot := l.allocaFor(inner, "got")
		l.emit("store ptr %s, ptr %s", xv.v, slot)
		if !moved {
			return llVal{t: inner, v: slot, place: true}
		}
		return llVal{t: inner, v: slot, tmp: l.newTemp(inner, slot)}
	}
	if !moved {
		return llVal{t: inner, v: xv.v, place: true}
	}
	slot := l.allocaFor(inner, "got")
	l.emit("store ptr %s, ptr %s", xv.v, slot)
	return llVal{t: inner, v: xv.v, tmp: l.newTemp(inner, slot)}
}

// ---------------------------------------------------------------------------
// if let as a value

func (l *llGen) ifLetValue(s *ast.IfStmt, rt types.Type, res string) {
	l.pushScope()
	// The subject's temporaries live as long as the bindings may borrow
	// from them, the whole if; those of the expression around it are
	// not this if's to drop (SPEC §2.9).
	l.pushTemps()
	subj, owned, st := l.subject(s.Cond, s.Own)
	c := l.patternCond(s.Let, st, subj)
	l.keepTemps()
	l.popTemps()
	then, els, done := l.label("viflet"), l.label("vifnot"), l.label("vendiflet")
	if c == "" {
		l.emit("br label %%%s", then)
	} else {
		l.emit("br i1 %s, label %%%s, label %%%s", c, then, els)
	}
	l.block(then)
	l.pushScope()
	l.bindPattern(s.Let, st, subj, owned)
	l.blockValue(s.Then, rt, res)
	if !l.fn.term {
		l.popScope()
		l.emit("br label %%%s", done)
	} else {
		l.fn.scopes = l.fn.scopes[:len(l.fn.scopes)-1]
	}
	l.block(els)
	l.dropUnbound(st, subj, owned)
	switch el := s.Else.(type) {
	case *ast.Block:
		l.blockValue(el, rt, res)
	case *ast.IfStmt:
		l.pushScope()
		l.coverStmt(el)
		l.ifValue(el, rt, res)
		if l.fn.term {
			l.fn.scopes = l.fn.scopes[:len(l.fn.scopes)-1]
		} else {
			l.popScope()
		}
	}
	if !l.fn.term {
		l.emit("br label %%%s", done)
	}
	l.block(done)
	l.popScope()
}

// ---------------------------------------------------------------------------
// C function pointers

// funcRefValue is a function name used as a C function pointer: the
// C unit exports its address (a callback trampoline for a function
// written here, the symbol itself for an extern one).
func (l *llGen) funcRefValue(x ast.Expr, f *types.Func) llVal {
	if sig, ok := types.Underlying(l.g.subst(l.g.typeOf(x))).(*types.Signature); ok && sig.Extern == "" && f.Extern == "" {
		// A closure value with no environment over the C thunk of the
		// function (plainThunk), which the IR names directly.
		thunk := l.g.plainThunk(l.g.instance(f, nil), f, sig, false)
		l.declare(thunk, fmt.Sprintf("declare void @%s()", thunk))
		p := l.allocaFor(sig, "closure")
		l.emit("store ptr null, ptr %s", p)
		l.emit("store ptr @%s, ptr %s", thunk, l.gep(p, l.ptrBytes()))
		l.emit("store ptr null, ptr %s", l.gep(p, 2*l.ptrBytes()))
		return llVal{t: sig, v: p, tmp: l.newTemp(sig, p)}
	}
	// The value is the C pointer, whatever signature the name has.
	var t types.Type = &types.Signature{Extern: "c"}
	if sig, ok := types.Underlying(l.g.subst(l.g.typeOf(x))).(*types.Signature); ok {
		cp := *sig
		cp.Extern = "c"
		t = &cp
	}
	key := "fref:" + l.g.funcRef(x, f)
	name, ok := l.bridges[key]
	if !ok {
		l.bridgeN++
		name = fmt.Sprintf("dxb_fref%d", l.bridgeN)
		l.bridges[key] = name
		fmt.Fprintf(&l.g.funcs, "void *const %s = (void *)%s;\n", name, l.g.funcRef(x, f))
		l.declare(name, fmt.Sprintf("@%s = external constant ptr", name))
	}
	p := l.tmp()
	l.emit("%s = load ptr, ptr @%s", p, name)
	return llVal{t: t, v: p}
}

// callExtern calls a C function pointer value through the wrapper of
// its pointer type, which runs it on the thread's stack.
func (l *llGen) callExtern(x *ast.CallExpr, ci *checker.CallInfo, fv llVal, sig *types.Signature) llVal {
	key := "callfp:" + l.g.typeKey(sig)
	name, ok := l.bridges[key]
	hasAgg := sig.Result != nil && !isUnit(sig.Result) && !l.isScalar(sig.Result)
	irRet := "void"
	if sig.Result != nil && !isUnit(sig.Result) && l.isScalar(sig.Result) {
		_, irRet = l.bridgeScalar(sig.Result)
	}
	if !ok {
		l.bridgeN++
		name = fmt.Sprintf("dxb_callfp%d", l.bridgeN)
		l.bridges[key] = name
		st := l.g.ensureType(sig)
		var cParams, cArgs, irParams []string
		if hasAgg {
			cParams = append(cParams, fmt.Sprintf("%s *out", l.g.cType(sig.Result)))
			irParams = append(irParams, "ptr")
		}
		cParams = append(cParams, "void *fp")
		irParams = append(irParams, "ptr")
		for i, p := range sig.Params {
			pn := fmt.Sprintf("a%d", i)
			ct := l.g.cType(p.Type)
			if !l.isScalar(p.Type) {
				cParams = append(cParams, fmt.Sprintf("%s const *%s", ct, pn))
				cArgs = append(cArgs, "*"+pn)
				irParams = append(irParams, "ptr")
				continue
			}
			cT, irT := l.bridgeScalar(p.Type)
			cParams = append(cParams, fmt.Sprintf("%s %s", cT, pn))
			cArgs = append(cArgs, l.fromBridge(p.Type, pn))
			irParams = append(irParams, irT)
		}
		call := fmt.Sprintf("%s_call((%s_fp)fp%s)", st, st, prefixComma(cArgs))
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
		fmt.Fprintf(&l.g.funcs, "%s %s(%s) { %s }\n", cRet, name, joinComma(cParams), body)
		l.declare(name, fmt.Sprintf("declare %s @%s(%s)", irRet, name, joinComma(irParams)))
	}
	var args []string
	var out string
	if hasAgg {
		out = l.allocaFor(sig.Result, "fpret")
		args = append(args, "ptr "+out)
	}
	args = append(args, "ptr "+fv.v)
	for i, p := range sig.Params {
		pt := l.g.subst(p.Type)
		v := l.coerce(l.expr(ci.Args[i], pt), pt)
		if !l.isScalar(pt) {
			args = append(args, "ptr "+v.v)
			continue
		}
		_, irT := l.bridgeScalar(pt)
		args = append(args, irT+" "+l.widen(v, irT))
	}
	switch {
	case hasAgg:
		l.emit("call void @%s(%s)", name, joinComma(args))
		return llVal{t: sig.Result, v: out, tmp: l.newTemp(sig.Result, out)}
	case irRet != "void":
		r := l.tmp()
		l.emit("%s = call %s @%s(%s)", r, irRet, name, joinComma(args))
		return l.scalarResult(sig.Result, l.narrow(r, irRet, sig.Result).v, sig.ResultBorrow)
	}
	l.emit("call void @%s(%s)", name, joinComma(args))
	return llVal{t: types.Unit, v: "undef"}
}

// scalarResult is the value a call returns in a register: a handle or
// channel the caller owns is a temporary until something consumes it.
func (l *llGen) scalarResult(rt types.Type, v string, borrowed bool) llVal {
	if borrowed {
		return llVal{t: rt, v: v, place: true}
	}
	if isTrivial(rt) {
		return llVal{t: rt, v: v}
	}
	// An owned handle, or an Option of one: a slot of the frame, which
	// the panic handler drops it from when the statement or the scope
	// that keeps it is left by a panic. A plain alloca is not there.
	_, a := l.scalarLayout(rt)
	slot := l.alloca(l.mem(rt), a, "res")
	l.store(rt, slot, v)
	return llVal{t: rt, v: v, tmp: l.newTemp(rt, slot)}
}

func joinComma(parts []string) string {
	s := ""
	for i, p := range parts {
		if i > 0 {
			s += ", "
		}
		s += p
	}
	return s
}

// ---------------------------------------------------------------------------
// Cleanup on panic (SPEC §7.6)
//
// Every alloca of a function is a slot of one frame, whose first 24
// bytes are a dx_pad. A function with cleanups registers the pad on
// entry with a handler of its own, and unregisters it before every
// return. The handler is an IR function over the frame that runs every
// cleanup the function ever registered, innermost first, each guarded
// by its own flag, so only what is live at the panic runs: what a
// normal exit would run.

type llSlot struct {
	name string
	off  int64
	flag bool // an i8: a drop flag, a defer's or a borrow's
}

type llReload struct {
	name string // a pointer parameter, or the environment of a closure
	slot string // where the function saved it
}

type llDerived struct {
	name string // a pointer computed from base
	base string
	off  int64
	load bool // loaded from base+off rather than being that address
}

const llPadSize = 24

// newFn starts a function's state with the pad at the frame's start.
func (l *llGen) newFn(inst *fnInst, retT types.Type) *llFn {
	return &llFn{inst: inst, vars: map[*types.Var]*llVar{}, retT: retT, frameSize: llPadSize}
}

// irTypeSize is the size of an alloca's type.
func irTypeSize(ty string) int64 {
	if strings.HasPrefix(ty, "[") {
		n, _ := strconv.ParseInt(strings.TrimPrefix(strings.Fields(ty)[0], "["), 10, 64)
		return n
	}
	switch ty {
	case "i1", "i8":
		return 1
	case "i16":
		return 2
	case "i32", "float":
		return 4
	case "i128":
		return 16
	}
	return 8
}

// savePtr keeps a pointer the function received in a slot, so the
// handler can reach what it points at.
func (l *llGen) savePtr(name string) {
	if l.fn.handler {
		return
	}
	slot := l.alloca("ptr", 8, "save")
	l.emit("store ptr %s, ptr %s", name, slot)
	l.fn.reloads = append(l.fn.reloads, llReload{name: name, slot: slot})
}

// ret returns from the function, unregistering its pad first.
func (l *llGen) ret(text string) {
	if !l.fn.handler {
		l.emit("@POP@")
	}
	l.emit("%s", text)
}

// assemble writes the function: its frame, the pad when it has
// cleanups, and then its handler.
func (l *llGen) assemble(ret, name string, params []string, linkage string) {
	fn := l.fn
	body := fn.body.String()
	// A pad only when a panic would have something to run: an owned
	// value to drop, a defer, a borrow to release.
	hasPad := false
	for _, c := range fn.all {
		if fn.noPanic {
			break // nothing below it unwinds (nopanic.go)
		}
		if (c.v != nil && c.v.owned) || (c.defer_ != nil && !fn.inlineExits) || c.xl != "" {
			hasPad = true
		}
	}
	if hasPad {
		// dx_pad: fn, frame and prev, three pointers at the frame's
		// start (llPadSize holds them at any width).
		push := fmt.Sprintf("\tstore ptr @llu_%s, ptr %%frame\n\t%%pad.frame = getelementptr inbounds i8, ptr %%frame, i64 %d\n\tstore ptr %%frame, ptr %%pad.frame\n", name, l.ptrBytes())
		inline := l.padSlotAsm() != ""
		if inline {
			// The head inline, as the C backend's DX_PAD_PUSH: the slot
			// read afresh, then prev linked and the head set (#1399,
			// part C).
			push += l.padSlot("%pad.slot") + fmt.Sprintf("\t%%pad.prev = getelementptr inbounds i8, ptr %%frame, i64 %d\n\t%%pad.old = load ptr, ptr %%pad.slot\n\tstore ptr %%pad.old, ptr %%pad.prev\n\tstore ptr %%frame, ptr %%pad.slot\n", 2*l.ptrBytes())
		} else {
			l.declare("dx_pad_push", "declare void @dx_pad_push(ptr)")
			l.declare("dx_pad_pop", "declare void @dx_pad_pop()")
			push += "\tcall void @dx_pad_push(ptr %frame)\n"
		}
		// The handler reads every flag of the frame, set or not: a
		// panic before a local is initialised must find its flag clear.
		var clear strings.Builder
		for _, s := range fn.slots {
			if s.flag {
				fmt.Fprintf(&clear, "\tstore i8 0, ptr %s\n", s.name)
			}
		}
		push = clear.String() + push
		body = strings.Replace(body, "\t@PUSH@\n", push, 1)
		if inline {
			// Each pop reads the slot afresh too: the task may have
			// come back on another thread since the push.
			for i := 0; strings.Contains(body, "\t@POP@\n"); i++ {
				p := fmt.Sprintf("%%pop.%d", i)
				pop := l.padSlot(p+".slot") + fmt.Sprintf("\t%s.cur = load ptr, ptr %s.slot\n\t%s.at = getelementptr inbounds i8, ptr %s.cur, i64 %d\n\t%s.prev = load ptr, ptr %s.at\n\tstore ptr %s.prev, ptr %s.slot\n", p, p, p, p, 2*l.ptrBytes(), p, p, p, p)
				body = strings.Replace(body, "\t@POP@\n", pop, 1)
			}
		} else {
			body = strings.ReplaceAll(body, "\t@POP@\n", "\tcall void @dx_pad_pop()\n")
		}
	} else {
		body = strings.Replace(body, "\t@PUSH@\n", "", 1)
		body = strings.ReplaceAll(body, "\t@POP@\n", "")
	}
	size := fn.frameSize
	if size < llPadSize {
		size = llPadSize
	}
	if fn.leafNeed > 0 {
		// A leaf goes unchecked when the frame this backend gave it,
		// every aggregate local and temporary in memory, is within
		// the bound taken from its source, with the same factor of
		// two the C frames are held to. Otherwise it is checked: more
		// than the rule asks, never less.
		check := "\tbr label %start\n"
		if 2*int(size) > fn.leafNeed || hasPad {
			var sb strings.Builder
			emit := func(format string, args ...any) { fmt.Fprintf(&sb, "\t"+format+"\n", args...) }
			block := func(name string) { fmt.Fprintf(&sb, "%s:\n", name) }
			l.stackCheck("start", emit, block)
			check = sb.String()
		}
		body = strings.Replace(body, "\t@LEAF@\n", check, 1)
	}
	if l.g.debug {
		body = dbgPrologueInEntry(body)
	}
	if ret == "i1" {
		// The C ABI returns a bool as a byte that is 0 or 1, and a C
		// caller (gcc tests the whole of al) relies on it. Without
		// zeroext LLVM leaves bits 1 to 7 as they happen to be, which
		// clang 18 zeroed and clang 23 does not: every function here
		// may be called from the C unit.
		ret = "zeroext i1"
	}
	if (ret == "i8" || ret == "i16") && fn.retT != nil {
		// The same for a byte or a half word, which C's callers on x86
		// read extended to the register (clang relies on it), and for a
		// 16-bit float's bits, which a thunk returns as a uint16_t.
		if b := basicOf(fn.retT); b != nil && isSignedKind(b) && !b.IsHalf() {
			ret = "signext " + ret
		} else {
			ret = "zeroext " + ret
		}
	}
	fmt.Fprintf(&l.funcs, "define %s%s @%s(%s)%s {\nentry:\n\t%%frame = alloca [%d x i8], align 16\n%s%s}\n\n", linkage, ret, name, strings.Join(params, ", "), fn.attrs+l.dbgDefine(name), size, fn.entry.String(), body)
	if hasPad {
		l.emitHandler(fn, name)
	}
}

// padSlotAsm is the inline asm, as IR writes it, that gives the address
// of the running task's head of the stack of pads, dx_pads, on this
// thread: the thread pointer read afresh and the head's initial-exec
// offset added, in one asm that clobbers memory, so that nothing of it
// is kept across a call and a task that resumes on another thread
// reaches that thread's head (deox.h, DX_PADS_SLOT, the C backend's
// form; TestPadMigration). Only where the C backend inlines it too:
// Linux on x86-64 and aarch64, in a program; a library (c-archive,
// c-shared) may be dlopen'ed, with no initial-exec room to count on,
// and every other target keeps the calls, Android's among them. deox.h
// also keeps them for C compiled -fPIC without -fPIE, which is how a
// library's C is built; a program's IR is never built so, and a
// library's is the Library case. A build whose C asks for the calls
// (DX_PADS_CALLS, PadsCalls) has them in the IR too. "" for the calls.
func (l *llGen) padSlotAsm() string {
	t := l.g.info.Target
	if l.g.info.Library || l.g.info.PadsCalls || t.OS != "linux" {
		return ""
	}
	switch t.Arch {
	case "amd64":
		return `call ptr asm sideeffect "movq dx_pads@gottpoff(%rip), $0\0Aaddq %fs:0, $0", "=r,~{memory}"()`
	case "arm64":
		return `call { ptr, i64 } asm sideeffect "mrs $0, tpidr_el0\0Aadrp $1, :gottprel:dx_pads\0Aldr $1, [$1, #:gottprel_lo12:dx_pads]\0Aadd $0, $0, $1", "=&r,=&r,~{memory}"()`
	}
	return ""
}

// padSlot writes the instructions that set the SSA value name to the
// address of this thread's head of the stack of pads (padSlotAsm).
func (l *llGen) padSlot(name string) string {
	asm := l.padSlotAsm()
	if strings.HasPrefix(asm, "call ptr") {
		return fmt.Sprintf("\t%s = %s\n", name, asm)
	}
	return fmt.Sprintf("\t%s.tls = %s\n\t%s = extractvalue { ptr, i64 } %s.tls, 0\n", name, asm, name, name)
}

// startRef is a branch's or a phi's reference to the block start.
var startRef = regexp.MustCompile(`%start(\s|,|\]|$)`)

// dbgPrologueInEntry moves, in a debug build, the stack check after the
// end of the prologue (dbgEndPrologue), so that the end is in the
// entry block. LLVM puts the prologue_end mark that lldb stops at on
// the first instruction of the entry block with a line, and else right
// after the frame is set up, before the parameters are where their
// descriptions say (clang 21; gdb and older clangs looked further).
// The check still runs before the first statement; the parameters'
// stores before it fall inside its margin, as the spills LLVM makes at
// -O0 already do. The body is left as it is when the end is not in the
// block start, or the check's allocas would leave the entry block.
func dbgPrologueInEntry(body string) string {
	lines := strings.Split(body, "\n")
	start, mark := -1, -1
	for i, ln := range lines {
		if start < 0 && ln == "start:" {
			start = i
			continue
		}
		if start >= 0 && strings.HasPrefix(ln, "\tstore volatile i8 0, ptr %dbg.at") {
			mark = i
			break
		}
		if start >= 0 && ln != "" && !strings.HasPrefix(ln, "\t") {
			return body // another block begins before the end
		}
	}
	if start < 0 || mark < 0 {
		return body
	}
	var allocas, check []string
	for _, ln := range lines[:start] {
		if strings.Contains(ln, " = alloca ") {
			allocas = append(allocas, ln)
			continue
		}
		check = append(check, startRef.ReplaceAllString(ln, "%start.after$1"))
	}
	out := append([]string{}, allocas...)
	out = append(out, lines[start+1:mark+1]...)
	out = append(out, check...)
	out = append(out, "start.after:")
	for _, ln := range lines[mark+1:] {
		out = append(out, startRef.ReplaceAllString(ln, "%start.after$1"))
	}
	return strings.Join(out, "\n")
}

// emitHandler writes the panic handler of a function: the slots of its
// frame under their names, the pointers it saved, then every cleanup in
// reverse order of registration.
func (l *llGen) emitHandler(fn *llFn, name string) {
	h := &llFn{inst: fn.inst, vars: fn.vars, n: fn.n, handler: true}
	saved := l.fn
	l.fn = h
	for _, s := range fn.slots {
		fmt.Fprintf(&h.entry, "\t%s = getelementptr inbounds i8, ptr %%frame, i64 %d\n", s.name, s.off)
	}
	for _, r := range fn.reloads {
		fmt.Fprintf(&h.entry, "\t%s = load ptr, ptr %s\n", r.name, r.slot)
	}
	for _, d := range fn.derived {
		if d.load {
			at := d.base
			if d.off != 0 {
				at = d.name + ".at"
				fmt.Fprintf(&h.entry, "\t%s = getelementptr inbounds i8, ptr %s, i64 %d\n", at, d.base, d.off)
			}
			fmt.Fprintf(&h.entry, "\t%s = load ptr, ptr %s\n", d.name, at)
			continue
		}
		fmt.Fprintf(&h.entry, "\t%s = getelementptr inbounds i8, ptr %s, i64 %d\n", d.name, d.base, d.off)
	}
	l.block("start")
	h.scopes = append(h.scopes, &llScope{})
	for i := len(fn.all) - 1; i >= 0; i-- {
		c := fn.all[i]
		if c.free != "" {
			continue // the process is ending
		}
		l.runCleanup(c)
	}
	l.flushTemps()
	l.emit("ret void")
	fmt.Fprintf(&l.funcs, "define internal void @llu_%s(ptr %%frame) {\nentry:\n%s\tbr label %%start\n%s}\n\n", name, h.entry.String(), h.body.String())
	l.fn = saved
}

// errExitKind classifies a return value for the errdefers of the frame.
func (l *llGen) errExitKind(e ast.Expr) int {
	if !l.fn.hasErrDefer {
		return errExitNever
	}
	rt, ok := l.fn.retT.(*types.Named)
	if !ok || rt.Origin() != l.g.resultType {
		return errExitNever
	}
	if vi := l.g.info.Variants[e]; vi != nil {
		if vi.Variant.Name == "Err" {
			return errExitAlways
		}
		return errExitNever
	}
	return errExitDynamic
}

// ---------------------------------------------------------------------------
// Fast paths: interface calls in IR, sort sites with a closure literal

// simpleABI reports whether a method's signature crosses from IR to C
// without a bridge: every parameter and the result travel as a 64-bit
// integer, a double or a pointer, which C and the IR pass alike.
func (l *llGen) simpleABI(sig *types.Signature) bool {
	simple := func(t types.Type) bool {
		if !l.isScalar(t) {
			return false
		}
		switch l.scalar(t) {
		case "i64", "double", "ptr":
			return true
		}
		return false
	}
	for _, p := range sig.Params {
		if p.Mode != ast.Mut && !simple(p.Type) {
			return false
		}
	}
	if sig.Result != nil && !isUnit(sig.Result) && !isNeverT(sig.Result) && !simple(sig.Result) {
		return false
	}
	return true
}

// dynDirect calls an interface method through its table in IR: the box
// and the table are the two words of the value, the method is the
// table's slot after drop.
func (l *llGen) dynDirect(x *ast.CallExpr, ci *checker.CallInfo, iface *types.Named, method string, sig *types.Signature) llVal {
	u := iface.Underlying().(*types.Interface)
	slot := -1
	for i, m := range u.Methods {
		if m.Name == method {
			slot = i
		}
	}
	if slot < 0 {
		l.errorf("internal: %s has no method %s", iface, method)
		return llVal{t: types.Typ[types.Invalid], v: "undef"}
	}
	base := l.dynRecv(ci, sig)
	box := l.tmp()
	l.emit("%s = load ptr, ptr %s", box, base)
	vt := l.tmp()
	l.emit("%s = load ptr, ptr %s", vt, l.gep(base, l.ptrBytes()))
	fnp := l.tmp()
	// The table: a u64 type id, then the finder in a program that has
	// one (hasFinders), then drop, then the methods in order (struct
	// I_vt, gen.go): the id takes 8 bytes on every target, and a
	// pointer after it needs no padding.
	before := int64(slot + 1)
	if l.g.hasFinders() {
		before++
	}
	l.emit("%s = load ptr, ptr %s", fnp, l.gep(vt, 8+l.ptrBytes()*before))
	args := make([]string, 1+len(sig.Params))
	args[0] = "ptr " + box
	leaves, mark := laterLeaves(ci.Args[:len(sig.Params)]), len(l.fn.holds)
	for _, i := range writtenOrder(ci.Args[:len(sig.Params)]) {
		p := sig.Params[i]
		pt := l.g.subst(p.Type)
		e := ci.Args[i]
		if p.Mode == ast.Mut {
			args[1+i] = "ptr " + l.place(stripAnd(e))
			continue
		}
		own := p.Mode == ast.Own && !isTrivial(pt)
		if own {
			l.g.offerDepth++ // a handle the callee keeps (noteMoved)
		}
		v := l.coerce(l.expr(e, pt), pt)
		if own {
			saved := l.fn.holdArg
			l.fn.holdArg = leaves[i]
			v = l.consumeHeld(v, e)
			l.g.offerDepth--
			l.fn.holdArg = saved
		}
		args[1+i] = l.scalar(pt) + " " + v.v
	}
	l.releaseHolds(mark)
	l.xlExclBegin(x)
	rt := sig.Result
	if rt == nil || isUnit(rt) || isNeverT(rt) {
		l.emit("call void %s(%s)", fnp, joinComma(args))
		if rt != nil && isNeverT(rt) {
			l.emit("unreachable")
			l.deadBlock("after.never")
		}
		return llVal{t: types.Unit, v: "undef"}
	}
	r := l.tmp()
	l.emit("%s = call %s %s(%s)", r, l.scalar(rt), fnp, joinComma(args))
	return l.scalarResult(rt, r, sig.ResultBorrow)
}

// sortSite is xs.sort(fn(a, b) => ...) with a closure literal: a sort of
// its own in the C unit whose comparison calls the closure's IR body
// directly, as the C backend does with the closure's C code.
func (l *llGen) sortSite(ci *checker.CallInfo, lit *ast.FuncLit) llVal {
	recvT := l.typeOf(ci.Recv).(*types.Named)
	elem := l.g.subst(recvT.Args[0])
	place := l.place(stripAnd(ci.Recv))
	cv := l.closureValue(lit)
	body := l.lastClosureBody
	l.sortN++
	name := fmt.Sprintf("dxs_ll%d", l.sortN)
	ct := l.g.cType(elem)
	var args string
	if l.isScalar(elem) {
		cT, _ := l.bridgeScalar(elem)
		args = l.toBridge(elem, cT, "*a") + ", " + l.toBridge(elem, cT, "*b")
	} else {
		args = fmt.Sprintf("(%s *)a, (%s *)b", ct, ct)
	}
	fmt.Fprintf(&l.g.funcs, "static inline bool %s_less(void *ctx, %s const *a, %s const *b) { return (bool)%s(ctx, %s); }\n", name, ct, ct, body, args)
	fmt.Fprintf(&l.g.funcs, "DX_DEFINE_SORT_DIRECT(%s, %s, %s_less, %d)\n", name, ct, name, sortWipe(elem))
	fmt.Fprintf(&l.g.funcs, "void dxb_%s(%s *l, void *env) { %s %s(l->items, l->len, env); }\n", name, l.g.cType(recvT), l.g.listMut(recvT, "*l"), name)
	l.declare("dxb_"+name, fmt.Sprintf("declare void @dxb_%s(ptr, ptr)", name))
	env := l.tmp()
	l.emit("%s = load ptr, ptr %s", env, cv.v)
	l.emit("call void @dxb_%s(ptr %s, ptr %s)", name, place, env)
	return llVal{t: types.Unit, v: "undef"}
}

// ---------------------------------------------------------------------------
// for over a map or a set: every used slot of the table

// forTable loops over the entries of a Map (or of the map inside a Set),
// binding the (key, value) pair, or the key, as a borrow. An entry is
// laid out as the C struct { key; val }, which is the layout of the
// tuple (K, V) with a unit value taking a byte as C's empty struct does.
func (l *llGen) forTable(s *ast.ForStmt, ii *checker.IterInfo, elem types.Type) {
	base := l.forCopy(s, l.exprBase(s.Iter))
	mt := l.typeOf(s.Iter)
	var k, v types.Type
	if ii.Kind == checker.IterSet {
		base, _ = l.fieldPtr(mt, base, fieldC("m"))
		k, v = elem, types.Typ[types.U8]
	} else {
		tt := types.Underlying(elem).(*types.Tuple)
		k, v = tt.Elems[0], tt.Elems[1]
		if isUnit(v) {
			v = types.Typ[types.U8]
		}
	}
	entT := &types.Tuple{Elems: []types.Type{k, v}}
	el := l.layoutOf(entT)
	ents := l.tmp()
	l.emit("%s = load ptr, ptr %s", ents, base)
	used := l.tmp()
	l.emit("%s = load ptr, ptr %s", used, l.gep(base, l.ptrBytes()))
	capv := l.tmp()
	l.emit("%s = load i64, ptr %s", capv, l.gep(base, roundUp(2*l.ptrBytes(), l.sizeAlign())+8))
	iv := l.allocaPlain("i64", 8, "i")
	l.emit("store i64 0, ptr %s", iv)
	head, test, body, next, done := l.label("fortab"), l.label("tabused"), l.label("tabbody"), l.label("tabnext"), l.label("endfortab")
	l.emit("br label %%%s", head)
	l.block(head)
	cur := l.tmp()
	l.emit("%s = load i64, ptr %s", cur, iv)
	c := l.tmp()
	l.emit("%s = icmp ult i64 %s, %s", c, cur, capv)
	l.emit("br i1 %s, label %%%s, label %%%s", c, test, done)
	l.block(test)
	flagp := l.tmp()
	l.emit("%s = getelementptr inbounds i8, ptr %s, i64 %s", flagp, used, cur)
	flag := l.tmp()
	l.emit("%s = load i8, ptr %s", flag, flagp)
	on := l.tmp()
	l.emit("%s = icmp ne i8 %s, 0", on, flag)
	l.emit("br i1 %s, label %%%s, label %%%s", on, body, next)
	l.block(body)
	l.pushScope()
	at := l.tmp()
	l.emit("%s = getelementptr inbounds [%d x i8], ptr %s, i64 %s", at, el.size, ents, cur)
	l.bindPattern(s.Pattern, elem, at, false)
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
	n := l.tmp()
	l.emit("%s = add i64 %s, 1", n, cur)
	l.emit("store i64 %s, ptr %s", n, iv)
	l.emit("br label %%%s", head)
	l.block(done)
}

// neverSafe evaluates a fallback; one that never returns, such as
// panic(f"..."), keeps its temporaries to itself, since the statement's
// end is not reached through it and the other path never built them.
func (l *llGen) neverSafe(e ast.Expr, want types.Type) llVal {
	if !isNeverT(l.g.typeOf(e)) {
		return l.expr(e, want)
	}
	l.pushTemps()
	v := l.expr(e, want)
	l.recycleTemps()
	l.popTemps()
	return v
}

// recycleTemps gives back the memory of temporaries on a path that has
// ended (a return, a panic): nothing after reads them there, and the
// code that follows is on another path, free to reuse the slots.
func (l *llGen) recycleTemps() {
	if !l.fn.term {
		return
	}
	for _, t := range l.fn.temps {
		if !t.adopted {
			l.recycle(t.ptr)
		}
		l.recycle(t.cond)
	}
	l.fn.temps = nil
}

// listMut makes the list or map at self its buffer's only holder
// before a change, as the C backend's listMut does (a map's entries
// are where a list's items are): the count is tested here,
// and a buffer another handle shares is copied by a C helper. A list
// whose elements the collector traces is never shared.
func (l *llGen) listMut(t types.Type, self string) {
	n, ok := t.(*types.Named)
	if !ok || l.g.listMut(l.g.subst(n), "*l") == "" {
		return // not a list or a map, or one never shared
	}
	n = l.g.subst(n).(*types.Named)
	key := "lmut:" + l.g.typeKey(n)
	name, ok := l.bridges[key]
	if !ok {
		l.bridgeN++
		name = fmt.Sprintf("dxb_lmut%d", l.bridgeN)
		l.bridges[key] = name
		fmt.Fprintf(&l.g.funcs, "void %s(%s *l) { %s }\n", name, l.g.cType(n), l.g.listMut(n, "*l"))
		l.declare(name, fmt.Sprintf("declare void @%s(ptr)", name))
	}
	ip := l.intptr()
	items := l.tmp()
	l.emit("%s = load ptr, ptr %s%s", items, self, l.tbaa("header"))
	null := l.tmp()
	l.emit("%s = icmp eq ptr %s, null", null, items)
	check, plain, slow, done := l.label("lmut"), l.label("lplain"), l.label("lslow"), l.label("lown")
	l.emit("br i1 %s, label %%%s, label %%%s", null, done, check)
	l.block(check)
	// The header, DX_LIST_HDR (16) bytes before the items: the count,
	// a pointer wide, then the flags.
	h := l.tmp()
	l.emit("%s = getelementptr inbounds i8, ptr %s, i64 -16", h, items)
	fp := l.tmp()
	l.emit("%s = getelementptr inbounds i8, ptr %s, i64 %d", fp, h, l.g.info.Target.PointerBits()/8)
	fl := l.tmp()
	l.emit("%s = load i16, ptr %s", fl, fp)
	fm := l.tmp()
	l.emit("%s = and i16 %s, 3", fm, fl) // DX_SHARED | DX_IMMORTAL
	isPlain := l.tmp()
	l.emit("%s = icmp eq i16 %s, 0", isPlain, fm)
	l.emit("br i1 %s, label %%%s, label %%%s", isPlain, plain, slow)
	l.block(plain)
	c := l.tmp()
	l.emit("%s = load %s, ptr %s", c, ip, h)
	one := l.tmp()
	l.emit("%s = icmp eq %s %s, 1", one, ip, c)
	l.emit("br i1 %s, label %%%s, label %%%s", one, done, slow)
	l.block(slow)
	// Shared, crossed or immortal: the helper decides, and copies.
	l.emit("call void @%s(ptr %s)", name, self)
	l.emit("br label %%%s", done)
	l.block(done)
}

// storagePath reports whether e names storage of the function or the
// package: a variable, its fields and its elements, which a change to
// an element is made in. A list that is a temporary is no such place,
// and is not made unique, as in the C backend (isPlace).
func (l *llGen) storagePath(e ast.Expr) bool {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.SelectorExpr:
			sel := l.g.info.Selections[x]
			if sel == nil {
				return false
			}
			if sel.Kind == checker.SelPkgMember {
				_, ok := sel.Obj.(*types.Var)
				return ok
			}
			if sel.Kind != checker.SelField || sel.Bits != nil {
				return false
			}
			e = x.X
		case *ast.IndexExpr:
			if _, ok := x.Index[0].(*ast.RangeExpr); ok || l.g.info.OpCalls[x] != nil {
				return false
			}
			e = x.X
		case *ast.Ident:
			_, ok := l.g.info.Uses[x].(*types.Var)
			return ok
		default:
			return false
		}
	}
}
