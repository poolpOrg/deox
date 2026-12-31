package cgen

import (
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/framesplit"
	"github.com/poolpOrg/deox/internal/lexer"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// ---------------------------------------------------------------------------
// Function state

type fnState struct {
	// parks says the function may park the task (mayPark): its exits
	// keep the calls before them from being tail calls (DX_NO_SIBCALL).
	parks bool
	// ctSink says the function is a @ct_test: what it discards and the
	// locals it writes are kept (ctKeep, #1896).
	ctSink bool
	// closureMark says the function is a closure's body behind a
	// scrubbing entry (closureScrubs), which marks the stack it reaches:
	// its inst is the enclosing function's, whose scrubMarks says
	// nothing of it.
	closureMark bool
	// letVar is the variable of the let being written, declared before
	// the statement's block (predeclare).
	letVar *cvar
	// directRet is the expression a return builds as a filled enum's
	// variant, until its constructor is written (directVariant).
	directRet ast.Expr
	// srcFile is the source file of the function, for the sites its
	// checks name in a fast or -g build.
	srcFile string
	// prologue is written first in the body, before the stack check
	// and the frame: the call of a session's newer definition
	// (replSlot).
	prologue string
	// branchTypes maps a branch result temporary to the type its
	// branches must produce, so an arm of a concrete type is boxed when
	// the result is an interface.
	branchTypes map[string]types.Type
	// branchOwned maps the result temporary of an if or a match whose
	// value may be a borrow to the flag a branch sets when what it
	// yields is owned instead.
	branchOwned map[string]string
	// xlScope is the scope in which each binding keeps the run-time
	// borrows of the ref mut boxes it reads through (xlHold); reading
	// is set while a place is generated to be read, not changed.
	xlScope map[any]*scope
	reading int
	// xlTemps are the borrows counted so far for each operation that
	// holds them until it has been evaluated (Info.XlBorrow, XlOp).
	xlTemps map[checker.XlOp][]xlTemp
	// posts are what the arguments of the calls being written leave
	// to do once each has returned (afterCall).
	posts []func()
	// unwinding is set while the panic handler is rendered: the
	// process is ending, and a deferred statement counts nothing.
	unwinding bool
	inst      *fnInst
	decls     strings.Builder // hoisted declarations
	body      strings.Builder
	indent    int
	scopes    []*scope
	vars      map[*types.Var]*cvar
	retType   types.Type
	temps     []*cvar // owned temporaries of the current statement
	// litTemp is the last temporary ownedTemp declared: a let of a
	// literal that holds a secret wipes it once it has copied it
	// (genLet, #1796).
	litTemp string
	// outer holds the pending temporaries of the enclosing statements,
	// innermost last, so an exit from a nested block drops them too.
	outer  [][]*cvar
	labelN int
	varN   int
	// keepTemps is set while emitting an early exit inside an expression.
	keepTemps bool
	// orFallback is the flag a borrowed or whose fallback is owned
	// leaves for the let that consumes it (genOr, genLet, #1652), and
	// orFallbackOf that or, so that the let takes it only when the or
	// is its whole value.
	orFallback   string
	orFallbackOf ast.Expr
	// ptrParams says the parameters are those of a declared function,
	// whose large borrowed ones arrive by address (conv.go); a
	// closure's and a thunk's are values.
	ptrParams bool
	// outSlot says the function writes its result into the caller's
	// slot, r_out, and returns nothing (conv.go, resultByPtr).
	outSlot bool
	// slotFor is the call whose result goes straight into slotDest,
	// at the address slotAddr: a let's fresh variable, or a return's
	// own slot (conv.go, resultByPtr).
	slotFor            ast.Expr
	slotDest, slotAddr string
	slotType           types.Type
	// slotTemps are the temporaries calls wrote their results into.
	slotTemps map[string]bool
	// pinWipes is set while an interface or closure call pins its arguments: a
	// pinned copy of one that holds a secret is wiped where the
	// statement ends (pinNow, #1725).
	pinWipes bool
	// noCheck says the function is emitted without a stack check: a
	// leaf that runs in its caller's margin (leaf.go).
	noCheck bool
	// noPanic says the function is one a @nopanic function reaches
	// (nopanic.go): no stack check, no frame registration, and its
	// calls of others of the kind go to their bodies.
	noPanic bool
	// scrub says the function holds secrets (scrub.go): its prologue
	// marks the stack it reaches, it is the body behind an entry that
	// scrubs, and its calls of others that hold secrets go to their
	// bodies.
	scrub bool
	// mutSlice is set while a slice is taken to be written through,
	// &xs[a..b]: what it views is located as a place.
	mutSlice int
	// uniq counts the lists and maps, by hoistKey, whose buffer the
	// loops being generated made their own before them (hoist.go).
	uniq map[string]int

	// The frame: owned locals, drop flags, defer flags, and any local a
	// deferred statement mentions live in a struct whose address the
	// panic handler receives (SPEC §7.6). A function that owns nothing has
	// no frame and registers no handler.
	frame    strings.Builder // struct fields
	hasFrame bool
	all      []cleanup // every cleanup ever registered, in order
	// errExit is set while emitting an exit through an error, when the
	// errdefers run; hasErrDefer says the function has one.
	errExit     bool
	hasErrDefer bool
	frameVars   map[*types.Var]bool
	deferN      int

	// Debug builds (lines.go): the source file of the function, the
	// position of its declaration and of the statement being emitted, and
	// what the last line directive written into body left in effect.
	file    string
	declPos token.Pos
	pos     token.Pos
	line    lineState
}

func newFnState(inst *fnInst) *fnState {
	return &fnState{inst: inst, vars: map[*types.Var]*cvar{}, indent: 1, frameVars: map[*types.Var]bool{}}
}

// cvar is a C local backing a deox variable or a temporary.
type cvar struct {
	v          *types.Var
	name       string
	sym        string // a read-only package-level value: its C symbol, name reaching it unqualified
	typ        types.Type
	owned      bool   // carries a drop flag
	live       string // the flag's name
	ptr        bool   // a mut parameter: accessed through *name
	inFrame    bool   // lives in the frame struct as f_.name
	structural bool   // the receiver of its own drop method: drop fields only
	// made, for a struct a loop fills, is the C lvalue of how many of
	// its fields are made, the first ones in declaration order: only
	// they are dropped.
	made string
	cond string // a temporary dropped only when this flag is set
	// moveWipe: a moved value's temporary (moveWiped), wiped, not
	// dropped, at the end of the statement: its value went elsewhere.
	moveWipe bool
	// dropC, for a temporary that is not a value of the program's (an
	// f-string's builder), is the C statement that drops it.
	dropC string
}

type scope struct {
	cleanups []cleanup
	isLoop   bool
	label    string
	brk      string
	cont     string
	// tempDepth is len(fn.outer) when a loop scope was pushed: the
	// entries above it belong to statements inside the loop.
	tempDepth int
	// header is set while a for loop's iterable is generated. It is
	// evaluated once, before the loop, so a break or a continue in it
	// (`for x in (m.get(k) or continue)`) is the enclosing loop's.
	header bool
	// ctKeep are the C locals of a @ct_test function declared in the
	// scope, which DX_CT_KEEP holds where it ends (ctKeep).
	ctKeep []string
}

// xlTemp is a borrow counted in the box behind the handle held in the
// C local hx, live while the flag says so. excl marks a place passed by
// &: the box is also held exclusively for the call, which expects n
// borrows in it.
type xlTemp struct {
	hx, live string
	excl     bool
	n        int
}

type cleanup struct {
	v      *cvar
	defer_ ast.Stmt
	armed  string // the defer's reached-flag
	onErr  bool   // an errdefer: runs only on an exit through an error
	xl     string // a handle whose exclusivity borrow is released, with xlLive its flag
	xlLive string
	wipe   string // a local holding secrets, overwritten with zeros (docs/secrets.md)
}

func (g *Gen) w(format string, args ...any) {
	fs := g.fn
	if g.debug {
		g.wDebug(fs, fmt.Sprintf(format, args...))
		return
	}
	fs.body.WriteString(strings.Repeat("\t", fs.indent))
	fmt.Fprintf(&fs.body, format, args...)
	fs.body.WriteByte('\n')
}

func (g *Gen) pushScope(isLoop bool, label string) *scope {
	s := &scope{isLoop: isLoop, label: label, tempDepth: len(g.fn.outer)}
	if isLoop {
		g.fn.labelN++
		s.brk = fmt.Sprintf("L%d_brk", g.fn.labelN)
		s.cont = fmt.Sprintf("L%d_cont", g.fn.labelN)
	}
	g.fn.scopes = append(g.fn.scopes, s)
	return s
}

func (g *Gen) popScope() {
	g.emitScopeCleanups(g.fn.scopes[len(g.fn.scopes)-1])
	g.fn.scopes = g.fn.scopes[:len(g.fn.scopes)-1]
}

// addWipe has the local cv overwritten with zeros where its scope
// ends, by every path out of it, when it is an array or a struct that
// holds secrets (docs/secrets.md). A panic ends the process, so the
// wipe is the scope's alone and not the panic handler's, and a
// function that holds only secrets keeps the frame it had.
// addLentWipe wipes, where the innermost scope ends, a C local holding
// a copy of a borrowed value with a secret in it and something to drop,
// which nothing drops (wipesLentCopy, #1623): a binding of a pattern
// over what is lent, the subject of a match or an if let, the value a
// let takes apart. The scope's end comes after the bindings that read
// it where it lies.
func (g *Gen) addLentWipe(name string, t types.Type) {
	if !wipesLentCopy(t) {
		return
	}
	s := g.fn.scopes[len(g.fn.scopes)-1]
	s.cleanups = append(s.cleanups, cleanup{wipe: name})
}

func (g *Gen) addWipe(cv *cvar) {
	if !wipesLocal(cv.typ) && !(!cv.owned && !cv.ptr && wipesLentCopy(cv.typ)) {
		return
	}
	s := g.fn.scopes[len(g.fn.scopes)-1]
	s.cleanups = append(s.cleanups, cleanup{wipe: cv.name})
}

// dropFallback makes a let bound to a borrowed or, l.get(i) or mk(i),
// drop at its scope's end what the fallback made, when the fallback
// was the path taken (flag, genOr): the binding borrows, so nothing
// else drops it, and it reads it until its scope ends (#1652). The
// flag is copied to one that lives as long as the binding: the
// statement may be in a block of its own. Where the binding is in the
// frame, the panic handler drops it too; else the drop is the scope's
// alone, and a panic, which ends the process, leaves it.
func (g *Gen) dropFallback(cv *cvar, flag string) {
	base := strings.TrimPrefix(cv.name, "f_.")
	var live string
	if cv.inFrame {
		live = g.frameSlot("bool", base+"_fb")
	} else {
		live = base + "_fb"
		fmt.Fprintf(&g.fn.decls, "\tbool %s = 0;\n", live)
	}
	g.w("%s = %s;", live, flag)
	c := cleanup{v: &cvar{name: cv.name, typ: cv.typ, owned: true, live: live}}
	if cv.inFrame {
		g.addCleanup(c)
		return
	}
	s := g.fn.scopes[len(g.fn.scopes)-1]
	s.cleanups = append(s.cleanups, c)
}

// wipesLocal reports whether a local of type t is wiped at the end of
// its scope: an array, struct, tuple or enum value with a secret in it
// (types.StoresSecret), with nothing to drop. A scalar secret lives in
// a register, or in a slot
// the next frame reuses, and wiping it would force it into memory; so
// does one vector of secret lanes, Simd[Secret[u8], 16], a register
// too, which an AES round key in a loop is.
func wipesLocal(t types.Type) bool {
	return types.StoresSecret(t) && !types.IsSecret(t) && !types.SecretLanes(t) && isTrivial(t)
}

// wipesLentCopy reports whether memory of the function's own that holds
// a copy of a borrowed value, which nothing drops, is wiped (#1623): a
// value with a secret in it, a resource with a @secret field or a
// trivial struct or array of secrets alike, but not a scalar secret or
// a vector of secret lanes, which live in registers (wipesLocal). let x
// = l.get(i) or f.get() binds such a copy, and the Option a get builds,
// an or's result, a match's subject and a pattern's bindings are more.
func wipesLentCopy(t types.Type) bool {
	return types.StoresSecret(t) && !types.IsSecret(t) && !types.SecretLanes(t)
}

func (g *Gen) addCleanup(c cleanup) {
	s := g.fn.scopes[len(g.fn.scopes)-1]
	s.cleanups = append(s.cleanups, c)
	g.fn.all = append(g.fn.all, c)
}

// emitScopeCleanups runs a scope's cleanups in reverse order.
func (g *Gen) emitScopeCleanups(s *scope) {
	for _, name := range s.ctKeep {
		g.w("DX_CT_KEEP(&%s);", name)
	}
	for i := len(s.cleanups) - 1; i >= 0; i-- {
		g.emitCleanup(s.cleanups[i])
	}
}

func (g *Gen) emitCleanup(c cleanup) {
	if c.wipe != "" {
		g.w("dx_ct_wipe(&%s, sizeof %s);", c.wipe, c.wipe)
		return
	}
	if c.defer_ != nil {
		if c.onErr && !g.fn.errExit {
			return
		}
		g.w("if (%s) {", c.armed)
		g.fn.indent++
		g.w("%s = 0;", c.armed)
		g.genStmt(c.defer_)
		g.fn.indent--
		g.w("}")
		return
	}
	if c.xl != "" {
		g.w("if (%s) { dx_xl_release(&%s->hdr); %s = 0; }", c.xlLive, c.xl, c.xlLive)
		return
	}
	drop := g.dropStmt(c.v.typ, c.v.name)
	if c.v.structural {
		drop = g.structuralDropStmt(c.v.typ, c.v.name)
	}
	if c.v.made != "" {
		drop = fmt.Sprintf("%s(&%s, %s);", g.dropMadeFn(c.v.typ.(*types.Named)), c.v.name, c.v.made)
	}
	// The flag first: a drop that panics leaves the value to the
	// unwind, which must not drop it again (#2080, SPEC §11.14). What
	// it does of the value is the drop's own: a drop method's receiver
	// is a local of that method's frame, whose unwind drops its fields.
	g.w("if (%s) { %s = 0; %s }", c.v.live, c.v.live, drop)
}

// mutHandleOf returns the ref mut handle an expression reads through: the
// handle of a field selection (possibly under further fields or
// indexing) whose selection goes through a mutable box.
func (g *Gen) mutHandleOf(e ast.Expr) (ast.Expr, bool) {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.IndexExpr:
			if g.info.OpCalls[x] != nil {
				return nil, false // m[i, j] that is a call of index()
			}
			e = x.X
		case *ast.SelectorExpr:
			sel := g.info.Selections[x]
			if sel == nil || sel.Kind != checker.SelField || sel.Raw {
				return nil, false
			}
			if sel.Derefs > 0 {
				if r, ok := g.typeOf(x.X).(*types.Ref); ok && r.Mut {
					return x.X, true
				}
				return nil, false
			}
			e = x.X
		default:
			return nil, false
		}
	}
}

// purePath reports whether e is a variable or a field path from one:
// evaluating it twice costs nothing and changes nothing.
func purePath(e ast.Expr) bool {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.SelectorExpr:
			e = x.X
		case *ast.Ident:
			return true
		default:
			return false
		}
	}
}

// xlHold counts a borrow in the box behind the handle value h, of
// type ht, when the checker found that the read at node is kept as a
// borrow (Info.XlBorrow): from here until the scope of the binding
// that keeps it ends, a change to the object through another handle
// traps (SPEC §2.9). The handle is evaluated once, into a slot of the
// frame, which is what the caller reads through; the release is a
// cleanup of the binding's scope, so it also runs on early exits.
func (g *Gen) xlHold(node ast.Expr, ht types.Type, h string) string {
	b := g.info.XlBorrow[node]
	if b == nil {
		return h
	}
	if op, ok := b.(checker.XlOp); ok {
		return g.xlHoldTemp(op, node, ht, h)
	}
	g.fn.varN++
	hx := g.frameSlot(g.cType(ht), fmt.Sprintf("hx_%d", g.fn.varN))
	live := g.frameSlot("bool", fmt.Sprintf("hx_%d_live", g.fn.varN))
	g.w("%s = %s; dx_xl_borrow(&%s->hdr); %s = 1;", hx, h, hx, live)
	sc := g.fn.xlScope[b]
	if sc == nil {
		sc = g.fn.scopes[len(g.fn.scopes)-1]
	}
	c := cleanup{xl: hx, xlLive: live}
	sc.cleanups = append(sc.cleanups, c)
	g.fn.all = append(g.fn.all, c)
	return hx
}

// xlHoldTemp counts a borrow that lasts until the operation op has been
// evaluated (xlFinish). The handle and its flag are plain locals: a
// panic ends the process, so only the exits that leave the operation
// half-evaluated, a ? or a return in a later operand, need to find
// them, and those run the cleanups of the scope the operation is in.
func (g *Gen) xlHoldTemp(op checker.XlOp, node ast.Expr, ht types.Type, h string) string {
	if g.fn.unwinding {
		return h
	}
	g.fn.varN++
	hx := fmt.Sprintf("hx_%d", g.fn.varN)
	live := hx + "_live"
	fmt.Fprintf(&g.fn.decls, "\t%s %s; bool %s = 0;\n", g.cType(ht), hx, live)
	g.w("%s = %s; dx_xl_borrow(&%s->hdr); %s = 1;", hx, h, hx, live)
	sc := g.fn.xlScope[op]
	if sc == nil {
		sc = g.fn.scopes[len(g.fn.scopes)-1]
	}
	sc.cleanups = append(sc.cleanups, cleanup{xl: hx, xlLive: live})
	if g.fn.xlTemps == nil {
		g.fn.xlTemps = map[checker.XlOp][]xlTemp{}
	}
	g.fn.xlTemps[op] = append(g.fn.xlTemps[op], xlTemp{hx: hx, live: live, excl: g.info.XlExcl[node], n: g.info.XlHeld[node]})
	return hx
}

// xlExclBegin holds exclusively, for the call x about to be made, the
// boxes of the places it passes by & that were counted where they were
// located. The arguments are computed to the end first, so that
// nothing they run finds the box held.
func (g *Gen) xlExclBegin(x ast.Expr, args []string) {
	var held []xlTemp
	for _, t := range g.fn.xlTemps[checker.XlOp{Expr: x}] {
		if t.excl {
			held = append(held, t)
		}
	}
	if len(held) == 0 {
		return
	}
	for i, a := range args {
		if a == "" {
			continue
		}
		name := g.tmp("a")
		g.w("__auto_type %s = %s;", name, a)
		args[i] = name
	}
	for _, t := range held {
		g.w("dx_xl_begin_n(&%s->hdr, %d);", t.hx, t.n)
	}
}

// xlFinish releases the borrows counted for the operation op once its
// value v is computed, and returns the value.
func (g *Gen) xlFinish(op checker.XlOp, v string) string {
	held := g.fn.xlTemps[op]
	if len(held) == 0 {
		return v
	}
	delete(g.fn.xlTemps, op)
	if v != "" {
		name := g.tmp("o")
		g.w("__auto_type %s = %s;", name, v)
		v = name
	}
	for i := len(held) - 1; i >= 0; i-- {
		if t := held[i]; t.excl {
			g.w("dx_xl_end_n(&%s->hdr, %d);", t.hx, t.n)
		}
	}
	for i := len(held) - 1; i >= 0; i-- {
		t := held[i]
		g.w("if (%s) { dx_xl_release(&%s->hdr); %s = 0; }", t.live, t.hx, t.live)
	}
	return v
}

// xlBinding notes the scope in which the binding b, a let, a for or
// the subject of a match, keeps its borrows.
func (g *Gen) xlBinding(b any) {
	if g.fn.xlScope == nil {
		g.fn.xlScope = map[any]*scope{}
	}
	g.fn.xlScope[b] = g.fn.scopes[len(g.fn.scopes)-1]
}

// frameSlot declares a field in the frame and returns its C path.
func (g *Gen) frameSlot(ctype, base string) string {
	g.fn.hasFrame = true
	fmt.Fprintf(&g.fn.frame, "\t%s %s;\n", ctype, base)
	return "f_." + base
}

// declLocal emits the definition of a local with an initial value; a
// frame local is only assigned, since the frame is zeroed at entry.
func (g *Gen) declLocal(cv *cvar, init string) {
	if cv.inFrame {
		if init != "" {
			g.w("%s = %s;", cv.name, init)
		}
		return
	}
	if init == "" {
		g.w("%s %s;", g.cType(cv.typ), cv.name)
		return
	}
	g.w("%s %s = %s;", g.cType(cv.typ), cv.name, init)
}

// ret emits a return, unregistering the frame's handler first.
func (g *Gen) ret(expr string) {
	g.w("@POP@")
	if g.fn.outSlot {
		// Into the caller's slot (conv.go, resultByPtr).
		if expr != "" && expr != "(*r_out)" {
			g.w("*r_out = %s;", expr)
		}
		if g.fn.parks {
			g.w("DX_NO_SIBCALL();")
		}
		g.w("return;")
		return
	}
	if expr == "" && g.fn.retType != nil && isUnit(g.fn.retType) {
		// A closure whose result was inferred as unit returns nothing
		// in its source.
		expr = "(dx_unit_){ 0 }"
	}
	switch {
	case expr == "" && g.fn.parks:
		g.w("DX_NO_SIBCALL();")
		g.w("return;")
	case expr == "":
		g.w("return;")
	case g.fn.parks:
		g.w("return DX_NOTAIL(%s);", expr)
	default:
		g.w("return %s;", expr)
	}
}

// emitCleanups runs cleanups of every scope from the innermost down to
// scope index from (inclusive), without popping them. Used by return,
// break, and continue.
func (g *Gen) emitCleanups(from int) {
	for i := len(g.fn.scopes) - 1; i >= from; i-- {
		g.emitScopeCleanups(g.fn.scopes[i])
	}
}

func (g *Gen) tmp(prefix string) string {
	for {
		g.tmpN++
		name := fmt.Sprintf("%s%d", prefix, g.tmpN)
		if !cPredefined[name] {
			return name
		}
	}
}

// cPredefined are the names a prefix and a count can spell that a C
// compiler defines as macros for some target: i386 is 1 on 32-bit x86,
// where a loop index named so does not compile.
var cPredefined = map[string]bool{"i386": true, "i486": true, "i586": true, "i686": true}

// newLocal declares a C local for a deox variable. Owned locals
// and locals a defer mentions go in the frame.
func (g *Gen) newLocal(v *types.Var, t types.Type) *cvar {
	g.fn.varN++
	base := fmt.Sprintf("%s_%d", localC(v.Name()), g.fn.varN)
	cv := &cvar{v: v, name: base, typ: t}
	owned := !isTrivial(t) && !v.Borrowed
	if owned || g.fn.frameVars[v] {
		cv.inFrame = true
		cv.name = g.frameSlot(g.cType(t), base)
		if owned {
			cv.owned = true
			cv.live = g.frameSlot("bool", base+"_live")
		}
		g.debugScope(base)
	}
	g.fn.vars[v] = cv
	g.ctKeep(cv.name)
	return cv
}

// ctKeep has a @ct_test function's local kept where its scope ends, by
// every path out of it, before the scope's wipes and drops: a timing
// test's work is in what it computes, and a C compiler deletes the
// stores into a local nothing reads after them, and the code that
// computed them, which the test would then time without (#1896). The
// local's address is given to an empty assembly statement
// (DX_CT_KEEP), which emits no instruction: the same for every input.
func (g *Gen) ctKeep(name string) {
	if g.fn == nil || !g.fn.ctSink || len(g.fn.scopes) == 0 {
		return
	}
	s := g.fn.scopes[len(g.fn.scopes)-1]
	s.ctKeep = append(s.ctKeep, name)
}

// isLvaluePath reports whether the C expression s is a variable or a
// path of fields from one, which can be changed where it lies.
func isLvaluePath(s string) bool {
	if s == "" || (s[0] >= '0' && s[0] <= '9') {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '_' && c != '.' && (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return false
		}
	}
	return true
}

// ownedTemp declares a temporary holding an owned value and registers it
// to be dropped at the end of the statement unless it is consumed.
func (g *Gen) ownedTemp(t types.Type, init string, consume bool) string {
	name := g.tmp("t")
	g.w("%s %s = %s;", g.cType(t), name, init)
	g.fn.litTemp = name
	if !consume && !isTrivial(t) {
		cv := &cvar{name: name, typ: t, owned: true}
		g.fn.temps = append(g.fn.temps, cv)
	} else if consume && wipesMoveSource(t) {
		// Consumed, its value moves on: a literal into the variable or
		// the place it builds, a call's result into a container. The
		// temporary keeps the bytes, a secret's among them, which the C
		// compiler may leave in the frame: wiped where the statement
		// ends, as a moved value's temporary is (moveWiped; #1509 step
		// 2, #1624).
		g.moveWipeTemp(name, t)
	}
	return name
}

// flushTemps drops the statement's pending temporaries at its end.
func (g *Gen) flushTemps() { g.dropTemps(true) }

// dropTemps emits the drops of the pending temporaries. An early-exit
// path inside an expression (a ? that fails, an `or return`) passes false
// so the list survives for the path that continues; a statement-level
// exit clears it.
func (g *Gen) dropTemps(clear bool) {
	for i := len(g.fn.temps) - 1; i >= 0; i-- {
		g.dropTemp(g.fn.temps[i])
	}
	if clear {
		g.fn.temps = nil
	}
}

func (g *Gen) dropTemp(cv *cvar) {
	if cv.moveWipe {
		g.w("dx_ct_wipe(&%s, sizeof %s);", cv.name, cv.name)
		return
	}
	if cv.dropC != "" {
		g.w("if (%s) { %s }", cv.cond, cv.dropC)
		return
	}
	if cv.cond != "" {
		g.w("if (%s) { %s }", cv.cond, g.dropStmt(cv.typ, cv.name))
		return
	}
	g.w("%s", g.dropStmt(cv.typ, cv.name))
}

// dropPending drops the temporaries of the enclosing statements that an
// exit leaves, innermost first: every one for a return, those of the
// statements inside the loop for a break or continue. The lists stay
// as they are, since the statements' own ends still drop them on the
// path that gets there.
func (g *Gen) dropPending(from int) {
	for i := len(g.fn.outer) - 1; i >= from; i-- {
		for j := len(g.fn.outer[i]) - 1; j >= 0; j-- {
			g.dropTemp(g.fn.outer[i][j])
		}
	}
}

// pushTemps starts a fresh temporary list for a nested statement or
// expression, keeping the enclosing one in outer; popTemps restores it.
func (g *Gen) pushTemps() {
	g.fn.outer = append(g.fn.outer, g.fn.temps)
	g.fn.temps = nil
}

func (g *Gen) popTemps() {
	g.fn.temps = g.fn.outer[len(g.fn.outer)-1]
	g.fn.outer = g.fn.outer[:len(g.fn.outer)-1]
}

// ---------------------------------------------------------------------------
// Statements

func (g *Gen) genBlockStmts(stmts []ast.Stmt) {
	for _, s := range stmts {
		g.genStmt(s)
	}
}

func (g *Gen) genStmt(s ast.Stmt) {
	saved := g.at(s.Pos())
	g.coverStmt(s)
	block := g.tempBlock(s)
	if block {
		// The statement's temporaries in a block of their own, so that
		// the C compiler gives their slots to the next statement's
		// (stack-frames notes): a let's variable is declared before it.
		if l, ok := s.(*ast.LetStmt); ok {
			g.predeclare(l)
		}
		g.w("{")
		g.fn.indent++
	}
	g.pushTemps()
	moved := g.moved
	g.genStmt0(s)
	g.flushTemps()
	g.popTemps()
	if g.moved != moved && g.offerDepth == 0 {
		// The statement stored a moved handle and offered it: a
		// collection the offer asked for runs now, nothing of the
		// statement left to use the object (dx_cbox_poll, #1992).
		g.w("dx_cbox_poll();")
	}
	if block {
		g.fn.indent--
		g.w("}")
	}
	g.fn.pos = saved
}

func (g *Gen) genStmt0(s ast.Stmt) {
	switch s := s.(type) {
	case *ast.FillStmt:
		g.genFillStmt(s)
	case *ast.ExprStmt:
		g.genExprStmt(s.X)
	case *ast.LetStmt:
		g.genLet(s)
	case *ast.AssignStmt:
		g.genAssign(s)
	case *ast.SendStmt:
		g.genSend(s)
	case *ast.ReturnStmt:
		g.genReturn(s.Value)
	case *ast.BreakStmt:
		g.genBreak(s.Label)
	case *ast.ContinueStmt:
		g.genContinue(s.Label)
	case *ast.IfStmt:
		g.genIf(s, "")
	case *ast.ForStmt:
		g.hoistC(s, func() { g.genFor(s) })
	case *ast.WhileStmt:
		g.hoistC(s, func() { g.genWhile(s) })
	case *ast.LoopStmt:
		g.hoistC(s, func() { g.genLoop(s) })
	case *ast.Block:
		g.w("{")
		g.fn.indent++
		g.pushScope(false, "")
		g.genBlockStmts(s.Stmts)
		g.popScope()
		g.fn.indent--
		g.w("}")
	case *ast.ExitStmt:
		g.fn.deferN++
		var armed string
		if g.fn.noCheck {
			// Nothing below it unwinds (leaf.go): the statement runs at
			// the exits alone, and its flag is a plain local.
			armed = fmt.Sprintf("d%d_armed", g.fn.deferN)
			fmt.Fprintf(&g.fn.decls, "\tbool %s = 0;\n", armed)
		} else {
			armed = g.frameSlot("bool", fmt.Sprintf("d%d_armed", g.fn.deferN))
		}
		g.w("%s = 1;", armed)
		if s.OnErr {
			g.fn.hasErrDefer = true
		}
		g.addCleanup(cleanup{defer_: s.Stmt, armed: armed, onErr: s.OnErr})
	case *ast.DiscardStmt:
		if g.fn.ctSink {
			g.ctDiscard(s.X)
			break
		}
		g.genExprStmt(s.X)
	case *ast.WithStmt:
		g.genWith(s)
	case *ast.UnsafeStmt:
		g.genStmt0(s.Body)
	case *ast.AsmStmt:
		g.genAsm(s)
	case *ast.SelectStmt:
		g.genSelect(s)
	default:
		g.unsupported(fmt.Sprintf("statement at %s", s.Pos()))
	}
}

// ctDiscard is `discard e` in a @ct_test function: the value is kept
// (DX_CT_KEEP), through a copy the compiler must assume is read, so
// that what computed it is not deleted as dead (#1896); a copy holding
// a secret is wiped once kept. A value of no type, a unit's or a
// never's, is the plain statement's.
func (g *Gen) ctDiscard(e ast.Expr) {
	t := g.typeOf(e)
	if t == nil || isUnit(t) || isNever(t) {
		g.genExprStmt(e)
		return
	}
	x := g.genExpr(e, false)
	if x == "" {
		return
	}
	if wipesLentCopy(t) {
		// The copy holds a secret: wiped once kept, as a local holding
		// one is where its scope ends. A Secret of a number is left to
		// the frame's scrub, as everywhere (docs/secrets.md). scrubLean
		// does not count this copy: that matters only if a timing test
		// were ever a lean frame, and TestScrubLeanFrames builds none.
		g.w("{ __typeof__(%s) ct_v = %s; DX_CT_KEEP(&ct_v); dx_ct_wipe(&ct_v, sizeof ct_v); }", x, x)
		return
	}
	g.w("{ __typeof__(%s) ct_v = %s; DX_CT_KEEP(&ct_v); }", x, x)
}

func (g *Gen) genExprStmt(e ast.Expr) {
	x := g.genExpr(e, false)
	if x != "" && !strings.HasPrefix(x, "t") {
		g.w("(void)(%s);", x)
	} else if x != "" {
		// A hoisted temporary: already evaluated; it is dropped at the end
		// of the statement.
		if _, isCall := e.(*ast.CallExpr); !isCall {
			g.w("(void)%s;", x)
		}
	}
}

func (g *Gen) genLet(s *ast.LetStmt) {
	g.xlBinding(s)
	switch p := s.Pattern.(type) {
	case *ast.BindPat:
		v := g.info.Defs[p]
		t := g.subst(v.Type)
		cv, pre := g.fn.letVar, g.fn.letVar != nil
		g.fn.letVar = nil
		if !pre && s.Value != nil && g.letListGetInPlace(p, v, t, s.Value) {
			return
		}
		if !pre && s.Value != nil && g.letInPlace(p, t, s.Value) {
			// A borrow of a trivial aggregate that nothing changes while
			// it lives, as the checker found (#1775): the address of
			// what it reads, read through, with no copy to make or wipe.
			g.fn.varN++
			cv := &cvar{v: v, name: fmt.Sprintf("%s_%d", localC(v.Name()), g.fn.varN), typ: t, ptr: true}
			g.w("%s *%s = &%s;", g.cType(t), cv.name, g.readPlace(s.Value))
			g.fn.vars[v] = cv
			return
		}
		if !pre {
			cv = g.newLocal(v, t)
		}
		if s.Value == nil {
			if !pre {
				g.declLocal(cv, "")
			}
			g.addWipe(cv)
			return
		}
		g.fn.orFallback, g.fn.orFallbackOf = "", nil
		if c, ok := unparen(s.Value).(*ast.CallExpr); ok && wipesLentCopy(t) {
			// A call that gives its result through a slot writes it
			// into the variable itself (conv.go, resultByPtr): fresh,
			// so no argument points at it.
			if !pre {
				g.declLocal(cv, "")
				pre = true
			}
			g.fn.slotFor, g.fn.slotDest, g.fn.slotAddr, g.fn.slotType = c, cv.name, "&"+cv.name, t
		}
		val := g.coerce(g.genExprHint(s.Value, t, true), g.typeOf(s.Value), t)
		g.fn.slotFor = nil
		fallback := ""
		if g.fn.orFallbackOf != nil && g.fn.orFallbackOf == unparen(s.Value) {
			fallback = g.fn.orFallback
		}
		g.fn.orFallback, g.fn.orFallbackOf = "", nil
		if pre {
			// Declared before the statement's block (predeclare), or
			// above for a result written into it.
			if val != cv.name {
				g.w("%s = %s;", cv.name, val)
			}
		} else {
			g.declLocal(cv, val)
		}
		if wipesLocal(t) && literalWithValue(s.Value) && val == g.fn.litTemp {
			// A let of a literal of a trivial aggregate of secrets: the
			// variable is wiped where its scope ends, and the literal's
			// temporary it was copied from, kept whole in the live
			// frame under C (a struct literal's, #1796), at once.
			g.w("dx_ct_wipe(&%s, sizeof %s);", val, val)
		}
		if fallback != "" && !cv.owned && !cv.ptr {
			g.dropFallback(cv, fallback)
		}
		g.addWipe(cv)
		if cv.owned {
			g.w("%s = 1;", cv.live)
			g.addCleanup(cleanup{v: cv})
		}
	case *ast.TuplePat, *ast.StructPat:
		t := g.typeOf(s.Value)
		// A borrowed value is read, not taken apart: its bindings
		// borrow and what `_` skips stays with the owner.
		owned := !g.info.Borrowed[s.Value]
		val := g.genExpr(s.Value, owned)
		tmp := g.tmp("d")
		g.w("%s %s = %s;", g.cType(t), tmp, val)
		if !owned || isTrivial(t) || wipesMoveSource(t) {
			// A copy nothing drops: of what is lent, or of a value
			// with nothing to drop, a call's tuple of secrets among
			// them, which the bindings copy their parts out of. Wiped
			// where the scope ends (#1623, #1624). So is the copy of
			// an owned value with a drop, whose parts move into the
			// bindings and whose bytes stayed whole in the live frame
			// under C (#1796).
			g.addLentWipe(tmp, t)
		}
		g.bindPattern(p, t, tmp, owned)
	case *ast.WildcardPat:
		g.genExprStmt(s.Value)
	default:
		g.unsupported("this let pattern")
	}
}

// literalWithValue reports whether e is a struct, tuple or array
// literal, whose value genExpr builds in a temporary (ownedTemp), with
// a value in it that is not a constant: a zero array's or a literal of
// constants' temporary holds no secret to wipe.
func literalWithValue(e ast.Expr) bool {
	var elems []ast.Expr
	switch x := unparen(e).(type) {
	case *ast.StructLit:
		if x.Fill != nil {
			return true
		}
		for _, f := range x.Fields {
			elems = append(elems, f.Value)
		}
	case *ast.TupleLit:
		elems = x.Elems
	case *ast.ArrayLit:
		elems = x.Elems
	default:
		return false
	}
	for _, el := range elems {
		switch y := unparen(el).(type) {
		case *ast.BasicLit:
		case *ast.StructLit, *ast.TupleLit, *ast.ArrayLit:
			if literalWithValue(y) {
				return true
			}
		default:
			return true
		}
	}
	return false
}

// structFieldType is the type of a named field of the struct type t.
func (g *Gen) structFieldType(t types.Type, name string) types.Type {
	if st, ok := types.Underlying(g.subst(t)).(*types.Struct); ok {
		for _, f := range st.Fields {
			if f.Name == name {
				return g.subst(f.Type)
			}
		}
	}
	return types.Typ[types.Invalid]
}

// bindPattern declares the bindings of an irrefutable pattern over the C
// value at path. owned says the payloads are moved into the bindings.
func (g *Gen) bindPattern(p ast.Pattern, t types.Type, path string, owned bool) {
	switch p := p.(type) {
	case *ast.BindPat:
		if vi := g.info.Patterns[p]; vi != nil {
			return // a variant name, not a binding
		}
		v := g.info.Defs[p]
		if v == nil {
			return
		}
		if v.MutBind {
			// A binding of match mut is the address of what it
			// matched, as a mut parameter is.
			g.fn.varN++
			cv := &cvar{v: v, name: fmt.Sprintf("%s_%d", localC(v.Name()), g.fn.varN), typ: t, ptr: true}
			if g.fn.frameVars[v] {
				base := cv.name
				cv.inFrame = true
				cv.name = g.frameSlot(g.cType(t)+" *", cv.name)
				g.w("%s = &%s;", cv.name, path)
				// In the frame, like any local kept there: the debugger
				// is told where the binding is in scope.
				g.debugScope(base)
			} else {
				g.w("%s *%s = &%s;", g.cType(t), cv.name, path)
			}
			g.fn.vars[v] = cv
			return
		}
		cv := g.newLocal(v, t)
		g.declLocal(cv, path)
		if cv.owned && owned {
			g.w("%s = 1;", cv.live)
			g.addCleanup(cleanup{v: cv})
		} else if !owned && !cv.owned {
			// A copy of a part of what is lent (#1623).
			g.addLentWipe(cv.name, t)
		} else if !cv.owned {
			// A part with nothing to drop that holds a secret, a
			// tuple let's from a call among them: wiped where its
			// scope ends, as a let's variable is (#1624).
			g.addWipe(cv)
		}
	case *ast.AtPat:
		// The name takes the whole value; what the pattern beside it
		// binds reads from it and owns nothing.
		g.bindPattern(p.Bind, t, path, owned)
		g.bindPattern(p.Pat, t, path, false)
	case *ast.WildcardPat:
		if owned {
			if d := g.dropStmt(t, path); d != "" {
				g.w("%s", d)
			}
		}
	case *ast.TuplePat:
		tt := types.Underlying(t).(*types.Tuple)
		for i, el := range p.Elems {
			g.bindPattern(el, tt.Elems[i], fmt.Sprintf("%s._%d", path, i), owned)
		}
	case *ast.StructPat:
		for _, f := range p.Fields {
			ft := g.structFieldType(t, f.Name)
			g.bindPattern(f.Pat, ft, g.boxedBindPath(f.Pat, g.subst(t), ft, path+"."+fieldC(f.Name), owned), owned)
		}
	case *ast.VariantPat:
		vi := g.info.Patterns[p]
		if vi == nil {
			return
		}
		en := g.subst(vi.Enum).(*types.Named)
		if pt, ok := g.optNiche(en); ok {
			if vi.Variant.Name == "Some" && len(p.Args) == 1 {
				g.bindPattern(p.Args[0], pt, path, owned)
			}
			return
		}
		fields := en.Underlying().(*types.Enum).Variants[vi.Variant.Index].Fields
		for i, a := range p.Args {
			ft := g.subst(fields[i].Type)
			g.bindPattern(a, ft, g.boxedBindPath(a, en, ft, fmt.Sprintf("%s.u.%s.%s", path, variantC(vi.Variant.Name), fieldName(fields[i], i)), owned), owned)
		}
	case *ast.LitPat, *ast.RangePat, *ast.OrPat:
		// Nothing to bind, so nothing takes an owned value.
		if owned {
			if d := g.dropStmt(t, path); d != "" {
				g.w("%s", d)
			}
		}
	}
}

func (g *Gen) genAssign(s *ast.AssignStmt) {
	if call := g.info.StrAppends[s]; call != nil {
		g.genExprStmt(call) // s += t on a string: s.push(t)
		return
	}
	if plain := g.info.OpAssigns[s]; plain != nil {
		g.genAssign(plain) // a += b on a type with its own add(): a = a + b
		return
	}
	// A store into a place, or through a variable that refers to one (a
	// mut parameter), may close a cycle with a moved handle: the moves
	// are counted and the place offered once stored (noteMoved, #1992).
	place := true
	if id, ok := unparen(s.LHS).(*ast.Ident); ok {
		v, _ := g.info.Uses[id].(*types.Var)
		cv := g.fn.vars[v]
		place = cv != nil && (cv.ptr || !cv.owned)
	}
	if place {
		g.offerDepth++
		defer func() { g.offerDepth-- }()
	}
	moved := g.moved
	if ix, ok := unparen(s.LHS).(*ast.IndexExpr); ok && g.info.MapStores[ix] != nil {
		g.genMapStore(ix, s.RHS)
		return
	}
	if id, ok := s.LHS.(*ast.Ident); ok {
		v, _ := g.info.Uses[id].(*types.Var)
		cv := g.fn.vars[v]
		if cv == nil {
			cv = g.globalVar(v)
		}
		if cv == nil {
			g.unsupported("assignment to " + id.Name)
			return
		}
		target := cv.name
		if cv.ptr {
			target = "(*" + cv.name + ")"
		}
		if g.sharedGlobal(s.LHS) != nil {
			// A package-level let mut: each word stored atomically
			// (globalatomic.go). Trivially copyable, it drops nothing.
			ct := g.cType(cv.typ)
			if s.Op != token.ASSIGN {
				r := g.tmp("r")
				g.w("%s %s = %s;", g.cType(g.typeOf(s.RHS)), r, g.genExpr(s.RHS, false))
				g.w("DX_GSTORE(%s, %s, %s);", ct, target, g.arithAt(s, opOf(s.Op), cv.typ, g.typeOf(s.RHS), "DX_GLOAD("+ct+", "+target+")", r))
				return
			}
			g.w("DX_GSTORE(%s, %s, %s);", ct, target, g.coerce(g.genExpr(s.RHS, true), g.typeOf(s.RHS), cv.typ))
			return
		}
		if s.Op != token.ASSIGN {
			// The value first, to the end, and then the target as the
			// value left it: n += bump(&n) adds to the n that bump
			// changed. Written as one C expression, target op value,
			// the read of the target and the call are unsequenced:
			// gcc happened to call first and clang on arm64 to read
			// first.
			r := g.tmp("r")
			g.w("%s %s = %s;", g.cType(g.typeOf(s.RHS)), r, g.genExpr(s.RHS, false))
			g.w("%s = %s;", target, g.arithAt(s, opOf(s.Op), cv.typ, g.typeOf(s.RHS), target, r))
			return
		}
		rhs := g.coerce(g.genExpr(s.RHS, true), g.typeOf(s.RHS), cv.typ)
		// The old value is taken out, the new one stored, and then the
		// old one dropped: a drop that panics leaves the variable, or
		// the place, holding the new value, which the unwind drops
		// once, and never the old one again (#2080, SPEC §11.14).
		if cv.owned {
			if d := g.dropStmt(cv.typ, "o_"); d != "" {
				g.w("{ %s o_ = %s; bool h_ = %s; %s = %s; %s = 1; if (h_) { %s } }", g.cType(cv.typ), cv.name, cv.live, target, rhs, cv.live, d)
				return
			}
			g.w("%s = %s;", target, rhs)
			g.w("%s = 1;", cv.live)
			return
		}
		if cv.ptr && !isTrivial(cv.typ) {
			if d := g.dropStmt(cv.typ, "o_"); d != "" {
				// Nothing runs between the copy and the drop: the old
				// value needs no pad entry. The offer, which may collect
				// and so run drops, comes after.
				g.w("{ %s o_ = %s; %s = %s; %s }", g.cType(cv.typ), target, target, rhs, d)
				if place && g.moved != moved {
					g.offerStored(cv.typ, target)
				}
				return
			}
		}
		g.w("%s = %s;", target, rhs)
		if place && g.moved != moved {
			g.offerStored(cv.typ, target)
		}
		return
	}
	if sel := g.bitsSel(s.LHS); sel != nil {
		g.genBitsAssign(s, sel)
		return
	}
	// The right side is evaluated to the end before the target is
	// located, and the target is located once: what the right side does
	// to the collection the target lives in cannot leave the address
	// dangling, and an index is not evaluated twice.
	t := g.typeOf(s.LHS)
	r := g.tmp("r")
	p := g.tmp("p")
	if ix, ok := unparen(s.LHS).(*ast.IndexExpr); ok && types.IsSimd(g.subst(g.typeOf(ix.X))) {
		// A lane of a vector has no address (clang refuses one): the
		// lane is written where it is, after the value, as the
		// subscript locates it once.
		g.w("%s %s = %s;", g.cType(t), r, g.genExpr(s.RHS, false))
		place := g.genPlace(s.LHS)
		if s.Op != token.ASSIGN {
			g.w("{ %s *%s = &%s; dx_size %s_i = %s; %s.a[%s_i] = %s; }", g.cType(g.typeOf(ix.X)), p, g.genPlace(ix.X), p, g.indexValueChecked(ix), p, p, g.arith(opOf(s.Op), t, "("+p+"->a["+p+"_i])", r))
			return
		}
		g.w("%s = %s;", place, r)
		return
	}
	if g.sharedGlobal(s.LHS) != nil && !g.packedPlace(s.LHS) {
		// A field or an element of a package-level let mut: located
		// once, after the value, then each word stored atomically
		// (globalatomic.go).
		ct := g.cType(t)
		if s.Op != token.ASSIGN {
			g.w("%s %s = %s;", g.cType(g.typeOf(s.RHS)), r, g.genExpr(s.RHS, false))
			g.w("%s *%s = &%s;", ct, p, g.genPlace(s.LHS))
			g.w("DX_GSTORE(%s, *%s, %s);", ct, p, g.arithAt(s, opOf(s.Op), t, g.typeOf(s.RHS), "DX_GLOAD("+ct+", *"+p+")", r))
			return
		}
		g.w("%s %s = %s;", ct, r, g.coerce(g.genExpr(s.RHS, true), g.typeOf(s.RHS), t))
		g.w("%s *%s = &%s;", ct, p, g.genPlace(s.LHS))
		g.w("DX_GSTORE(%s, *%s, %s);", ct, p, r)
		return
	}
	// A field of a @packed struct may lie at any address, and the
	// pointer says so.
	pt := g.cType(t)
	if g.packedPlace(s.LHS) {
		pt = g.unalignedC(t)
	}
	if s.Op != token.ASSIGN {
		rhs := g.genExpr(s.RHS, false)
		g.w("%s %s = %s;", g.cType(g.typeOf(s.RHS)), r, rhs)
		g.w("%s *%s = &%s;", pt, p, g.genPlace(s.LHS))
		g.w("*%s = %s;", p, g.arithAt(s, opOf(s.Op), t, g.typeOf(s.RHS), "(*"+p+")", r))
		return
	}
	rhs := g.coerce(g.genExpr(s.RHS, true), g.typeOf(s.RHS), t)
	g.w("%s %s = %s;", g.cType(t), r, rhs)
	g.w("%s *%s = &%s;", pt, p, g.genPlace(s.LHS))
	// The old value out, the new one in, then the old one dropped: a
	// drop that panics leaves the place holding the new value, which
	// its owner's unwind drops once (#2080, SPEC §11.14).
	if d := g.dropStmt(t, "o_"); d != "" {
		// Nothing runs between the copy and the drop, so the old value
		// needs no pad entry; the offer, which may collect and so run
		// drops, comes after it.
		g.w("{ %s o_ = *%s; *%s = %s; %s }", g.cType(t), p, p, r, d)
		if g.moved != moved {
			g.offerStored(t, "(*"+p+")")
		}
		return
	}
	g.w("*%s = %s;", p, r)
	if g.moved != moved {
		g.offerStored(t, "(*"+p+")")
	}
}

// offerStored offers the cycle-candidate boxes of the value of type t
// in place, stored there just now with a handle a variable's last use
// moved (noteMoved): the cycle it closes, if any, is in place, so the
// collector may run from here on (dx_cbox_offer, #1992).
func (g *Gen) offerStored(t types.Type, place string) {
	if g.canCycle(t) {
		g.w("%s(&%s, %s, NULL);", g.traceFn(t), place, g.offerVisit())
	}
}

// genMapStore emits m[k] = v on a Map: the value, then the key, then
// insert, which replaces and drops the value of a key already there.
func (g *Gen) genMapStore(ix *ast.IndexExpr, rhs ast.Expr) {
	mapT, ok := g.typeOf(ix.X).(*types.Named)
	if !ok || len(mapT.Args) != 2 {
		g.unsupported("this map assignment")
		return
	}
	inst := g.methodInstance(mapT, "insert", nil, nil)
	v, k := g.tmp("r"), g.tmp("k")
	moved := g.moved
	g.w("%s %s = %s;", g.cType(mapT.Args[1]), v, g.coerce(g.genExpr(rhs, true), g.typeOf(rhs), mapT.Args[1]))
	g.w("%s %s = %s;", g.cType(mapT.Args[0]), k, g.genExpr(ix.Index[0], true))
	callee := inst.name
	if g.moved != moved {
		callee = g.offerWrapper(inst, callee)
	}
	g.w("%s(&%s, %s, %s);", callee, g.genPlace(ix.X), k, v)
}

func opOf(k token.Kind) token.Kind {
	switch k {
	case token.ADD_ASSIGN:
		return token.ADD
	case token.SUB_ASSIGN:
		return token.SUB
	case token.MUL_ASSIGN:
		return token.MUL
	case token.QUO_ASSIGN:
		return token.QUO
	case token.REM_ASSIGN:
		return token.REM
	case token.SHL_ASSIGN:
		return token.SHL
	case token.SHR_ASSIGN:
		return token.SHR
	case token.AND_ASSIGN:
		return token.AND
	case token.OR_ASSIGN:
		return token.OR
	case token.XOR_ASSIGN:
		return token.XOR
	}
	return k
}

func (g *Gen) genSend(s *ast.SendStmt) {
	ch := g.genExpr(s.Chan, false)
	ct := types.Underlying(g.typeOf(s.Chan)).(*types.Chan)
	val := g.coerce(g.genExpr(s.Value, true), g.typeOf(s.Value), ct.Elem)
	tmp := g.tmp("s")
	g.w("{ %s %s = %s;", g.cType(ct.Elem), tmp, val)
	if fn := g.shareFn(ct.Elem); fn != "" {
		g.w("%s(&%s);", fn, tmp)
	}
	g.w("dx_chan_send(%s, &%s);", ch, tmp)
	if builtinOwnByPtr(ct.Elem) {
		// The value is in the channel's slot now: the copy it was sent
		// from is wiped, as a moved place is (moveWiped), a plain
		// aggregate of secrets's too (#1725).
		g.w("dx_ct_wipe(&%s, sizeof %s);", tmp, tmp)
	}
	g.w("}")
}

func (g *Gen) genReturn(e ast.Expr) {
	if e == nil || g.fn.retType == nil {
		if e != nil {
			g.genExprStmt(e)
		}
		g.dropTemps(!g.fn.keepTemps)
		g.dropPending(0)
		g.emitCleanups(0)
		g.ret("")
		return
	}
	if isNever(g.typeOf(e)) {
		// `return fail(...)`: the call does not come back, so there is
		// no value to return and nothing after it runs.
		g.genExprStmt(e)
		return
	}
	if lit, ok := g.directVariant(e); ok {
		// One literal over values already computed: returned as it is,
		// after the cleanups, which it cannot be affected by.
		g.dropTemps(!g.fn.keepTemps)
		g.dropPending(0)
		if g.errExitKind(e) == errExitAlways {
			g.fn.errExit = true
			g.emitCleanups(0)
			g.fn.errExit = false
		} else {
			g.emitCleanups(0)
		}
		g.ret(lit)
		return
	}
	var val string
	if g.info.PlaceReturns[e] {
		val = "&" + g.genPlace(e) // index_mut: the place's address
	} else {
		if g.fn.outSlot {
			// A call whose result is this one's passes r_out on.
			g.fn.slotFor, g.fn.slotDest, g.fn.slotAddr, g.fn.slotType = unparen(e), "(*r_out)", "r_out", g.subst(g.fn.retType)
		}
		val = g.coerce(g.genExpr(e, true), g.typeOf(e), g.fn.retType)
		g.fn.slotFor = nil
	}
	tmp := g.tmp("r")
	if g.fn.outSlot {
		// Written into the caller's slot before the cleanups, which
		// wipe what it was computed from; no return temporary is left
		// to wipe (conv.go, resultByPtr).
		if val != "(*r_out)" {
			g.w("*r_out = %s;", val)
		}
		tmp = "(*r_out)"
	} else {
		g.w("%s %s = %s;", g.cType(g.fn.retType), tmp, val)
	}
	g.dropTemps(!g.fn.keepTemps)
	g.dropPending(0)
	// A return of an Err leaves through an error (SPEC §7.7): the
	// errdefers run. The variant is tested at run time unless it is
	// written out, and only when the function has an errdefer at all.
	switch g.errExitKind(e) {
	case errExitDynamic:
		g.w("if (%s.tag == 1) {", tmp)
		g.fn.indent++
		g.fn.errExit = true
		g.emitCleanups(0)
		g.fn.errExit = false
		g.fn.indent--
		g.w("} else {")
		g.fn.indent++
		g.emitCleanups(0)
		g.fn.indent--
		g.w("}")
	case errExitAlways:
		g.fn.errExit = true
		g.emitCleanups(0)
		g.fn.errExit = false
	default:
		g.emitCleanups(0)
	}
	g.ret(tmp)
}

// directVariant writes e, a return's value, as one compound literal when
// it builds a variant of an enum fillEnum laid out (every byte a
// member), and reports whether it did. Its arguments are computed into
// locals where they stand, so that the literal, written in the return
// itself after the cleanups and the frame's pop, only copies values:
// gcc then builds it in the caller's slot, where a named temp is built
// on the stack and copied out with loads wider than its stores.
func (g *Gen) directVariant(e ast.Expr) (string, bool) {
	rt, ok := g.subst(g.fn.retType).(*types.Named)
	if !ok || g.info.PlaceReturns[e] || !types.Identical(g.subst(g.typeOf(e)), rt) {
		return "", false
	}
	if _, isEnum := rt.Underlying().(*types.Enum); !isEnum {
		return "", false
	}
	ct := g.cType(rt) // defines it, and so lays it out
	if !g.filled[g.typeKey(rt)] {
		return "", false
	}
	// An exit whose errdefers depend on the tag at run time needs the
	// value named, to test it.
	if g.errExitKind(e) == errExitDynamic {
		return "", false
	}
	if x, ok := e.(*ast.CallExpr); ok && g.info.Erased[x] == nil {
		if ci := g.info.Calls[x]; ci != nil && ci.Kind == checker.CallVariant {
			g.fn.directRet = x
			lit := g.genExpr(x, true)
			return lit, true
		}
		return "", false
	}
	if vi := g.info.Variants[e]; vi != nil && len(vi.Variant.Fields) == 0 && g.info.Erased[e] == nil {
		return fmt.Sprintf("(%s){ .tag = %d }", ct, vi.Variant.Index), true
	}
	return "", false
}

// variantLiteral is the literal of a filled enum's variant over args,
// each computed into a fresh local first unless it is a constant: a
// return writes it after its cleanups (directVariant), and a cleanup
// may change a local the argument names (a wipe of a secret, whose
// value the return carries out).
func (g *Gen) variantLiteral(vi *checker.VariantInfo, args []string) string {
	en := g.subst(vi.Enum).(*types.Named)
	v := vi.Variant
	fields := en.Underlying().(*types.Enum).Variants[v.Index].Fields
	var parts []string
	for i, a := range args {
		ft := g.subst(fields[i].Type)
		init := g.fieldInit(en, ft, a)
		if !plainC.MatchString(init) {
			name := g.tmp("a")
			g.w("%s %s = %s;", g.cType(g.fieldT(en, ft)), name, init)
			init = name
		}
		parts = append(parts, fmt.Sprintf(".%s = %s", fieldName(fields[i], i), init))
	}
	return fmt.Sprintf("(%s){ .tag = %d, .u.%s = { %s } }", g.cType(en), v.Index, variantC(v.Name), strings.Join(parts, ", "))
}

// plainC matches a C number: a value a literal may copy after the
// statements that follow it.
var plainC = regexp.MustCompile(`^(\(\([a-z_0-9]+\)-?[0-9]+(LL|ULL|U)?\)|-?[0-9]+(LL|ULL|U)?)$`)

// An exit through an error, for the errdefers of the frame.
const (
	errExitNever   = iota // not an error: a plain value, an Ok, an Option
	errExitAlways         // an Err written out, or a ? that propagates
	errExitDynamic        // a Result whose variant the run time tells
)

// errExitKind classifies a return value.
func (g *Gen) errExitKind(e ast.Expr) int {
	if !g.fn.hasErrDefer {
		return errExitNever
	}
	rt, ok := g.fn.retType.(*types.Named)
	if !ok || rt.Origin() != g.resultType {
		return errExitNever
	}
	if vi := g.info.Variants[e]; vi != nil {
		if vi.Variant.Name == "Err" {
			return errExitAlways
		}
		return errExitNever
	}
	return errExitDynamic
}

func (g *Gen) loopScope(label string) (int, *scope) {
	for i := len(g.fn.scopes) - 1; i >= 0; i-- {
		s := g.fn.scopes[i]
		if s.isLoop && !s.header && (label == "" || s.label == label) {
			return i, s
		}
	}
	return -1, nil
}

func (g *Gen) genBreak(label string) {
	i, s := g.loopScope(label)
	if s == nil {
		g.errorf("internal: break outside loop")
		return
	}
	g.dropTemps(!g.fn.keepTemps)
	g.dropPending(s.tempDepth + 1)
	g.emitCleanups(i + 1)
	g.w("goto %s;", s.brk)
}

func (g *Gen) genContinue(label string) {
	i, s := g.loopScope(label)
	if s == nil {
		g.errorf("internal: continue outside loop")
		return
	}
	g.dropTemps(!g.fn.keepTemps)
	g.dropPending(s.tempDepth + 1)
	g.emitCleanups(i + 1)
	g.w("goto %s;", s.cont)
}

// genIf emits an if statement; when result is non-empty the branches are
// value blocks assigning to it.
func (g *Gen) genIf(s *ast.IfStmt, result string) {
	// An owned subject the pattern did not match has no bindings to
	// take it: the else path drops it.
	unmatched := ""
	if s.Let != nil {
		// A scope for the subject: a borrow through a handle lasts for
		// the whole if, else included, and no longer.
		g.w("{")
		g.pushScope(false, "")
		// The subject's temporaries are declared in that scope, so
		// they are dropped in it too, not at the statement's end.
		g.pushTemps()
		st := g.subjectType(s.Cond)
		subj, owned := g.matchSubjectOwn(s.Cond, s.Own)
		if owned {
			unmatched = g.dropStmt(g.subjectType(s.Cond), subj)
		}
		cond := g.patternCond(s.Let, st, subj)
		g.w("if (%s) {", cond)
		g.fn.indent++
		g.pushScope(false, "")
		g.bindPattern(s.Let, st, subj, owned)
		g.genBranch(s.Then, result)
		g.popScope()
		g.fn.indent--
		defer func() {
			g.flushTemps()
			g.popTemps()
			g.popScope()
			g.w("}")
		}()
	} else {
		// A condition's temporaries end with the condition, before
		// either branch runs, as a while's do each time round: nothing
		// borrows from them once the bool is known (SPEC §2.9).
		g.pushTemps()
		cond := g.genExpr(s.Cond, false)
		if len(g.fn.temps) > 0 {
			cv := g.tmp("c")
			g.w("bool %s = %s;", cv, cond)
			cond = cv
			g.flushTemps()
		}
		g.popTemps()
		g.w("if (%s) {", cond)
		g.fn.indent++
		g.pushScope(false, "")
		g.genBranch(s.Then, result)
		g.popScope()
		g.fn.indent--
	}
	if s.Else == nil {
		if unmatched != "" {
			g.w("} else {")
			g.fn.indent++
			g.w("%s", unmatched)
			g.fn.indent--
		}
		g.w("}")
		return
	}
	g.w("} else {")
	g.fn.indent++
	if unmatched != "" {
		g.w("%s", unmatched)
	}
	g.pushScope(false, "")
	switch el := s.Else.(type) {
	case *ast.Block:
		g.genBranch(el, result)
	case *ast.IfStmt:
		// The nested if is a statement of the else block: its
		// condition's temporaries are declared in that block and must
		// be dropped before it closes, not at the outer statement's end.
		g.pushTemps()
		g.coverStmt(el)
		g.genIf(el, result)
		g.flushTemps()
		g.popTemps()
	}
	g.popScope()
	g.fn.indent--
	g.w("}")
}

// branchType records the type a branch result temporary must receive.
func (g *Gen) branchType(res string, t types.Type) {
	if g.fn.branchTypes == nil {
		g.fn.branchTypes = map[string]types.Type{}
	}
	g.fn.branchTypes[res] = t
}

// genBranch emits a block; with a result variable its final expression is
// assigned to it, boxed when the result is an interface.
func (g *Gen) genBranch(b *ast.Block, result string) {
	if result == "" {
		g.genBlockStmts(b.Stmts)
		return
	}
	if len(b.Stmts) == 0 {
		return
	}
	g.genBlockStmts(b.Stmts[:len(b.Stmts)-1])
	last := b.Stmts[len(b.Stmts)-1]
	if es, ok := last.(*ast.ExprStmt); ok {
		saved := g.at(es.Pos())
		g.coverStmt(es)
		g.pushTemps()
		g.assignBranch(result, es.X)
		g.flushTemps()
		g.popTemps()
		g.fn.pos = saved
		return
	}
	g.genStmt(last)
}

// borrowedResult prepares the result temporary of an if or a match
// that the checker found to be a borrow: one branch may still yield an
// owned value, so a flag says at run time whether the result is to be
// dropped. It returns the flag, empty when the result is always owned.
func (g *Gen) borrowedResult(x ast.Expr, res string, t types.Type) string {
	if !isTrivial(t) {
		g.noteOwn(x, "result", map[bool]string{true: "flag", false: "owned"}[g.info.Borrowed[x]], t)
	}
	if !g.info.Borrowed[x] || isTrivial(t) {
		return ""
	}
	flag := g.tmp("own")
	g.w("bool %s = 0;", flag)
	if g.fn.branchOwned == nil {
		g.fn.branchOwned = map[string]string{}
	}
	g.fn.branchOwned[res] = flag
	return flag
}

// assignBranch stores the value of a branch in the result temporary:
// a borrow by its bits, anything else by ownership.
func (g *Gen) assignBranch(result string, e ast.Expr) {
	flag := g.fn.branchOwned[result]
	own := flag == "" || (!g.info.Borrowed[e] && !isTrivial(g.typeOf(e)) && !isNever(g.typeOf(e)))
	if flag != "" && g.valueCopy(e) && !isTrivial(g.typeOf(e)) {
		// A branch inside this one that may have borrowed: the checker
		// has it copied here, and the result owns the copy.
		own = true
	}
	if flag != "" && !own && g.boxes(g.typeOf(e), g.fn.branchTypes[result]) {
		// A scalar boxed into an interface value: the box is the
		// result's to drop, whatever the scalar was read from.
		own = true
	}
	if flag != "" {
		g.noteOwn(e, "branch", ownedOrLent(own), g.typeOf(e))
	}
	val := g.genExpr(e, own)
	if val == "" {
		return
	}
	g.w("%s = %s;", result, g.coerce(val, g.typeOf(e), g.fn.branchTypes[result]))
	if flag != "" && own {
		g.w("%s = 1;", flag)
	}
}

// branchResult hands over the result of an if or a match.
func (g *Gen) branchResult(res string, t types.Type, flag string, consume bool) string {
	if flag == "" {
		return g.resultTemp(res, t, consume)
	}
	if !consume {
		g.fn.temps = append(g.fn.temps, &cvar{name: res, typ: t, owned: true, cond: flag})
	}
	return res
}

// forCopy is the collection coll a for loop walks: a copy of it, owned
// by the loop statement and dropped when it ends, when the body changes
// the collection (checker.Info.ForCopies), so that the loop walks it as
// it was when it began; coll itself otherwise.
func (g *Gen) forCopy(s *ast.ForStmt, coll string) string {
	if !g.info.ForCopies[s] {
		return coll
	}
	g.noteOwn(s, "for", "copied", g.typeOf(s.Iter))
	t := g.typeOf(s.Iter)
	src := g.tmp("fs")
	g.w("%s %s = %s;", g.cType(t), src, coll)
	return g.ownedTemp(t, fmt.Sprintf("%s(&%s)", g.copyFn(t), src), false)
}

func (g *Gen) genFor(s *ast.ForStmt) {
	ii := g.info.Iters[s]
	if ii == nil {
		g.unsupported("this for loop")
		return
	}
	if ii.Kind == checker.IterVariants {
		g.genVariantsFor(s, ii)
		return
	}
	if ii.Kind == checker.IterFields {
		g.genFieldsFor(s, ii)
		return
	}
	round := g.fxLoop(s.Attrs, s.Label, s.At)
	elem := g.subst(ii.Elem)
	sc := g.pushScope(true, s.Label)
	sc.header = true
	g.xlBinding(s)
	switch ii.Kind {
	case checker.IterRange:
		r := s.Iter.(*ast.RangeExpr)
		lo, hi := "0", ""
		if r.Lo != nil {
			lo = g.pin(g.genExpr(r.Lo, false), r.Lo, r.Hi)
		}
		if r.Hi != nil {
			hi = g.genExpr(r.Hi, false)
		}
		hiT := g.tmp("hi")
		g.w("%s %s = %s;", g.cType(elem), hiT, hi)
		idx := g.tmp("i")
		op := "<"
		if r.Inclusive {
			op = "<="
		}
		if g.unrolls(s) {
			g.w("DX_UNROLL_FULL")
		}
		sc.header = false
		if k := wideKind(elem); k != "" {
			if r.Lo == nil {
				lo = wideZero(k)
			}
			g.w("for (%s %s = %s; dx_%s_cmp(%s, %s) %s 0; %s = dx_%s_wadd(%s, %s)) {", g.cType(elem), idx, lo, k, idx, hiT, op, idx, k, idx, wideLit(k, big.NewInt(1)))
		} else {
			g.w("for (%s %s = %s; %s %s %s; %s++) {", g.cType(elem), idx, lo, idx, op, hiT, idx)
		}
		g.fn.indent++
		g.pushScope(false, "")
		g.bindPattern(s.Pattern, elem, idx, false)
		g.fxRound(round)
		g.genBlockStmts(s.Body.Stmts)
		g.popScope()
	case checker.IterSlice, checker.IterArray, checker.IterList:
		// An array of a package-level let mut is walked where it lies,
		// as any array with a place, and each element is read a word at
		// a time (SPEC §11.18): its read is the variable's own, which
		// genExpr's whole-value read (DX_GLOAD, no lvalue) is not the
		// way to (#2328).
		shared := ii.Kind == checker.IterArray && g.sharedGlobal(s.Iter) != nil
		var coll string
		if shared {
			coll = g.forCopy(s, g.genPlace(s.Iter))
		} else {
			coll = g.forCopy(s, g.genExpr(s.Iter, false))
		}
		ct := g.tmp("c")
		if ii.Kind == checker.IterArray && (shared || g.isPlace(s.Iter) || g.throughHandle(s.Iter)) && !strings.Contains(coll, "({") {
			// An array that has a place is walked where it lies: each
			// round reads its element as it is then, so a body that
			// changes the array (which the checker allows, an array's
			// storage never moves) sees what the LLVM backend sees,
			// and the array is not copied to be read.
			g.w("%s *%s = &%s;", g.cType(g.typeOf(s.Iter)), ct, coll)
			ct = "(*" + ct + ")"
		} else {
			g.w("%s %s = %s;", g.cType(g.typeOf(s.Iter)), ct, coll)
		}
		idx := g.tmp("i")
		var length, at string
		switch ii.Kind {
		case checker.IterSlice:
			length, at = ct+".len", ct+".ptr["+idx+"]"
		case checker.IterArray:
			length, at = fmt.Sprint(types.Underlying(g.typeOf(s.Iter)).(*types.Array).Len), ct+".a["+idx+"]"
		case checker.IterList:
			length, at = ct+".len", ct+".items["+idx+"]"
		}
		if g.unrolls(s) {
			g.w("DX_UNROLL_FULL")
		}
		sc.header = false
		g.w("for (dx_size %s = 0; %s < %s; %s++) {", idx, idx, length, idx)
		g.fn.indent++
		g.pushScope(false, "")
		if shared {
			el := g.tmp("ge")
			g.w("%s %s = DX_GLOAD(%s, %s);", g.cType(elem), el, g.cType(elem), at)
			at = el
		}
		if ii.Enumerated {
			// for (i, x) in enumerate(xs): the index, then the element.
			tp := s.Pattern.(*ast.TuplePat)
			g.bindPattern(tp.Elems[0], types.Typ[types.Int], "((dx_int)"+idx+")", false)
			g.bindPattern(tp.Elems[1], elem, at, false)
		} else {
			g.bindPattern(s.Pattern, elem, at, false)
		}
		g.fxRound(round)
		g.genBlockStmts(s.Body.Stmts)
		g.popScope()
	case checker.IterMap, checker.IterSet:
		// Every used slot of the table; a set is its map's keys.
		coll := g.forCopy(s, g.genExpr(s.Iter, false))
		ct := g.tmp("c")
		g.w("%s %s = %s;", g.cType(g.typeOf(s.Iter)), ct, coll)
		m := ct
		if ii.Kind == checker.IterSet {
			m = ct + "." + fieldC("m")
		}
		idx := g.tmp("i")
		sc.header = false
		g.w("for (dx_size %s = 0; %s < %s.cap; %s++) {", idx, idx, m, idx)
		g.fn.indent++
		g.w("if (!%s.used[%s]) continue;", m, idx)
		g.pushScope(false, "")
		if ii.Kind == checker.IterMap {
			pair := g.tmp("e")
			g.w("%s %s = { ._0 = %s.ents[%s].key, ._1 = %s.ents[%s].val };", g.cType(elem), pair, m, idx, m, idx)
			g.bindPattern(s.Pattern, elem, pair, false)
		} else {
			g.bindPattern(s.Pattern, elem, fmt.Sprintf("%s.ents[%s].key", m, idx), false)
		}
		g.fxRound(round)
		g.genBlockStmts(s.Body.Stmts)
		g.popScope()
	case checker.IterChan:
		ch := g.genExpr(s.Iter, false)
		sc.header = false
		g.w("for (;;) {")
		g.fn.indent++
		g.pushScope(false, "")
		v := g.tmp("v")
		g.w("%s %s;", g.cType(elem), v)
		g.w("if (!dx_chan_recv(%s, &%s)) break;", ch, v)
		g.bindPattern(s.Pattern, elem, v, true)
		g.fxRound(round)
		g.genBlockStmts(s.Body.Stmts)
		g.popScope()
	case checker.IterNext:
		itT := g.typeOf(s.Iter)
		var itPlace string
		if id, ok := s.Iter.(*ast.Ident); ok {
			itPlace = g.genPlace(id)
		} else {
			val := g.genExpr(s.Iter, true)
			base := g.tmp("it")
			itPlace = g.frameSlot(g.cType(itT), base)
			cv := &cvar{name: itPlace, typ: itT, owned: true, live: g.frameSlot("bool", base+"_live"), inFrame: true}
			g.w("%s = %s;", itPlace, val)
			g.w("%s = 1;", cv.live)
			g.addCleanup(cleanup{v: cv})
		}
		nextInst := g.methodInstance(itT, "next", ii.NextFn, nil)
		optT := g.subst(ii.NextSig.Result)
		sc.header = false
		g.w("for (;;) {")
		g.fn.indent++
		g.pushScope(false, "")
		// next takes its receiver by mut: the iterator's own storage,
		// or, for a ref mut T iterated, the T behind the handle, held
		// exclusively for the call as a mut method call through a
		// handle holds it (dx_xl_begin_n).
		recv, held := "&"+itPlace, ""
		if ii.Derefs > 0 {
			recv, held = "&"+itPlace+"->val", itPlace
		}
		if held != "" {
			g.w("dx_xl_begin_n(&%s->hdr, 0);", held)
		}
		if _, discard := s.Pattern.(*ast.WildcardPat); discard && g.skipsElements(nextInst) {
			// The element is never bound: advance without building,
			// copying and dropping it.
			if held != "" {
				sk := g.tmp("sk")
				g.w("bool %s = %s_skip(%s);", sk, nextInst.name, recv)
				g.w("dx_xl_end_n(&%s->hdr, 0);", held)
				g.w("if (!%s) break;", sk)
			} else {
				g.w("if (!%s_skip(%s)) break;", nextInst.name, recv)
			}
		} else {
			o := g.tmp("o")
			g.w("%s %s = %s(%s);", g.cType(optT), o, nextInst.name, recv)
			if held != "" {
				g.w("dx_xl_end_n(&%s->hdr, 0);", held)
			}
			g.w("if %s break;", g.optIsNone(optT, o))
			g.bindPattern(s.Pattern, elem, g.optPayload(optT, o), !ii.Borrowed)
		}
		g.fxRound(round)
		g.genBlockStmts(s.Body.Stmts)
		g.popScope()
	}
	g.w("%s:;", sc.cont)
	g.fn.indent--
	g.w("}")
	g.w("%s:;", sc.brk)
	g.popScope()
}

// neverTurns reports whether a loop body always leaves the loop at its
// end: by a break, a return, a continue of an enclosing loop, or a call
// that does not come back. Such a loop runs its body once at most, and
// gcc warns ("ignoring loop annotation") when asked to unroll it.
func (g *Gen) neverTurns(body []ast.Stmt, label string) bool {
	if len(body) == 0 {
		return false
	}
	switch s := body[len(body)-1].(type) {
	case *ast.ReturnStmt, *ast.BreakStmt:
		return true
	case *ast.ContinueStmt:
		return s.Label != "" && s.Label != label
	case *ast.ExprStmt:
		return isNever(g.typeOf(s.X))
	case *ast.Block:
		return g.neverTurns(s.Stmts, label)
	case *ast.IfStmt:
		if s.Else == nil || !g.neverTurns(s.Then.Stmts, label) {
			return false
		}
		return g.neverTurns([]ast.Stmt{s.Else}, label)
	}
	return false
}

func (g *Gen) genWhile(s *ast.WhileStmt) {
	round := g.fxLoop(s.Attrs, s.Label, s.At)
	sc := g.pushScope(true, s.Label)
	g.w("for (;;) {")
	g.fn.indent++
	g.pushScope(false, "")
	if s.Let != nil {
		// The subject's temporaries are made anew each round, in the
		// round's C scope: each round drops its own, when it ends, when
		// the pattern fails, and on a break or a continue (dropPending
		// finds the list below the statements of the body).
		g.pushTemps()
		st := g.subjectType(s.Cond)
		subj, owned := g.matchSubjectOwn(s.Cond, s.Own)
		unmatched := ""
		if owned {
			// Nothing binds the subject that ends the loop.
			unmatched = g.dropStmt(g.subjectType(s.Cond), subj)
		}
		g.w("if (!(%s)) {", g.patternCond(s.Let, st, subj))
		g.fn.indent++
		if unmatched != "" {
			g.w("%s", unmatched)
		}
		g.emitScopeCleanups(g.fn.scopes[len(g.fn.scopes)-1])
		g.dropTemps(false)
		g.w("goto %s;", sc.brk)
		g.fn.indent--
		g.w("}")
		g.bindPattern(s.Let, st, subj, owned)
	} else {
		// The condition is computed into a bool before its temporaries
		// are dropped, as an if's is: dropping them first freed what a
		// call in the condition was passed, while (!f(x.copy())), before
		// the call read it.
		g.pushTemps()
		cond := g.genExpr(s.Cond, false)
		if len(g.fn.temps) > 0 {
			cv := g.tmp("c")
			g.w("bool %s = %s;", cv, cond)
			cond = cv
			g.flushTemps()
		}
		g.popTemps()
		g.w("if (!(%s)) goto %s;", cond, sc.brk)
	}
	g.fxRound(round)
	g.genBlockStmts(s.Body.Stmts)
	g.popScope()
	if s.Let != nil {
		g.flushTemps()
		g.popTemps()
	}
	g.w("%s:;", sc.cont)
	g.fn.indent--
	g.w("}")
	g.w("%s:;", sc.brk)
	g.popScope()
}

// fxRound writes what a round of a loop under @bound(n) runs first in
// a build for the sanitizer, fxLoop's.
func (g *Gen) fxRound(round string) {
	if round != "" {
		g.w("%s", round)
	}
}

func (g *Gen) genLoop(s *ast.LoopStmt) {
	round := g.fxLoop(s.Attrs, s.Label, s.At)
	sc := g.pushScope(true, s.Label)
	g.w("for (;;) {")
	g.fn.indent++
	g.pushScope(false, "")
	g.fxRound(round)
	g.genBlockStmts(s.Body.Stmts)
	g.popScope()
	g.w("%s:;", sc.cont)
	g.fn.indent--
	g.w("}")
	g.w("%s:;", sc.brk)
	g.popScope()
}

func (g *Gen) genWith(s *ast.WithStmt) {
	g.w("{")
	g.fn.indent++
	g.pushScope(false, "")
	for _, b := range s.Bindings {
		v := g.info.Defs[b]
		t := g.subst(v.Type)
		cv := g.newLocal(v, t)
		val := g.genExpr(b.Value, true)
		g.declLocal(cv, val)
		if cv.owned {
			g.w("%s = 1;", cv.live)
			g.addCleanup(cleanup{v: cv})
		}
	}
	g.genBlockStmts(s.Body.Stmts)
	g.popScope()
	g.fn.indent--
	g.w("}")
}

// genSelect builds the case table and lets the runtime choose.
func (g *Gen) genSelect(s *ast.SelectStmt) {
	hasDefault := false
	var cases []*ast.SelectCase
	for _, cs := range s.Cases {
		if cs.Default {
			hasDefault = true
			continue
		}
		cases = append(cases, cs)
	}
	tbl := g.tmp("sel")
	g.w("dx_sel_case %s[%d];", tbl, max(len(cases), 1))
	// Evaluate channels and send values up front; receive slots are
	// declared per case.
	slots := make([]string, len(cases))
	for i, cs := range cases {
		if cs.Send != nil {
			ch := g.genExpr(cs.Send.Chan, false)
			ct := types.Underlying(g.typeOf(cs.Send.Chan)).(*types.Chan)
			val := g.coerce(g.genExpr(cs.Send.Value, true), g.typeOf(cs.Send.Value), ct.Elem)
			slot := g.tmp("sv")
			g.w("%s %s = %s;", g.cType(ct.Elem), slot, val)
			// What it offered, gone into the channel or dropped below,
			// is wiped where the select's scope ends (#1725).
			g.addLentWipe(slot, ct.Elem)
			if fn := g.shareFn(ct.Elem); fn != "" {
				g.w("%s(&%s);", fn, slot)
			}
			g.w("%s[%d] = (dx_sel_case){ %s, 1, &%s, false };", tbl, i, ch, slot)
			slots[i] = slot
		} else {
			ch := g.genExpr(cs.Recv, false)
			ct := types.Underlying(g.typeOf(cs.Recv)).(*types.Chan)
			slot := g.tmp("rv")
			g.w("%s %s;", g.cType(ct.Elem), slot)
			// The slot the runtime writes what it received into, wiped
			// where the select's scope ends (#1725).
			g.addLentWipe(slot, ct.Elem)
			g.w("%s[%d] = (dx_sel_case){ %s, 0, &%s, false };", tbl, i, ch, slot)
			slots[i] = slot
		}
	}
	chosen := g.tmp("ch")
	g.w("int %s = dx_select(%s, %d, %v);", chosen, tbl, len(cases), hasDefault)
	// A value offered by a send case that was not the one taken went
	// nowhere: it was moved into its slot, so it is dropped from there.
	for i, cs := range cases {
		if cs.Send == nil {
			continue
		}
		ct := types.Underlying(g.typeOf(cs.Send.Chan)).(*types.Chan)
		if d := g.dropStmt(ct.Elem, slots[i]); d != "" {
			g.w("if (%s != %d) { %s }", chosen, i, d)
		}
	}
	g.w("switch (%s) {", chosen)
	for i, cs := range cases {
		g.w("case %d: {", i)
		g.fn.indent++
		g.pushScope(false, "")
		if cs.Send == nil {
			ct := types.Underlying(g.typeOf(cs.Recv)).(*types.Chan)
			if cs.Bind != nil {
				// The binding is Option[T]: None when the channel is closed.
				optT := g.optionType.Instantiate([]types.Type{ct.Elem})
				o := g.tmp("o")
				g.w("%s %s; if (%s[%d].ok) { %s } else { %s }", g.cType(optT), o, tbl, i, g.optSetSome(optT, o, slots[i]), g.optSetNone(optT, o))
				// The Option built of the slot, which the binding takes
				// a copy of: wiped where the arm ends (#1725).
				g.addLentWipe(o, optT)
				g.bindPattern(cs.Bind, optT, o, true)
			} else {
				if d := g.dropStmt(ct.Elem, slots[i]); d != "" {
					g.w("if (%s[%d].ok) { %s }", tbl, i, d)
				}
			}
		}
		g.genBlockStmts(cs.Body)
		g.popScope()
		g.w("break; }")
		g.fn.indent--
	}
	for _, cs := range s.Cases {
		if !cs.Default {
			continue
		}
		g.w("default: {")
		g.fn.indent++
		g.pushScope(false, "")
		g.genBlockStmts(cs.Body)
		g.popScope()
		g.w("break; }")
		g.fn.indent--
	}
	g.w("}")
}

// ---------------------------------------------------------------------------
// spawn and closures

// ---------------------------------------------------------------------------
// Places

// genPlace returns a C lvalue for an assignable expression.
// isPlace reports whether e denotes storage that can be read and written
// in place: a variable, a field of a place, an element of a place. An
// index or field read of a place then needs no copy of the whole
// aggregate, and a write through it lands in the original.
func (g *Gen) isPlace(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.Ident:
		v, ok := g.info.Uses[x].(*types.Var)
		return ok && v != nil && (g.fn.vars[v] != nil || g.globalVar(v) != nil)
	case *ast.ParenExpr:
		return g.isPlace(x.X)
	case *ast.SelectorExpr:
		sel := g.info.Selections[x]
		if sel != nil && sel.Kind == checker.SelPkgMember {
			v, ok := sel.Obj.(*types.Var)
			return ok && g.globalVar(v) != nil
		}
		return sel != nil && sel.Kind == checker.SelField && sel.Bits == nil && !sel.Raw && sel.Derefs == 0 && g.isPlace(x.X)
	case *ast.IndexExpr:
		if g.info.IndexMuts[x] != nil {
			return true // m[i, j] changed: where index_mut points
		}
		if g.info.OpCalls[x] != nil {
			return false // m[i, j] that is a call of index(): a value
		}
		if _, ok := x.Index[0].(*ast.RangeExpr); ok {
			return false
		}
		if b, ok := types.Underlying(g.typeOf(x.X)).(*types.Basic); ok && (b.Kind == types.String || b.Kind == types.Bytes) {
			return false
		}
		return g.isPlace(x.X)
	case *ast.UnaryExpr:
		return x.Op == token.MUL
	}
	return false
}

func (g *Gen) genPlace(e ast.Expr) string {
	if op := g.info.FieldOps[e]; op != nil && op.Op == "get" {
		return g.genFieldOp(op)
	}
	switch x := e.(type) {
	case *ast.Ident:
		v, _ := g.info.Uses[x].(*types.Var)
		cv := g.fn.vars[v]
		if cv == nil {
			cv = g.globalVar(v)
		}
		if cv == nil {
			g.unsupported("variable " + x.Name)
			return x.Name
		}
		if cv.ptr {
			return "(*" + cv.name + ")"
		}
		return cv.name
	case *ast.ParenExpr:
		return g.genPlace(x.X)
	case *ast.SelectorExpr:
		sel := g.info.Selections[x]
		if sel != nil && sel.Kind == checker.SelPkgMember {
			if v, ok := sel.Obj.(*types.Var); ok {
				if cv := g.globalVar(v); cv != nil {
					if cv.ptr {
						return "(*" + cv.name + ")"
					}
					return cv.name
				}
			}
		}
		if sel == nil || sel.Kind != checker.SelField {
			g.unsupported("assigning through this selector")
			return "0"
		}
		if sel.Raw {
			return fmt.Sprintf("%s->%s", g.genExpr(x.X, false), selFieldC(x, sel.Field))
		}
		if sel.Derefs > 0 {
			ht := g.typeOf(x.X)
			reading := g.fn.reading > 0
			h := g.xlHold(x, ht, g.genExpr(x.X, false))
			if _, held := g.info.XlBorrow[x].(checker.XlOp); held && !reading {
				// Passed by & and counted for the call, which checks
				// the box when it takes it (xlExclBegin).
				return g.boxSel(sel, fmt.Sprintf("%s->val.%s", h, selFieldC(x, sel.Field)), !reading)
			}
			if r, ok := ht.(*types.Ref); ok && r.Mut && !reading {
				// A place to change: the box may hold the borrows the
				// checker counted, and no other.
				return g.boxSel(sel, fmt.Sprintf("(*({ %s h_ = %s; dx_xl_check_n(&h_->hdr, %d); &h_->val.%s; }))", g.cType(ht), h, g.info.XlHeld[x], selFieldC(x, sel.Field)), true)
			}
			return g.boxSel(sel, fmt.Sprintf("%s->val.%s", h, selFieldC(x, sel.Field)), !reading)
		}
		var base string
		if g.isPlace(x.X) || g.throughHandle(x.X) {
			base = g.genPlace(x.X)
		} else {
			base = g.genExpr(x.X, false)
		}
		// A boxed field's cell is made unique before it is changed
		// (boxed.go); read, it is looked through.
		return g.boxSel(sel, fmt.Sprintf("%s.%s", base, selFieldC(x, sel.Field)), g.fn.reading == 0)
	case *ast.IndexExpr:
		if call := g.info.IndexMuts[x]; call != nil {
			return "(*" + g.genExpr(call, false) + ")" // the place index_mut returns
		}
		if op := (checker.XlOp{Expr: x}); g.fn.reading > 0 && g.info.XlTemps[x] && g.fn.xlScope[op] == nil {
			// An element read where it lies, of a collection that
			// counts a borrow while the index is evaluated: located
			// now, so that the count ends with the index.
			g.xlBinding(op)
			p := g.genPlace(x)
			delete(g.fn.xlScope, op)
			if len(g.fn.xlTemps[op]) == 0 {
				return p
			}
			return "(*" + g.xlFinish(op, "&"+p) + ")"
		}
		var base string
		if g.isPlace(x.X) || g.throughHandle(x.X) {
			// A collection behind a handle is a place too: an element
			// changed there checks the borrows of the object.
			base = g.genPlace(x.X)
		} else {
			base = g.genExpr(x.X, false)
			if xt := g.typeOf(x.X); isMapType(xt) {
				// The lookup takes the map's address; a copy of the
				// header reaches the same entries.
				b := g.tmp("b")
				g.w("%s %s = %s;", g.cType(xt), b, base)
				base = b
			}
		}
		idx := g.indexValue(x.Index[0])
		at := g.elementAt(g.typeOf(x.X), base, idx, g.indexProven(x), x.Index[0].Pos())
		if g.fn.reading == 0 && (g.isPlace(x.X) || g.throughHandle(x.X)) && g.changeable(x.X) && !g.hoistedKey(g.fn.uniq, x.X) {
			// An element to change, or to lend to a change: the list's
			// buffer is made its own first (listMut).
			if m := g.listMut(g.typeOf(x.X), base); m != "" {
				return fmt.Sprintf("(*({ %s &%s; }))", m, at)
			}
		}
		return at
	case *ast.UnaryExpr:
		if x.Op == token.MUL {
			return "(*" + g.genExpr(x.X, false) + ")"
		}
	}
	switch e.(type) {
	case *ast.CallExpr, *ast.TryExpr, *ast.OrExpr, *ast.MatchExpr, *ast.IfExpr, *ast.BlockExpr, *ast.StructLit:
		// A value that is no place, as the receiver of a mut method
		// called on a temporary (make()?.next()): it is given a slot
		// for the statement, the method changes it there, and it is
		// dropped with the statement's other temporaries.
		v := g.genExpr(e, false)
		if isLvaluePath(v) {
			// Already held for the statement: a hoisted temporary, or
			// the payload of one (q.u.v_Ok._0 after a ?).
			return v
		}
		return g.ownedTemp(g.typeOf(e), v, false)
	}
	g.unsupported(fmt.Sprintf("the assignment target at %s", e.Pos()))
	return "0"
}

// indexValue generates an index. One that runs code is computed where
// it is written, so that the indices of xs[f()][g()] run in that order
// and before anything written after them.
func (g *Gen) indexValue(e ast.Expr) string {
	v := g.genExpr(e, false)
	if simpleExpr(e) {
		return v
	}
	return g.pinNow(v, e)
}

// throughHandle reports whether e selects a field through a counted
// handle, possibly under further fields and elements: h.a.b,
// h.list[1].
func (g *Gen) throughHandle(e ast.Expr) bool {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.IndexExpr:
			if g.info.OpCalls[x] != nil {
				return false
			}
			if _, ok := x.Index[0].(*ast.RangeExpr); ok {
				return false
			}
			if b, ok := types.Underlying(g.typeOf(x.X)).(*types.Basic); ok && (b.Kind == types.String || b.Kind == types.Bytes) {
				return false
			}
			e = x.X
		case *ast.SelectorExpr:
			sel := g.info.Selections[x]
			if sel == nil || sel.Kind != checker.SelField || sel.Raw {
				return false
			}
			if sel.Derefs > 0 {
				return true
			}
			e = x.X
		default:
			return false
		}
	}
}

// readPlace is genPlace for a place that is only read: reached through
// a ref mut handle, it checks nothing, as any other read.
func (g *Gen) readPlace(e ast.Expr) string {
	g.fn.reading++
	p := g.genPlace(e)
	g.fn.reading--
	return p
}

// elementAt returns an lvalue for element idx of a collection with a
// bounds check, or without one when the index is proven to be within
// it (bounds.go).
func (g *Gen) elementAt(t types.Type, base, idx string, proven bool, at token.Pos) string {
	switch u := types.Underlying(t).(type) {
	case *types.Slice:
		if proven {
			return fmt.Sprintf("%s.ptr[%s]", base, idx)
		}
		return fmt.Sprintf("(*({ dx_size i_ = %s; dx_bounds_s(i_, %s.len, %s); &%s.ptr[i_]; }))", idx, base, g.site(at), base)
	case *types.Array:
		if proven {
			return fmt.Sprintf("%s.a[%s]", base, idx)
		}
		return fmt.Sprintf("(*({ dx_size i_ = %s; dx_bounds_s(i_, %d, %s); &%s.a[i_]; }))", idx, u.Len, g.site(at), base)
	case *types.Opaque:
		if u.Name == "Simd" {
			// A lane: a vector's element is no object, so the index is
			// checked inside the subscript, never through its address.
			_, n := g.simdShape(t)
			if proven {
				return fmt.Sprintf("%s.a[%s]", base, idx)
			}
			return fmt.Sprintf("%s.a[({ dx_size i_ = %s; dx_bounds(i_, %d); i_; })]", base, idx, n)
		}
		if u.Name == "List" {
			if proven {
				return fmt.Sprintf("%s.items[%s]", base, idx)
			}
			return fmt.Sprintf("(*({ dx_size i_ = %s; dx_bounds_s(i_, %s.len, %s); &%s.items[i_]; }))", idx, base, g.site(at), base)
		}
		if n, ok := t.(*types.Named); ok && isMapType(t) {
			// base is addressable: a place, or a temporary of the caller's.
			return fmt.Sprintf("(*({ %s k_ = %s; %s(&%s, &k_); }))", g.cType(n.Args[0]), idx, g.mapAtFn(n), base)
		}
	}
	g.unsupported("indexing " + t.String())
	return "0"
}

// ---------------------------------------------------------------------------
// Expressions

// genExpr emits the statements an expression needs and returns a C
// expression for its value. consume says the caller takes ownership.
// ---------------------------------------------------------------------------
// Evaluation order
//
// Operands are evaluated left to right, as written (SPEC §2.9). C leaves
// the order of an operator's operands and of a call's arguments open,
// and what genExpr returns for an operand is often a C expression that
// is only computed where it ends up, after the statements that later
// operands emit. So an operand followed by one that may run code or
// trap is computed into a temporary first.

// simpleExpr reports whether evaluating e runs no code and cannot trap:
// a literal, a variable, or a field path under one.
func simpleExpr(e ast.Expr) bool {
	switch x := e.(type) {
	case nil:
		return true
	case *ast.ParenExpr:
		return simpleExpr(x.X)
	case *ast.BasicLit, *ast.Ident:
		return true
	case *ast.SelectorExpr:
		return simpleExpr(x.X)
	case *ast.UnaryExpr:
		return x.Op == token.AND && simpleExpr(x.X)
	}
	return false
}

// constExpr reports whether e is a literal, whose value is the same
// whenever it is computed.
func constExpr(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return constExpr(x.X)
	case *ast.BasicLit:
		return true
	}
	return false
}

// codeFree reports whether evaluating e runs no code: no call, nothing
// changed, nothing allocated, so that its value is the same wherever
// between the operands around it it is computed. traps is whether it
// may still panic, on an index out of range or integer arithmetic that
// overflows, divides by zero or shifts too far (SPEC §4.3). Operators
// count only on the built-in numbers, bools and runes, and a comparison
// on those and strings: a user type's operator or compare() is a call.
func (g *Gen) codeFree(e ast.Expr) (ok, traps bool) {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return g.codeFree(x.X)
	case *ast.BasicLit, *ast.Ident:
		return true, false
	case *ast.SelectorExpr:
		if simpleExpr(x) {
			return true, false
		}
		return false, false
	case *ast.UnaryExpr:
		if g.info.OpCalls[x] != nil {
			return false, false
		}
		ok, traps := g.codeFree(x.X)
		if !ok {
			return false, false
		}
		switch x.Op {
		case token.AND:
			return simpleExpr(x.X), false
		case token.NOT, token.TILDE:
			return builtinOperand(g.typeOf(x.X)), traps
		case token.SUB:
			b := builtinNumber(g.typeOf(x.X))
			if b == nil {
				return false, false
			}
			// Negating the smallest signed value overflows.
			return true, traps || !isFloatKind(b)
		}
		return false, false
	case *ast.BinaryExpr:
		if g.info.OpCalls[x] != nil {
			return false, false
		}
		lok, ltraps := g.codeFree(x.X)
		rok, rtraps := g.codeFree(x.Y)
		if !lok || !rok {
			return false, false
		}
		traps := ltraps || rtraps
		ot := g.typeOf(x.X)
		switch x.Op {
		case token.LAND, token.LOR:
			return true, traps
		case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
			if b, isBasic := ot.(*types.Basic); isBasic && (builtinOperand(b) || b.Kind == types.String) {
				return true, traps
			}
			return false, false
		case token.ADD, token.SUB, token.MUL, token.QUO, token.REM:
			b := builtinNumber(ot)
			if b == nil {
				return false, false
			}
			return true, traps || !isFloatKind(b)
		case token.AND, token.OR, token.XOR:
			if builtinNumber(ot) == nil || isFloatKind(basicOf(ot)) {
				return false, false
			}
			return true, traps
		case token.SHL, token.SHR:
			if builtinNumber(ot) == nil {
				return false, false
			}
			if b := basicOf(ot); b != nil && litBelow(x.Y, shiftKinds[b.Name].bits) {
				// A count written as a number below the width: the shift
				// cannot fail its check (constShift writes it without one).
				return true, traps
			}
			return true, true
		}
		return false, false
	case *ast.CallExpr:
		// T.wrapping_add, _sub or _mul of an integer of 64 bits or
		// fewer: one C expression, defined for every input (genIntOp).
		ci := g.info.Calls[x]
		if ci == nil || ci.Kind != checker.CallIntOp || g.info.Erased[x] != nil || len(ci.Args) != 2 {
			return false, false
		}
		mode, op, ok := checker.IntOp(ci.Conv)
		if !ok || mode != "wrapping" || (op != "add" && op != "sub" && op != "mul") || wideKind(g.subst(ci.ConvType)) != "" {
			return false, false
		}
		traps := false
		for _, a := range ci.Args {
			aok, atraps := g.codeFree(a)
			if !aok {
				return false, false
			}
			traps = traps || atraps
		}
		return true, traps
	case *ast.IndexExpr:
		// An element of an array, a slice or a string, read where it
		// lies: a bounds check and a load. A list's or a map's index is
		// a call.
		switch t := g.typeOf(x.X).(type) {
		case *types.Array, *types.Slice:
		case *types.Basic:
			if t.Kind != types.String {
				return false, false
			}
		default:
			return false, false
		}
		if len(x.Index) != 1 {
			return false, false
		}
		cok, _ := g.codeFree(x.X)
		iok, _ := g.codeFree(x.Index[0])
		if !cok || !iok || builtinNumber(g.typeOf(x.Index[0])) == nil {
			return false, false
		}
		return true, true
	}
	return false, false
}

// litBelow reports whether e is an integer literal from 0 to bits less
// one; bits 0 (a kind not in shiftKinds) is never.
func litBelow(e ast.Expr, bits int64) bool {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.INT || bits == 0 {
		return false
	}
	n, err := strconv.ParseInt(strings.ReplaceAll(lit.Lit, "_", ""), 0, 64)
	return err == nil && n >= 0 && n < bits
}

// builtinNumber returns t as a built-in integer or float type, not a
// type of the program's own, or nil.
func builtinNumber(t types.Type) *types.Basic {
	b, ok := t.(*types.Basic)
	if !ok {
		return nil
	}
	if isFloatKind(b) || b.Kind == types.Rune || intBitsKnown(b) {
		return b
	}
	return nil
}

// builtinOperand is builtinNumber or bool.
func builtinOperand(t types.Type) bool {
	if b, ok := t.(*types.Basic); ok && b.Kind == types.Bool {
		return true
	}
	return builtinNumber(t) != nil
}

// intBitsKnown reports whether b is one of the built-in integers.
func intBitsKnown(b *types.Basic) bool {
	switch b.Kind {
	case types.Int, types.Offset, types.Size, types.I8, types.I16, types.I32, types.I64, types.I128,
		types.U8, types.U16, types.U32, types.U64, types.U128, types.UntypedInt:
		return true
	}
	return false
}

// pin computes the operand e, whose C expression is v, into a
// temporary now, when the order between it and an operand evaluated
// after it can be told and the later one is not a constant. It can be
// told when one of the two runs code, which may change what the other
// reads or do what the other's panic would keep from being done, or
// when both may trap, as which panic comes first tells it. Two operands
// that run no code, of which one at most may trap, are left where they
// are: x*x + y*y on floats is computed as it is written in C. A value
// is pinned by its bits: a borrow stays a borrow and an owned value
// keeps its one owner.
func (g *Gen) pin(v string, e ast.Expr, after ...ast.Expr) string {
	for _, a := range after {
		if a == nil || constExpr(a) || (simpleExpr(e) && simpleExpr(a)) {
			continue
		}
		eok, etraps := g.codeFree(e)
		aok, atraps := g.codeFree(a)
		if eok && aok && !(etraps && atraps) {
			continue
		}
		return g.pinNow(v, e)
	}
	return v
}

// pinNow computes the operand e into a temporary unless it is a
// constant, a function, or has no value.
func (g *Gen) pinNow(v string, e ast.Expr) string {
	if v == "" || e == nil || constExpr(e) || g.info.FuncRefs[e] != nil {
		return v
	}
	if _, isLit := e.(*ast.FuncLit); isLit {
		return v
	}
	if g.info.Types[e] == nil {
		return v
	}
	t := g.typeOf(e)
	if t == nil || isUnit(t) || isNever(t) {
		return v
	}
	if _, isSig := t.(*types.Signature); isSig {
		return v
	}
	name := g.tmp("o")
	g.w("__auto_type %s = %s;", name, v)
	if g.fn.pinWipes && wipesLentCopy(t) {
		// An interface or closure call's argument that holds a secret, a struct of
		// @secret fields, an array of secrets or a value with something
		// to drop that holds one (a Cipher): the C compiler keeps this
		// copy of it beside the one it passes by value (gcc 16 a
		// trivial one's at -O0 and -O2, gcc 13 a Cipher's at -O2),
		// wiped where the statement ends (#1725). One with something to
		// drop is a bitwise copy of a value the statement drops after
		// this wipe, so nothing reads it once wiped.
		g.moveWipeTemp(name, t)
	}
	return name
}

// writtenOrder returns the indices of exprs in the order the
// expressions are written in the source: the arguments of a call are
// stored by parameter, and named ones may be written in another order.
func writtenOrder(exprs []ast.Expr) []int {
	order := make([]int, 0, len(exprs))
	for i, e := range exprs {
		if e != nil {
			order = append(order, i)
		}
	}
	sort.SliceStable(order, func(a, b int) bool {
		pa, pb := exprs[order[a]].Pos(), exprs[order[b]].Pos()
		if pa.Line != pb.Line {
			return pa.Line < pb.Line
		}
		return pa.Col < pb.Col
	})
	return order
}

// inOrder generates the operands exprs in the order they are written,
// whatever order they are stored in, and pins each one whose order with
// a later operand can be told. gen(i) generates operand i; a nil
// expression is skipped.
func (g *Gen) inOrder(exprs []ast.Expr, gen func(i int) string) []string {
	order := writtenOrder(exprs)
	vals := make([]string, len(exprs))
	for k, i := range order {
		var after []ast.Expr
		for _, j := range order[k+1:] {
			after = append(after, exprs[j])
		}
		vals[i] = g.pin(gen(i), exprs[i], after...)
	}
	return vals
}

func (g *Gen) genExpr(e ast.Expr, consume bool) string {
	if lit := g.info.Literals[e]; lit != nil {
		return g.genLiteral(lit, consume)
	}
	if g.sharedGlobal(e) != nil {
		// A package-level let mut's place: each word read atomically
		// (globalatomic.go, SPEC §11.18).
		return g.sharedRead(e)
	}
	if consume && g.valueCopy(e) {
		// A value taken where its source stays: read, then copied.
		t := g.typeOf(e)
		v := g.genExpr(e, false)
		if isTrivial(t) {
			return v
		}
		g.noteOwn(e, "copy", "copied", t)
		// Copied now, into a value of its own: what follows, as the
		// drop of an assignment's old value (x = x), may free the
		// source.
		c, d := g.tmp("vc"), g.tmp("vd")
		g.w("%s %s = %s;", g.cType(t), c, v)
		g.w("%s %s = %s(&%s);", g.cType(t), d, g.copyFn(t), c)
		return d
	}
	if g.fn.reading > 0 {
		// An operand inside a place that is read is its own
		// expression: what it changes is checked.
		saved := g.fn.reading
		g.fn.reading = 0
		defer func() { g.fn.reading = saved }()
	}
	if g.info.XlTemps[e] {
		if _, fs := e.(*ast.FString); !fs {
			// An operand counts a borrow until e has been evaluated.
			op := checker.XlOp{Expr: e}
			g.xlBinding(op)
			v := g.genExpr0(e, consume)
			delete(g.fn.xlScope, op)
			return g.xlFinish(op, v)
		}
	}
	if consume && movesOutOfPlace(e) {
		if t := g.typeOf(e); t != nil && wipesMoveSource(t) {
			v := g.genExpr0(e, consume)
			if movedPlaceC.MatchString(v) {
				return g.moveWiped(t, v)
			}
			return v
		}
	}
	return g.genExpr0(e, consume)
}

// wipesMoveSource reports whether a move of a value of type t wipes the
// place it was moved out of (#1509): a value that holds secrets in its
// own bytes (types.StoresSecret) and is moved, not copied, which a
// trivial value is. Its bytes left where it was would lie in the
// function's frame until the function returns and the scrub runs.
func wipesMoveSource(t types.Type) bool {
	return !isTrivial(t) && types.StoresSecret(t)
}

// movesOutOfPlace reports whether e, consumed, is a move out of a place:
// a variable, or a field of one.
func movesOutOfPlace(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return movesOutOfPlace(x.X)
	case *ast.Ident:
		return true
	case *ast.SelectorExpr:
		return movesOutOfPlace(x.X)
	}
	return false
}

// movedPlaceC is a C lvalue of a place the function keeps: a local, a
// parameter, or one in the frame, and their fields. What else genExpr0
// gives for a consumed identifier (a package-level value's copy, a
// call's temporary) is no place of the function's to wipe.
var movedPlaceC = regexp.MustCompile(`^(l_|p_|f_\.)[A-Za-z0-9_.]*$`)

// moveWiped moves the value at place out through a temporary and wipes
// the place at once, as the move ends the value's life there (SPEC
// §4.6, #1509); the temporary is wiped at the end of the statement,
// once its value has gone where it was moved. What the C compiler
// copies on its own (an argument's area, a compound literal's) is not
// reached here: the scrub wipes it when the function returns.
func (g *Gen) moveWiped(t types.Type, place string) string {
	mv := g.tmp("mv")
	g.w("%s %s = %s; dx_ct_wipe(&%s, sizeof %s);", g.cType(t), mv, place, place, place)
	g.fn.temps = append(g.fn.temps, &cvar{name: mv, typ: t, moveWipe: true})
	return mv
}

func (g *Gen) genExpr0(e ast.Expr, consume bool) string {
	g.coverExpr(e)
	if f := g.info.Consts[e]; f != nil {
		return g.foldedConst(f, g.typeOf(e))
	}
	if op := g.info.FieldOps[e]; op != nil {
		return g.genFieldOp(op)
	}
	if op := g.info.VariantOps[e]; op != nil {
		return g.genVariantOp(op)
	}
	if lit := g.info.FnAdapts[e]; lit != nil {
		// A function that lends, where one that keeps is wanted: the
		// closure that stands for it (checker's fnadapt.go).
		return g.genExpr(lit, consume)
	}
	if c, ok := e.(*ast.CallExpr); ok {
		if am := g.info.ArenaMakes[c]; am != nil {
			return g.genArenaMake(c, am)
		}
		if kr := g.info.KernelRuns[c]; kr != nil {
			return g.genKernelRun(c, kr, consume)
		}
		if s, ok := g.groupIndex(c); ok {
			return s
		}
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return g.genExpr(x.X, consume)
	case *ast.Ident:
		return g.genIdent(x, consume)
	case *ast.BasicLit:
		return g.genLit(x)
	case *ast.FString:
		return g.genFString(x, consume)
	case *ast.CmdLit:
		return g.genExpr(g.info.Erased[x], consume) // the block that builds its Pipeline
	case *ast.CollectionLit:
		return g.genExpr(g.info.Erased[x], consume) // the block that builds the collection
	case *ast.UnaryExpr:
		return g.genUnary(x, consume)
	case *ast.BinaryExpr:
		return g.genBinary(x, consume)
	case *ast.SelectorExpr:
		return g.genSelector(x, consume)
	case *ast.IndexExpr:
		return g.genIndex(x, consume)
	case *ast.CallExpr:
		return g.genCall(x, consume)
	case *ast.StructLit:
		return g.genStructLit(x, consume)
	case *ast.TupleLit:
		return g.genTupleLit(x, consume)
	case *ast.ArrayLit:
		if inner := g.info.Erased[x]; inner != nil {
			return g.genExpr(inner, consume) // [] where a List is wanted: [T][]
		}
		return g.genArrayLit(x, consume)
	case *ast.TryExpr:
		return g.genTry(x, consume)
	case *ast.OrExpr:
		if v, ok := g.tagOr(x, consume); ok {
			return v
		}
		return g.genOr(x, consume)
	case *ast.MatchExpr:
		return g.genMatch(x, consume)
	case *ast.IfExpr:
		t := g.typeOf(x)
		if isUnit(t) || isNever(t) {
			g.genIf(x.If, "")
			return ""
		}
		res := g.tmp("v")
		g.w("%s %s;", g.cType(t), res)
		g.branchType(res, t)
		flag := g.borrowedResult(x, res, t)
		g.genIf(x.If, res)
		return g.branchResult(res, t, flag, consume)
	case *ast.BlockExpr:
		t := g.typeOf(x)
		if isUnit(t) || isNever(t) {
			// A block that leaves, such as `{ print(...); return }`,
			// has no value to hold: it runs as a statement.
			g.genStmt0(x.Block)
			return ""
		}
		res := g.tmp("v")
		g.w("%s %s;", g.cType(t), res)
		g.branchType(res, t)
		// A block whose value may be a borrow, of what lives outside
		// it, says at run time whether its result is to be dropped, as
		// an if's or a match's does: its tail is stored by its bits and
		// stays its owner's (#2020).
		flag := g.borrowedResult(x, res, t)
		g.w("{")
		g.fn.indent++
		g.pushScope(false, "")
		g.genBranch(x.Block, res)
		g.popScope()
		g.fn.indent--
		g.w("}")
		return g.branchResult(res, t, flag, consume)
	case *ast.ChanExpr:
		ct := g.typeOf(x).(*types.Chan)
		cp := "0"
		if x.Cap != nil {
			cp = g.genExpr(x.Cap, false)
		}
		drop := g.dropFn(ct.Elem)
		dropArg := "NULL"
		if drop != "" {
			dropArg = "(void (*)(void *))" + drop
		}
		return g.ownedTemp(ct, wipingChan(ct.Elem, fmt.Sprintf("dx_chan_new(sizeof(%s), %s, %s)", g.cType(ct.Elem), cp, dropArg)), consume)
	case *ast.ControlExpr:
		switch x.Kind {
		case token.RETURN:
			g.genReturn(x.Value)
		case token.BREAK:
			g.genBreak(x.Label)
		case token.CONTINUE:
			g.genContinue(x.Label)
		}
		return ""
	case *ast.FuncLit:
		return g.genClosure(x, consume)
	case *ast.RefExpr:
		rt := g.typeOf(x).(*types.Ref)
		box := g.boxName(rt.Elem)
		val := g.genExpr(x.X, true)
		b := g.tmp("bx")
		g.w("%s *%s = (%s *)dx_box_new(sizeof *%s);", box, b, box, b)
		if g.canCycle(rt.Elem) {
			g.w("%s->desc = &%s;", b, g.boxDesc(rt.Elem))
		}
		g.w("%s->val = %s;", b, val)
		return g.resultTemp(b, rt, consume)
	}
	g.unsupported(fmt.Sprintf("expression at %s", e.Pos()))
	return "0"
}

func isNever(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && b.Kind == types.Never
}

// genSortInline emits List.sort with the closure literal lit as a sort
// of its own, whose comparison calls the closure's code directly.
func (g *Gen) genSortInline(ci *checker.CallInfo, lit *ast.FuncLit) {
	recvT := g.typeOf(ci.Recv).(*types.Named)
	ct := g.cType(g.subst(recvT.Args[0]))
	place := g.genPlace(ci.Recv)
	fv := g.genClosure(lit, true)
	thunk := g.lastThunk
	fnType := g.subst(ci.Sig.Params[0].Type)
	fnT := g.cType(fnType)
	g.sortN++
	name := fmt.Sprintf("dxs_site%d", g.sortN)
	fmt.Fprintf(&g.funcs, "static inline bool %s_less(void *ctx, const %s *a, const %s *b) { %s *f = ctx; return %s(f->env, *a, *b); }\n", name, ct, ct, fnT, thunk)
	fmt.Fprintf(&g.funcs, "DX_DEFINE_SORT_DIRECT(%s, %s, %s_less, %d)\n\n", name, ct, name, sortWipe(g.subst(recvT.Args[0])))
	fmt.Fprintf(&g.protos, "static void %s(%s *a, dx_size n, void *ctx);\n", name, ct)
	less := g.tmp("less")
	g.w("%s %s = %s;", fnT, less, fv)
	if m := g.listMut(recvT, place); m != "" {
		g.w("%s", m)
	}
	g.w("%s(%s.items, %s.len, &%s);", name, place, place, less)
	if d := g.dropStmt(fnType, less); d != "" {
		g.w("%s", d)
	}
}

// genVariadicCall renders a call to a variadic C function on the system
// stack. The arguments' types differ per call site, so each site gets
// its own carrier struct and thunk; args holds the callee first, then the
// fixed arguments, and extra the variadic part.
func (g *Gen) genVariadicCall(sig *types.Signature, args []string, extra []ast.Expr) string {
	g.variadicN++
	name := fmt.Sprintf("dxv_%d", g.variadicN)
	st := g.ensureType(sig)
	fields := []string{fmt.Sprintf("%s_fp fp;", st)}
	var pass []string
	for i, p := range sig.Params {
		fields = append(fields, fmt.Sprintf(" %s a%d;", g.cType(p.Type), i))
		pass = append(pass, toCABI(p.Type, fmt.Sprintf("a->a%d", i)))
	}
	vals := append([]string{}, args...)
	for i, e := range extra {
		fields = append(fields, fmt.Sprintf(" %s v%d;", g.cType(g.typeOf(e)), i))
		pass = append(pass, fmt.Sprintf("a->v%d", i))
		vals = append(vals, g.genExpr(e, false))
	}
	assign, result := "", ""
	if sig.Result != nil {
		fields = append(fields, fmt.Sprintf(" %s r;", g.cType(sig.Result)))
		assign, result = "a->r = ", " a_.r;"
	}
	fmt.Fprintf(&g.protos, "struct %s_args { %s };\n", name, strings.Join(fields, ""))
	call := fmt.Sprintf("a->fp(%s)", strings.Join(pass, ", "))
	if sig.Result != nil {
		call = fromCABI(sig.Result, call)
	}
	g.protos.WriteString(g.thunkC(name, name+"_args", assign+call, sig.Result, true))
	carried := []types.Type{sig.Result}
	for _, p := range sig.Params {
		carried = append(carried, p.Type)
	}
	for _, e := range extra {
		carried = append(carried, g.typeOf(e))
	}
	if wipe := g.boundaryWipes("a_", nil, carried); wipe != "" {
		// What carried a secret into C is wiped once the call has
		// returned, the result read out first (#1793).
		if sig.Result != nil && types.StoresSecret(g.subst(sig.Result)) {
			// Read out into a temporary of the statement's, wiped where
			// it ends, with no copy of the call's own (#1811).
			rt := g.subst(sig.Result)
			t := g.tmp("vr")
			g.w("%s %s;", g.cType(rt), t)
			g.w("{ struct %s_args a_ = { %s }; dx_foreign_call(%s_thunk, &a_); %s = a_.r;%s }", name, strings.Join(vals, ", "), name, t, wipe)
			g.moveWipeTemp(t, rt)
			return t
		}
		if sig.Result != nil {
			result = fmt.Sprintf(" %s r_ = a_.r;%s r_;", g.cType(sig.Result), wipe)
		} else {
			result = wipe
		}
	}
	return fmt.Sprintf("({ struct %s_args a_ = { %s }; dx_foreign_call(%s_thunk, &a_);%s })", name, strings.Join(vals, ", "), name, result)
}

// funcRef renders a function handed to C as a pointer. A C function is
// its own symbol; a generated one gets a trampoline that moves back onto
// the task's stack before running it (SPEC §6.1, §9).
func (g *Gen) funcRef(x ast.Expr, f *types.Func) string {
	inst := g.instance(f, nil)
	if f.Extern != "" {
		return inst.name
	}
	// A C pointer type may be named, type Cmp = extern "c" fn(...).
	sig, ok := types.Underlying(g.subst(g.typeOf(x))).(*types.Signature)
	if !ok {
		return g.entryV(inst)
	}
	if sig.Extern == "" {
		// A closure value with no environment: the code is a thunk that
		// drops the environment argument and calls the function, its
		// unchecked body where it is a face (nopanic.go).
		if g.faceFor(x) == f {
			return fmt.Sprintf("(%s){ NULL, %s, NULL }", g.cType(sig), g.faceThunk(f, sig, true))
		}
		return fmt.Sprintf("(%s){ NULL, %s, NULL }", g.cType(sig), g.plainThunk(inst, f, sig, true))
	}
	if name, ok := g.callbacks[inst]; ok {
		return name
	}
	if g.callbacks == nil {
		g.callbacks = map[*fnInst]string{}
	}
	name := g.uniqueName("dxcb_" + sanitize(f.Name()))
	g.callbacks[inst] = name
	g.cFaces = true
	st := g.ensureType(sig)
	var params, args, inits []string
	for i, p := range sig.Params {
		params = append(params, fmt.Sprintf("%s a%d", g.cABIType(p.Type), i))
		args = append(args, fmt.Sprintf("a->a%d", i))
		inits = append(inits, ", "+fromCABI(p.Type, fmt.Sprintf("a%d", i)))
	}
	if len(params) == 0 {
		params = []string{"void"}
	}
	rt := g.resultCABIType(sig)
	assign, ret := "", ""
	if sig.Result != nil {
		assign, ret = "a->r = ", " return "+toCABI(sig.Result, "a.r")+";"
	}
	proto := fmt.Sprintf("static %s %s(%s);\n", rt, name, strings.Join(params, ", "))
	g.protos.WriteString(proto)
	if g.cbProtos == nil {
		g.cbProtos = map[string]string{}
	}
	g.cbProtos[name] = proto
	g.callbackThunk(name, st+"_args", assign+g.entryV(inst)+"("+strings.Join(args, ", ")+")", sig)
	named := map[string]types.Type{}
	carried := []types.Type{sig.Result}
	for i, p := range sig.Params {
		named[fmt.Sprintf("a%d", i)] = p.Type
		carried = append(carried, p.Type)
	}
	if wipe := g.boundaryWipes("a", named, carried); wipe != "" {
		// What C handed in, or is handed back, with a secret: this
		// wrapper's copies, on the C caller's stack where no scrub
		// reaches, are wiped before it returns (#1793).
		if sig.Result != nil {
			ret = fmt.Sprintf(" %s r_ = %s;%s return r_;", rt, toCABI(sig.Result, "a.r"), wipe)
		} else {
			ret = wipe
		}
	}
	fmt.Fprintf(&g.funcs, "static %s %s(%s) { struct %s_args a = { 0%s }; dx_callback_call(%s_thunk, &a);%s }\n",
		rt, name, strings.Join(params, ", "), st, strings.Join(inits, ""), name, ret)
	return name
}

// plainThunk writes, once per function, the closure code of a named
// function used as a fn value: it takes the environment the closure
// convention passes, ignores it, and calls the function. The LLVM
// backend's IR refers to the thunk by name, so there it is not static.
func (g *Gen) plainThunk(inst *fnInst, f *types.Func, sig *types.Signature, static bool) string {
	if name, ok := g.plainThunks[inst]; ok {
		return name
	}
	if g.plainThunks == nil {
		g.plainThunks = map[*fnInst]string{}
	}
	name := g.uniqueName("dxfr_" + sanitize(f.Name()))
	g.plainThunks[inst] = name
	params := []string{"void *env"}
	var args []string
	for i, p := range sig.Params {
		params = append(params, fmt.Sprintf("%s a%d", g.paramCType(p), i))
		args = append(args, fmt.Sprintf("a%d", i))
	}
	rt := g.resultCType(sig)
	ret := "return "
	if rt == "void" {
		ret = ""
	}
	linkage := "static "
	if !static {
		linkage = ""
	}
	if r := sig.Result; r != nil && g.resultByPtr(inst) {
		// A result that holds a secret comes back through the by-value
		// wrapper's r_ (entryV), which a C compiler that sees through
		// the fn value inlines into the caller: gcc 16 at -O2 left the
		// whole result there, in the live frame, beside the caller's
		// own wiped copy (#1796). Not inlined, the copy is in the
		// thunk's frame, which the caller's scrub takes.
		linkage += "__attribute__((noinline)) "
	}
	var wipe strings.Builder
	for i, p := range sig.Params {
		t := g.subst(p.Type)
		if p.Mode != ast.Mut && (wipesPassedCopy(t) || wipesMoveSource(t)) {
			// As for a literal closure's entry, this thunk owns an
			// incoming copy in addition to what its callee receives.
			fmt.Fprintf(&wipe, " dx_ct_wipe(&a%d, sizeof a%d);", i, i)
		}
	}
	call := fmt.Sprintf("%s(%s)", g.entryV(inst), strings.Join(args, ", "))
	body := ret + call + ";"
	if wipe.Len() > 0 {
		if rt == "void" {
			body = call + ";" + wipe.String()
		} else {
			body = fmt.Sprintf("%s r_ = %s;%s return r_;", rt, call, wipe.String())
		}
	}
	fmt.Fprintf(&g.protos, "%s%s %s(%s);\n", linkage, rt, name, strings.Join(params, ", "))
	fmt.Fprintf(&g.funcs, "%s%s %s(%s) { (void)env; %s }\n", linkage, rt, name, strings.Join(params, ", "), body)
	return name
}

// resultTemp registers a named result temporary for dropping unless the
// caller consumes it.
func (g *Gen) resultTemp(name string, t types.Type, consume bool) string {
	if !consume && !isTrivial(t) {
		g.fn.temps = append(g.fn.temps, &cvar{name: name, typ: t, owned: true})
	} else if consume && wipesMoveSource(t) {
		// Consumed: wiped where the statement ends (ownedTemp).
		g.moveWipeTemp(name, t)
	}
	return name
}

// moveWipeTemp registers a temporary whose value moved on, a secret's
// bytes among it, to be wiped where the statement ends (moveWiped), once.
func (g *Gen) moveWipeTemp(name string, t types.Type) {
	for _, cv := range g.fn.temps {
		if cv.moveWipe && cv.name == name {
			return
		}
	}
	g.fn.temps = append(g.fn.temps, &cvar{name: name, typ: t, moveWipe: true})
}

// noteMoved counts a move of a cycle-candidate value by a variable's
// last use while a store into a place, or an own argument, is generated
// (offerDepth above zero): the move carries the counts with it, so no
// decrement would ever mark a cycle it closes, `a.next = Some(a)` or
// `t.kids.push(t)` (#1992). Whatever saw the count rise offers the
// stored value right after the store (dx_cbox_offer): an assignment into
// a place traces the place (genAssign), a builtin that keeps an own
// argument is called through a wrapper that traces what it stored
// (offerWrapper), and a function of the program's offers in its own
// stores. A move into a local, a return or a literal stores nothing
// yet: its value is counted when it is stored or passed on in turn.
func (g *Gen) noteMoved(cv *cvar) {
	if cv.typ == nil || !g.canCycle(cv.typ) || g.offerDepth == 0 {
		return
	}
	g.moved++
}

func (g *Gen) genIdent(x *ast.Ident, consume bool) string {
	if f := g.info.FuncRefs[x]; f != nil {
		return g.funcRef(x, f)
	}
	obj := g.info.Uses[x]
	switch o := obj.(type) {
	case *types.Var:
		cv := g.fn.vars[o]
		if cv == nil {
			cv = g.globalVar(o)
		}
		if cv == nil {
			g.unsupported("variable " + x.Name)
			return x.Name
		}
		if consume && cv.owned {
			g.w("%s = 0;", cv.live)
			g.noteMoved(cv)
		}
		if cv.ptr {
			return "(*" + cv.name + ")"
		}
		return cv.name
	case *types.VariantName:
		if vi := g.info.Variants[x]; vi != nil {
			return g.variantValue(vi, nil, consume)
		}
	case *types.TypeName:
		// A constant parameter used as a value: the constant this
		// instance was made for.
		if n, t, ok := constParam(o, g.currentBinds()); ok {
			if k := wideKind(t); k != "" {
				return wideLit(k, n)
			}
			if !n.IsInt64() {
				// Past a signed long long: spelled unsigned, as C wants.
				return fmt.Sprintf("((%s)%sULL)", g.cType(t), n)
			}
			return fmt.Sprintf("((%s)%sLL)", g.cType(t), n)
		}
	}
	g.unsupported("identifier " + x.Name)
	return x.Name
}

func (g *Gen) genLit(x *ast.BasicLit) string { return g.genLitTyped(x, nil) }

// genExprHint renders e, giving an untyped constant expression under it
// the type hint of its context, so a wide literal keeps its width through
// a minus or an arithmetic operator the checker left untyped.
func (g *Gen) genExprHint(e ast.Expr, hint types.Type, consume bool) string {
	if b, ok := hint.(*types.Basic); !ok || b.IsUntyped() || !b.IsNumeric() {
		return g.genExpr(e, consume)
	}
	et, ok := g.info.Types[e].(*types.Basic)
	if !ok || !et.IsUntyped() {
		return g.genExpr(e, consume)
	}
	switch x := e.(type) {
	case *ast.BasicLit:
		return g.genLitTyped(x, hint)
	case *ast.ParenExpr:
		return "(" + g.genExprHint(x.X, hint, consume) + ")"
	case *ast.UnaryExpr:
		if x.Op == token.SUB || x.Op == token.TILDE {
			v := g.genExprHint(x.X, hint, false)
			if x.Op == token.SUB {
				return fmt.Sprintf("(-(%s))", v)
			}
			return fmt.Sprintf("(~(%s))", v)
		}
	case *ast.BinaryExpr:
		switch x.Op {
		case token.ADD, token.SUB, token.MUL, token.QUO, token.REM, token.SHL, token.SHR, token.AND, token.OR, token.XOR:
			a := g.genExprHint(x.X, hint, false)
			b := g.genExprHint(x.Y, hint, false)
			if types.Identical(g.typeOf(x), hint) {
				// The type the checker proved the operation in.
				return g.arithAt(x, x.Op, hint, g.typeOf(x.Y), a, b)
			}
			return g.arith(x.Op, hint, a, b)
		}
	}
	return g.genExpr(e, consume)
}

// constParam returns the value and the type of the constant parameter
// that o names, in the instance being generated.
func constParam(o *types.TypeName, binds map[*types.TypeParam]types.Type) (*big.Int, types.Type, bool) {
	tp, ok := o.Type.(*types.TypeParam)
	if !ok || !tp.IsConst() {
		return nil, nil, false
	}
	cv, ok := binds[tp].(*types.ConstValue)
	if !ok {
		return nil, nil, false
	}
	return cv.Int(), tp.Bounds[0], true
}

// genLitTyped renders a literal; hint supplies the type when the literal
// is a pattern rather than an expression.
func (g *Gen) genLitTyped(x *ast.BasicLit, hint types.Type) string {
	litType := func() string {
		if hint != nil {
			return g.cType(hint)
		}
		return g.cType(g.typeOf(x))
	}
	switch x.Kind {
	case token.INT:
		lt := hint
		if lt == nil {
			lt = g.typeOf(x)
		} else {
			lt = g.subst(lt)
		}
		if b := basicOf(lt); b != nil && b.IsHalf() {
			// An integer given as a T that is a half float here (#1644):
			// the type's constant, as a float literal's, not a C cast
			// to what is a struct where the target has no half type.
			if n, ok := new(big.Int).SetString(strings.ReplaceAll(x.Lit, "_", ""), 0); ok {
				return halfLit(b, types.RoundHalf(b.Kind, new(big.Rat).SetInt(n)))
			}
		}
		if k := wideKind(lt); k != "" {
			if n, ok := new(big.Int).SetString(x.Lit, 0); ok {
				return wideLit(k, n)
			}
		}
		lit := strings.ReplaceAll(x.Lit, "_", "")
		if strings.HasPrefix(lit, "0o") {
			lit = "0" + lit[2:]
		}
		if strings.HasPrefix(lit, "0b") {
			v, _ := strconv.ParseUint(lit[2:], 2, 64)
			lit = fmt.Sprint(v)
		}
		if _, err := strconv.ParseUint(lit, 0, 64); err != nil {
			// Wider than C's literals: assembled from two halves.
			n := new(big.Int)
			if _, ok := n.SetString(strings.ReplaceAll(x.Lit, "_", ""), 0); ok {
				lo := new(big.Int).And(n, new(big.Int).SetUint64(^uint64(0)))
				hi := new(big.Int).Rsh(n, 64)
				return fmt.Sprintf("((%s)(((unsigned __int128)%sULL << 64) | %sULL))", litType(), hi.String(), lo.String())
			}
		}
		if _, err := strconv.ParseInt(lit, 0, 64); err != nil {
			// Beyond a signed long long: spelled unsigned, as C wants.
			return fmt.Sprintf("((%s)%sULL)", litType(), lit)
		}
		return fmt.Sprintf("((%s)%sLL)", litType(), lit)
	case token.FLOAT:
		if b := basicOf(g.typeOf(x)); b != nil && b.IsHalf() {
			// Not folded (an exponent past the folder's bound): the
			// nearest double, which is an infinity or a zero there.
			f, _ := strconv.ParseFloat(strings.ReplaceAll(x.Lit, "_", ""), 64)
			return halfLit(b, types.RoundHalfFloat64(b.Kind, f))
		}
		return fmt.Sprintf("((%s)%s)", litType(), strings.ReplaceAll(x.Lit, "_", ""))
	case token.STRING:
		return g.stringLit(unescape(x.Lit))
	case token.RAWSTRING:
		return g.stringLit(x.Lit)
	case token.RUNE:
		r := []rune(unescape(x.Lit))
		if len(r) == 0 {
			return "((dx_rune)0)"
		}
		return fmt.Sprintf("((dx_rune)%d)", r[0])
	case token.TRUE:
		return "true"
	case token.FALSE:
		return "false"
	case token.NIL:
		return "NULL"
	}
	return "0"
}

// foldedConst renders a constant expression the checker folded (SPEC
// §4.2): its value in the type it took, not its arithmetic, which could
// trap on a step the exact value does not take.
func (g *Gen) foldedConst(f *checker.Folded, t types.Type) string {
	ct := g.cType(t)
	if b, ok := types.Underlying(t).(*types.Basic); ok && b.IsHalf() && f.IsFloat {
		return halfLit(b, f.Float)
	}
	if f.IsFloat {
		if k := wideKind(t); k != "" {
			return wideConv(types.Typ[types.F64], types.Underlying(t).(*types.Basic), cFloat(f.Float))
		}
		return fmt.Sprintf("((%s)%s)", ct, cFloat(f.Float))
	}
	if k := wideKind(t); k != "" {
		return wideLit(k, f.Int)
	}
	return fmt.Sprintf("((%s)%s)", ct, cInt(f.Int))
}

// cInt spells an integer of up to 128 bits as a C expression.
func cInt(n *big.Int) string {
	switch {
	case n.IsInt64():
		if n.Int64() == math.MinInt64 {
			return "(-9223372036854775807LL - 1)"
		}
		return n.String() + "LL"
	case n.IsUint64():
		return n.String() + "ULL"
	}
	// Wider than C's literals: assembled from two halves, in two's
	// complement for a negative value.
	m := new(big.Int).Set(n)
	if m.Sign() < 0 {
		m.Add(m, new(big.Int).Lsh(big.NewInt(1), 128))
	}
	lo := new(big.Int).And(m, new(big.Int).SetUint64(^uint64(0)))
	hi := new(big.Int).Rsh(m, 64)
	return fmt.Sprintf("(((unsigned __int128)%sULL << 64) | %sULL)", hi, lo)
}

// halfLit spells a value of a 16-bit float as its bits.
func halfLit(b *types.Basic, x float64) string {
	return fmt.Sprintf("((dx_%s){ 0x%04x })", b.Name, types.HalfBits(b.Kind, x))
}

// toF64 is v, a float of type b, as a C double: a 16-bit float through
// its exact f32.
func toF64(b *types.Basic, v string) string {
	if b.IsHalf() {
		return fmt.Sprintf("((dx_f64)dx_%s_to_f32(%s))", b.Name, v)
	}
	return fmt.Sprintf("((dx_f64)(%s))", v)
}

// cFloat spells a double exactly, as C reads it back.
func cFloat(f float64) string {
	s := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(s, ".eEn") {
		s += ".0"
	}
	return s
}

// stringLit returns an expression for an immortal string literal.
func (g *Gen) stringLit(s string) string {
	return fmt.Sprintf("dx_str_lit((dx_strbuf *)&dxl_%d)", g.litObject(s))
}

// litObject returns the number of the static object holding the bytes
// of a string literal, defining it on first use.
func (g *Gen) litObject(s string) int {
	idx, ok := g.litIndex[s]
	if !ok {
		idx = len(g.litIndex)
		g.litIndex[s] = idx
		var esc strings.Builder
		for i := 0; i < len(s); i++ {
			c := s[i]
			switch {
			case c == '"' || c == '\\' || (c == '?' && i > 0 && s[i-1] == '?'):
				// A second ? is escaped: "??/" would be a trigraph to
				// a compiler that reads them, a warning to one that
				// does not.
				esc.WriteByte('\\')
				esc.WriteByte(c)
			case c >= 32 && c < 127:
				esc.WriteByte(c)
			default:
				fmt.Fprintf(&esc, "\\%03o", c)
			}
		}
		linkage := "static "
		if g.bridge {
			linkage = "" // the IR refers to literals by name
		}
		fmt.Fprintf(&g.lits, "%sstruct { dx_hdr hdr; dx_size len; dx_size cap; char data[%d]; } dxl_%d = { {0, DX_IMMORTAL, 0}, %d, %d, \"%s\" };\n", linkage, len(s)+1, idx, len(s), len(s), esc.String())
	}
	return idx
}

func unescape(s string) string { return lexer.Unescape(s) }

func (g *Gen) genFString(x *ast.FString, consume bool) string {
	sb := g.tmp("sb")
	g.w("dx_sb %s = dx_sb_new();", sb)
	if n, ok := g.fstringBound(x); ok {
		g.w("dx_sb_reserve_exact(&%s, %d);", sb, n)
	}
	// A part that leaves the statement early (a ?) leaves the builder
	// and what it holds: the statement drops it on that way out, under
	// a flag cleared once every part is in (inOrderMoved's reason).
	var held *cvar
	for _, part := range x.Parts {
		if part.X != nil && mayLeave(part.X) {
			flag := sb + "_l"
			g.w("_Bool %s = 1;", flag)
			held = &cvar{name: sb, cond: flag, dropC: fmt.Sprintf("dx_str_drop(dx_sb_into_string(&%s));", sb)}
			g.fn.temps = append(g.fn.temps, held)
			break
		}
	}
	g.genFStringInto(x, sb)
	if held != nil {
		g.release(held)
	}
	return g.ownedTemp(types.Typ[types.String], fmt.Sprintf("dx_sb_into_string(&%s)", sb), consume)
}

// fstringFirstBlock is the room a builder's first block has when
// nothing was reserved (dx_sb_reserve).
const fstringFirstBlock = 64

// fstringBound is the most bytes an f-string can come to, when its
// parts say so before it runs: literal text, and integers, bools and
// runes written without a spec. Such an f-string reserves that much
// and its string keeps a block of that size, where the first block of
// a builder is 64 bytes whatever is written to it: f"key-{i}" is 24
// bytes at most. An f-string with a part of any length (a string, a
// float, a value with its own format, a spec's width) has no bound, and
// one whose bound reaches the first block's size gains nothing from it.
func (g *Gen) fstringBound(x *ast.FString) (int, bool) {
	n := 0
	for _, part := range x.Parts {
		if part.X == nil {
			n += len(unescape(part.Text))
			continue
		}
		if part.Spec != "" {
			return 0, false
		}
		b, ok := g.typeOf(part.X).(*types.Basic)
		if !ok {
			return 0, false
		}
		switch {
		case b.Kind == types.Bool:
			n += len("false")
		case b.Kind == types.Rune:
			n += 4 // UTF-8's longest
		case b.Kind == types.U128 || b.Kind == types.I128:
			n += 40 // 39 digits and a sign
		case b.IsInteger() && !b.IsUntyped():
			n += 20 // 2^64 has 20 digits; -2^63 has 19 and a sign
		default:
			return 0, false
		}
	}
	if n == 0 || n >= fstringFirstBlock {
		return 0, false
	}
	return n, true
}

// genFStringInto appends the pieces of an f-string to the dx_sb at sb,
// an lvalue.
func (g *Gen) genFStringInto(x *ast.FString, sb string) {
	for i, part := range x.Parts {
		if part.X == nil {
			g.w("dx_sb_push_str(&%s, %s);", sb, g.stringLit(unescape(part.Text)))
			continue
		}
		// A part may count a borrow until it has been formatted.
		op := checker.XlOp{Expr: x, Part: i + 1}
		if g.info.XlTemps[x] {
			g.xlBinding(op)
		}
		t := g.typeOf(part.X)
		val := g.genExpr(part.X, false)
		if part.Spec != "" {
			g.pushWithSpec(sb, t, val, part.Spec, part.X.Pos())
		} else {
			g.pushFormatted(sb, t, val)
		}
		if g.info.XlTemps[x] {
			delete(g.fn.xlScope, op)
			g.xlFinish(op, "")
		}
	}
}

// pushWithSpec formats a value with an f-string spec such as 08x or .3f.
func (g *Gen) pushWithSpec(sb string, t types.Type, val, spec string, pos token.Pos) {
	lit := g.stringLit(spec)
	switch u := types.Underlying(t).(type) {
	case *types.Basic:
		switch {
		case u.Kind == types.String || u.Kind == types.Bytes:
			g.w("dx_sb_push_fmt_str(&%s, %s, dx_str_data(%s), %d);", sb, val, lit, len(spec))
		case u.IsFloat():
			g.w("dx_sb_push_fmt_f64(&%s, %s, dx_str_data(%s), %d);", sb, toF64(u, val), lit, len(spec))
		case u.IsUnsigned():
			g.w("dx_sb_push_fmt_uint(&%s, (dx_uint)%s, dx_str_data(%s), %d);", sb, val, lit, len(spec))
		case u.IsInteger():
			g.w("dx_sb_push_fmt_int(&%s, (dx_int)%s, dx_str_data(%s), %d);", sb, val, lit, len(spec))
		default:
			g.pushPadded(sb, t, val, lit, len(spec))
		}
	default:
		g.pushPadded(sb, t, val, lit, len(spec))
	}
}

// pushPadded formats a value that is neither a number nor a string, a
// Formattable for one, and applies the spec to the text it gives: a
// width, an alignment, a maximum length.
func (g *Gen) pushPadded(sb string, t types.Type, val, lit string, n int) {
	tmp, s := g.tmp("sb"), g.tmp("s")
	g.w("{ dx_sb %s = dx_sb_new();", tmp)
	g.pushFormatted(tmp, t, val)
	g.w("dx_string %s = dx_sb_into_string(&%s); dx_sb_push_fmt_str(&%s, %s, dx_str_data(%s), %d); dx_str_drop(%s); }", s, tmp, sb, s, lit, n, s)
}

func (g *Gen) pushFormatted(sb string, t types.Type, val string) {
	if g.derivesFormat(t) {
		// A struct, an enum, a collection or bytes, through its derived
		// helper (derivefmt.go), which reads a copy of the value.
		v := g.tmp("fv")
		g.w("{ %s %s = %s; %s(&%s, &%s); }", g.cType(t), v, val, g.fmtFn(t), sb, v)
		return
	}
	switch u := t.(type) {
	case *types.Basic:
		switch {
		case u.Kind == types.String || u.Kind == types.Bytes:
			g.w("dx_sb_push_str(&%s, %s);", sb, val)
		case u.Kind == types.Bool:
			g.w("dx_sb_push_bool(&%s, %s);", sb, val)
		case u.Kind == types.Rune:
			g.w("dx_sb_push_rune(&%s, %s);", sb, val)
		case u.IsFloat():
			g.w("dx_sb_push_f64(&%s, %s);", sb, toF64(u, val))
		case u.Kind == types.U128:
			g.w("dx_sb_push_u128(&%s, %s);", sb, val)
		case u.Kind == types.I128:
			g.w("dx_sb_push_i128(&%s, %s);", sb, val)
		case u.IsUnsigned():
			g.w("dx_sb_push_uint(&%s, (dx_uint)%s);", sb, val)
		default:
			g.w("dx_sb_push_int(&%s, (dx_int)%s);", sb, val)
		}
		return
	case *types.Ref:
		g.pushFormatted(sb, u.Elem, val+"->val")
		return
	case *types.Named:
		if _, ok := u.Underlying().(*types.Interface); ok {
			if m := u.Underlying().(*types.Interface).Lookup("message"); m != nil {
				g.w("{ dx_string m_ = %s.vt->m_message(%s.box); dx_sb_push_str(&%s, m_); dx_str_drop(m_); }", val, val, sb)
				return
			}
		}
		for _, name := range []string{"format", "message"} {
			if f := u.Method(name); f != nil {
				inst := g.methodInstance(u, name, f, nil)
				g.w("{ dx_string m_ = %s(%s); dx_sb_push_str(&%s, m_); dx_str_drop(m_); }", g.entryV(inst), val, sb)
				return
			}
		}
		if b, ok := u.Underlying().(*types.Basic); ok {
			g.pushFormatted(sb, b, val)
			return
		}
	}
	g.unsupported("formatting " + t.String())
}

func (g *Gen) genUnary(x *ast.UnaryExpr, consume bool) string {
	if call := g.ringCall(x); call != nil {
		return g.genExpr(call, consume) // a ring's -a on a type with neg()
	}
	if call := g.info.OpCalls[x]; call != nil {
		return g.genExpr(call, consume) // -a on a type with its own neg()
	}
	switch x.Op {
	case token.AND:
		if call, ok := unparen(x.X).(*ast.CallExpr); ok {
			if ci := g.info.Calls[call]; ci != nil && ci.Kind == checker.CallConversion && ci.Conv == "view" {
				// &(w as []f64) for a mut slice parameter: w's
				// storage under the other name, in a temporary the
				// callee may write through and may narrow, as
				// &w[..] is.
				name := g.tmp("v")
				g.w("%s %s = %s;", g.cType(g.subst(g.typeOf(call))), name, g.genExpr(call, false))
				return "&" + name
			}
		}
		if ix, ok := unparen(x.X).(*ast.IndexExpr); ok {
			if _, ok := ix.Index[0].(*ast.RangeExpr); ok {
				// &xs[a..b] for a mut slice parameter: a view of
				// the caller's own storage, held in a temporary that
				// the callee may write through and may narrow.
				g.fn.mutSlice++
				v := g.genIndex(ix, false)
				g.fn.mutSlice--
				name := g.tmp("v")
				g.w("%s %s = %s;", g.cType(g.typeOf(ix)), name, v)
				return "&" + name
			}
		}
		return "&" + g.genPlace(x.X)
	case token.LARROW:
		ch := g.genExpr(x.X, false)
		ct := types.Underlying(g.typeOf(x.X)).(*types.Chan)
		optT := g.typeOf(x)
		o := g.tmp("o")
		g.w("%s %s;", g.cType(optT), o)
		if _, ok := g.optNiche(optT); ok {
			g.w("if (!dx_chan_recv(%s, &%s)) %s", ch, o, g.optSetNone(optT, o))
		} else {
			g.w("if (dx_chan_recv(%s, &%s.u.v_Some._0)) %s.tag = DX_OPT_SOME; else %s.tag = DX_OPT_NONE;", ch, o, o, o)
		}
		_ = ct
		if wipesLentCopy(optT) {
			// The Option the runtime wrote the element into holds it
			// until the statement ends, wherever its value went: wiped
			// there (#1725). Registered before resultTemp's drop, as the
			// statement's temporaries end last first: a value not
			// consumed is dropped, and then wiped, never the other way.
			g.moveWipeTemp(o, optT)
		}
		return g.resultTemp(o, optT, consume)
	case token.MUL:
		return "(*" + g.genExpr(x.X, false) + ")"
	}
	t := g.typeOf(x)
	v := g.genExprHint(x.X, t, false)
	switch x.Op {
	case token.SUB:
		b, _ := types.Underlying(t).(*types.Basic)
		if lit, ok := unparen(x.X).(*ast.BasicLit); ok && lit.Kind == token.INT && b != nil && b.IsInteger() {
			// A negative constant is spelled as one: the smallest
			// value of a type has no positive literal to negate.
			n := new(big.Int)
			if k := wideKind(t); k != "" {
				if _, ok := n.SetString(lit.Lit, 0); ok {
					return wideLit(k, n.Neg(n))
				}
			}
			if _, ok := n.SetString(strings.ReplaceAll(lit.Lit, "_", ""), 0); ok && n.Neg(n).IsInt64() {
				if n.Int64() == math.MinInt64 {
					return fmt.Sprintf("((%s)(-9223372036854775807LL - 1))", g.cType(t))
				}
				return fmt.Sprintf("((%s)%dLL)", g.cType(t), n.Int64())
			} else if ok {
				// Wider than C's literals: the two halves of its two's
				// complement, so that -2^127 is not a negation either.
				n.And(n, new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 128), big.NewInt(1)))
				lo := new(big.Int).And(n, new(big.Int).SetUint64(^uint64(0)))
				hi := new(big.Int).Rsh(n, 64)
				return fmt.Sprintf("((%s)(((unsigned __int128)%sULL << 64) | %sULL))", g.cType(t), hi.String(), lo.String())
			}
		}
		if b != nil && b.Kind == types.Int {
			return fmt.Sprintf("dx_neg_int(%s)", v)
		}
		if b != nil && b.IsInteger() {
			// Negation overflows on the smallest value, as any
			// subtraction from zero does.
			zero := fmt.Sprintf("((%s)0)", g.cType(t))
			if k := wideKind(t); k != "" {
				zero = wideZero(k)
			}
			return g.arith(token.SUB, t, zero, v)
		}
		if b != nil && b.IsHalf() {
			return fmt.Sprintf("dx_%s_neg(%s)", b.Name, v)
		}
		return fmt.Sprintf("(-(%s))", v)
	case token.NOT:
		return fmt.Sprintf("(!(%s))", v)
	case token.TILDE:
		if k := wideKind(t); k != "" {
			return fmt.Sprintf("dx_%s_not(%s)", k, v)
		}
		// C promotes a narrow operand to int before ~: the cast brings
		// the result back to the operand's width.
		return fmt.Sprintf("((%s)~(%s))", g.cType(t), v)
	}
	return v
}

// arith returns the C expression for an arithmetic operation with the
// overflow checks of SPEC §4.3.
// shiftKinds are the integer kinds a constant shift is written for in
// line: their width in bits and the unsigned C type a left shift is done
// in, as dx_shl_ does it (deox_core.h, DX_INT_OPS).
var shiftKinds = map[string]struct {
	bits int64
	u    string
}{
	"i8": {8, "dx_u8"}, "u8": {8, "dx_u8"}, "i16": {16, "dx_u16"}, "u16": {16, "dx_u16"},
	"i32": {32, "dx_u32"}, "u32": {32, "dx_u32"}, "i64": {64, "dx_u64"}, "u64": {64, "dx_u64"},
	"int": {64, "dx_u64"},
}

// constCount matches a count the generator wrote as a constant, 14 or
// ((dx_u64)14LL): the text it writes for an expression the checker
// folded to a constant (genLitTyped), and for nothing else. A count the
// checker proved below the width from what it knows of a variable, n &
// 63 or a tested one, is the checker's to say (Info.SafeOps,
// provenArith), not this text's. A negative one (-1) does not match and
// keeps the check.
var constCount = regexp.MustCompile(`^(?:\(\(dx_[a-z0-9]+\))?([0-9]+)(?:U?LL|U)?\)?$`)

// constShift reports whether b, the count of a shift of the integer kind
// kind, is a constant below the width, and the unsigned C type of the
// width. Such a shift cannot fail dx_shl_/dx_shr_'s check, and an
// unoptimized build that inlines the helper (DX_CHECK_FN) gives each of
// its locals a slot of its own: sha512's compress, a thousand rotations,
// had a 39 KB frame in a fast build (stack-frames notes). The 128-bit
// kinds are not in shiftKinds: their shifts stay the runtime's
// functions (dx_shl_u128), which a constant count does not change. The
// LLVM backend checks a shift's count in line (a compare and a branch),
// with no helper and no frame cost, and is left as it is.
func constShift(kind, b string) (string, bool) {
	k, ok := shiftKinds[kind]
	if !ok {
		return "", false
	}
	m := constCount.FindStringSubmatch(b)
	if m == nil {
		return "", false
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil || n >= k.bits {
		return "", false
	}
	return k.u, true
}

// provenArith is the operation op of a and b, of type t, at n, written
// without the check of its helper when the checker proved it cannot
// trap (Info.SafeOps, bounds.go's safeOp): a shift whose count is
// below the width, a division or remainder by a divisor that is not
// zero, and for a signed / not -1. The helper's panic, which can never
// run, is then not in the object either: a static reader of the
// object, the switch's measure of its interrupt stack among them,
// would otherwise follow it into the unwinder, as -O0 keeps it
// (#2473). A signed % keeps its helper, which defines T.min % -1 as 0
// where C leaves it undefined, and the proof allows a -1 there; the
// 128-bit kinds keep theirs, which are the arithmetic where the
// compiler has no __int128. "" when the operation keeps its helper.
func (g *Gen) provenArith(n ast.Node, op token.Kind, t types.Type, count types.Type, a, b string) string {
	if n == nil || !g.info.SafeOps[n] {
		return ""
	}
	bt, ok := types.Underlying(t).(*types.Basic)
	if !ok || !bt.IsInteger() || wideKind(t) != "" {
		return ""
	}
	k, ok := shiftKinds[bt.Name]
	if !ok {
		return ""
	}
	ct := g.cType(t)
	if ProvenGuard() {
		return g.provenGuarded(op, bt, k.bits, k.u, ct, count, a, b)
	}
	switch op {
	case token.SHL, token.SHR:
		if count == nil || wideKind(count) != "" {
			return ""
		}
		if op == token.SHL {
			// dx_shl_'s own expression, without the check: the operand
			// shifted as unsigned, whose overflow is defined.
			return fmt.Sprintf("((%s)((%s)(%s)(%s) << (%s)))", ct, k.u, ct, a, b)
		}
		return fmt.Sprintf("((%s)((%s)(%s) >> (%s)))", ct, ct, a, b)
	case token.QUO:
		return fmt.Sprintf("((%s)((%s)(%s) / (%s)(%s)))", ct, ct, a, ct, b)
	case token.REM:
		if !bt.IsUnsigned() {
			return ""
		}
		return fmt.Sprintf("((%s)((%s)(%s) %% (%s)(%s)))", ct, ct, a, ct, b)
	}
	return ""
}

// ProvenGuard says whether a build keeps, as a trap of its own, the
// check of each operation the checker proved cannot trap ($DEOX_PROVEN_GUARD=1):
// a diagnostic mode, off by default, that shows a hole in the proofs
// as the panic "proven-safe op failed its check" where a build without
// it would compute a wrong value or undefined behaviour (#2473). Each
// such operation that runs adds one to dx_proven_ran, which a hosted
// program appends to the file $DEOX_PROVEN_LOG names when it exits.
// The generated text differs with it, so the objects' keys do.
func ProvenGuard() bool { return os.Getenv("DEOX_PROVEN_GUARD") == "1" }

// provenGuardMsg is the guard mode's panic.
const provenGuardMsg = "proven-safe op failed its check"

// provenGuarded is provenArith's operation under ProvenGuard: counted,
// and its operands checked as the helper would, failing with
// provenGuardMsg.
func (g *Gen) provenGuarded(op token.Kind, bt *types.Basic, bits int64, u, ct string, count types.Type, a, b string) string {
	switch op {
	case token.SHL, token.SHR:
		if count == nil || wideKind(count) != "" {
			return ""
		}
		shift := fmt.Sprintf("((%s)((%s)a_ << b_))", ct, u)
		if op == token.SHR {
			shift = fmt.Sprintf("((%s)(a_ >> b_))", ct)
		}
		return fmt.Sprintf("({ %s a_ = (%s); dx_u64 b_ = (dx_u64)(%s); dx_proven_ran_add(); if (b_ >= %d) dx_proven_failed(); %s; })", ct, a, b, bits, shift)
	case token.QUO, token.REM:
		if op == token.REM && !bt.IsUnsigned() {
			return ""
		}
		bad := "b_ == 0"
		if !bt.IsUnsigned() {
			bad += fmt.Sprintf(" || (b_ == -1 && a_ == (%s)((%s)1 << %d))", ct, u, bits-1)
		}
		sym := map[token.Kind]string{token.QUO: "/", token.REM: "%"}[op]
		return fmt.Sprintf("({ %s a_ = (%s); %s b_ = (%s); dx_proven_ran_add(); if (%s) dx_proven_failed(); (%s)(a_ %s b_); })", ct, a, ct, b, bad, ct, sym)
	}
	return ""
}

// provenGuardPrologue is what each unit holds in the guard mode: the
// count of proven operations run, one for the program (weak), the
// failure, and on a hosted target the report at exit.
func (g *Gen) provenGuardPrologue() string {
	s := `__attribute__((weak)) uint64_t dx_proven_ran;
static inline void dx_proven_ran_add(void) { __atomic_fetch_add(&dx_proven_ran, 1, __ATOMIC_RELAXED); }
__attribute__((weak, noreturn, noinline, cold)) void dx_proven_failed(void) { dx_panic_cstr("` + provenGuardMsg + `"); }
`
	if g.info.Target.IsFreestanding() {
		return s
	}
	return s + `#include <stdio.h>
#include <stdlib.h>
__attribute__((weak, destructor)) void dx_proven_report(void) {
	const char *p = getenv("DEOX_PROVEN_LOG");
	FILE *f = p ? fopen(p, "a") : NULL;
	if (f) { fprintf(f, "%llu\n", (unsigned long long)__atomic_load_n(&dx_proven_ran, __ATOMIC_RELAXED)); fclose(f); }
}
`
}

// arithAt is arith for the operation at n, the expression or the
// compound assignment the checker read: without the helper's check
// where it proved the operation cannot trap (provenArith).
func (g *Gen) arithAt(n ast.Node, op token.Kind, t types.Type, count types.Type, a, b string) string {
	if e := g.provenArith(n, op, t, count, a, b); e != "" {
		return e
	}
	return g.arith(op, t, a, b)
}

func (g *Gen) arith(op token.Kind, t types.Type, a, b string) string {
	if bt, ok := types.Underlying(t).(*types.Basic); ok && bt.IsHalf() {
		// Through f32, rounded back (docs/f16.md).
		fn := map[token.Kind]string{token.ADD: "add", token.SUB: "sub", token.MUL: "mul", token.QUO: "div"}[op]
		if fn == "" {
			fn = map[token.Kind]string{token.ADD_ASSIGN: "add", token.SUB_ASSIGN: "sub", token.MUL_ASSIGN: "mul", token.QUO_ASSIGN: "div"}[op]
		}
		return fmt.Sprintf("dx_%s_%s(%s, %s)", bt.Name, fn, a, b)
	}
	if bt, ok := types.Underlying(t).(*types.Basic); ok && bt.IsInteger() {
		kind := bt.Name
		if wideKind(t) != "" {
			switch op {
			case token.AND:
				return fmt.Sprintf("dx_%s_and(%s, %s)", kind, a, b)
			case token.OR:
				return fmt.Sprintf("dx_%s_or(%s, %s)", kind, a, b)
			case token.XOR:
				return fmt.Sprintf("dx_%s_xor(%s, %s)", kind, a, b)
			}
		}
		switch op {
		case token.ADD:
			return fmt.Sprintf("dx_add_%s(%s, %s)", kind, a, b)
		case token.SUB:
			return fmt.Sprintf("dx_sub_%s(%s, %s)", kind, a, b)
		case token.MUL:
			return fmt.Sprintf("dx_mul_%s(%s, %s)", kind, a, b)
		case token.QUO:
			return fmt.Sprintf("dx_div_%s(%s, %s)", kind, a, b)
		case token.REM:
			return fmt.Sprintf("dx_rem_%s(%s, %s)", kind, a, b)
		case token.SHL:
			if u, ok := constShift(kind, b); ok {
				// A constant count below the width cannot fail its
				// check: dx_shl_'s own expression, its operand made a T
				// as its parameter is, without the check (constShift).
				ct := g.cType(t)
				return fmt.Sprintf("((%s)((%s)(%s)(%s) << %s))", ct, u, ct, a, b)
			}
			return fmt.Sprintf("dx_shl_%s(%s, DX_COUNT(%s))", kind, a, b)
		case token.SHR:
			if _, ok := constShift(kind, b); ok {
				// dx_shr_'s return a >> n, the result made a T as its
				// return makes it.
				ct := g.cType(t)
				return fmt.Sprintf("((%s)((%s)(%s) >> %s))", ct, ct, a, b)
			}
			return fmt.Sprintf("dx_shr_%s(%s, DX_COUNT(%s))", kind, a, b)
		}
	}
	if bt, ok := types.Underlying(t).(*types.Basic); ok && (bt.Kind == types.String || bt.Kind == types.Bytes) && op == token.ADD {
		return fmt.Sprintf("dx_str_concat(%s, %s)", a, b)
	}
	return fmt.Sprintf("(%s %s %s)", a, op, b)
}

// userCompares reports whether a comparison of two values of t goes
// through a method of its own: t is a named string or number with
// equals(), for == and !=, or with compare(), for the ordering
// operators. Without the method the operator compares what the type is
// declared over.
func userCompares(t types.Type, op token.Kind) bool {
	n, ok := t.(*types.Named)
	if !ok {
		return false
	}
	if _, ok := types.Underlying(t).(*types.Basic); !ok {
		return false
	}
	if op == token.EQL || op == token.NEQ {
		return n.Method("equals") != nil
	}
	return n.Method("compare") != nil
}

// mixedCompare compares two integers of different types by their
// values. Both widen to a type that holds each exactly: a 64-bit one
// when neither is wider (docs/targets.md, step 5), else a 128-bit one.
// No type holds both an unsigned type of the widest width and a signed
// one: there a negative value decides the comparison alone.
func (g *Gen) mixedCompare(x *ast.BinaryExpr) string {
	xt, yt := basicOf(g.typeOf(x.X)), basicOf(g.typeOf(x.Y))
	a := g.pin(g.genExpr(x.X, false), x.X, x.Y)
	b := g.genExpr(x.Y, false)
	xbits, _, _ := intLimits(xt)
	ybits, _, _ := intLimits(yt)
	if xbits <= 64 && ybits <= 64 {
		widest := func(t *types.Basic) bool {
			bits, _, _ := intLimits(t)
			return t.IsUnsigned() && bits == 64
		}
		switch {
		case widest(xt) && !yt.IsUnsigned(), widest(yt) && !xt.IsUnsigned():
			return g.signTestCompare(x, xt, yt, a, b, "dx_u64")
		case xt.IsUnsigned() && yt.IsUnsigned():
			return fmt.Sprintf("((dx_u64)(%s) %s (dx_u64)(%s))", a, x.Op, b)
		}
		return fmt.Sprintf("((dx_i64)(%s) %s (dx_i64)(%s))", a, x.Op, b)
	}
	u, i := types.Typ[types.U128], types.Typ[types.I128]
	switch {
	case xt.Kind == types.U128 && !yt.IsUnsigned(), yt.Kind == types.U128 && !xt.IsUnsigned():
		return g.signTestCompare(x, xt, yt, a, b, "dx_u128")
	case xt.Kind == types.U128 || yt.Kind == types.U128:
		return fmt.Sprintf("(dx_u128_cmp(%s, %s) %s 0)", wideConv(xt, u, a), wideConv(yt, u, b), x.Op)
	}
	return fmt.Sprintf("(dx_i128_cmp(%s, %s) %s 0)", wideConv(xt, i, a), wideConv(yt, i, b), x.Op)
}

// signTestCompare compares a signed integer with an unsigned one that
// no signed type of the comparison's width holds: a negative signed
// side decides, and otherwise both are compared as the unsigned type
// wide.
func (g *Gen) signTestCompare(x *ast.BinaryExpr, xt, yt *types.Basic, a, b, wide string) string {
	ta, tb := g.tmp("ca"), g.tmp("cb")
	g.w("%s %s = %s; %s %s = %s;", g.cType(xt), ta, a, g.cType(yt), tb, b)
	neg, signedLeft := tb, false
	if yt.IsUnsigned() {
		neg, signedLeft = ta, true
	}
	// A negative signed side is below every unsigned value.
	below := map[token.Kind]bool{token.LSS: true, token.LEQ: true, token.NEQ: true}[x.Op]
	above := map[token.Kind]bool{token.GTR: true, token.GEQ: true, token.NEQ: true}[x.Op]
	k := above
	if signedLeft {
		k = below
	}
	if wide == "dx_u128" {
		st := yt
		if signedLeft {
			st = xt
		}
		isNeg := neg + " < 0"
		if st.Kind == types.I128 {
			isNeg = fmt.Sprintf("dx_i128_neg(%s)", neg)
		}
		u := types.Typ[types.U128]
		return fmt.Sprintf("(%s ? %t : (dx_u128_cmp(%s, %s) %s 0))", isNeg, k, wideConv(xt, u, ta), wideConv(yt, u, tb), x.Op)
	}
	return fmt.Sprintf("(%s < 0 ? %t : ((%s)%s %s (%s)%s))", neg, k, wide, ta, x.Op, wide, tb)
}

func (g *Gen) genBinary(x *ast.BinaryExpr, consume bool) string {
	t := g.typeOf(x)
	switch x.Op {
	case token.LAND, token.LOR:
		return g.genLogical(x)
	}
	if call := g.ringCall(x); call != nil {
		return g.genExpr(call, consume) // a ring's + on a type with add()
	}
	if call := g.info.OpCalls[x]; call != nil {
		return g.genExpr(call, consume) // a + b on a type with its own add()
	}
	if inner := g.info.Erased[x]; inner != nil {
		return g.genExpr(inner, consume) // x * m: a unit attached, nothing multiplied
	}
	if tt := g.info.TagTests[x]; tt != nil {
		// opt == None on an Option whose payload == cannot compare:
		// which variant it is, and nothing of what it holds.
		en := g.subst(tt.Variant.Enum)
		v := g.tmp("tv")
		g.w("%s %s = %s;", g.cType(en), v, g.genExpr(tt.Value, false))
		is := fmt.Sprintf("(%s.tag == %d)", v, tt.Variant.Variant.Index)
		if isNicheOption(g, en) {
			is = g.optIsNone(en, v)
			if tt.Variant.Variant.Name == "Some" {
				is = g.optIsSome(en, v)
			}
		}
		if x.Op == token.NEQ {
			return "(!" + is + ")"
		}
		return is
	}
	if g.info.MixedCompares[x] {
		return g.mixedCompare(x)
	}
	a := g.pin(g.genExprHint(x.X, t, false), x.X, x.Y)
	b := g.genExprHint(x.Y, t, false)
	ot := g.typeOf(x.X)
	if ob, ok := ot.(*types.Basic); ok && ob.IsUntyped() {
		ot = g.typeOf(x.Y)
	}
	switch x.Op {
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
		if elem := types.SecretElem(t); elem != nil {
			return g.secretCmp(x.Op, elem, t, a, b)
		}
		// A named string or number with its own equals() or compare().
		namedStr := userCompares(ot, x.Op)
		if bt, ok := types.Underlying(ot).(*types.Basic); ok && (bt.Kind == types.String || bt.Kind == types.Bytes) && !namedStr {
			if x.Op == token.EQL {
				return fmt.Sprintf("dx_str_eq(%s, %s)", a, b)
			}
			if x.Op == token.NEQ {
				return fmt.Sprintf("(!dx_str_eq(%s, %s))", a, b)
			}
			return fmt.Sprintf("(dx_str_cmp(%s, %s) %s 0)", a, b, x.Op)
		}
		if _, ok := types.Underlying(ot).(*types.Basic); !ok || namedStr {
			la, lb := g.tmp("ea"), g.tmp("eb")
			g.w("%s %s = %s; %s %s = %s;", g.cType(ot), la, a, g.cType(ot), lb, b)
			if x.Op != token.EQL && x.Op != token.NEQ {
				// Ordering is the sign of the type's compare().
				fn := g.cmpFn(ot)
				if fn == "" {
					g.unsupported("ordering values of type " + ot.String())
					return "false"
				}
				return fmt.Sprintf("(%s(&%s, &%s) %s 0)", fn, la, lb, x.Op)
			}
			eq := fmt.Sprintf("%s(&%s, &%s)", g.eqFn(ot), la, lb)
			if x.Op == token.NEQ {
				return "(!" + eq + ")"
			}
			return eq
		}
		if bt, ok := types.Underlying(ot).(*types.Basic); ok && bt.IsHalf() {
			return fmt.Sprintf("(dx_%s_to_f32(%s) %s dx_%s_to_f32(%s))", bt.Name, a, x.Op, bt.Name, b)
		}
		if k := wideKind(ot); k != "" {
			return fmt.Sprintf("(dx_%s_cmp(%s, %s) %s 0)", k, a, b, x.Op)
		}
		return fmt.Sprintf("(%s %s %s)", a, x.Op, b)
	case token.AND, token.OR, token.XOR:
		if wideKind(t) != "" {
			return g.arith(x.Op, t, a, b)
		}
		return fmt.Sprintf("(%s %s %s)", a, x.Op, b)
	}
	if g.info.IndexArith[x] {
		// A product index's * or + that the bounds pass proves below
		// the collection's length (Info.IndexArith): it cannot
		// overflow, and C's signed operation says so to the vectorizer.
		return fmt.Sprintf("(%s %s %s)", a, x.Op, b)
	}
	if g.info.IndexAdds[x] {
		// An index the bounds check that follows refuses if this
		// overflows (Info.IndexAdds): added as unsigned, which wraps.
		return fmt.Sprintf("((%s)((uint64_t)(%s) + (uint64_t)(%s)))", g.cType(t), a, b)
	}
	expr := g.arithAt(x, x.Op, t, g.typeOf(x.Y), a, b)
	if bt, ok := types.Underlying(t).(*types.Basic); ok && (bt.Kind == types.String || bt.Kind == types.Bytes) {
		return g.ownedTemp(t, expr, consume)
	}
	return expr
}

// genLogical emits && and ||. The right operand is evaluated only when
// the left one does not settle the result, so the statements it emits
// (an or's fallback, a call's temporaries) go under a test of the left
// side, with its temporaries dropped there.
func (g *Gen) genLogical(x *ast.BinaryExpr) string {
	a := g.genExpr(x.X, false)
	mark := g.fn.body.Len()
	n := len(g.fn.temps)
	b := g.genExpr(x.Y, false)
	if g.fn.body.Len() == mark && len(g.fn.temps) == n {
		return fmt.Sprintf("(%s %s %s)", a, x.Op, b)
	}
	text := g.fn.body.String()
	g.fn.body.Reset()
	g.fn.body.WriteString(text[:mark])
	r := g.tmp("lg")
	g.w("bool %s = %s;", r, a)
	if x.Op == token.LAND {
		g.w("if (%s) {", r)
	} else {
		g.w("if (!%s) {", r)
	}
	g.fn.indent++
	for _, line := range strings.Split(strings.TrimSuffix(text[mark:], "\n"), "\n") {
		g.replay(strings.TrimLeft(line, "\t"))
	}
	g.w("%s = %s;", r, b)
	for i := len(g.fn.temps) - 1; i >= n; i-- {
		g.dropTemp(g.fn.temps[i])
	}
	g.fn.temps = g.fn.temps[:n]
	g.fn.indent--
	g.w("}")
	return r
}

func (g *Gen) genSelector(x *ast.SelectorExpr, consume bool) string {
	if f := g.info.FuncRefs[x]; f != nil {
		return g.funcRef(x, f)
	}

	sel := g.info.Selections[x]
	if sel == nil {
		g.unsupported("selector at " + x.At.String())
		return "0"
	}
	if sel.Kind == checker.SelConst {
		return g.genExpr(sel.Const, consume) // u32.max: its literal
	}
	switch sel.Kind {
	case checker.SelField:
		if consume && sel.FromTemp && !isTrivial(g.typeOf(x)) {
			return g.fieldOfTemp(x, sel)
		}
		base := g.genExpr(x.X, false)
		var field string
		switch {
		case sel.Raw:
			field = fmt.Sprintf("%s->%s", base, selFieldC(x, sel.Field))
		case sel.Derefs > 0:
			field = fmt.Sprintf("%s->val.%s", g.xlHold(x, g.typeOf(x.X), base), selFieldC(x, sel.Field))
		default:
			field = fmt.Sprintf("%s.%s", base, selFieldC(x, sel.Field))
		}
		if sel.Bits != nil {
			// The field is the word, and a field of a @bits struct
			// its bits.
			return g.bitsReadC(g.bitsOfRecv(sel.Recv), sel.Bits, field)
		}
		return g.boxSel(sel, field, false)
	case checker.SelVariant:
		if vi := g.info.Variants[x]; vi != nil {
			return g.variantValue(vi, nil, consume)
		}
	case checker.SelPkgMember:
		if vn, ok := sel.Obj.(*types.VariantName); ok {
			_ = vn
			if vi := g.info.Variants[x]; vi != nil {
				return g.variantValue(vi, nil, consume)
			}
		}
		if v, ok := sel.Obj.(*types.Var); ok {
			// A package-level value of another package.
			if cv := g.globalVar(v); cv != nil {
				if consume && cv.owned {
					g.w("%s = 0;", cv.live)
				}
				if cv.ptr {
					return "(*" + cv.name + ")"
				}
				return cv.name
			}
		}
	}
	g.unsupported("this selector")
	return "0"
}

// fieldOfTemp moves a field out of a temporary that nothing else owns,
// `make().body` or `f()?.body` where the result is kept. The temporary
// is taken apart: the field leaves, and the fields that stay behind
// are dropped one by one at the end of the statement. Dropping the
// temporary whole would drop the field that left with it. The checker
// allows this only for a type without a destructor.
func (g *Gen) fieldOfTemp(x *ast.SelectorExpr, sel *checker.Selection) string {
	bt := g.subst(g.typeOf(x.X))
	base := g.tmp("t")
	g.w("%s %s = %s;", g.cType(bt), base, g.genExpr(x.X, true))
	taken := selFieldC(x, sel.Field)
	rest := func(name string, t types.Type) {
		if t = g.subst(t); name != taken && !isTrivial(t) {
			g.fn.temps = append(g.fn.temps, &cvar{name: base + "." + name, typ: t, owned: true})
		}
	}
	switch u := types.Underlying(bt).(type) {
	case *types.Struct:
		for _, f := range u.Fields {
			rest(fieldC(f.Name), f.Type)
		}
	case *types.Tuple:
		for i, et := range u.Elems {
			rest(fmt.Sprintf("_%d", i), et)
		}
	}
	return base + "." + taken
}

func (g *Gen) genIndex(x *ast.IndexExpr, consume bool) string {
	if g.info.IndexMuts[x] != nil {
		return g.genPlace(x) // m[i, j] whose element is changed
	}
	if call := g.info.OpCalls[x]; call != nil {
		return g.genExpr(call, consume) // m[i, j] on a type with its own index()
	}
	xt := g.typeOf(x.X)
	var bt string
	if g.fn.mutSlice > 0 && (g.isPlace(x.X) || g.throughHandle(x.X)) {
		// A view to write through: the storage is located as a place
		// is, with the checks a change through a handle makes.
		g.fn.mutSlice--
		bt = g.tmp("b")
		g.w("%s *%s = &%s;", g.cType(xt), bt, g.genPlace(x.X))
		bt = "(*" + bt + ")"
		if m := g.listMut(xt, bt); m != "" && !g.hoistedKey(g.fn.uniq, x.X) {
			g.w("%s", m) // written through: a buffer of its own
		}
		g.fn.mutSlice++
	} else if g.isPlace(x.X) {
		// Index the storage itself: no copy of the aggregate, and an
		// element written through the result is the original.
		bt = g.readPlace(x.X)
	} else if g.indexInPlace(x) {
		// An array read through a handle or a Frozen's get(), indexed
		// where it lies: a copy of the whole array for one element was
		// 256 to 512 bytes an index in AES-GCM's kernels, kept by a fast
		// build and never wiped (#1632).
		bt = "(" + g.genExpr(x.X, false) + ")"
	} else {
		base := g.genExpr(x.X, false)
		bt = g.tmp("b")
		g.w("%s %s = %s;", g.cType(xt), bt, base)
		if wipesLentCopy(xt) {
			// An element or a slice read out of a copy, a call's result
			// among them (fe_bytes(x)[0]): the copy holds every element,
			// a secret's, and is wiped where the statement ends (#1624).
			// A slice of it cannot outlive the statement: the checker
			// refuses a borrow of a temporary past its end.
			g.moveWipeTemp(bt, xt)
		}
	}
	if r, ok := x.Index[0].(*ast.RangeExpr); ok {
		lo, hi := "0", ""
		if r.Lo != nil {
			lo = g.pin(g.genExpr(r.Lo, false), r.Lo, r.Hi)
		}
		if r.Hi != nil {
			hi = g.genExpr(r.Hi, false)
			if r.Inclusive {
				// xs[a..=b] ends after b.
				hi = g.arith(token.ADD, types.Typ[types.Size], "(dx_size)("+hi+")", "((dx_size)1)")
			}
		}
		rt := g.typeOf(x)
		switch u := types.Underlying(xt).(type) {
		case *types.Basic:
			if hi == "" {
				hi = bt + ".len"
			}
			return fmt.Sprintf("dx_str_slice_s(%s, %s, %s, %s)", bt, lo, hi, g.site(x.Pos()))
		case *types.Slice:
			if hi == "" {
				hi = bt + ".len"
			}
			return fmt.Sprintf("({ dx_size lo_ = %s, hi_ = %s; dx_slice_s(lo_, hi_, %s.len, %s); (%s){ %s.ptr + lo_, hi_ - lo_ }; })", lo, hi, bt, g.site(x.Pos()), g.cType(rt), bt)
		case *types.Array:
			if hi == "" {
				hi = fmt.Sprint(u.Len)
			}
			return fmt.Sprintf("({ dx_size lo_ = %s, hi_ = %s; dx_slice_s(lo_, hi_, %d, %s); (%s){ %s.a + lo_, hi_ - lo_ }; })", lo, hi, u.Len, g.site(x.Pos()), g.cType(rt), bt)
		case *types.Opaque:
			if hi == "" {
				hi = bt + ".len"
			}
			return fmt.Sprintf("({ dx_size lo_ = %s, hi_ = %s; dx_slice_s(lo_, hi_, %s.len, %s); (%s){ %s.items + lo_, hi_ - lo_ }; })", lo, hi, bt, g.site(x.Pos()), g.cType(rt), bt)
		}
		g.unsupported("slicing " + xt.String())
		return "0"
	}
	idx := g.indexValue(x.Index[0])
	if b, ok := types.Underlying(xt).(*types.Basic); ok && (b.Kind == types.String || b.Kind == types.Bytes) {
		if g.indexProven(x) {
			return fmt.Sprintf("((dx_u8)%s.buf->data[%s.off + (%s)])", bt, bt, idx)
		}
		return fmt.Sprintf("dx_str_at_s(%s, %s, %s)", bt, idx, g.site(x.Index[0].Pos()))
	}
	return g.elementAt(xt, bt, idx, g.indexProven(x), x.Index[0].Pos())
}

func (g *Gen) genStructLit(x *ast.StructLit, consume bool) string {
	if x.Fill != nil {
		return g.genFill(x, consume)
	}
	n := g.subst(g.info.StructLits[x]).(*types.Named)
	if types.BitsOf(n) != nil {
		return g.genBitsLit(x, n, consume)
	}
	st := n.Underlying().(*types.Struct)
	// The fields are evaluated in the order they are written.
	exprs := make([]ast.Expr, len(x.Fields))
	for i, fi := range x.Fields {
		exprs[i] = fi.Value
	}
	vals := g.inOrderMoved(exprs, func(i int) types.Type { return g.structFieldType(n, x.Fields[i].Name) }, func(i int) string {
		ft := g.structFieldType(n, x.Fields[i].Name)
		return g.coerce(g.genExpr(x.Fields[i].Value, true), g.typeOf(x.Fields[i].Value), ft)
	})
	var parts []string
	for _, f := range st.Fields {
		for i, fi := range x.Fields {
			if fi.Name == f.Name {
				// A boxed field's value goes into a cell (boxed.go).
				parts = append(parts, fmt.Sprintf(".%s = %s", fieldC(f.Name), g.fieldInit(n, g.structFieldType(n, f.Name), vals[i])))
			}
		}
	}
	init := fmt.Sprintf("(%s){ %s }", g.cType(n), strings.Join(parts, ", "))
	if len(parts) == 0 {
		init = fmt.Sprintf("(%s){ 0 }", g.cType(n))
	}
	return g.ownedTemp(n, init, consume)
}

func (g *Gen) genTupleLit(x *ast.TupleLit, consume bool) string {
	t := g.typeOf(x)
	if len(x.Elems) == 0 {
		return "(dx_unit_){ 0 }"
	}
	var parts []string
	if g.info.Borrowed[x] || g.info.TupleViews[x] {
		g.noteOwn(x, "tuple", "view", g.typeOf(x))
		// A match subject made of borrows: the bits of each element,
		// which stays where it is and is dropped by its owner. One the
		// checker copies, read through a shared T, is laid down so and
		// then copied (genExpr's value copy), the copy owned (#2013).
		for i, v := range g.inOrder(x.Elems, func(i int) string { return g.genExpr(x.Elems[i], false) }) {
			parts = append(parts, fmt.Sprintf("._%d = %s", i, v))
		}
		return fmt.Sprintf("(%s){ %s }", g.cType(t), strings.Join(parts, ", "))
	}
	var elemT []types.Type
	if tt, ok := types.Underlying(g.subst(t)).(*types.Tuple); ok {
		elemT = tt.Elems
	}
	tupleT := func(i int) types.Type {
		if i < len(elemT) {
			return g.subst(elemT[i])
		}
		return g.typeOf(x.Elems[i])
	}
	for i, v := range g.inOrderMoved(x.Elems, tupleT, func(i int) string {
		v := g.genExpr(x.Elems[i], true)
		if i < len(elemT) {
			// An element may be boxed into the interface its place wants.
			v = g.coerce(v, g.typeOf(x.Elems[i]), elemT[i])
		}
		return v
	}) {
		parts = append(parts, fmt.Sprintf("._%d = %s", i, v))
	}
	return g.ownedTemp(t, fmt.Sprintf("(%s){ %s }", g.cType(t), strings.Join(parts, ", ")), consume)
}

func (g *Gen) genArrayLit(x *ast.ArrayLit, consume bool) string {
	t := g.typeOf(x)
	if len(x.Elems) == 0 {
		if at, ok := types.Underlying(t).(*types.Array); ok && at.Len == 0 {
			// Nothing to zero: a 0 would be one element too many.
			return g.ownedTemp(t, fmt.Sprintf("(%s){ }", g.cType(t)), consume)
		}
		if g.zeroNeedsInit(t) {
			// [4]string{}: four empty strings, not four without a buffer;
			// [4]Option[int]{}: four None, not four Some(0).
			return g.ownedTemp(t, g.zeroValue(t), consume)
		}
		return g.ownedTemp(t, fmt.Sprintf("(%s){ 0 }", g.cType(t)), consume)
	}
	if g.info.Borrowed[x] {
		// The variadic part of a call: the bits of each argument, which
		// stays where it is and is dropped by its owner. The array has
		// a name, so that it lasts as long as the block the call is in.
		et := types.Underlying(g.subst(t)).(*types.Array).Elem
		parts := g.inOrder(x.Elems, func(i int) string {
			return g.lend(g.genExpr(x.Elems[i], false), g.typeOf(x.Elems[i]), et)
		})
		name := g.tmp("t")
		g.w("%s %s = (%s){ .a = { %s } };", g.cType(t), name, g.cType(t), strings.Join(parts, ", "))
		return name
	}
	var elemT types.Type
	if at, ok := types.Underlying(g.subst(t)).(*types.Array); ok {
		elemT = at.Elem
	} else if lane, _, ok := types.SimdShape(g.subst(t)); ok {
		// The lanes of a Simd, whose member a takes them as an array's
		// does (simd.go).
		elemT = lane
	}
	parts := g.inOrderMoved(x.Elems, func(i int) types.Type {
		if elemT == nil {
			return g.typeOf(x.Elems[i])
		}
		return g.subst(elemT)
	}, func(i int) string {
		return g.coerce(g.genExpr(x.Elems[i], true), g.typeOf(x.Elems[i]), elemT)
	})
	if at, ok := types.Underlying(g.subst(t)).(*types.Array); ok && at.Len > int64(len(parts)) && g.zeroNeedsInit(at.Elem) {
		// [4]string{"a"}: the elements not given take the default, which
		// is not zero bits (zeroNeedsInit): the array is the default,
		// and the given elements are written over it, the default's
		// owning nothing that would need a drop.
		name := g.tmp("a")
		g.w("%s %s = %s;", g.cType(t), name, g.zeroValue(t))
		for i, p := range parts {
			g.w("%s.a[%d] = %s;", name, i, p)
		}
		return g.ownedTemp(t, name, consume)
	}
	return g.ownedTemp(t, fmt.Sprintf("(%s){ .a = { %s } }", g.cType(t), strings.Join(parts, ", ")), consume)
}

// variantValue builds an enum value.
func (g *Gen) variantValue(vi *checker.VariantInfo, args []string, consume bool) string {
	v := g.variantValue0(vi, args, consume)
	if en := g.subst(vi.Enum); consume && len(args) > 0 && wipesPassedCopy(en) {
		// A variant built around a large secret payload, Some(words(b)),
		// is built in a temporary and copied where it goes: gcc 16 kept
		// that temporary at -O2 beside the variable it was copied into.
		// Wiped where the statement ends, as a moved value's is (#1725).
		// Only enums: a struct or an array literal of secrets, a field
		// element returned by its arithmetic, keeps today's code, which
		// a wipe per operation would cost the curves (#1725, group 3).
		g.moveWipeTemp(v, en)
	}
	return v
}

func (g *Gen) variantValue0(vi *checker.VariantInfo, args []string, consume bool) string {
	en := g.subst(vi.Enum).(*types.Named)
	v := vi.Variant
	ct := g.cType(en)
	if _, ok := g.optNiche(en); ok {
		if len(args) == 0 {
			return g.ownedTemp(en, g.optNone(en), consume)
		}
		return g.ownedTemp(en, g.optSome(en, args[0]), consume)
	}
	if len(args) == 0 {
		return g.ownedTemp(en, fmt.Sprintf("(%s){ .tag = %d }", ct, v.Index), consume)
	}
	fields := en.Underlying().(*types.Enum).Variants[v.Index].Fields
	if payloads(en) > 1 && !g.filled[g.typeKey(en)] {
		// An enum fillEnum did not lay out with every byte a member:
		// the union is zeroed and the variant then written into it,
		// field by field, so that no byte of the value is left unset:
		// a compound literal leaves the union's bytes past its
		// variant indeterminate, and copied about and inlined, gcc 16
		// reports them as maybe uninitialized where a caller reads
		// another variant (a ? on a Result whose Err is the larger).
		// The C compiler trims the zeroing to the bytes the fields do
		// not cover.
		name := g.tmp("t")
		g.w("%s %s;", ct, name)
		g.w("memset(&%s, 0, sizeof %s);", name, name)
		g.w("%s.tag = %d;", name, v.Index)
		for i, a := range args {
			g.w("%s.u.%s.%s = %s;", name, variantC(v.Name), fieldName(fields[i], i), g.fieldInit(en, g.subst(fields[i].Type), a))
		}
		if !consume && !isTrivial(en) {
			g.fn.temps = append(g.fn.temps, &cvar{name: name, typ: en, owned: true})
		}
		return name
	}
	// One literal: a filled enum's pads, members it does not name, are
	// zeroed with it (fillEnum).
	var parts []string
	for i, a := range args {
		parts = append(parts, fmt.Sprintf(".%s = %s", fieldName(fields[i], i), g.fieldInit(en, g.subst(fields[i].Type), a)))
	}
	return g.ownedTemp(en, fmt.Sprintf("(%s){ .tag = %d, .u.%s = { %s } }", ct, v.Index, variantC(v.Name), strings.Join(parts, ", ")), consume)
}

// payloads is how many variants of the enum en carry fields.
func payloads(en *types.Named) int {
	n := 0
	for _, v := range en.Underlying().(*types.Enum).Variants {
		if len(v.Fields) > 0 {
			n++
		}
	}
	return n
}

// ---------------------------------------------------------------------------
// Calls

// methodInstance resolves the instance of a method on a concrete receiver
// type, binding the receiver type's parameters and the method's own.
func (g *Gen) methodInstance(recvT types.Type, name string, fn *types.Func, binds map[*types.TypeParam]types.Type) *fnInst {
	t := g.subst(recvT)
	for {
		if r, ok := t.(*types.Ref); ok {
			t = r.Elem
			continue
		}
		break
	}
	all := map[*types.TypeParam]types.Type{}
	for k, v := range binds {
		all[k] = v
	}
	if n, ok := t.(*types.Named); ok {
		if fn == nil {
			fn = n.Method(name)
		}
		for i, tp := range n.Origin().TypeParams {
			if i < len(n.Args) {
				all[tp] = n.Args[i]
			}
		}
	}
	if fn == nil {
		g.unsupported("method " + name + " on " + t.String())
		return &fnInst{name: "dx_missing", sig: &types.Signature{}}
	}
	return g.instance(fn, all)
}

func (g *Gen) genCall(x *ast.CallExpr, consume bool) string {
	if inner := g.info.Erased[x]; inner != nil {
		return g.genExpr(inner, consume) // T.rescale(x): x times a factor
	}
	ci := g.info.Calls[x]
	if ci == nil {
		g.unsupported("call at " + x.At.String())
		return "0"
	}
	moved := g.moved
	switch ci.Kind {
	case checker.CallVariant:
		direct := g.fn != nil && g.fn.directRet == ast.Expr(x)
		if direct {
			g.fn.directRet = nil // not for the variants its arguments build
		}
		en := g.subst(ci.Variant.Enum).(*types.Named)
		fields := en.Underlying().(*types.Enum).Variants[ci.Variant.Variant.Index].Fields
		args := g.inOrderMoved(ci.Args, func(i int) types.Type { return g.subst(fields[i].Type) }, func(i int) string {
			return g.coerce(g.genExpr(ci.Args[i], true), g.typeOf(ci.Args[i]), fields[i].Type)
		})
		if direct {
			return g.variantLiteral(ci.Variant, args)
		}
		return g.variantValue(ci.Variant, args, consume)
	case checker.CallBuiltin:
		return g.genBuiltinCall(x, ci, consume)
	case checker.CallConversion:
		t := g.subst(ci.ConvType)
		if ci.Conv == "downcast" {
			return g.genDowncast(t, ci.Args[0])
		}
		if ci.Conv == "shuffle" {
			return g.simdShuffle(t, ci)
		}
		if ci.Conv == "bits" || ci.Conv == "lanes" {
			// To or from a vector (simd.go).
			return g.simdConvert(t, g.subst(g.typeOf(ci.Args[0])), g.genExpr(ci.Args[0], false), ci.Conv)
		}
		if ci.Conv == "float_to_bits" || ci.Conv == "float_from_bits" {
			return g.floatBits(t, g.typeOf(ci.Args[0]), g.genExpr(ci.Args[0], false), ci.Conv)
		}
		if ci.Conv == "view" {
			// A slice under its elements' other name, []float as
			// []f64: the same pointer and length, in the other
			// slice's struct. Nothing is copied or moved.
			src := g.tmp("v")
			g.w("%s %s = %s;", g.cType(g.subst(g.typeOf(ci.Args[0]))), src, g.genExpr(ci.Args[0], false))
			return fmt.Sprintf("((%s){ %s.ptr, %s.len })", g.cType(t), src, src)
		}
		if ci.Conv == "rename" {
			// Between a named type and what it is declared over: the
			// same C type, and the value moves.
			return g.ownedTemp(t, g.genExpr(ci.Args[0], true), consume)
		}
		if bt, ok := g.info.Types[ci.Args[0]].(*types.Basic); ok && bt.IsUntyped() {
			// A constant the checker found representable: spelled in
			// the target type directly, so no default type intervenes.
			// Spelled in C that is a cast, which is also what truncate
			// means; saturate needs the value in its default type first.
			if ci.Conv != "" {
				if bt.Kind == types.UntypedFloat {
					return g.convExprMode(types.Typ[types.F64], t, g.genExpr(ci.Args[0], false), ci.Conv)
				}
				if n, ok := g.constInt(ci.Args[0]); ok {
					return g.convExprMode(types.Typ[types.Int], t, intLit(n), ci.Conv)
				}
				if lit, ok := g.untypedConst(ci.Args[0], t); ok {
					// Beyond int's range: the literal itself fits the
					// target or the checker would have refused it.
					return fmt.Sprintf("((%s)(%s))", g.cType(t), lit)
				}
			}
			if lit, ok := g.untypedConst(ci.Args[0], t); ok {
				return lit
			}
		}
		v := g.genExpr(ci.Args[0], false)
		if ci.Conv == "" && g.info.SafeOps[x] && wideKind(t) == "" && wideKind(g.typeOf(ci.Args[0])) == "" {
			// A signed value the checker proved at least zero, to an
			// unsigned type as wide or wider (Info.SafeOps, nonneg.go):
			// it fits, and the cast is the conversion, its check's panic
			// not in the object (#2473).
			if ProvenGuard() {
				return fmt.Sprintf("({ %s v_ = (%s); dx_proven_ran_add(); if (v_ < 0) dx_proven_failed(); (%s)v_; })", g.cType(g.typeOf(ci.Args[0])), v, g.cType(t))
			}
			return fmt.Sprintf("((%s)(%s))", g.cType(t), v)
		}
		// The conversion's place, for its check's panic in a fast or -g
		// build (convFail).
		saved := g.convAt
		g.convAt = x.Pos()
		defer func() { g.convAt = saved }()
		return g.convExprMode(g.typeOf(ci.Args[0]), t, v, ci.Conv)
	case checker.CallIntOp:
		return g.genIntOp(x, ci)
	case checker.CallCarry:
		return g.genCarry(x, ci)
	case checker.CallEnumOp:
		return g.genEnumOp(x, ci)
	case checker.CallBitsOp:
		return g.genBitsOp(x, ci)
	case checker.CallMmio:
		return g.genMmio(x, ci)
	case checker.CallDefault:
		t := g.subst(ci.ConvType)
		return g.ownedTemp(t, g.zeroValue(t), consume)
	case checker.CallValue:
		fv := g.pin(g.genExpr(x.Fun, false), x.Fun, ci.Args...)
		sig := types.Subst(ci.Sig, g.currentBinds()).(*types.Signature)
		if sig.Extern != "" {
			cargs := append([]string{fv}, g.inOrder(ci.Args[:len(sig.Params)], func(i int) string {
				return g.genExpr(ci.Args[i], sig.Params[i].Mode == ast.Own)
			})...)
			call := fmt.Sprintf("%s_call(%s)", g.ensureType(sig), strings.Join(cargs, ", "))
			if sig.Variadic {
				call = g.genVariadicCall(sig, cargs, ci.Extra)
			}
			if sig.Result == nil {
				g.w("%s;", call)
				return ""
			}
			return call
		}
		savedPin := g.fn.pinWipes
		g.fn.pinWipes = true
		args := append([]string{fv + ".env"}, g.inOrder(ci.Args[:len(sig.Params)], func(i int) string {
			// As for interface calls, argument-order temporaries own a
			// copy too. Nested expressions keep their own pin policy.
			g.fn.pinWipes = savedPin
			defer func() { g.fn.pinWipes = true }()
			p := sig.Params[i]
			return g.coerceAs(g.genExpr(ci.Args[i], p.Mode == ast.Own), g.typeOf(ci.Args[i]), p.Type, p.Mode == ast.Own)
		})...)
		g.fn.pinWipes = savedPin
		g.xlExclBegin(x, args)
		call := fmt.Sprintf("%s.fn(%s)", fv, strings.Join(args, ", "))
		if sig.Result == nil || isNever(sig.Result) {
			g.w("%s;", call)
			return ""
		}
		if rt := g.subst(sig.Result); !sig.ResultBorrow && isTrivial(rt) && wipesLentCopy(rt) {
			// A secret aggregate returned by value through a function
			// value, a closure's or a named function's thunk: into a
			// temporary of the statement's, which the C compiler builds
			// it in, wiped where the statement ends (#1624).
			r := g.tmp("rv")
			g.w("%s %s = %s;", g.cType(rt), r, call)
			return g.slotTemp(r, rt, true, consume)
		}
		if isTrivial(sig.Result) {
			return call
		}
		return g.ownedTemp(sig.Result, call, consume)
	}
	// s.push(f"...") on a string formats straight into s's buffer, with
	// no temporary string built, pushed and freed per call, unless the
	// f-string reads s, whose buffer the pushes may move.
	if g.stringPushFString(ci) != nil {
		fs := ci.Args[0].(*ast.FString)
		place := g.genPlace(ci.Recv)
		sb := g.tmp("sb")
		g.w("dx_sb %s = dx_str_take(&%s);", sb, place)
		g.genFStringInto(fs, sb)
		g.w("dx_str_put(&%s, &%s);", place, sb)
		return ""
	}
	// xs.sort(fn(a, b) => ...) with a closure literal: a sort specialised
	// to this call site, whose comparison is a direct call the C
	// compiler inlines.
	if ci.Kind == checker.CallMethod && ci.Fn != nil && ci.Fn.Builtin && ci.Fn.Recv != nil && ci.Fn.Pkg != nil &&
		ci.Fn.Pkg.Name == "prelude" && ci.Fn.Recv.Obj.Name() == "List" && ci.Fn.Name() == "sort" && ci.Derefs == 0 {
		// Not through a ref mut handle: the general call below holds
		// the object while the comparison runs.
		_, held := g.mutHandleOf(ci.Recv)
		if lit, ok := ci.Args[0].(*ast.FuncLit); ok && !held {
			g.genSortInline(ci, lit)
			return ""
		}
	}
	if v, ok := g.genCtOpCall(x, ci); ok {
		return v
	}
	if v, ok := g.genMemOpCall(x, ci); ok {
		return v
	}
	// f.get() on a sync.Frozen: the value where it lies in the box, a
	// borrow as long as f is. Called, the builtin returned it by value,
	// a copy of the whole value in the caller's frame on each call that
	// nothing wiped, a secret's bytes included (#1618).
	if isFrozenGet(ci) {
		if ci.Derefs == 0 {
			return fmt.Sprintf("(%s).p->val", g.genExpr(ci.Recv, false))
		}
		if _, ok := g.typeOf(ci.Recv).(*types.Ref); ok && ci.Derefs == 1 {
			// Through a handle to the Frozen: the handle is held as
			// long as what it lends, as for any method's result
			// (xlHold), and the value read where it lies (#1623).
			h := g.pin(g.genExpr(ci.Recv, false), ci.Recv)
			return fmt.Sprintf("(%s->val).p->val", g.xlHold(x, g.typeOf(ci.Recv), h))
		}
	}
	// Function or method.
	var inst *fnInst
	var args []string
	// What this call's arguments leave to do once it has returned
	// (callArgs, the adapter); a call among the arguments has taken
	// its own already.
	posts := len(g.fn.posts)
	var xlHandle string  // a ref mut receiver held exclusively for the call
	var xlField ast.Expr // the handle a field receiver is reached through
	if ci.Kind == checker.CallMethod {
		sel := methodSel(x)
		recvT := g.typeOf(ci.Recv)
		if ci.Dynamic {
			if n, ok := recvT.(*types.Named); ok {
				if _, isIface := n.Underlying().(*types.Interface); isIface {
					return g.genIfaceCall(x, ci, n, consume)
				}
			}
		}
		inst = g.methodInstance(recvT, sel.Sel, ci.Fn, ci.Binds)
		recvParam := inst.sig.Recv
		if recvParam == nil {
			g.errorf("internal: method %s on %s at %s has no receiver (fn=%v dynamic=%v)", sel.Sel, recvT, x.At, ci.Fn != nil, ci.Dynamic)
			return "0"
		}
		var pre []string
		if ci.ArgsFirst {
			// k * v is v.scale(k) with k written first: evaluated into
			// temporaries now, before the receiver (SYNTAX §14).
			pre = g.callArgs(ci, inst, true)
		}
		// A method called through a type parameter bound at a handle,
		// y.grow() in fn poke[T: Grow](x: T) instantiated at shared
		// Node: the checker saw a T and recorded no deref, and the
		// instance's receiver is the handle; the method takes the
		// object behind it (#2012).
		derefs := ci.Derefs
		if _, ok := recvT.(*types.Ref); ok && derefs == 0 {
			if _, recvIsRef := recvParam.Type.(*types.Ref); !recvIsRef {
				derefs = 1
			}
		}
		var recv string
		switch {
		case recvParam.Mode == ast.Mut:
			if derefs > 0 {
				if r, ok := recvT.(*types.Ref); ok && r.Mut {
					xlHandle = g.tmp("hx")
					g.w("%s %s = %s;", g.cType(recvT), xlHandle, g.genExpr(ci.Recv, false))
					g.w("dx_xl_begin_n(&%s->hdr, %d);", xlHandle, g.info.XlHeld[x])
					recv = "&" + xlHandle + "->val"
				} else {
					recv = "&" + g.genExpr(ci.Recv, false) + "->val"
				}
			} else if h, ok := g.mutHandleOf(ci.Recv); ok && purePath(h) {
				// A mut method on a field of the object behind a
				// handle holds the object too: located below, once the
				// arguments are evaluated.
				xlField = h
			} else {
				recv = "&" + g.genPlace(ci.Recv)
			}
		case recvParam.Mode == ast.Own && g.byPtr(inst, recvParam):
			// By address, from a temporary wiped after the call
			// (conv.go, byPtr): the receiver holds a secret.
			recv = g.ownArgAddr(g.genExpr(ci.Recv, true), recvParam.Type)
		case recvParam.Mode == ast.Own:
			recv = g.pin(g.genExpr(ci.Recv, true), ci.Recv, ci.Args...)
		case g.byPtr(inst, recvParam) && derefs == 0:
			// By address: the receiver's own storage, or a temporary.
			recv = g.addrArg(ci.Recv, recvParam.Type, false)
		default:
			recv = g.pin(g.genExpr(ci.Recv, false), ci.Recv, ci.Args...)
			if derefs > 0 {
				recv = g.xlHold(x, recvT, recv) + "->val"
			}
			if g.byPtr(inst, recvParam) {
				// The object behind the handle, which the handle keeps
				// where it is for the call.
				recv = "&" + recv
			}
		}
		args = append(args, recv)
		args = append(args, pre...)
	} else if ci.Static != nil {
		if v, ok := g.numberStatic(ci.Static); ok {
			return v
		}
		fn, binds := g.staticFunc(ci.Static)
		if fn == nil {
			return "0"
		}
		inst = g.instance(fn, binds)
	} else {
		inst = g.instance(ci.Fn, ci.Binds)
	}
	if !ci.ArgsFirst {
		args = append(args, g.callArgs(ci, inst, xlField != nil)...)
	}
	g.xlExclBegin(x, args)
	if xlField != nil {
		xlHandle = g.tmp("hx")
		rp := g.tmp("rp")
		g.w("%s %s = %s;", g.cType(g.typeOf(xlField)), xlHandle, g.genExpr(xlField, false))
		g.w("%s *%s = &%s;", g.cType(inst.sig.Recv.Type), rp, g.genPlace(ci.Recv))
		g.w("dx_xl_begin_n(&%s->hdr, %d);", xlHandle, g.info.XlHeld[x])
		args[0] = rp
	}
	callee := inst.name
	if ci.Kind == checker.CallMethod && ci.Derefs == 0 && xlField == nil && g.uncheckedBuiltin(inst) && g.hoistedKey(g.fn.uniq, stripAnd(ci.Recv)) {
		callee += "_u" // a list made its own before the loop (hoist.go)
	} else if g.noPanicDirect(inst) && g.noPanicOutOfLine(inst.fn) {
		callee += "_ni" // never inlined into a recursion (nopanic.go)
	} else if g.noPanicDirect(inst) {
		callee += "_np" // its bound is in this function's (nopanic.go)
	} else if g.scrubBody(inst) {
		callee += "_sb" // scrubbed where this function is entered (scrub.go)
	}
	if g.moved != moved {
		// An own argument moved a candidate handle: a builtin that keeps
		// it offers it once stored (#1992).
		callee = g.offerWrapper(inst, callee)
	}
	if g.resultByPtr(inst) {
		return g.slotCall(x, inst, callee, args, xlHandle, posts, consume)
	}
	call := fmt.Sprintf("%s(%s)", callee, strings.Join(args, ", "))
	// An extern "c" call whose result holds a secret: NAME_call_to and
	// the arguments after its out pointer (#1811).
	callTo, callToArgs := "", ""
	if g.cpuIntrinsic(inst.fn) {
		call = g.cpuIntrinsicCall(inst, args)
		g.neon = g.neon || g.info.Target.Resolve().Arch == "arm64"
	}
	g.cpuNeedC(x, inst.fn)
	if c, ok := g.simdFirstCall(inst, args, g.info.LanesInBounds[x]); ok {
		// load_first or store_first in a function with AVX-512: the
		// masked move, inline (simd.go).
		call = c
	} else if g.info.LanesInBounds[x] {
		// A load or a store the source proves within its slice: the
		// copy alone, with no check (simd.go).
		if c, ok := g.simdLanesProven(inst, args); ok {
			call = c
		}
	}
	if xlHandle != "" {
		// The exclusive access ends with the call; its result survives it.
		if inst.sig.Result == nil || isNever(inst.sig.Result) {
			g.w("%s;", call)
			g.w("dx_xl_end_n(&%s->hdr, %d);", xlHandle, g.info.XlHeld[x])
			g.afterCall(posts)
			return ""
		}
		call = fmt.Sprintf("({ %s r_ = %s; dx_xl_end_n(&%s->hdr, %d); r_; })", g.cType(inst.sig.Result), call, xlHandle, g.info.XlHeld[x])
	}
	if isAsmFunc(inst.fn) {
		// The program's own code, called where the caller runs (asmfunc.go).
		call = asmDirectCall(inst, args)
	} else if inst.fn.Extern != "" && inst.fn.Extern != "js" {
		// On the system stack, through the wrapper of the C pointer type
		// with this signature; the Func carries the ABI, its Signature
		// does not. A JavaScript function is called directly: a wasm
		// module has the one stack (js.go).
		es := *inst.sig
		es.Extern = inst.fn.Extern
		call = fmt.Sprintf("%s_call(%s)", g.ensureType(&es), strings.Join(append([]string{inst.name}, args...), ", "))
		if es.Variadic {
			call = g.genVariadicCall(&es, append([]string{inst.name}, args...), ci.Extra)
		} else if es.Result != nil && types.StoresSecret(g.subst(es.Result)) {
			// Written through *out (gen.go, NAME_call_to, #1811).
			callTo, callToArgs = g.ensureType(&es)+"_call_to", strings.Join(append([]string{inst.name}, args...), ", ")
		}
	}
	if inst.sig.Result == nil {
		g.w("%s;", call)
		g.afterCall(posts)
		return ""
	}
	if isNever(inst.sig.Result) {
		g.w("%s;", call)
		g.fn.posts = g.fn.posts[:posts]
		return ""
	}
	if g.liesOwned(ci.Sig, inst.sig) {
		// Checked against a bound whose method gives its result owned,
		// and this instance's method returns a part of an argument with
		// no count, by its body (#608 step 11, part 2b-ii): the call's
		// result is copied here, and is the caller's as it was checked.
		rt := g.subst(inst.sig.Result)
		g.noteOwn(x, "result-lies", "copied", rt)
		call = fmt.Sprintf("({ %s l_ = %s; %s(&l_); })", g.cType(rt), call, g.copyFn(rt))
		r := g.ownedTemp(inst.sig.Result, call, consume)
		g.afterCall(posts)
		return r
	}
	if rt := g.subst(inst.sig.Result); !inst.sig.ResultBorrow && isTrivial(rt) && wipesLentCopy(rt) {
		// A secret aggregate returned by value, by a builtin or a C
		// function (no slot of its own, resultByPtr): taken into a
		// temporary of the statement's, which the C compiler builds it
		// in, and wiped where the statement ends (#1624). A C function
		// writes it there itself, through NAME_call_to (#1811).
		r := g.tmp("rv")
		if callTo != "" {
			g.w("%s %s;", g.cType(rt), r)
			g.w("%s(&%s, %s);", callTo, r, callToArgs)
		} else {
			g.w("%s %s = %s;", g.cType(rt), r, call)
		}
		g.afterCall(posts)
		return g.slotTemp(r, rt, true, consume)
	}
	if isTrivial(inst.sig.Result) || inst.sig.ResultBorrow {
		if len(g.fn.posts) > posts {
			// The call is made now, so that what follows it does.
			r := g.tmp("r")
			g.w("%s %s = %s;", g.cType(inst.sig.Result), r, call)
			g.afterCall(posts)
			return r
		}
		return call
	}
	r := g.ownedTemp(inst.sig.Result, call, consume)
	g.afterCall(posts)
	return r
}

// slotCall writes a call of inst that gives its result through r_out
// (conv.go, resultByPtr) and returns the C value of the result: the
// let's variable or the return's slot the call was written for
// (slotFor), else a temporary of the statement's, wiped where it ends.
func (g *Gen) slotCall(x *ast.CallExpr, inst *fnInst, callee string, args []string, xlHandle string, posts int, consume bool) string {
	rt := g.subst(inst.sig.Result)
	liesOwned := g.liesOwned(g.info.Calls[x].Sig, inst.sig)
	dest, addr, given := g.slotDest(x, rt, !liesOwned)
	g.w("%s(%s);", callee, strings.Join(append([]string{addr}, args...), ", "))
	if xlHandle != "" {
		// The exclusive access ends with the call; its result survives it.
		g.w("dx_xl_end_n(&%s->hdr, %d);", xlHandle, g.info.XlHeld[x])
	}
	g.afterCall(posts)
	if given {
		return dest
	}
	if liesOwned {
		g.noteOwn(x, "result-lies", "copied", rt)
		g.slotTemp(dest, rt, slotTempWiped(inst), true)
		// Checked against a bound whose method gives its result owned
		// (genCall): copied here, and the copy is the caller's.
		return g.ownedTemp(rt, fmt.Sprintf("%s(&%s)", g.copyFn(rt), dest), consume)
	}
	return g.slotTemp(dest, rt, slotTempWiped(inst), consume)
}

// slotDest is where a call x writes its result through a slot: the
// let's variable or the return's slot it was written for (slotFor),
// when may and the types agree, with given true; else a temporary of
// the statement's, declared here, whose address is addr.
func (g *Gen) slotDest(x ast.Expr, rt types.Type, may bool) (dest, addr string, given bool) {
	given = may && g.fn.slotFor == x && types.Identical(rt, g.fn.slotType)
	if g.fn.slotFor == x {
		g.fn.slotFor = nil
	}
	if given {
		return g.fn.slotDest, g.fn.slotAddr, true
	}
	dest = g.tmp("rs")
	g.w("%s %s;", g.cType(rt), dest)
	return dest, "&" + dest, false
}

// slotTemp registers a statement's temporary a call wrote its result
// into (slotDest): it holds the secret until the statement ends, where
// it is wiped once whatever its value went to has taken it; one that is
// not consumed is dropped there first.
func (g *Gen) slotTemp(dest string, rt types.Type, wiped, consume bool) string {
	if wiped {
		g.moveWipeTemp(dest, rt)
	}
	if g.fn.slotTemps == nil {
		g.fn.slotTemps = map[string]bool{}
	}
	g.fn.slotTemps[dest] = true
	if !consume && !isTrivial(rt) {
		g.fn.temps = append(g.fn.temps, &cvar{name: dest, typ: rt, owned: true})
	}
	return dest
}

// slotTempWiped reports whether a statement's temporary that a call
// of inst writes its result into is wiped where the statement ends.
// Every one is: the measured alternative, leaving those of @inline
// callees to the scrub (wiped when the marked body returns), would
// return false for them here (#1624, docs/secrets.md).
func slotTempWiped(inst *fnInst) bool { return true }

// afterCall runs what the arguments of the call that has just been
// written left for after it, those from index from on.
func (g *Gen) afterCall(from int) {
	todo := append([]func(){}, g.fn.posts[from:]...)
	g.fn.posts = g.fn.posts[:from]
	for _, f := range todo {
		f()
	}
}

// localVar is the local or parameter an argument names, nil for any
// other expression.
func (g *Gen) localVar(e ast.Expr) *types.Var {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	id, ok := e.(*ast.Ident)
	if !ok {
		return nil
	}
	v, ok := g.info.Uses[id].(*types.Var)
	if !ok || v == nil || g.fn.vars[v] == nil {
		return nil
	}
	return v
}

// callArgs generates the arguments of a call of inst, in the order they
// are written. With temps each is evaluated into a temporary where it
// is generated, for a call whose receiver is located after them: one
// through a handle held for the call, or one written after them, as
// the v of k * v is.
func (g *Gen) callArgs(ci *checker.CallInfo, inst *fnInst, temps bool) []string {
	ownT := func(i int) types.Type {
		if p := inst.sig.Params[i]; p.Mode == ast.Own && !g.adapted(ci, inst, i) && !temps {
			return g.subst(p.Type)
		}
		return nil
	}
	return g.inOrderMoved(ci.Args[:len(inst.sig.Params)], ownT, func(i int) string {
		p := inst.sig.Params[i]
		var a, ct string
		if g.adapted(ci, inst, i) {
			// The call was checked against a bound that keeps the
			// argument, and this instance's method only borrows it
			// (#608 step 10, the adapter). A local or a parameter is
			// lent for the call, where it stays what a panic drops,
			// then taken and dropped once the call has returned. Any
			// other value is taken here, lent to the method, and
			// dropped with the statement's temporaries, after the call.
			t := g.subst(p.Type)
			if !temps && g.localVar(ci.Args[i]) != nil && types.Identical(g.subst(g.typeOf(ci.Args[i])), t) {
				arg := ci.Args[i]
				g.fn.posts = append(g.fn.posts, func() {
					if d := g.dropStmt(t, g.genExpr(arg, true)); d != "" {
						g.w("%s", d)
					}
				})
				if g.byPtr(inst, p) {
					return g.addrArg(arg, p.Type, false)
				}
				return g.lend(g.genExpr(arg, false), g.typeOf(arg), p.Type)
			}
			owned := g.ownedTemp(t, g.coerce(g.genExpr(ci.Args[i], true), g.typeOf(ci.Args[i]), p.Type), false)
			if g.byPtr(inst, p) {
				return "&" + owned
			}
			return owned
		}
		switch p.Mode {
		case ast.Mut:
			a, ct = g.genExpr(ci.Args[i], false), g.cType(p.Type)+" *" // &place
		case ast.Own:
			g.offerDepth++ // a handle the callee keeps (noteMoved)
			a, ct = g.coerce(g.genExpr(ci.Args[i], true), g.typeOf(ci.Args[i]), p.Type), g.cType(p.Type)
			g.offerDepth--
			if g.byPtr(inst, p) {
				a, ct = g.ownArgAddr(a, p.Type), g.cType(p.Type)+" *"
			}
		default:
			if g.byPtr(inst, p) {
				coerced := !types.Identical(g.subst(g.typeOf(ci.Args[i])), g.subst(p.Type))
				a, ct = g.addrArg(ci.Args[i], p.Type, coerced), g.cType(p.Type)+" *"
				break
			}
			a, ct = g.lend(g.genExpr(ci.Args[i], false), g.typeOf(ci.Args[i]), p.Type), g.cType(p.Type)
		}
		if temps {
			// Evaluated to the end before the object is held, so an
			// argument may still go through the handle.
			t := g.tmp("a")
			g.w("%s %s = %s;", ct, t, a)
			a = t
		}
		return a
	})
}

// liesOwned reports whether a call made under want, which gives its
// result owned, reaches have, whose result lies in an argument by its
// body (#608 step 11): the result is then copied where it is returned.
func (g *Gen) liesOwned(want, have *types.Signature) bool {
	return want != nil && have != nil && have.Result != nil && have.ResultBorrow && !want.ResultBorrow && !isTrivial(g.subst(have.Result))
}

// adapted reports whether argument i of a call is one the checker
// moved, under the signature the call was checked against, into a
// parameter that the function this instance calls only borrows: a
// method reached through a bound whose interface keeps the value.
func (g *Gen) adapted(ci *checker.CallInfo, inst *fnInst, i int) bool {
	if ci.Sig == nil || i >= len(ci.Sig.Params) || i >= len(inst.sig.Params) {
		return false
	}
	return ci.Sig.Params[i].Mode == ast.Own && inst.sig.Params[i].Mode == ast.Borrow && !isTrivial(g.subst(inst.sig.Params[i].Type))
}

// cLvalue matches a C name, with the fields selected under it: a
// variable or a temporary of the statement, which can be written.
var cLvalue = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`)

func (g *Gen) genIfaceCall(x *ast.CallExpr, ci *checker.CallInfo, iface *types.Named, consume bool) string {
	sel := x.Fun.(*ast.SelectorExpr)
	sig := types.Subst(ci.Sig, g.currentBinds()).(*types.Signature)
	var recv string
	if sig.Recv != nil && sig.Recv.Mode == ast.Own {
		// The method takes the value the interface value boxes: the
		// interface value is given up here, and the table's entry
		// frees its box (vtable). Nothing of it is left to drop.
		recv = g.tmp("iv")
		g.w("%s %s = %s;", g.cType(iface), recv, g.genExpr(ci.Recv, true))
	} else if sig.Recv != nil && sig.Recv.Mode == ast.Mut && g.isPlace(ci.Recv) {
		// The method changes what the value boxes: copies of it share
		// the box, so it first takes one of its own where it lies
		// (#1497, step 3). The place is written, a list's element made
		// unique with its list as any write does.
		rp := g.tmp("rp")
		g.w("%s *%s = &%s;", g.cType(iface), rp, g.genPlace(ci.Recv))
		g.w("if (__builtin_expect(!dx_iface_alone(%s->box), 0)) %s(%s);", rp, g.uniqueFn(iface), rp)
		recv = "(*" + rp + ")"
	} else if sig.Recv != nil && sig.Recv.Mode == ast.Mut && !g.info.Borrowed[ci.Recv] {
		// A temporary changed by a mut method: a call's result (a copy
		// among them), an if's, a match's or a block's value. A value
		// of its own, whose box another may share all the same: it
		// takes a box of its own where the statement holds it, which
		// drops the box it ends with; the change goes with it (#1497,
		// step 3).
		recv = g.genExpr(ci.Recv, false)
		if !cLvalue.MatchString(recv) {
			// Every temporary a mut method is called on is one the
			// statement holds by name (an owned temporary), and a box
			// of its own written there is dropped with it. Anything
			// else would share its box unseen: said, not passed over.
			g.errorf("internal: a mut method's temporary receiver is no temporary the statement holds (%s) (#1497)", recv)
		}
		g.w("if (__builtin_expect(!dx_iface_alone(%s.box), 0)) %s(&%s);", recv, g.uniqueFn(iface), recv)
	} else {
		recv = g.genExpr(ci.Recv, false)
		if !simpleExpr(ci.Recv) || len(ci.Args) > 0 {
			// The receiver is used twice below, and comes before the
			// arguments.
			recv = g.pinNow(recv, ci.Recv)
		}
	}
	savedPin := g.fn.pinWipes
	g.fn.pinWipes = true
	args := append([]string{recv + ".box"}, g.inOrder(ci.Args[:len(sig.Params)], func(i int) string {
		// The argument's own operands are pinned as any call's are;
		// the flag is this call's, for the pin inOrder makes of it.
		g.fn.pinWipes = savedPin
		defer func() { g.fn.pinWipes = true }()
		p := sig.Params[i]
		if p.Mode == ast.Mut {
			return g.genExpr(ci.Args[i], false)
		}
		return g.coerceAs(g.genExpr(ci.Args[i], p.Mode == ast.Own), g.typeOf(ci.Args[i]), p.Type, p.Mode == ast.Own)
	})...)
	g.fn.pinWipes = savedPin
	g.xlExclBegin(x, args)
	call := fmt.Sprintf("%s.vt->%s(%s)", recv, fieldC(sel.Sel), strings.Join(args, ", "))
	if sig.Result == nil {
		g.w("%s;", call)
		return ""
	}
	if rt := g.subst(sig.Result); !sig.ResultBorrow && isTrivial(rt) && wipesLentCopy(rt) {
		// A secret aggregate returned by value through the table: into
		// a temporary of the statement's, which the C compiler builds
		// it in, wiped where the statement ends (#1624).
		r := g.tmp("rv")
		g.w("%s %s = %s;", g.cType(rt), r, call)
		return g.slotTemp(r, rt, true, consume)
	}
	if isTrivial(sig.Result) {
		return call
	}
	return g.ownedTemp(sig.Result, call, consume)
}

func (g *Gen) currentBinds() map[*types.TypeParam]types.Type {
	if g.fn == nil {
		return nil
	}
	return g.fn.inst.binds
}

func (g *Gen) genBuiltinCall(x *ast.CallExpr, ci *checker.CallInfo, consume bool) string {
	if ci.Builtin == "pow" {
		// x ** y on floats: the library's pow, called at run time
		// (target.MathFlags).
		fn := "pow"
		if types.Underlying(g.subst(ci.ConvType)).(*types.Basic).Kind == types.F32 {
			fn = "powf"
		}
		v := g.inOrder(ci.Args, func(i int) string { return g.genExpr(ci.Args[i], false) })
		return fmt.Sprintf("%s(%s, %s)", fn, v[0], v[1])
	}
	recvT := g.typeOf(ci.Recv)
	switch ci.Builtin {
	case "len":
		recv := g.genExpr(ci.Recv, false)
		switch u := types.Underlying(recvT).(type) {
		case *types.Array:
			if !plainPlace(ci.Recv) {
				// The length is known, and what the receiver runs to be
				// reached is not: a call, an index's check (#1748).
				return fmt.Sprintf("((void)(%s), (dx_size)%d)", recv, u.Len)
			}
			return fmt.Sprintf("((dx_size)%d)", u.Len)
		default:
			return fmt.Sprintf("(%s).len", recv)
		}
	case "copy":
		if isTrivial(recvT) {
			return g.genExpr(ci.Recv, false)
		}
		var place string
		if _, ok := ci.Recv.(*ast.Ident); ok {
			place = g.genPlace(ci.Recv)
		} else if g.isPlace(ci.Recv) {
			// A field or an element: the helper copies from where it
			// lies, read as a read reads it (no list made unique). A
			// copy of its bits first was one more slot of the value's
			// size in the frame, which gcc does not share.
			place = g.readPlace(ci.Recv)
		} else {
			val := g.genExpr(ci.Recv, false)
			place = g.tmp("c")
			g.w("%s %s = %s;", g.cType(recvT), place, val)
		}
		return g.ownedTemp(recvT, fmt.Sprintf("%s(&%s)", g.copyFn(recvT), place), consume)
	}
	g.unsupported("builtin " + ci.Builtin)
	return "0"
}

// zeroNeedsInit reports whether t's default value is not all zero bits
// (SPEC §11.2): a string, whose default is the empty literal; an
// Option with a tag, whose None is not the tag zero bits read as, Some
// being variant 0; or an array, a tuple or a struct that holds either
// where it lies, at any depth. Zero bits there would be a string with
// no buffer, or Some of bytes nobody wrote, whose drop runs on them.
// An Option in a pointer's niche is None as NULL, which zero bits are,
// and the numbers, bools, runes, pointers and collections are zero
// bits too: those stay a memset.
func (g *Gen) zeroNeedsInit(t types.Type) bool {
	if n, ok := t.(*types.Named); ok && g.optionType != nil && n.Origin() == g.optionType {
		_, niche := g.optNiche(t)
		return !niche
	}
	switch u := types.Underlying(t).(type) {
	case *types.Basic:
		return u.Kind == types.String || u.Kind == types.Bytes
	case *types.Array:
		return u.Len > 0 && g.zeroNeedsInit(u.Elem)
	case *types.Tuple:
		for _, e := range u.Elems {
			if g.zeroNeedsInit(e) {
				return true
			}
		}
	case *types.Struct:
		for _, f := range u.Fields {
			if g.zeroNeedsInit(f.Type) {
				return true
			}
		}
	}
	return false
}

// zeroValue returns the default value of t (SYNTAX.md §14).
func (g *Gen) zeroValue(t types.Type) string {
	return g.zeroValueAt(t, 0)
}

// zeroValueAt is zeroValue at a depth of nested arrays, which names the
// loop of each.
func (g *Gen) zeroValueAt(t types.Type, depth int) string {
	if g.zeroNeedsInit(t) {
		switch u := types.Underlying(t).(type) {
		case *types.Array:
			// Element by element: the array may be long.
			z, i := fmt.Sprintf("z%d_", depth), fmt.Sprintf("i%d_", depth)
			return fmt.Sprintf("({ %s %s; for (dx_size %s = 0; %s < %d; %s++) %s.a[%s] = %s; %s; })",
				g.cType(t), z, i, i, u.Len, i, z, i, g.zeroValueAt(u.Elem, depth+1), z)
		case *types.Tuple:
			var parts []string
			for i, e := range u.Elems {
				if g.zeroNeedsInit(e) {
					parts = append(parts, fmt.Sprintf("._%d = %s", i, g.zeroValueAt(e, depth)))
				}
			}
			return fmt.Sprintf("(%s){ %s }", g.cType(t), strings.Join(parts, ", "))
		case *types.Struct:
			var parts []string
			for i, f := range u.Fields {
				if g.zeroNeedsInit(f.Type) {
					parts = append(parts, fmt.Sprintf(".%s = %s", fieldName(f, i), g.zeroValueAt(f.Type, depth)))
				}
			}
			return fmt.Sprintf("(%s){ %s }", g.cType(t), strings.Join(parts, ", "))
		}
	}
	switch u := types.Underlying(t).(type) {
	case *types.Basic:
		if u.Kind == types.String || u.Kind == types.Bytes {
			return g.stringLit("")
		}
		if u.IsHalf() {
			return fmt.Sprintf("((dx_%s){ 0 })", u.Name)
		}
		return "0"
	case *types.Enum:
		if n, ok := t.(*types.Named); ok && n.Origin() == g.optionType {
			return g.optNone(t)
		}
	}
	return fmt.Sprintf("(%s){ 0 }", g.cType(t))
}

// ---------------------------------------------------------------------------
// ?, or, match

func (g *Gen) genTry(x *ast.TryExpr, consume bool) string {
	xt := g.typeOf(x.X).(*types.Named)
	val := g.genExpr(x.X, !g.info.Borrowed[x.X])
	tmp := val
	if !g.freshTemp(x.X, xt, val) {
		tmp = g.tmp("q")
		g.w("%s %s = %s;", g.cType(xt), tmp, val)
	}
	rt := g.fn.retType.(*types.Named)
	isOption := xt.Origin() == g.optionType
	if isOption {
		g.w("if %s {", g.optIsNone(xt, tmp))
	} else {
		g.w("if (%s.tag == 1) {", tmp)
	}
	g.fn.indent++
	r := g.tmp("r")
	if isOption {
		g.w("%s %s = %s;", g.cType(rt), r, g.optNone(rt))
	} else {
		conv := g.info.Conversions[x]
		errT := g.subst(rt.Args[1])
		fromT := g.subst(xt.Args[1])
		src := tmp + ".u.v_Err._0"
		if g.info.Borrowed[x.X] && !isTrivial(fromT) {
			// A borrowed Result: its error stays with its owner, and
			// what propagates is a copy of it (#2021).
			g.noteOwn(x, "try-err", "copied", fromT)
			ec := g.tmp("ec")
			g.w("%s %s = %s(&%s);", g.cType(fromT), ec, g.copyFn(fromT), src)
			src = ec
		}
		var errVal string
		switch {
		case conv == nil || conv.Kind == checker.ConvNone:
			errVal = src
		case conv.Kind == checker.ConvLift:
			en := errT.(*types.Named)
			v := conv.Variant
			f := en.Underlying().(*types.Enum).Variants[v.Index].Fields[0]
			errVal = fmt.Sprintf("(%s){ .tag = %d, .u.%s = { .%s = %s } }", g.cType(en), v.Index, variantC(v.Name), fieldName(f, 0), src)
		case conv.Kind == checker.ConvBox:
			errVal = g.boxInto(errT.(*types.Named), fromT, src)
		}
		g.w("%s %s = { .tag = 1, .u.v_Err = { ._0 = %s } };", g.cType(rt), r, errVal)
	}
	g.dropTemps(false)
	g.dropPending(0)
	// A ? that propagates is an exit through an error.
	g.fn.errExit = true
	g.emitCleanups(0)
	g.fn.errExit = false
	g.ret(r)
	g.fn.indent--
	g.w("}")
	inner := g.subst(xt.Args[0])
	payload := tmp + ".u.v_Ok._0"
	if isOption {
		payload = g.optPayload(xt, tmp)
	}
	if g.info.Borrowed[x] || g.info.Borrowed[x.X] {
		// The payload of a borrowed operand is lent, whether or not the
		// ? is: a ? whose value is taken is copied where it is taken
		// (Info.ValueCopies), which drops Borrowed[x], and the payload
		// stays its owner's (#2021).
		if !isTrivial(inner) {
			g.noteOwn(x, "try", "lent", inner)
		}
		return payload
	}
	if !isTrivial(inner) {
		g.noteOwn(x, "try", "owned", inner)
	}
	return g.resultTemp(payload, inner, consume)
}

// lendInto builds an interface value that borrows a concrete value: the
// box is a local of the calling function holding the value's bits, marked
// so that nothing counts or drops it, and the value stays its owner's
// (SPEC §3.1). The local is the function's, not the block's: a result
// that borrows from the argument, `let r = if a { first(x) } else { .. }`,
// is read after the block the call was in.
func (g *Gen) lendInto(iface *types.Named, concrete types.Type, val string) string {
	if from, ok := dynamicIfaceOf(concrete); ok {
		box := g.boxName(from)
		b := g.tmp("bx")
		fmt.Fprintf(&g.fn.decls, "\t%s %s;\n", box, b)
		return fmt.Sprintf("%s(&%s, %s)", g.lendFn(iface, from), b, val)
	}
	box := g.boxName(concrete)
	vt := g.vtable(iface, concrete)
	b := g.tmp("bx")
	fmt.Fprintf(&g.fn.decls, "\t%s %s;\n", box, b)
	g.w("dx_hdr_init(&%s.hdr); %s.hdr.flags = DX_LENT; %s.val = %s;", b, b, b, val)
	return fmt.Sprintf("(%s){ &%s.hdr, &%s }", g.cType(iface), b, vt)
}

// boxInto builds an interface value from a concrete value, which the box
// now owns.
func (g *Gen) boxInto(iface *types.Named, concrete types.Type, val string) string {
	if from, ok := dynamicIfaceOf(concrete); ok {
		return fmt.Sprintf("%s(%s)", g.convertFn(iface, from), val)
	}
	box := g.boxName(concrete)
	vt := g.vtable(iface, concrete)
	if table, enum := g.staticBoxes(iface, concrete); table != "" {
		// A value with no data: one of its type's immortal boxes,
		// picked where the heap box would have been written, so the
		// value is evaluated where it always was.
		h := g.tmp("bx")
		if enum {
			g.w("dx_hdr *%s = &%s[(%s).tag].hdr;", h, table, val)
		} else {
			g.w("(void)(%s); dx_hdr *%s = &%s[0].hdr;", val, h, table)
		}
		return fmt.Sprintf("(%s){ %s, &%s }", g.cType(iface), h, vt)
	}
	b := g.tmp("bx")
	g.w("%s *%s = (%s *)dx_box_raw(sizeof *%s); %s->val = %s;", box, b, box, b, b, val)
	if g.canCycle(concrete) {
		// A candidate box (#2010): the collector reads its descriptor.
		g.w("%s->desc = &%s;", b, g.ifaceDesc(concrete))
	}
	return fmt.Sprintf("(%s){ &%s->hdr, &%s }", g.cType(iface), b, vt)
}

// staticBoxLimit is the most values a type's table of static boxes
// holds: an enum of more variants boxes on the heap, so that a large
// one does not put a box per variant in the image (#1476).
const staticBoxLimit = 64

// staticBoxes returns the table of static, immortal boxes of a type
// with no data, an empty struct or an enum none of whose variants has a
// payload, one box per value in variant order, and whether the type is
// an enum, whose tag indexes the table; "" for any other type, which
// boxes on the heap (#1476 (2)). Such a box is never counted
// (DX_IMMORTAL), so never dropped, freed or made a collector's
// candidate; a mut method finds it shared and copies it, as any shared
// box. A type with a drop of its own keeps the heap box, whose drop runs
// once per conversion, and so does one that holds a secret, which no
// static box may keep in the image: neither has data here, but the
// test is the rule's. So does any value boxed into an interface with an
// own method: its table takes the value out of the box and frees the
// box, which only a heap box held once can be (main's review of #2307).
func (g *Gen) staticBoxes(iface *types.Named, concrete types.Type) (string, bool) {
	n, ok := concrete.(*types.Named)
	if !ok || !isTrivial(n) || g.dropStmt(n, "v") != "" || g.canCycle(n) || types.HoldsSecret(n) || types.StoresSecret(n) {
		return "", false
	}
	it, isIface := iface.Underlying().(*types.Interface)
	if !isIface {
		return "", false
	}
	for _, m := range it.Methods {
		if m.Sig.Recv != nil && m.Sig.Recv.Mode == ast.Own {
			return "", false
		}
	}
	if _, niche := g.optNiche(n); niche {
		return "", false
	}
	values, enum := 0, false
	switch u := n.Underlying().(type) {
	case *types.Struct:
		if len(u.Fields) > 0 {
			return "", false
		}
		values = 1
	case *types.Enum:
		for _, v := range u.Variants {
			if len(v.Fields) > 0 {
				return "", false
			}
		}
		values, enum = len(u.Variants), true
	default:
		return "", false
	}
	if values == 0 || values > staticBoxLimit {
		return "", false
	}
	key := "staticbox:" + g.typeKey(n)
	if name, ok := g.helpers[key]; ok {
		return name, enum
	}
	box := g.boxName(n)
	name := g.uniqueName("dxsb_" + g.mangle(n))
	g.helpers[key] = name
	var sb strings.Builder
	fmt.Fprintf(&sb, "static %s %s[%d] = {", box, name, values)
	for i := 0; i < values; i++ {
		if i > 0 {
			sb.WriteString(",")
		}
		if enum {
			fmt.Fprintf(&sb, " { .hdr = { .count = 1, .flags = DX_IMMORTAL }, .val = { .tag = %d } }", i)
		} else {
			sb.WriteString(" { .hdr = { .count = 1, .flags = DX_IMMORTAL } }")
		}
	}
	sb.WriteString(" };\n")
	g.lits.WriteString(sb.String())
	return name, enum
}

// vtable emits the method table of concrete for iface and returns its name.
func (g *Gen) vtable(iface *types.Named, concrete types.Type) string {
	key := "vt:" + g.typeKey(iface) + ":" + g.typeKey(concrete)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxv_" + g.mangle(iface) + "_" + g.mangle(concrete))
	g.helpers[key] = name
	// A box of a type that can cycle is a candidate (or a node layer),
	// which only a table with trace and release slots can hold: the
	// program's map must list the type for this interface, which then
	// cycles. A site that boxes into an interface without the map
	// knowing it would otherwise leave the box out of the graph, a cycle
	// never found (values' review of #2042: ?, wrap, lift and as?'s
	// finder were such sites). Refused here, so that the next one is
	// found by its first program, not by a leak.
	if g.canCycle(concrete) && !g.cyclingIface(iface) {
		g.errorf("internal: %s boxed into %s, which the interface map does not list for it (checker.IfaceImpls)", concrete, iface)
	}
	if inner, ok := dynamicIfaceOf(concrete); ok {
		// An interface value where another interface is wanted: a box
		// holding it, whose table forwards to its own (#1345).
		g.forwardTable(name, iface, inner)
		return name
	}
	it := iface.Underlying().(*types.Interface)
	box := g.boxName(concrete)
	g.debugVtable(name, iface, concrete, box)
	ifaceC := g.cType(iface)
	var sb strings.Builder
	// drop: destroy the boxed value and free the box. A candidate box
	// (#2010), its value's drop in its descriptor, is let go of as the
	// collector's own are: not freed while a root or a collection still
	// names it.
	dropName := name + "_drop"
	cand := g.canCycle(concrete)
	if cand {
		fmt.Fprintf(&sb, "static void %s(dx_hdr *h) { dx_cbox_zero(h); }\n", dropName)
	} else {
		fmt.Fprintf(&sb, "static void %s(dx_hdr *h) { %s *b = (%s *)h; %s dx_box_free(&b->hdr); }\n", dropName, box, box, g.dropStmt(concrete, "b->val"))
	}
	// tid: the concrete type, which x as? T compares (typeID).
	entries := []string{g.tidC(g.typeID(types.KeyString(concrete)))}
	if g.hasFinders() {
		entries = append(entries, g.finderFn(concrete))
	}
	entries = append(entries, dropName)
	for _, m := range it.Methods {
		inst := g.methodInstance(concrete, m.Name, nil, nil)
		wrapper := fmt.Sprintf("%s_%s", name, sanitize(m.Name))
		var params []string
		var args []string
		// A handle boxed into the interface (`let v: Named = h`, h a
		// shared or ref N): the method takes the object behind it, as a
		// call through the handle does, and a mut one holds the object
		// exclusively for the call (#2044). The checker refuses a
		// method that consumes its receiver, or a mut one on a ref.
		obj := "b->val"
		through := false
		if _, isRef := concrete.(*types.Ref); isRef && inst.sig.Recv != nil {
			if _, recvRef := inst.sig.Recv.Type.(*types.Ref); !recvRef {
				obj, through = "b->val->val", true
			}
		}
		recv := obj
		if inst.sig.Recv != nil && inst.sig.Recv.Mode == ast.Mut {
			recv = "&" + obj
		}
		// A method the interface gives the value to (`fn close(own)`)
		// takes it out of its box, which ends here: the caller gave
		// the interface value up. Where the method only borrows its
		// receiver (the adapter), the value waits in the frame with
		// the parameters that are kept, and is dropped as they are.
		takes := m.Sig.Recv != nil && m.Sig.Recv.Mode == ast.Own
		lends := takes && inst.sig.Recv != nil && inst.sig.Recv.Mode == ast.Borrow && !isTrivial(concrete)
		if takes {
			recv = "v_"
			if lends {
				recv = "f_.self"
				if through {
					// The object behind the lent handle, by value,
					// as entryV takes its receiver.
					recv = "f_.self->val"
				} else if g.byPtr(inst, inst.sig.Recv) {
					recv = "&" + recv
				}
			}
		}
		args = append(args, recv)
		// A parameter the interface keeps and the method only borrows
		// (#608 step 10, the adapter): the caller gave the value up,
		// so the wrapper drops it once the method has returned, and
		// its handler does if the method panics.
		var kept []int
		for i, p := range m.Sig.Params {
			params = append(params, fmt.Sprintf("%s a%d", g.paramCType(p), i))
			arg := fmt.Sprintf("a%d", i)
			if i < len(inst.sig.Params) && p.Mode == ast.Own && inst.sig.Params[i].Mode == ast.Borrow && !isTrivial(g.subst(p.Type)) {
				kept = append(kept, i)
				arg = fmt.Sprintf("f_.a%d", i)
				if g.byPtr(inst, inst.sig.Params[i]) {
					arg = "&" + arg
				}
			}
			args = append(args, arg)
		}
		fmt.Fprintf(&sb, "static %s %s(dx_hdr *h%s) { %s *b = (%s *)h; ", g.resultCType(m.Sig), wrapper, prefixComma(params), box, box)
		if takes && cand {
			// A candidate box may still be a root: freed by the
			// collection that drops it, and never counted in (dx_box_raw),
			// so not counted out (dx_box_dead_raw).
			fmt.Fprintf(&sb, "%s v_ = b->val; dx_box_dead_raw(&b->hdr); ", g.cType(concrete))
		} else if takes {
			fmt.Fprintf(&sb, "%s v_ = b->val; dx_box_free(&b->hdr); ", g.cType(concrete))
		}
		call := fmt.Sprintf("%s(%s)", g.entryV(inst), strings.Join(args, ", "))
		if through {
			// The object is held for the call as a call through the
			// handle holds it: exclusively for a mut method, a borrow
			// counted for one that reads it, so that a change through
			// another handle meanwhile traps (#2044, values' review).
			h := "b->val"
			if takes && lends {
				h = "f_.self"
			}
			begin := fmt.Sprintf("dx_xl_borrow(&%s->hdr);", h)
			end := fmt.Sprintf("dx_xl_release(&%s->hdr);", h)
			if inst.sig.Recv.Mode == ast.Mut {
				begin = fmt.Sprintf("dx_xl_begin_n(&%s->hdr, 0);", h)
				end = fmt.Sprintf("dx_xl_end_n(&%s->hdr, 0);", h)
			}
			if m.Sig.Result != nil {
				call = fmt.Sprintf("({ %s __auto_type r__ = %s; %s r__; })", begin, call, end)
			} else {
				call = fmt.Sprintf("({ %s %s; %s })", begin, call, end)
			}
		}
		if g.liesOwned(m.Sig, inst.sig) {
			// The method returns a part of its receiver or of an argument
			// with no count, by its body, and the interface's caller owns
			// what it is given (#608 step 11, part 2b-ii): the entry takes
			// the count, before the frame lets anything go.
			rt := g.subst(inst.sig.Result)
			call = fmt.Sprintf("({ %s l_ = %s; %s(&l_); })", g.cType(rt), call, g.copyFn(rt))
		}
		// A parameter whose value holds a secret, taken by value: the
		// C ABI's copy of it, in this wrapper's argument area, is wiped
		// once the call has returned (#1725). The method, or the entry
		// it is called through, has taken or read it by then.
		var wipe strings.Builder
		for i, p := range m.Sig.Params {
			if p.Mode != ast.Mut && wipesLentCopy(g.subst(p.Type)) {
				fmt.Fprintf(&wipe, " dx_ct_wipe(&a%d, sizeof a%d);", i, i)
			}
		}
		switch {
		case len(kept) == 0 && !lends && m.Sig.Result != nil && wipe.Len() > 0:
			fmt.Fprintf(&sb, "%s r_ = %s;%s return r_; }\n", g.resultCType(m.Sig), call, wipe.String())
		case len(kept) == 0 && !lends && wipe.Len() > 0:
			fmt.Fprintf(&sb, "%s;%s }\n", call, wipe.String())
		case len(kept) == 0 && !lends && m.Sig.Result != nil:
			fmt.Fprintf(&sb, "return %s; }\n", call)
		case len(kept) == 0 && !lends:
			fmt.Fprintf(&sb, "%s; }\n", call)
		default:
			// The values wait in a frame the handler reaches.
			frameT := wrapper + "_fr"
			unwind := wrapper + "_unwind"
			var fields, inits, drops, unwinds []string
			if lends {
				fields = append(fields, fmt.Sprintf("%s self;", g.cType(concrete)))
				inits = append(inits, "v_")
				drops = append(drops, g.dropStmt(concrete, "f_.self"))
				unwinds = append(unwinds, g.dropStmt(concrete, "f->self"))
			}
			for _, i := range kept {
				t := g.subst(m.Sig.Params[i].Type)
				fields = append(fields, fmt.Sprintf("%s a%d;", g.cType(t), i))
				inits = append(inits, fmt.Sprintf("a%d", i))
				drops = append(drops, g.dropStmt(t, fmt.Sprintf("f_.a%d", i)))
				unwinds = append(unwinds, g.dropStmt(t, fmt.Sprintf("f->a%d", i)))
			}
			fmt.Fprintf(&g.typeDefs, "struct %s { %s };\n", frameT, strings.Join(fields, " "))
			fmt.Fprintf(&g.protos, "static void %s(void *p);\n", unwind)
			var ub strings.Builder
			fmt.Fprintf(&ub, "static void %s(void *p) { struct %s *f = p; %s }\n", unwind, frameT, strings.Join(unwinds, " "))
			g.funcs.WriteString(ub.String())
			fmt.Fprintf(&sb, "struct %s f_ = { %s }; dx_pad pad_ = { %s, &f_, NULL }; DX_PAD_PUSH(&pad_); ", frameT, strings.Join(inits, ", "), unwind)
			if m.Sig.Result != nil {
				fmt.Fprintf(&sb, "%s r_ = %s; DX_PAD_POP(); %s%s return r_; }\n", g.resultCType(m.Sig), call, strings.Join(drops, " "), wipe.String())
			} else {
				fmt.Fprintf(&sb, "%s; DX_PAD_POP(); %s%s }\n", call, strings.Join(drops, " "), wipe.String())
			}
		}
		entries = append(entries, wrapper)
	}
	if types.IsCopyable(concrete) {
		// clone: a box of its own over a copy of the value, for the copy
		// of an interface value that only borrows one.
		cloneName := name + "_clone"
		init := "b->val"
		if !isTrivial(concrete) {
			init = fmt.Sprintf("%s(&b->val)", g.copyFn(concrete))
		}
		descInit := ""
		if cand {
			descInit = fmt.Sprintf(" n->desc = &%s;", g.ifaceDesc(concrete))
		}
		fmt.Fprintf(&sb, "static dx_hdr *%s(dx_hdr *h) { %s *b = (%s *)h; %s *n = (%s *)dx_box_raw(sizeof *n);%s n->val = %s; return &n->hdr; }\n", cloneName, box, box, box, box, descInit, init)
		entries = append(entries, cloneName)
	} else {
		entries = append(entries, "NULL")
	}
	// share: what the boxed value holds counts atomically once its box
	// has crossed to another task (SPEC §6.2).
	if fn := g.shareFn(concrete); fn != "" {
		shareName := name + "_share"
		fmt.Fprintf(&sb, "static void %s(dx_hdr *h) { %s *b = (%s *)h; %s(&b->val); }\n", shareName, box, box, fn)
		entries = append(entries, shareName)
	} else {
		entries = append(entries, "NULL")
	}
	if g.cyclingIface(iface) {
		if cand {
			traceName, releaseName := name+"_trace", name+"_release"
			fmt.Fprintf(&sb, "static void %s(dx_hdr *h, void (*visit)(dx_hdr *, void *), void *ctx) { if (!(h->flags & DX_LENT)) visit(h, ctx); }\n", traceName)
			fmt.Fprintf(&sb, "static void %s(dx_hdr *h) { if (!(h->flags & DX_LENT)) dx_cbox_release(h); }\n", releaseName)
			entries = append(entries, traceName, releaseName)
		} else {
			entries = append(entries, "NULL", "NULL")
		}
	}
	fmt.Fprintf(&sb, "static const struct %s_vt %s = { %s };\n\n", ifaceC, name, strings.Join(entries, ", "))
	g.funcs.WriteString(sb.String())
	fmt.Fprintf(&g.protos, "static const struct %s_vt %s;\n", ifaceC, name)
	return name
}

func prefixComma(parts []string) string {
	if len(parts) == 0 {
		return ""
	}
	return ", " + strings.Join(parts, ", ")
}

func (g *Gen) genOr(x *ast.OrExpr, consume bool) string {
	xt := g.typeOf(x.X).(*types.Named)
	inner := g.subst(xt.Args[0])
	borrowed := g.info.Borrowed[x.X]
	if !isTrivial(inner) {
		g.noteOwn(x, "or", ownedOrLent(!borrowed), inner)
	}
	val := g.genExpr(x.X, !borrowed)
	tmp := val
	if !g.freshTemp(x.X, xt, val) {
		tmp = g.tmp("q")
		g.w("%s %s = %s;", g.cType(xt), tmp, val)
	}
	res := g.tmp("v")
	g.w("%s %s;", g.cType(inner), res)
	payload := tmp + ".u.v_Ok._0"
	isSome := fmt.Sprintf("(%s.tag == 0)", tmp)
	if xt.Origin() == g.optionType {
		payload = g.optPayload(xt, tmp)
		isSome = g.optIsSome(xt, tmp)
	}
	// With a borrowed operand the payload is a borrow, but a fallback
	// value is owned; it is dropped at statement end only when it was
	// the path taken and the caller did not consume it.
	fbFlag := ""
	if borrowed && !isTrivial(inner) {
		fbFlag = g.tmp("fb")
		g.w("bool %s = 0;", fbFlag)
	}
	mark := g.fn.body.Len()
	var hoisted []string
	g.w("if %s { %s = %s; } else {", isSome, res, payload)
	g.fn.indent++
	if fbFlag != "" {
		g.w("%s = 1;", fbFlag)
	}
	// The error payload, if any, is dropped on the fallback path.
	if xt.Origin() == g.resultType {
		if d := g.dropStmt(g.subst(xt.Args[1]), tmp+".u.v_Err._0"); d != "" {
			g.w("%s", d)
		}
	}
	switch fb := x.Fallback.(type) {
	case *ast.ControlExpr:
		g.genDivergingFallback(fb)
	default:
		if isNever(g.typeOf(fb)) {
			g.genDivergingFallback(fb)
		} else {
			before := len(g.fn.temps)
			fv := g.coerce(g.genExpr(fb, true), g.typeOf(fb), inner)
			g.w("%s = %s;", res, fv)
			// What the fallback made and did not hand over, such as
			// a string built for a parameter that only reads it, is
			// declared in this block but dropped with the statement,
			// since the result may still read it. Each moves to a
			// slot declared before the test, with a flag that says
			// this path was taken.
			kept := g.fn.temps[:before]
			for _, cv := range g.fn.temps[before:] {
				if cv.moveWipe {
					// A moved value's temporary (moveWiped): its value
					// is in the result now, so it is wiped here, in
					// the block that declared it.
					g.dropTemp(cv)
					continue
				}
				kept = append(kept, cv)
				slot, flag := g.tmp("h"), g.tmp("hf")
				hoisted = append(hoisted, fmt.Sprintf("%s %s; bool %s = 0;", g.cType(cv.typ), slot, flag))
				set := "1"
				if cv.cond != "" {
					set = cv.cond
				}
				g.w("%s = %s; %s = %s;", slot, cv.name, flag, set)
				cv.name, cv.cond = slot, flag
			}
			g.fn.temps = kept
		}
	}
	g.fn.indent--
	g.w("}")
	if len(hoisted) > 0 {
		text := g.fn.body.String()
		g.fn.body.Reset()
		g.fn.body.WriteString(text[:mark])
		for _, d := range hoisted {
			g.fn.body.WriteString(strings.Repeat("\t", g.fn.indent) + d + "\n")
		}
		g.fn.body.WriteString(text[mark:])
	}
	if borrowed {
		if wipesLentCopy(inner) {
			// Copies of what is lent, the Option and its payload,
			// which nothing drops (#1623): wiped where the statement
			// ends, after a fallback in res is dropped (the list is
			// run last first).
			g.fn.temps = append(g.fn.temps, &cvar{name: res, typ: inner, moveWipe: true}, &cvar{name: tmp, typ: xt, moveWipe: true})
		}
		if fbFlag != "" && !consume {
			g.fn.temps = append(g.fn.temps, &cvar{name: res, typ: inner, owned: true, cond: fbFlag})
		}
		if fbFlag != "" && consume {
			// A let takes the result (genLet): it drops what the
			// fallback made, when that was the path taken (#1652).
			g.fn.orFallback, g.fn.orFallbackOf = fbFlag, x
		}
		return res
	}
	if consume && (wipesMoveSource(inner) || wipesLentCopy(inner)) {
		// The value goes on from res, and from the shell it was taken
		// out of: both are wiped where the statement ends, as a moved
		// place is (moveWiped). A trivial one too, a struct with a
		// @secret field or an array of secrets, whose copy in res a C
		// compiler may keep in the frame (gcc 13 does at -O2, #1624).
		g.fn.temps = append(g.fn.temps, &cvar{name: res, typ: inner, moveWipe: true})
		if tmp != val {
			g.fn.temps = append(g.fn.temps, &cvar{name: tmp, typ: xt, moveWipe: true})
		}
	}
	return g.resultTemp(res, inner, consume)
}

// matchSubject evaluates a subject into a named C value and reports
// whether its payloads are owned by the match (a temporary subject).
// subjectType is the type the patterns of a match apply to: the enum
// behind the handle when the subject is one.
func (g *Gen) subjectType(e ast.Expr) types.Type {
	t := g.typeOf(e)
	if g.info.MatchDeref[e] {
		return t.(*types.Ref).Elem
	}
	if g.info.MatchArena[e] {
		return types.ArenaPtr(t).Elem
	}
	return t
}

func (g *Gen) matchSubject(e ast.Expr) (string, bool) {
	return g.matchSubjectOwn(e, false)
}

// matchSubjectOwn is matchSubject with the subject consumed when own is
// set (`match own x`): the payloads then move into the bindings.
func (g *Gen) matchSubjectOwn(e ast.Expr, own bool) (subj string, subjOwned bool) {
	if g.own != nil {
		defer func() { g.noteOwn(e, "subject", ownedOrLent(subjOwned), g.typeOf(e)) }()
	}
	g.xlBinding(e)
	t := g.typeOf(e)
	if g.info.MatchMut[e] {
		// The subject where it lies: the patterns test it there and the
		// bindings are pointers into it (bindPattern).
		tmp := g.tmp("m")
		g.w("%s *%s = &%s;", g.cType(t), tmp, g.genPlace(e))
		return "(*" + tmp + ")", false
	}
	if g.info.MatchArena[e] {
		// borrow T of an @arena enum: the patterns read what it points
		// at, which the arena keeps for as long as the borrow lives.
		tmp := g.tmp("m")
		g.w("%s %s = %s;", g.cType(t), tmp, g.genExpr(e, false))
		return "(*" + tmp + ")", false
	}
	if own && !g.info.MatchDeref[e] && !isTrivial(t) {
		val := g.genExpr(e, true)
		if g.freshTemp(e, t, val) {
			return val, true
		}
		tmp := g.tmp("m")
		g.w("%s %s = %s;", g.cType(t), tmp, val)
		return tmp, true
	}
	if g.info.MatchDeref[e] && g.info.DerefCopies[e] {
		// A shared T of a value (#608 step 12, part 3): the object is
		// copied, and the bindings own their parts of the copy.
		var h string
		if g.isPlace(e) {
			h = g.readPlace(e)
		} else {
			h = g.ownedTemp(t, g.genExpr(e, true), false)
		}
		et := g.subjectType(e)
		tmp := g.tmp("m")
		g.w("%s %s = %s(&%s->val);", g.cType(et), tmp, g.copyFn(et), h)
		return tmp, true
	}
	if g.info.MatchDeref[e] {
		// The handle stays alive for the match (a temporary one is
		// dropped with the statement) and the patterns read through it.
		var h string
		if g.isPlace(e) {
			h = g.readPlace(e)
		} else {
			h = g.ownedTemp(t, g.genExpr(e, true), false)
		}
		tmp := g.tmp("m")
		g.w("%s %s = %s;", g.cType(t), tmp, h)
		// The bindings borrow through the handle for as long as the
		// checker says: the match, which runs inside a scope of its
		// own (genMatch, genIf, genWhile), or a binding around it.
		tmp = g.xlHold(e, t, tmp)
		return tmp + "->val", false
	}
	owned := false
	switch x := unparen(e).(type) {
	case *ast.Ident, *ast.IndexExpr:
		// A subject read through a shared T is copied (#608 step 12,
		// part 3): the bindings own their parts of the copy.
		owned = g.valueCopy(e) && !isTrivial(t)
	case *ast.SelectorExpr:
		// A field of a temporary is a temporary: the bindings own its
		// payloads, and what is left of it is dropped (fieldOfTemp).
		sel := g.info.Selections[x]
		owned = (sel != nil && sel.Kind == checker.SelField && sel.FromTemp || g.valueCopy(e)) && !isTrivial(t)
	default:
		owned = !isTrivial(t) && !g.info.Borrowed[e]
	}
	val := g.genExpr(e, owned)
	if g.freshTemp(e, t, val) {
		if !owned {
			g.addLentWipe(val, t)
		}
		return val, owned
	}
	tmp := g.tmp("m")
	g.w("%s %s = %s;", g.cType(t), tmp, val)
	if !owned {
		// A copy of what is lent, read where it lies by the bindings.
		g.addLentWipe(tmp, t)
	}
	return tmp, owned
}

// freshTemp reports whether val, the value of e of type t, is a call's
// result in a temporary of its own, the one the line just written
// declares: a match, a ? or an `or` reads it where it is. A second
// named copy of it was one more slot of its size in the frame, which
// gcc does not share with the first (stack-frames notes); the copy
// changed nothing else, as it held the same bits, and whether the
// temporary is dropped at the statement's end is as it was.
func (g *Gen) freshTemp(e ast.Expr, t types.Type, val string) bool {
	if _, ok := unparen(e).(*ast.CallExpr); !ok || !cIdentRe.MatchString(val) {
		return false
	}
	if g.fn.slotTemps[val] {
		return true // a call's result slot (slotCall)
	}
	body := strings.TrimRight(g.fn.body.String(), "\n")
	last := body[strings.LastIndexByte(body, '\n')+1:]
	return strings.HasPrefix(strings.TrimLeft(last, "\t"), g.cType(t)+" "+val+" = ")
}

// cIdentRe matches a C identifier.
var cIdentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z_0-9]*$`)

// patternCond returns a C condition testing pattern p against the value
// at path.
func (g *Gen) patternCond(p ast.Pattern, t types.Type, path string) string {
	switch p := p.(type) {
	case *ast.WildcardPat:
		return "1"
	case *ast.BindPat:
		if vi := g.info.Patterns[p]; vi != nil {
			if en := g.subst(vi.Enum); isNicheOption(g, en) {
				if vi.Variant.Name == "Some" {
					return g.optIsSome(en, path)
				}
				return g.optIsNone(en, path)
			}
			return fmt.Sprintf("%s.tag == %d", path, vi.Variant.Index)
		}
		return "1"
	case *ast.LitPat:
		if k := wideKind(t); k != "" {
			return fmt.Sprintf("dx_%s_cmp(%s, %s) == 0", k, path, g.widePatLit(p, t))
		}
		lit := g.genLitTyped(p.Lit, t)
		if p.Neg {
			lit = "(-" + lit + ")"
		}
		if b, ok := types.Underlying(t).(*types.Basic); ok && (b.Kind == types.String || b.Kind == types.Bytes) {
			return fmt.Sprintf("dx_str_eq(%s, %s)", path, lit)
		}
		return fmt.Sprintf("%s == %s", path, lit)
	case *ast.RangePat:
		if k := wideKind(t); k != "" {
			op := "<"
			if p.Inclusive {
				op = "<="
			}
			return fmt.Sprintf("(dx_%s_cmp(%s, %s) >= 0 && dx_%s_cmp(%s, %s) %s 0)", k, path, g.widePatLit(p.Lo, t), k, path, g.widePatLit(p.Hi, t), op)
		}
		lo := g.genLitTyped(p.Lo.Lit, t)
		hi := g.genLitTyped(p.Hi.Lit, t)
		if p.Lo.Neg {
			lo = "(-" + lo + ")"
		}
		if p.Hi.Neg {
			hi = "(-" + hi + ")"
		}
		op := "<"
		if p.Inclusive {
			op = "<="
		}
		return fmt.Sprintf("(%s >= %s && %s %s %s)", path, lo, path, op, hi)
	case *ast.TuplePat:
		tt := types.Underlying(t).(*types.Tuple)
		var conds []string
		for i, el := range p.Elems {
			c := g.patternCond(el, tt.Elems[i], fmt.Sprintf("%s._%d", path, i))
			if c != "1" {
				conds = append(conds, c)
			}
		}
		if len(conds) == 0 {
			return "1"
		}
		return "(" + strings.Join(conds, " && ") + ")"
	case *ast.StructPat:
		var conds []string
		for _, f := range p.Fields {
			ft := g.structFieldType(t, f.Name)
			c := g.patternCond(f.Pat, ft, g.fieldRead(g.subst(t), ft, path+"."+fieldC(f.Name)))
			if c != "1" {
				conds = append(conds, c)
			}
		}
		if len(conds) == 0 {
			return "1"
		}
		return "(" + strings.Join(conds, " && ") + ")"
	case *ast.VariantPat:
		if use := g.info.PatConsts[p]; use != nil {
			val := g.genExpr(use, false)
			if b, ok := types.Underlying(t).(*types.Basic); ok && (b.Kind == types.String || b.Kind == types.Bytes) {
				return fmt.Sprintf("dx_str_eq(%s, %s)", path, val)
			}
			if k := wideKind(t); k != "" {
				return fmt.Sprintf("dx_%s_cmp(%s, %s) == 0", k, path, val)
			}
			return fmt.Sprintf("%s == %s", path, val)
		}
		vi := g.info.Patterns[p]
		if vi == nil {
			return "0"
		}
		en := g.subst(vi.Enum).(*types.Named)
		if pt, ok := g.optNiche(en); ok {
			if vi.Variant.Name != "Some" {
				return g.optIsNone(en, path)
			}
			conds := []string{g.optIsSome(en, path)}
			if len(p.Args) == 1 {
				if c := g.patternCond(p.Args[0], pt, path); c != "1" {
					conds = append(conds, c)
				}
			}
			return "(" + strings.Join(conds, " && ") + ")"
		}
		conds := []string{fmt.Sprintf("%s.tag == %d", path, vi.Variant.Index)}
		fields := en.Underlying().(*types.Enum).Variants[vi.Variant.Index].Fields
		for i, a := range p.Args {
			c := g.patternCond(a, g.subst(fields[i].Type), g.fieldRead(en, g.subst(fields[i].Type), fmt.Sprintf("%s.u.%s.%s", path, variantC(vi.Variant.Name), fieldName(fields[i], i))))
			if c != "1" {
				conds = append(conds, c)
			}
		}
		return "(" + strings.Join(conds, " && ") + ")"
	case *ast.OrPat:
		var conds []string
		for _, alt := range p.Alts {
			conds = append(conds, g.patternCond(alt, t, path))
		}
		return "(" + strings.Join(conds, " || ") + ")"
	case *ast.AtPat:
		return g.patternCond(p.Pat, t, path)
	}
	return "0"
}

func (g *Gen) genMatch(x *ast.MatchExpr, consume bool) string {
	if x.Param {
		return g.genMatchTypeParam(x, consume)
	}
	if x.Type {
		return g.genMatchType(x, consume)
	}
	st := g.subjectType(x.Subject)
	rt := g.typeOf(x)
	// A scope for the subject: a borrow through a handle is released
	// when the match ends.
	g.pushScope(false, "")
	defer g.popScope()
	subj, owned := g.matchSubjectOwn(x.Subject, x.Own)
	res, flag := "", ""
	if !isUnit(rt) && !isNever(rt) {
		res = g.tmp("v")
		g.w("%s %s;", g.cType(rt), res)
		g.branchType(res, rt)
		flag = g.borrowedResult(x, res, rt)
	}
	open := false
	// With a guard an arm may match and still not be taken, so the arms
	// are not an else-if chain: a flag says that one was taken.
	taken := ""
	for _, arm := range x.Arms {
		if arm.Guard != nil && taken == "" {
			taken = g.tmp("mt")
			g.w("bool %s = 0;", taken)
		}
	}
	for i, arm := range x.Arms {
		kw := "if"
		if i > 0 && taken == "" {
			kw = "else if"
		}
		cond := g.patternCond(arm.Pattern, st, subj)
		open = cond != "1" || arm.Guard != nil
		if taken != "" {
			cond = "!" + taken + " && " + cond
		}
		g.w("%s (%s) {", kw, cond)
		g.fn.indent++
		g.pushScope(false, "")
		if arm.Guard != nil {
			// The guard reads the bindings where the subject lies; they
			// take what they bind only once it holds (SPEC §2.9).
			if owned {
				g.bindPattern(arm.Pattern, st, subj, false)
			} else {
				g.bindPattern(arm.Pattern, st, subj, owned)
			}
			g.pushTemps()
			pos := g.at(arm.Guard.Pos())
			ok := g.tmp("gd")
			g.w("bool %s = %s;", ok, g.genExpr(arm.Guard, false))
			g.flushTemps()
			g.fn.pos = pos
			g.popTemps()
			g.w("if (%s) {", ok)
			g.fn.indent++
			g.w("%s = 1;", taken)
			g.pushScope(false, "")
			if owned {
				g.bindPattern(arm.Pattern, st, subj, true)
			}
		} else {
			if taken != "" {
				g.w("%s = 1;", taken)
			}
			g.bindPattern(arm.Pattern, st, subj, owned)
		}
		if be, ok := arm.Body.(*ast.BlockExpr); ok {
			g.genBranch(be.Block, res)
		} else {
			// The arm's own temporaries are a list of their own, and
			// the statement's stay pending behind it: a return, a ? or
			// a break written as the arm drops them on its way out.
			g.pushTemps()
			pos := g.at(arm.Body.Pos())
			if res != "" {
				g.assignBranch(res, arm.Body)
			} else {
				// An arm whose value nobody takes is a statement: a call that
				// is only an expression would otherwise not be made.
				g.genExprStmt(arm.Body)
			}
			g.flushTemps()
			g.fn.pos = pos
			g.popTemps()
		}
		if arm.Guard != nil {
			g.popScope()
			g.fn.indent--
			g.w("}")
		}
		g.popScope()
		g.fn.indent--
		g.w("}")
	}
	if open && taken != "" {
		g.w("if (!%s) { __builtin_trap(); }", taken)
	} else if open {
		// The arms cover every value (the checker requires it), which
		// the C compiler cannot know: without this it sees a path on
		// which the result is never set and no arm's return is taken.
		// A value no arm matches is a corrupt one; stop there.
		g.w("else { __builtin_trap(); }")
	}
	if res == "" {
		return ""
	}
	return g.branchResult(res, rt, flag, consume)
}

// ---------------------------------------------------------------------------
// Closures as values

// coerce converts an owned value of type from to type to where the checker
// allowed an implicit conversion: boxing into an interface.
func (g *Gen) coerce(val string, from, to types.Type) string {
	return g.coerceAs(val, from, to, true)
}

// lend converts a borrowed value of type from to type to: an interface
// value made of a borrow takes nothing from its owner.
func (g *Gen) lend(val string, from, to types.Type) string {
	return g.coerceAs(val, from, to, false)
}

// boxes reports whether a value of type from used as to is boxed into an
// interface value.
func (g *Gen) boxes(from, to types.Type) bool {
	if from == nil || to == nil {
		return false
	}
	tn, ok := to.(*types.Named)
	if !ok {
		return false
	}
	if _, isIface := tn.Underlying().(*types.Interface); !isIface {
		return false
	}
	if fn, ok := from.(*types.Named); ok && fn.Origin() == tn.Origin() {
		return false
	}
	if b, ok := from.(*types.Basic); ok && b.Kind == types.Never {
		return false
	}
	return true
}

func (g *Gen) coerceAs(val string, from, to types.Type, owned bool) string {
	if val == "" || !g.boxes(from, to) {
		return val
	}
	tn := to.(*types.Named)
	if !owned {
		return g.lendInto(tn, from, val)
	}
	return g.boxInto(tn, from, val)
}

// genClosure builds a closure value. A closure that cannot outlive the
// call it is passed to keeps its environment on the stack and borrows
// its captures; one that escapes owns a heap environment.
func (g *Gen) genClosure(lit *ast.FuncLit, consume bool) string {
	ci := g.info.Closures[lit]
	if ci == nil {
		g.unsupported("this closure")
		return "0"
	}
	sig := types.Subst(ci.Sig, g.currentBinds()).(*types.Signature)
	fnT := g.cType(sig)
	g.thunkN++
	env := fmt.Sprintf("dxc_env%d", g.thunkN)
	thunk := fmt.Sprintf("dxc_fn%d", g.thunkN)
	type cap struct {
		v    *types.Var
		src  *cvar
		t    types.Type
		name string
		ref  bool // the environment points at the variable
	}
	var caps []cap
	var def strings.Builder
	fmt.Fprintf(&def, "struct %s {", env)
	for i, v := range ci.Captures {
		src := g.fn.vars[v]
		if src == nil {
			g.errorf("internal: captured variable %s has no C local", v.Name())
			continue
		}
		t := g.subst(v.Type)
		_, ref := ci.ByRef[v]
		c := cap{v: v, src: src, t: t, name: fmt.Sprintf("c%d", i), ref: ref || !ci.Escapes}
		caps = append(caps, c)
		if !c.ref {
			fmt.Fprintf(&def, " %s %s;", g.cType(t), c.name)
		} else {
			// A closure the callee cannot keep captures by borrow: the
			// environment points at the variables, so a write inside the
			// closure is a write to the variable (SPEC §2.9).
			fmt.Fprintf(&def, " %s *%s;", g.cType(t), c.name)
		}
	}
	if len(caps) == 0 {
		def.WriteString(" char _;")
	}
	def.WriteString(" };\n")
	g.typeDefs.WriteString(def.String())

	// The environment, filled here. Without captures there is none:
	// the value is plain (types.Signature.Plain), copied as a struct
	// and shared between tasks, so nothing may be owned through it.
	e := g.tmp("env")
	switch {
	case len(caps) == 0:
		g.w("struct %s *%s = NULL;", env, e)
	case ci.Escapes:
		g.w("struct %s *%s = dx_xmalloc(sizeof *%s);", env, e, e)
	default:
		// On the stack, declared with the function's own temporaries:
		// the closure lives as long as the expression it is lent to, a
		// call the branch of an if or a match is an argument of among
		// them, and a declaration in the branch's C block would end
		// with the branch, before the call (#2329). The LLVM backend
		// allocates at the function's entry as well.
		fmt.Fprintf(&g.fn.decls, "\tstruct %s %s_s;\n", env, e)
		g.w("struct %s *%s = &%s_s;", env, e, e)
	}
	for _, c := range caps {
		src := c.src.name
		if c.ref {
			g.noteOwn(lit, "capture "+c.v.Name(), "ref", c.t)
			if !c.src.ptr {
				src = "&" + src
			}
			g.w("%s->%s = %s;", e, c.name, src)
			if fn := g.shareFn(c.t); fn != "" && ci.Task {
				// A task of a scope borrows it from the with's frame:
				// what it reads there crosses (docs/scopes.md, step 5).
				g.w("%s(%s->%s);", fn, e, c.name)
			}
			continue
		}
		if c.src.ptr {
			src = "(*" + src + ")"
		}
		if ci.Copies[c.v] {
			// A value: the closure's own copy, and the variable stays.
			g.noteOwn(lit, "capture "+c.v.Name(), "copied", c.t)
			g.w("%s->%s = %s(&%s);", e, c.name, g.copyFn(c.t), src)
		} else {
			g.noteOwn(lit, "capture "+c.v.Name(), "bits", c.t)
			g.w("%s->%s = %s;", e, c.name, src)
			if c.src.owned && !c.v.Borrowed {
				g.w("%s = 0;", c.src.live)
				if wipesMoveSource(c.t) {
					// Moved into the environment: the variable it left
					// is wiped, as a moved place is (moveWiped; #1725).
					g.w("dx_ct_wipe(&%s, sizeof %s);", src, src)
				}
			}
		}
		if fn := g.shareFn(c.t); fn != "" && ci.Task {
			// The body of a task of a scope: what it captures, and a
			// borrow it copies from the with's frame, crosses.
			g.w("%s(&%s->%s);", fn, e, c.name)
		}
	}
	desc := "NULL"
	if ci.Escapes && len(caps) > 0 {
		dropName := env + "_drop"
		var d strings.Builder
		fmt.Fprintf(&d, "static void %s(void *p) { struct %s *env = p;", dropName, env)
		for _, c := range caps {
			if c.ref {
				// What a task changed in the with's frame was made by
				// it: marked shared before its scope's wait returns.
				if fn := g.shareFn(c.t); fn != "" && ci.ByRef[c.v] {
					fmt.Fprintf(&d, " %s(env->%s);", fn, c.name)
				}
				continue
			}
			if !c.v.Borrowed || ci.Copies[c.v] {
				if ds := g.dropStmt(c.t, "env->"+c.name); ds != "" {
					d.WriteString(" " + ds)
				}
			}
		}
		for _, c := range caps {
			if !c.ref && types.StoresSecret(c.t) {
				// What it captured of a secret by value, a trivial
				// value that no drop wipes among it, does not go back
				// to the allocator (#1618); a capture by reference
				// holds a pointer.
				d.WriteString(" dx_rt_wipe(env, sizeof *env);")
				break
			}
		}
		d.WriteString(" free(env); }\n")
		fmt.Fprintf(&g.protos, "static void %s(void *p);\n", dropName)
		// The value's third word (#1995): the environment's descriptor,
		// with the collector's trace and shallow drop when a capture it
		// owns can be part of a cycle.
		var names []string
		var ts []types.Type
		wipe := false
		for _, c := range caps {
			// Wiped as the drop wipes it (#1618).
			wipe = wipe || (!c.ref && types.StoresSecret(c.t))
			if c.ref || (c.v.Borrowed && !ci.Copies[c.v]) {
				continue
			}
			names = append(names, c.name)
			ts = append(ts, c.t)
		}
		trace, shallow := g.envCollector(env, names, ts, wipe, "static ")
		if ci.Shares {
			// A closure that may cross tasks: its descriptor carries the
			// share (#2222).
			share := g.envShare(env, envPtrs(names), ts, true, "static ")
			fmt.Fprintf(&g.protos, "static const dx_fn_desc_shared %s_desc = { { %s, %s, %s }, %s };\n", env, dropName, trace, shallow, share)
			desc = "&" + env + "_desc.fn"
		} else {
			fmt.Fprintf(&g.protos, "static const dx_fn_desc %s_desc = { %s, %s, %s };\n", env, dropName, trace, shallow)
			desc = "&" + env + "_desc"
		}
		g.funcs.WriteString(d.String())
	}

	// The code: captures are read from the environment as borrows.
	var captured []types.Type
	for _, c := range caps {
		captured = append(captured, c.t)
	}
	scrub := g.closureScrubs(lit, sig, captured)
	outer := g.fn
	fs := newFnState(outer.inst)
	fs.scrub, fs.closureMark = scrub, scrub
	// A face's body, the call's bound counting it (nopanic.go).
	fs.noPanic = !scrub && g.faceLit(lit)
	if fs.noPanic {
		// Marked as a @nopanic body is, for framesplit: its code is a
		// root of CheckedReach and held to its need by MeasuredNeeds.
		fs.prologue = framesplit.NeedLineC(g.closureNeed(lit, g.currentBinds()), 1) + "\n" + fs.prologue
		g.npMarked++
	}
	// What a closure reaches is not inferred: it may park.
	fs.parks = true
	g.begin(fs, outer.file, lit.Pos())
	fs.srcFile = outer.srcFile
	fs.retType = sig.Result
	if lit.Body != nil {
		fs.frameVars = g.deferVars(lit.Body)
	}
	g.fn = fs
	g.pushScope(false, "")
	g.w("struct %s *env = p;", env)
	for _, c := range caps {
		if c.ref {
			// Through the pointer, like a mut parameter: declared as
			// one, typed as the variable so a write drops the old value.
			cv := g.newLocal(c.v, &types.Ptr{Elem: c.t})
			if cv.inFrame {
				g.w("%s = env->%s;", cv.name, c.name)
			} else {
				g.w("%s *%s = env->%s;", g.cType(c.t), cv.name, c.name)
			}
			cv.typ = c.t
			cv.owned = false
			cv.ptr = true
			continue
		}
		// A capture by move lives in the environment, and the body
		// works on it there: a change the closure makes, a push that
		// moves a list's storage or an assignment, must be what the
		// next call finds and what the environment drops. A local
		// copy would leave the environment with the old bits.
		cv := g.newLocal(c.v, &types.Ptr{Elem: c.t})
		if cv.inFrame {
			g.w("%s = &env->%s;", cv.name, c.name)
		} else {
			g.w("%s *%s = &env->%s;", g.cType(c.t), cv.name, c.name)
		}
		cv.typ = c.t
		cv.owned = false
		cv.ptr = true
	}
	var params []string
	args := []string{"p"}
	for i, p := range sig.Params {
		v := g.info.Defs[lit.Params[i]]
		cname := "p_" + sanitize(p.Name)
		params = append(params, fmt.Sprintf("%s %s", g.paramCType(p), cname))
		args = append(args, cname)
		if v != nil {
			g.declareParam(v, cname, p)
		}
		if p.Mode == ast.Borrow && wipesPassedCopy(g.subst(p.Type)) {
			// A closure takes its parameters by value, through a
			// function value: one that holds a secret in a large
			// aggregate is the C ABI's copy, in the caller's argument
			// area, wiped where the closure ends; clang 23 kept it at
			// -O2 (#1725).
			g.addLentWipe(cname, g.subst(p.Type))
		}
	}
	if lit.Expr != nil {
		g.at(lit.Expr.Pos())
		moved := g.moved
		val := g.coerce(g.genExpr(lit.Expr, true), g.typeOf(lit.Expr), sig.Result)
		// An expression body is no statement: it polls as genStmt does.
		poll := func() {
			if g.moved != moved {
				g.w("dx_cbox_poll();")
			}
		}
		if sig.Result != nil {
			tmp := g.tmp("r")
			g.w("%s %s = %s;", g.cType(sig.Result), tmp, val)
			g.flushTemps()
			g.emitCleanups(0)
			poll()
			g.ret(tmp)
		} else {
			g.flushTemps()
			poll()
			g.popScope()
			g.w("@POP@")
			g.w("DX_NO_SIBCALL();")
		}
	} else {
		g.genBlockStmts(lit.Body.Stmts)
		if !endsWithReturn(lit.Body) {
			g.at(lit.Body.End)
			g.popScope()
			g.w("@POP@")
			// A closure may park (fs.parks), as a function's end does.
			g.w("DX_NO_SIBCALL();")
			g.endOfValueFn(sig)
		}
	}
	g.fn = outer
	header := fmt.Sprintf("static %s %s(void *p%s)", g.resultCType(sig), thunk, prefixComma(params))
	fmt.Fprintf(&g.protos, "%s;\n", header)
	if scrub {
		// The body, which marks the stack, behind the entry the value
		// points at, which scrubs it (#1699).
		bh := fmt.Sprintf("static %s %s_sb(void *p%s)", g.resultCType(sig), thunk, prefixComma(params))
		fmt.Fprintf(&g.protos, "%s;\n", bh)
		g.funcs.WriteString(g.assemble(bh, fs, thunk))
		result := g.resultCType(sig)
		if isNever(sig.Result) {
			result = ""
		}
		var entry, wipe strings.Builder
		for i, p := range sig.Params {
			t := g.subst(p.Type)
			if p.Mode != ast.Mut && (wipesPassedCopy(t) || wipesMoveSource(t)) {
				// The entry receives its own by-value copy, separate from
				// the body's. On AArch64 it lives in the caller's argument
				// area, above the scrub, and belongs to this wrapper.
				fmt.Fprintf(&wipe, "\tdx_ct_wipe(&%s, sizeof %s);\n", args[i+1], args[i+1])
			}
		}
		closureEntry(&entry, header, thunk, args, result, wipe.String())
		g.funcs.WriteString(entry.String())
	} else {
		g.funcs.WriteString(g.assemble(header, fs, thunk))
	}
	g.lastThunk = thunk
	return g.ownedTemp(sig, fmt.Sprintf("(%s){ %s, %s, %s }", fnT, e, thunk, desc), consume)
}

// ---------------------------------------------------------------------------
// Function assembly and the panic handler

// assemble renders a function from its state. With a frame, the function
// opens by zeroing the frame and registering its cleanup handler, and
// every @POP@ marker unregisters it; without one the markers vanish
// (dropPops).
func (g *Gen) assemble(header string, fs *fnState, name string) string {
	body := fs.body.String()
	var sb strings.Builder
	sb.WriteString(header + " {\n" + fs.prologue)
	if !fs.noPanic && !(fs.noCheck && !fs.hasFrame) {
		sb.WriteString("\tDX_STACK_CHECK();\n")
	}
	if fs.scrub && (fs.closureMark || g.scrubMarks(fs.inst)) {
		sb.WriteString("\tDX_SCRUB_MARK();\n")
	}
	if fs.hasFrame && fs.noPanic {
		// Nothing below it unwinds: the frame holds what the body
		// keeps there, and no handler is registered.
		frameT := "dxfr_" + name
		fmt.Fprintf(&g.typeDefs, "struct %s {\n%s};\n", frameT, fs.frame.String())
		fmt.Fprintf(&sb, "\tstruct %s f_ = {};\n", frameT)
		body = dropPops(body)
	} else if fs.hasFrame {
		frameT := "dxfr_" + name
		unwind := "dxfu_" + name
		// The handler first: writing it out runs the deferred bodies
		// through the generator again, and one that keeps a borrow
		// through a handle, or binds a pattern, adds slots to the frame
		// that the struct printed below must have.
		handler := g.unwindText(fs)
		fmt.Fprintf(&g.typeDefs, "struct %s {\n%s};\n", frameT, fs.frame.String())
		fmt.Fprintf(&g.protos, "static void %s(void *p);\n", unwind)
		fmt.Fprintf(&g.funcs, "static void %s(void *p) {\n\tstruct %s *f = p;\n\t(void)f;\n%s}\n\n", unwind, frameT, handler)
		fmt.Fprintf(&sb, "\tstruct %s f_ = {};\n\tdx_pad pad_ = { %s, &f_, NULL };\n\tDX_PAD_PUSH(&pad_);\n", frameT, unwind)
		body = strings.ReplaceAll(body, "@POP@", "DX_PAD_POP();")
	} else {
		body = dropPops(body)
	}
	sb.WriteString(fs.decls.String())
	if g.debug {
		// The body carries its own directives; whatever is written after
		// this function has no source line.
		prologue := g.onDeclLine(fs, sb.String())
		return prologue + body + "}\n" + lineReset + "\n\n"
	}
	sb.WriteString(body)
	sb.WriteString("}\n\n")
	return sb.String()
}

// unwindText renders every cleanup the function ever registered, in
// reverse order, as the body of its panic handler. Each is guarded by its
// own flag, so only what is live at the panic runs.
func (g *Gen) unwindText(fs *fnState) string {
	saved := g.fn
	g.fn = fs
	var text strings.Builder
	old := fs.body
	fs.body = strings.Builder{}
	oldIndent := fs.indent
	fs.indent = 1
	oldPos, oldLine := fs.pos, fs.line
	fs.pos, fs.line = token.Pos{}, lineState{}
	fs.scopes = append(fs.scopes, &scope{})
	fs.unwinding = true
	for i := len(fs.all) - 1; i >= 0; i-- {
		g.emitCleanup(fs.all[i])
	}
	fs.unwinding = false
	fs.scopes = fs.scopes[:len(fs.scopes)-1]
	if g.debug {
		g.endLines(fs)
	}
	text.WriteString(fs.body.String())
	fs.body = old
	fs.indent = oldIndent
	fs.pos, fs.line = oldPos, oldLine
	g.fn = saved
	if g.debug {
		return frameToPointer(text.String())
	}
	return strings.ReplaceAll(text.String(), "f_.", "f->")
}

// deferVars collects the local variables mentioned inside deferred
// statements; they must live in the frame so the handler can reach them.
func (g *Gen) deferVars(body *ast.Block) map[*types.Var]bool {
	vars := map[*types.Var]bool{}
	walkNodes(body, func(n any) {
		d, ok := n.(*ast.ExitStmt)
		if !ok {
			return
		}
		walkNodes(d.Stmt, func(m any) {
			if id, ok := m.(*ast.Ident); ok {
				if v, ok := g.info.Uses[id].(*types.Var); ok && v.Pkg == nil {
					vars[v] = true
				}
			}
		})
	})
	return vars
}

// stringPushFString is the f-string of s.push(f"...") on a string that
// can be formatted into s's buffer: one that does not read the variable
// s is rooted at. Nil for any other call.
func (g *Gen) stringPushFString(ci *checker.CallInfo) *ast.FString {
	if ci.Kind != checker.CallMethod || ci.Fn == nil || !ci.Fn.Builtin || ci.Fn.Recv != nil || ci.Fn.Pkg == nil ||
		ci.Fn.Pkg.Name != "prelude" || ci.Fn.Name() != "push" || ci.Derefs != 0 || ci.Sig == nil || ci.Sig.Recv == nil {
		return nil
	}
	if b, ok := ci.Sig.Recv.Type.(*types.Basic); !ok || b.Kind != types.String {
		return nil
	}
	fs, ok := ci.Args[0].(*ast.FString)
	if !ok {
		return nil
	}
	root := ci.Recv
	for {
		switch r := root.(type) {
		case *ast.ParenExpr:
			root = r.X
			continue
		case *ast.SelectorExpr:
			root = r.X
			continue
		case *ast.UnaryExpr:
			root = r.X
			continue
		}
		break
	}
	id, ok := root.(*ast.Ident)
	if !ok || g.info.Uses[id] == nil {
		return nil
	}
	v := g.info.Uses[id]
	reads := false
	walkNodes(fs, func(n any) {
		if i, ok := n.(*ast.Ident); ok && g.info.Uses[i] == v {
			reads = true
		}
	})
	if reads {
		return nil
	}
	return fs
}

// walkNodes visits every struct pointer reachable from n through fields,
// slices, and interfaces, in source order.
func walkNodes(n any, visit func(any)) {
	walkValue(reflect.ValueOf(n), visit)
}

func walkValue(v reflect.Value, visit func(any)) {
	switch v.Kind() {
	case reflect.Interface, reflect.Ptr:
		if v.IsNil() {
			return
		}
		if v.Kind() == reflect.Ptr && v.Elem().Kind() == reflect.Struct {
			visit(v.Interface())
		}
		walkValue(v.Elem(), visit)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			walkValue(v.Field(i), visit)
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			walkValue(v.Index(i), visit)
		}
	}
}

// smallLiteral returns the value of an integer literal, possibly inside
// parentheses or a conversion such as size(5): a loop bound the C
// compiler can count.
func (g *Gen) smallLiteral(e ast.Expr) (int64, bool) {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return g.smallLiteral(x.X)
	case *ast.BasicLit:
		if x.Kind == token.INT {
			v, err := strconv.ParseInt(strings.ReplaceAll(x.Lit, "_", ""), 0, 64)
			return v, err == nil
		}
	case *ast.CallExpr:
		if ci := g.info.Calls[x]; ci != nil && ci.Kind == checker.CallConversion && len(ci.Args) == 1 {
			return g.smallLiteral(ci.Args[0])
		}
	}
	return 0, false
}

// untypedConst renders a literal, possibly negated or parenthesised,
// in the type t.
func (g *Gen) untypedConst(e ast.Expr, t types.Type) (string, bool) {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return g.untypedConst(x.X, t)
	case *ast.BasicLit:
		return g.genLitTyped(x, t), true
	case *ast.UnaryExpr:
		if x.Op == token.SUB {
			if s, ok := g.untypedConst(x.X, t); ok {
				return "(-" + s + ")", true
			}
		}
	}
	return "", false
}

// intLimits describes an integer kind: its width and signedness.
func intLimits(b *types.Basic) (bits int, signed bool, ok bool) {
	switch b.Kind {
	case types.Int, types.Offset, types.I64:
		return 64, true, true
	case types.Uint, types.Size, types.U64:
		return 64, false, true
	case types.I8:
		return 8, true, true
	case types.I16:
		return 16, true, true
	case types.I32:
		return 32, true, true
	case types.I128:
		return 128, true, true
	case types.U8:
		return 8, false, true
	case types.U16:
		return 16, false, true
	case types.U32, types.Rune:
		return 32, false, true
	case types.U128:
		return 128, false, true
	}
	return 0, false, false
}

// convExpr renders a numeric conversion (SPEC §4.4): widening is a cast,
// narrowing traps when the value does not fit, and a float to an
// integer traps on NaN or a value out of range. Floats never trap.
func (g *Gen) convExpr(from, to types.Type, v string) string {
	return g.convExprMode(from, to, v, "")
}

// constInt is smallLiteral with a leading minus allowed.
func (g *Gen) constInt(e ast.Expr) (int64, bool) {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return g.constInt(x.X)
	case *ast.UnaryExpr:
		if x.Op == token.SUB {
			if n, ok := g.constInt(x.X); ok && n != math.MinInt64 {
				return -n, true
			}
			return 0, false
		}
	}
	return g.smallLiteral(e)
}

// intLit spells an int constant in C.
func intLit(n int64) string {
	if n == math.MinInt64 {
		return "((dx_int)(-9223372036854775807LL - 1))"
	}
	return fmt.Sprintf("((dx_int)%dLL)", n)
}

// intBounds spells the minimum and maximum of an integer kind of 64
// bits or fewer as C expressions, in 64-bit arithmetic (a 128-bit
// kind's are typedBounds').
func intBounds(bits int, signed bool) (lo, hi string) {
	if signed {
		hi = fmt.Sprintf("((int64_t)(~(uint64_t)0 >> %d))", 65-bits)
		return "(-" + hi + " - 1)", hi
	}
	return "0", fmt.Sprintf("(~(uint64_t)0 >> %d)", 64-bits)
}

// genIntOp is the arithmetic that does not trap: T.wrapping_add(a, b)
// keeps the low bits, T.saturating_add clamps to T's range, and
// T.checked_add is None where the others would differ from the sum.
func (g *Gen) genIntOp(x *ast.CallExpr, ci *checker.CallInfo) string {
	t := g.subst(ci.ConvType)
	ct := g.cType(t)
	mode, op, _ := checker.IntOp(ci.Conv)
	bt := types.Underlying(t).(*types.Basic)
	bits, signed, _ := intLimits(bt)
	v := g.inOrder(ci.Args, func(i int) string { return g.genExpr(ci.Args[i], false) })
	a, b := v[0], v[1]
	if op == "pow" {
		return g.genPow(x, ci, bt, mode, a, b)
	}
	wk := wideKind(t)
	if mode == "wrapping" && wk != "" {
		return fmt.Sprintf("dx_%s_w%s(%s, %s)", wk, op, a, b)
	}
	if mode == "wrapping" {
		// Unsigned arithmetic wraps in C, and its low bits are those
		// of the signed result; wide enough that nothing is promoted
		// to a signed int on the way.
		wide := "dx_u64"
		sym := map[string]string{"add": "+", "sub": "-", "mul": "*"}[op]
		return fmt.Sprintf("((%s)((%s)(%s) %s (%s)(%s)))", ct, wide, a, sym, wide, b)
	}
	va, vb, vr := g.tmp("a"), g.tmp("b"), g.tmp("r")
	over := fmt.Sprintf("__builtin_%s_overflow(%s, %s, &%s)", op, va, vb, vr)
	if wk != "" {
		// The runtime's, which are the builtins with __int128, and
		// which for a signed product call nothing some C libraries
		// lack.
		over = fmt.Sprintf("dx_%s_overflow_%s(%s, %s, &%s)", op, wk, va, vb, vr)
	}
	head := fmt.Sprintf("({ %s %s = %s; %s %s = %s; %s %s; ", ct, va, a, ct, vb, b, ct, vr)
	if mode == "checked" {
		ot := g.typeOf(x)
		return fmt.Sprintf("%s%s ? %s : %s; })", head, over, g.optNone(ot), g.optSome(ot, vr))
	}
	lo, hi := g.typedBounds(t, ct, bits, signed)
	// Which bound an overflow passed: the sign of what was added, or
	// of the product. What was added is not zero, since it overflowed.
	pos := func(v string) string { return fmt.Sprintf("%s > 0", v) }
	neg := func(v string) string { return fmt.Sprintf("(%s < 0)", v) }
	if wk != "" {
		pos = func(v string) string { return fmt.Sprintf("!dx_i128_neg(%s)", v) }
		neg = func(v string) string { return fmt.Sprintf("dx_i128_neg(%s)", v) }
	}
	bound := hi
	switch {
	case !signed && op == "sub":
		bound = lo
	case signed && op == "add":
		bound = fmt.Sprintf("(%s ? %s : %s)", pos(vb), hi, lo)
	case signed && op == "sub":
		bound = fmt.Sprintf("(%s ? %s : %s)", pos(vb), lo, hi)
	case signed && op == "mul":
		bound = fmt.Sprintf("(%s != %s ? %s : %s)", neg(va), neg(vb), lo, hi)
	}
	return fmt.Sprintf("%s%s ? %s : %s; })", head, over, bound, vr)
}

// genCarry is T.add_carry(a, b, c) and T.sub_borrow(a, b, c): two
// overflow builtins, which compilers turn into ADC and SBB, and the
// carry out of either, with no branch.
func (g *Gen) genCarry(x *ast.CallExpr, ci *checker.CallInfo) string {
	t := g.subst(ci.ConvType)
	ct := g.cType(t)
	v := g.inOrder(ci.Args, func(i int) string { return g.genExpr(ci.Args[i], false) })
	op := "add"
	if ci.Conv == "sub_borrow" {
		op = "sub"
	}
	fn := "dx_addc_"
	if op == "sub" {
		fn = "dx_subb_"
	}
	fn += types.Underlying(t).(*types.Basic).Name
	vo, vr := g.tmp("o"), g.tmp("r")
	// The runtime's, which are the add-with-carry builtins where the C
	// compiler has them (deox_core.h).
	return fmt.Sprintf("({ %[1]s %[2]s; %[1]s %[3]s = %[4]s(%[5]s, %[6]s, %[7]s, &%[2]s); (%[8]s){ ._0 = %[3]s, ._1 = %[2]s }; })",
		ct, vo, vr, fn, v[0], v[1], v[2], g.cType(g.typeOf(x)))
}

// genPow is T.pow(a, n) and its kin, through the runtime's power by
// squaring: the trapping one traps, the others read its overflow.
func (g *Gen) genPow(x *ast.CallExpr, ci *checker.CallInfo, bt *types.Basic, mode, a, n string) string {
	t := g.subst(ci.ConvType)
	ct := g.cType(t)
	if mode == "" {
		return fmt.Sprintf("dx_pow_%s(%s, (dx_u64)%s)", bt.Name, a, n)
	}
	va, vn, vr := g.tmp("a"), g.tmp("n"), g.tmp("r")
	head := fmt.Sprintf("({ %s %s = %s; dx_u64 %s = %s; %s %s; bool over_%s = dx_pow_overflow_%s(%s, %s, &%s); ", ct, va, a, vn, n, ct, vr, vr, bt.Name, va, vn, vr)
	switch mode {
	case "wrapping":
		return head + vr + "; })"
	case "checked":
		ot := g.typeOf(x)
		return fmt.Sprintf("%sover_%s ? %s : %s; })", head, vr, g.optNone(ot), g.optSome(ot, vr))
	}
	bits, signed, _ := intLimits(bt)
	lo, hi := g.typedBounds(t, ct, bits, signed)
	// A negative base to an odd power passed the low bound.
	bound := hi
	if signed {
		negBase := fmt.Sprintf("%s < 0", va)
		if wideKind(t) != "" {
			negBase = fmt.Sprintf("dx_i128_neg(%s)", va)
		}
		bound = fmt.Sprintf("(%s && (%s & 1) ? %s : %s)", negBase, vn, lo, hi)
	}
	return fmt.Sprintf("%sover_%s ? %s : %s; })", head, vr, bound, vr)
}

// genEnumOp emits an enum ordinal operation (SPEC §3.2). An enum's tag
// is its variant's index, so the ordinal is the tag; the checker made
// sure the target of a conversion holds every ordinal.
func (g *Gen) genEnumOp(x *ast.CallExpr, ci *checker.CallInfo) string {
	t := g.subst(ci.ConvType)
	switch ci.Conv {
	case "ordinal":
		if k := wideKind(t); k != "" {
			return fmt.Sprintf("dx_%s_of_u64((%s).tag)", k, g.genExpr(ci.Args[0], false))
		}
		return fmt.Sprintf("((%s)(%s).tag)", g.cType(t), g.genExpr(ci.Args[0], false))
	case "count":
		return intLit(int64(len(types.Underlying(t).(*types.Enum).Variants)))
	}
	n := len(types.Underlying(t).(*types.Enum).Variants)
	at := g.typeOf(ci.Args[0])
	_, signed, _ := intLimits(types.Underlying(at).(*types.Basic))
	v := g.tmp("n")
	cond := fmt.Sprintf("(dx_u64)%s < %d", v, n)
	if signed {
		cond = fmt.Sprintf("%s >= 0 && %s", v, cond)
	}
	tag := v
	if k := wideKind(at); k != "" {
		cond = fmt.Sprintf("dx_%s_cmp(%s, %s) < 0", k, v, wideLit(k, big.NewInt(int64(n))))
		if signed {
			cond = fmt.Sprintf("!dx_i128_neg(%s) && %s", v, cond)
		}
		tag = fmt.Sprintf("dx_%s_lo(%s)", k, v)
	}
	ot := g.typeOf(x)
	some := g.optSome(ot, fmt.Sprintf("(%s){ .tag = (uint32_t)%s }", g.cType(t), tag))
	return fmt.Sprintf("({ %s %s = %s; (%s) ? %s : %s; })", g.cType(at), v, g.genExpr(ci.Args[0], false), cond, some, g.optNone(ot))
}

// convExprMode converts v from one numeric type to another. mode "" is
// the trapping conversion, "truncate" keeps the low bits, "saturate"
// clamps to the target's range (SPEC §4.4).
func (g *Gen) convExprMode(from, to types.Type, v string, mode string) string {
	ct := g.cType(to)
	fb, ok1 := types.Underlying(from).(*types.Basic)
	tb, ok2 := types.Underlying(to).(*types.Basic)
	if !ok1 || !ok2 || fb.IsUntyped() {
		return fmt.Sprintf("((%s)(%s))", ct, v)
	}
	if tb.IsHalf() || fb.IsHalf() {
		if r, ok := halfConv(fb, tb, v); ok {
			return r
		}
		v = toF64(fb, v) // a 16-bit float to an integer: its exact double
		fb = types.Typ[types.F64]
	}
	tbits, tsigned, tInt := intLimits(tb)
	if wideKind(fb) != "" || wideKind(tb) != "" {
		if !tInt {
			return wideConv(fb, tb, v)
		}
		msg := ""
		if mode == "" {
			msg = g.stringLit(fmt.Sprintf("conversion to %s: value out of range", to) + releaseHint)
		}
		return g.wideConvMode(fb, tb, ct, v, mode, msg)
	}
	if !tInt {
		return fmt.Sprintf("((%s)(%s))", ct, v) // to a float
	}
	if mode == "truncate" {
		// C's conversion to an unsigned type is reduction modulo 2^n;
		// to a signed one it is implementation-defined, and every
		// compiler the backend supports defines it the same way.
		return fmt.Sprintf("((%s)(%s))", ct, v)
	}
	if mode == "saturate" {
		return g.saturate(fb, tb, ct, v)
	}
	msg := g.stringLit(fmt.Sprintf("conversion to %s: value out of range", to) + releaseHint)
	if fb.IsFloat() {
		// Compare against the open upper bound MAX+1, which is exact in
		// a double for every width; NaN fails both comparisons.
		var lo, hi string
		if tsigned {
			lo = fmt.Sprintf("-%s", pow2(tbits-1))
			hi = pow2(tbits - 1)
		} else {
			lo = "0.0"
			hi = pow2(tbits)
		}
		return fmt.Sprintf("({ dx_f64 v_ = (dx_f64)(%s); if (!(v_ >= %s && v_ < %s)) %s; (%s)v_; })", v, lo, hi, g.convFail(msg, "f", to), ct)
	}
	fbits, fsigned, fInt := intLimits(fb)
	if !fInt {
		return fmt.Sprintf("((%s)(%s))", ct, v)
	}
	fits := (tsigned && fsigned && fbits <= tbits) || (tsigned && !fsigned && fbits < tbits) || (!tsigned && !fsigned && fbits <= tbits)
	if fits {
		return fmt.Sprintf("((%s)(%s))", ct, v)
	}
	var conds []string
	if fsigned && !tsigned {
		conds = append(conds, "v_ < 0")
	}
	// Both fit 64 bits (a 128-bit side is wideConvMode's): the target's
	// range in 64-bit arithmetic, after the sign test above. A 64-bit
	// target of the other signedness only needs that test.
	switch {
	case tsigned && fsigned:
		conds = append(conds, fmt.Sprintf("(dx_i64)v_ < -((dx_i64)1 << %d)", tbits-1), fmt.Sprintf("(dx_i64)v_ > ((dx_i64)1 << %d) - 1", tbits-1))
	case tsigned:
		conds = append(conds, fmt.Sprintf("(dx_u64)v_ > (((dx_u64)1 << %d) - 1)", tbits-1))
	case tbits < 64:
		conds = append(conds, fmt.Sprintf("(dx_u64)v_ > (((dx_u64)1 << %d) - 1)", tbits))
	}
	kind := "i"
	if !fsigned {
		kind = "u"
	}
	return fmt.Sprintf("({ %s v_ = (%s); if (%s) %s; (%s)v_; })", g.cType(from), v, strings.Join(conds, " || "), g.convFail(msg, kind, to), ct)
}

// convFail is the panic of a conversion whose value is out of range: in
// a fast or -g build (DX_SITES) with the value v_ and the place,
// dx_panic_conv_i, _u or _f by kind; in a release build main's one
// message, the value-carrying call dropped unread (deox_core.h,
// DX_CONV_FAIL).
func (g *Gen) convFail(msg, kind string, to types.Type) string {
	var arg string
	switch kind {
	case "i":
		arg = "(long long)v_"
	case "u":
		arg = "(unsigned long long)v_"
	default:
		arg = "(double)v_"
	}
	site := "((const dx_site *)0)"
	if g.convAt.Line > 0 {
		site = g.site(g.convAt)
	}
	return fmt.Sprintf("DX_CONV_FAIL(%s, dx_panic_conv_%s(%s, %s, %s))", msg, kind, cString(to.String()), arg, site)
}

// halfConv converts v from fb to tb where either is a 16-bit float and
// the target is not an integer, each rounding once (docs/f16.md).
func halfConv(fb, tb *types.Basic, v string) (string, bool) {
	switch {
	case fb.IsHalf() && tb.IsHalf() && fb.Kind == tb.Kind:
		return v, true
	case fb.IsHalf() && tb.IsHalf():
		// Neither holds the other; the source is exact in an f32.
		return fmt.Sprintf("dx_%s_from_f32(dx_%s_to_f32(%s))", tb.Name, fb.Name, v), true
	case fb.IsHalf() && tb.IsFloat():
		return fmt.Sprintf("((dx_%s)dx_%s_to_f32(%s))", tb.Name, fb.Name, v), true
	case fb.IsHalf():
		return "", false
	case fb.Kind == types.F32:
		return fmt.Sprintf("dx_%s_from_f32(%s)", tb.Name, v), true
	case fb.IsFloat():
		return fmt.Sprintf("dx_%s_from_f64(%s)", tb.Name, v), true
	case fb.IsUnsigned():
		return fmt.Sprintf("dx_%s_from_u128(%s)", tb.Name, wideConv(fb, types.Typ[types.U128], v)), true
	case fb.IsInteger():
		return fmt.Sprintf("dx_%s_from_i128(%s)", tb.Name, wideConv(fb, types.Typ[types.I128], v)), true
	}
	return "", false
}

// saturate is the clamping conversion: a float source maps NaN to zero
// and either infinity to the nearest bound; an integer source clamps.
func (g *Gen) saturate(fb, tb *types.Basic, ct, v string) string {
	tbits, tsigned, _ := intLimits(tb)
	lo, hi := intBounds(tbits, tsigned)
	if fb.IsFloat() {
		var flo, fhi string
		if tsigned {
			flo, fhi = "-"+pow2(tbits-1), pow2(tbits-1)
		} else {
			flo, fhi = "0.0", pow2(tbits)
		}
		return fmt.Sprintf("({ dx_f64 v_ = %s; v_ != v_ ? (%s)0 : v_ <= %s ? (%s)%s : v_ >= %s ? (%s)%s : (%s)v_; })", toF64(fb, v), ct, flo, ct, lo, fhi, ct, hi, ct)
	}
	fbits, fsigned, _ := intLimits(fb)
	fits := (tsigned && fsigned && fbits <= tbits) || (tsigned && !fsigned && fbits < tbits) || (!tsigned && !fsigned && fbits <= tbits)
	if fits {
		return fmt.Sprintf("((%s)(%s))", ct, v)
	}
	// Compared in 64-bit arithmetic, which holds both sides (a 128-bit
	// side is wideConvMode's).
	st, ut := "dx_i64", "dx_u64"
	var low, high string
	if fsigned {
		low = fmt.Sprintf("(%s)v_ < %s", st, lo)
	}
	switch {
	case !fsigned:
		// Never below; above when the value exceeds the maximum.
		high = fmt.Sprintf("(%s)v_ > (%s)%s", ut, ut, hi)
	case tsigned || fbits > tbits:
		// A signed source checked against a signed target, or against
		// a narrower unsigned one after the sign test.
		high = fmt.Sprintf("(%s)v_ > (%s)%s", st, st, hi)
	}
	r := fmt.Sprintf("(%s)v_", ct)
	if high != "" {
		r = fmt.Sprintf("%s ? (%s)%s : %s", high, ct, hi, r)
	}
	if low != "" {
		r = fmt.Sprintf("%s ? (%s)%s : %s", low, ct, lo, r)
	}
	return fmt.Sprintf("({ %s v_ = (%s); %s; })", g.cType(fb), v, r)
}

// pow2 is 2^n as a C double literal.
func pow2(n int) string {
	return fmt.Sprintf("0x1p%d", n)
}

// skipsElements reports whether a builtin iterator's next has a _skip
// form that advances without producing the element (builtins.go).
func (g *Gen) skipsElements(next *fnInst) bool {
	fn := next.fn
	if !fn.Builtin || fn.Recv == nil || fn.Pkg == nil {
		return false
	}
	return fn.Pkg.Name == "strings" && fn.Recv.Obj.Name() == "Fields" && fn.Name() == "next"
}

// isNicheOption reports whether t is an Option represented as a nullable
// handle (option.go).
func isNicheOption(g *Gen, t types.Type) bool {
	_, ok := g.optNiche(t)
	return ok
}

// secretCmp is a comparison of secrets of the integer type elem, which
// is a mask of type t: all ones when it holds, zero when it does not,
// computed by the arithmetic of deox_core.h's dx_ct_ helpers and never
// by C's comparison operators, and passed through a value barrier
// (docs/secrets.md).
func (g *Gen) secretCmp(op token.Kind, elem, t types.Type, a, b string) string {
	bt := basicOf(elem)
	wide := bt.Kind == types.I128 || bt.Kind == types.U128
	ut, it, w := "uint64_t", "int64_t", "u64"
	if wide {
		ut, it, w = "unsigned __int128", "__int128", "u128"
	}
	key := func(v string) string {
		if bt.IsUnsigned() {
			return fmt.Sprintf("((%s)(%s))", ut, v)
		}
		// Sign-extended, then the top bit flipped: one unsigned order
		// for every signed value.
		return fmt.Sprintf("((%s)(%s)(%s) ^ ((%s)1 << (sizeof(%s) * 8 - 1)))", ut, it, v, ut, ut)
	}
	ka, kb := g.tmp("ka"), g.tmp("kb")
	g.w("%s %s = %s; %s %s = %s;", ut, ka, key(a), ut, kb, key(b))
	var bit string
	switch op {
	case token.EQL:
		bit = fmt.Sprintf("dx_ct_eq_%s(%s, %s)", w, ka, kb)
	case token.NEQ:
		bit = fmt.Sprintf("(dx_ct_eq_%s(%s, %s) ^ 1)", w, ka, kb)
	case token.LSS:
		bit = fmt.Sprintf("dx_ct_lt_%s(%s, %s)", w, ka, kb)
	case token.GTR:
		bit = fmt.Sprintf("dx_ct_lt_%s(%s, %s)", w, kb, ka)
	case token.LEQ:
		bit = fmt.Sprintf("(dx_ct_lt_%s(%s, %s) ^ 1)", w, kb, ka)
	case token.GEQ:
		bit = fmt.Sprintf("(dx_ct_lt_%s(%s, %s) ^ 1)", w, ka, kb)
	}
	// The mask passes a value barrier: what the optimiser cannot know to
	// be all ones or zero it cannot turn back into a branch.
	return fmt.Sprintf("((%s)dx_ct_barrier_%s((%s)0 - %s))", g.cType(t), w, ut, bit)
}

// floatBits is T.to_bits(v) or T.from_bits(v): the same bits, read as
// the other type.
func (g *Gen) floatBits(to, from types.Type, v, conv string) string {
	if conv == "float_from_bits" {
		if b := basicOf(to); b.IsHalf() {
			return fmt.Sprintf("((dx_%s){ (uint16_t)(%s) })", b.Name, v)
		}
	} else if b := basicOf(from); b.IsHalf() {
		return fmt.Sprintf("((dx_u16)(%s).bits)", v)
	}
	return fmt.Sprintf("({ %s bits_in_ = (%s); %s bits_out_; __builtin_memcpy(&bits_out_, &bits_in_, sizeof bits_out_); bits_out_; })", g.cType(from), v, g.cType(to))
}

// site is a pointer to a static record of where pos stands in the
// function's file, for a check's panic to name it in a fast or -g build
// (deox_core.h, DX_SITES). A release build's check drops the argument
// unread, record and all. The file is named relative to the directory
// the build runs in when it is below it, else by its base name.
func (g *Gen) site(pos token.Pos) string {
	if g.repl != nil {
		// A session's file is the REPL's own, numbered by its lines, not
		// by the inputs the reader typed: the values say enough.
		return "((const dx_site *)0)"
	}
	file := "?"
	if g.fn != nil && g.fn.srcFile != "" {
		file = siteFile(g.fn.srcFile)
	}
	return fmt.Sprintf("({ static const dx_site s_ = { %s, %d, %d }; &s_; })", cString(file), pos.Line, pos.Col)
}

// siteFile is how a check's panic names the file at path: relative to
// the directory the build runs in when it is below it, else its base
// name.
func siteFile(path string) string {
	if path == "" {
		return "?"
	}
	if wd, err := os.Getwd(); err == nil {
		if rel, err := filepath.Rel(wd, path); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.Base(path)
}

// isFrozenGet reports whether ci is f.get() on a sync.Frozen, which a
// call site reads where the value lies in the box (genCall, addrArg).
func isFrozenGet(ci *checker.CallInfo) bool {
	return ci != nil && ci.Kind == checker.CallMethod && ci.Fn != nil && ci.Fn.Builtin && ci.Fn.Recv != nil && ci.Fn.Pkg != nil &&
		ci.Fn.Pkg.Name == "sync" && ci.Fn.Recv.Obj.Name() == "Frozen" && ci.Fn.Name() == "get"
}

// plainPlace reports whether e is a variable or a field of one, reached
// with nothing to run: what a constant read of it, an array's length,
// may leave out. A call, an index (whose check may panic) or anything
// else is evaluated for what it does (#1748).
func plainPlace(e ast.Expr) bool {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.Ident:
			return true
		case *ast.SelectorExpr:
			e = x.X
		default:
			return false
		}
	}
}

// indexInPlace reports whether x, an element read of an array, may read
// its base where it lies rather than from a copy (#1632): the base is a
// field chain reached through a handle, or through a Frozen's get(),
// from a variable. Through a Frozen or a `ref` the object never changes,
// so in place reads what a copy would. Through a `shared` handle, another
// handle may change the object while the index is computed, and a copy
// taken first, as today, reads it as it was; in place does too only when
// the index makes no call, which is then what is required.
func (g *Gen) indexInPlace(x *ast.IndexExpr) bool {
	if _, ok := types.Underlying(g.typeOf(x.X)).(*types.Array); !ok {
		return false
	}
	if _, ranged := x.Index[0].(*ast.RangeExpr); ranged {
		return false
	}
	reached, mutable := false, false
	e := x.X
loop:
	for {
		switch y := e.(type) {
		case *ast.ParenExpr:
			e = y.X
		case *ast.CallExpr:
			ci := g.info.Calls[y]
			if !isFrozenGet(ci) || ci.Derefs != 0 {
				return false
			}
			reached = true
			e = ci.Recv
			if !g.isPlace(e) {
				return false
			}
			break loop
		case *ast.SelectorExpr:
			sel := g.info.Selections[y]
			if sel == nil || sel.Kind != checker.SelField || sel.Raw {
				return false
			}
			if sel.Derefs > 0 {
				r, ok := g.typeOf(y.X).(*types.Ref)
				if !ok {
					return false
				}
				reached = true
				mutable = mutable || r.Mut
			}
			e = y.X
		case *ast.Ident:
			break loop
		default:
			return false
		}
	}
	if !reached {
		return false
	}
	if mutable && g.makesCall(x.Index[0]) {
		return false
	}
	return true
}

// makesCall reports whether evaluating e may call a function: a call,
// or an operator a type of its own implements.
func (g *Gen) makesCall(e ast.Expr) bool {
	found := false
	walkNodes(e, func(n any) {
		switch y := n.(type) {
		case *ast.CallExpr:
			found = true
		case ast.Expr:
			if g.info.OpCalls[y] != nil {
				found = true
			}
		}
	})
	return found
}

// letInPlace reports whether the let of v, of type t, binds the address
// of what value reads rather than a copy of it (#1775). The checker
// decided once that it may (Info.InPlace): v is still a borrow when its
// function is checked, so nothing changes the place while v lives; the
// place is under a local or a parameter of v's function, never a
// global, which a callee may change unseen, nor through a handle or a
// pointer; v lives in no frame slot and no closure captures it. What
// depends on the instance is the backend's to weigh: the value has
// nothing to drop, and it is over a pointer's size (ptrThreshold),
// under which a copy reads the same and is cheaper.
func (g *Gen) letInPlace(bp *ast.BindPat, t types.Type, value ast.Expr) bool {
	in, ok := g.info.InPlace[bp]
	return ok && !in.ListGet && isTrivial(t) && sizeAtLeast(t) > ptrThreshold
}

// genDivergingFallback writes an or's fallback that never comes back.
// A jump (continue, break, return) drops the statement's temporaries on
// its way out and keeps the list for the path that stays; what the jump
// itself made, such as an argument of the value it returns, lives in
// this block only and is not on that list. Any other, panic(f"...") or
// a block that ends in a jump, has its own temporaries in this branch,
// and the statement's stay pending behind it, which a jump out of the
// block drops on its way (dropPending) and a panic leaves.
func (g *Gen) genDivergingFallback(fb ast.Expr) {
	if _, jump := fb.(*ast.ControlExpr); jump {
		before := len(g.fn.temps)
		g.fn.keepTemps = true
		g.genExpr(fb, false)
		g.fn.keepTemps = false
		if len(g.fn.temps) > before {
			g.fn.temps = g.fn.temps[:before]
		}
		return
	}
	g.pushTemps()
	g.genExpr(fb, false)
	g.popTemps()
}

// letListGetInPlace binds the let of v, of type t, to an element of a
// List where it lies when value is l.get(i) or a fallback that never
// comes back, l a local's place, and the checker kept v a borrow of l
// (#1776): nothing this function does changes l while v lives, so the
// element stays where it is. The Option List.get builds, its payload
// and the variable were three copies of the element, each wiped when
// it holds a secret (#1623); now there is none. A let the checker made
// a copy, one in a frame slot and one a closure captures stay as they
// were.
func (g *Gen) letListGetInPlace(bp *ast.BindPat, v *types.Var, t types.Type, value ast.Expr) bool {
	or, ci := g.listGetOr(bp, value)
	if or == nil {
		return false
	}
	base := g.readPlace(ci.Recv)
	idx := g.tmp("gi")
	g.w("dx_int %s = %s;", idx, g.genExpr(ci.Args[0], false))
	g.w("if ((uint64_t)%s >= (uint64_t)(%s).len) {", idx, base)
	g.fn.indent++
	g.genDivergingFallback(or.Fallback)
	g.fn.indent--
	g.w("}")
	g.fn.varN++
	cv := &cvar{v: v, name: fmt.Sprintf("%s_%d", localC(v.Name()), g.fn.varN), typ: t, ptr: true}
	g.w("%s *%s = &(%s).items[%s];", g.cType(t), cv.name, base, idx)
	g.fn.vars[v] = cv
	return true
}

// listGetOr is the or and the call of a let's value that both backends
// bind in place (#1776): l.get(i) on a List, the builtin, with a
// fallback that never comes back, which the checker decided once
// (Info.InPlace, ListGet), so that the backends and deox explain agree.
func (g *Gen) listGetOr(bp *ast.BindPat, value ast.Expr) (*ast.OrExpr, *checker.CallInfo) {
	if in, ok := g.info.InPlace[bp]; !ok || !in.ListGet {
		return nil, nil
	}
	or, ok := unparen(value).(*ast.OrExpr)
	if !ok {
		return nil, nil
	}
	call, ok := unparen(or.X).(*ast.CallExpr)
	if !ok {
		return nil, nil
	}
	return or, g.info.Calls[call]
}
