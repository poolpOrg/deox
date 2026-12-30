package checker

import (
	"fmt"
	"math"
	"math/big"
	"math/bits"
	"slices"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/lexer"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Compile-time evaluation (docs/consteval.md). A package-level `let`
// whose initialiser calls a function is evaluated here, by an
// interpreter over the checked program, and its value recorded in
// Info.Values, from where the backends emit it as static data. It is an
// optimization: whatever the interpreter cannot do (an impure
// operation, a type it does not hold yet, a trap, a budget spent)
// leaves the value to the package initialiser, which computes it at
// start-up as it always did, and traps there if it traps.
//
// Purity is not declared, nor computed ahead of the evaluation: the
// interpreter implements only what is pure, so reaching anything else
// (a builtin, a foreign function, a package-level `mut`, a value that
// is not itself a constant) ends the evaluation. Since the arguments
// are constants, the path taken is the one the program would take at
// run time, and what it does not take cannot change the result.
//
// Integers are 64 bits on every target, and nothing a pure function
// reaches depends on the target's byte order or pointer width, so the
// value is the same whichever target the program is built for. It
// holds integers of every width (the 128-bit ones in evalwide.go),
// bool, rune, f32 and f64 with the exact operations of math
// (evalfloat.go), and arrays, tuples, structs and enums of them; an
// assert or a panic that fires is a trap. Strings and the heap come
// later (docs/consteval.md, step 5).

// Value is a value computed when the program is compiled. It carries
// no type: whoever reads it knows the type it was computed for.
type Value struct {
	// Bits is an integer, sign-extended to 64 bits for a signed type
	// and zero-extended for an unsigned one; a bool as 0 or 1; a rune
	// as its code point; a float as the bits of the f64 equal to it.
	Bits uint64
	// Hi is the high word of an i128 or a u128, whose low word is Bits.
	Hi uint64
	// Elems are an array's elements, a tuple's, a struct's fields in
	// declaration order, or an enum variant's payload.
	Elems []*Value
	// Tag is the index of an enum value's variant.
	Tag int
	// S is a string's bytes (evalheap.go).
	S string
	// Map is a Map's entries; nil is the empty map.
	Map *evalMap
	// Ref is the box a ref handle points to, which its copies share.
	Ref *Value
}

// Limits of one evaluation. The memory counted is what aggregates
// allocate, never given back while the evaluation runs, so it bounds
// what a loop can churn through as well as what it keeps.
const (
	evalMaxMem   = 256 << 20
	evalMaxDepth = 1000
)

// evalMaxSteps bounds one evaluation. The interpreter runs some ten
// million steps a second, and std/hash's largest table takes a few
// hundred thousand, so this is about a second spent before a value
// that needs more is left to start-up. A variable so that a test can
// spend it sooner.
var evalMaxSteps int64 = 10_000_000

// evalConstSteps bounds the evaluation of a const, which asks for its
// value rather than for an optimization: ten seconds or so, before
// @steps(n) on the declaration says it needs more.
var evalConstSteps int64 = 100_000_000

// EvalError is why an evaluation stopped: what stopped it, where, and
// the chain of calls that led there, innermost last.
type EvalError struct {
	Pos   token.Pos
	Msg   string
	Kind  EvalKind
	Chain []EvalCall
}

// EvalKind is what kind of thing stopped an evaluation, which decides
// what a const's error tells its author to do.
type EvalKind int

const (
	// EvalNotYet is what the evaluator does not do yet: the compiler's
	// part to fix (docs/consteval.md, step 5).
	EvalNotYet EvalKind = iota
	// EvalImpure is what only the running program can do: a builtin
	// that reaches the system, a foreign function, a package-level
	// let mut, an inexact function of math.
	EvalImpure
	// EvalTrap is a trap the program would hit at start-up.
	EvalTrap
	// EvalSteps is a spent step budget.
	EvalSteps
	// EvalLimit is the memory or the depth of calls spent.
	EvalLimit
	// EvalRefused is a literal its type's from_literal refused, with
	// the library's message (evallit.go).
	EvalRefused
)

// EvalCall is one call on the chain of an EvalError: the function
// called, the file it is in, and where it was when the evaluation
// stopped.
type EvalCall struct {
	Func string
	File string
	Pos  token.Pos
}

func (e *EvalError) Error() string {
	return fmt.Sprintf("%s: %s%s", e.Pos, e.Msg, e.chain())
}

// chain is the calls that led to the error, innermost last, a line
// each.
func (e *EvalError) chain() string {
	var sb strings.Builder
	for i := len(e.Chain) - 1; i >= 0; i-- {
		at := e.Chain[i].Pos.String()
		if e.Chain[i].File != "" {
			at = e.Chain[i].File + ":" + at
		}
		fmt.Fprintf(&sb, "\n    in %s at %s", e.Chain[i].Func, at)
	}
	return sb.String()
}

// ctl is how a statement ended.
type ctl int

const (
	ctlNone ctl = iota
	ctlBreak
	ctlContinue
	ctlReturn
)

type evalFrame struct {
	fn    *types.Func
	binds map[*types.TypeParam]types.Type
	vars  map[*types.Var]*Value
	at    token.Pos // where the function is, for the chain
}

type evalGlobal struct {
	val   *Value
	err   *EvalError
	busy  bool
	steps int64 // what its evaluation took
}

type evaluator struct {
	// ensureFunc and ensureVar, when set, check on demand a body the
	// evaluation calls and a value it reads (evallen.go).
	ensureFunc func(*types.Func) bool
	ensureVar  func(*types.Var) *ast.ValueDecl
	info       *Info
	decls      map[*types.Var]*ast.ValueDecl
	files      map[*ast.FuncDecl]string // where each function is, for the chain
	globals    map[*types.Var]*evalGlobal
	conv       map[*Literal]*evalGlobal   // literals of types with from_literal (evallit.go)
	lits       map[*ast.BasicLit]*big.Int // integer literals, parsed once

	steps, mem int64
	maxSteps   int64
	err        *EvalError
	ctl        ctl
	label      string
	ret        *Value
	frames     []*evalFrame
	rounds     map[*types.Var]*evalRound // the round of each fields or variants loop running
}

func newEvaluator(info *Info) *evaluator {
	ev := &evaluator{info: info, decls: map[*types.Var]*ast.ValueDecl{}, files: map[*ast.FuncDecl]string{}, globals: map[*types.Var]*evalGlobal{}, conv: map[*Literal]*evalGlobal{}, lits: map[*ast.BasicLit]*big.Int{}, rounds: map[*types.Var]*evalRound{}, maxSteps: evalMaxSteps}
	for _, p := range info.Packages {
		for _, d := range info.Decls[p] {
			if vd, ok := d.Decl.(*ast.ValueDecl); ok && d.Var != nil {
				ev.decls[d.Var] = vd
			} else if ok && d.Blank != nil {
				ev.decls[d.Blank] = vd
			}
			if fd, ok := d.Decl.(*ast.FuncDecl); ok {
				ev.files[fd] = d.File
			}
		}
	}
	return ev
}

// evalGlobals evaluates every const, and the package-level values
// whose initialiser calls a function, and records those it could
// compute. A const it could not compute is an error.
func (c *Checker) evalGlobals() {
	ev := newEvaluator(c.info)
	c.convertLiterals(ev)
	for _, p := range c.info.Packages {
		for _, d := range c.info.Decls[p] {
			vd, ok := d.Decl.(*ast.ValueDecl)
			dv := d.Var
			if ok && dv == nil && vd.Const {
				dv = d.Blank
			}
			if ok && dv != nil && vd.Value != nil && placedDecl(vd) {
				// A value @export or @section places: evaluated whatever
				// its initialiser, a let mut's included, and refused when
				// it is no constant, as the build would (#2271).
				v, err := ev.globalAs(dv, true)
				if v != nil && dv.Type != nil && placedHeld(dv.Type, true) {
					c.info.Values[vd.Value] = v
				} else {
					c.file = d.File
					c.checkPlacedConstant(vd, dv, err)
				}
				continue
			}
			if !ok || dv == nil || vd.Value == nil || vd.Mutable || dv.Mutable || !vd.Const && !callsFunc(c.info, vd.Value) {
				continue
			}
			v, err := ev.global(dv)
			if v != nil {
				c.info.Values[vd.Value] = v
			} else if vd.Const && err != nil {
				c.file = d.File
				c.constError(vd, err)
			}
		}
	}
}

// constError reports the const vd that could not be computed: what
// stopped the evaluation, what to do about it, and the calls that led
// there.
func (c *Checker) constError(vd *ast.ValueDecl, err *EvalError) {
	name := vd.Name
	toLet := c.edit("Declare "+name+" with let", vd.Kw.Offset, vd.Kw.Offset+len("const"), "let")
	var msg string
	switch err.Kind {
	case EvalSteps:
		toLet = nil
		msg = fmt.Sprintf("%s; write @steps(N) before the const with a larger N, or compute less at build time", err.Msg)
	case EvalTrap:
		toLet = nil
		msg = fmt.Sprintf("its evaluation traps: %s; a const that traps would stop the program at every start, so correct the computation", err.Msg)
		if name == "_" {
			// const _ = check(...): a check at build time, which fails.
			c.errorf(vd.Value.Pos(), "this check at build time fails: %s%s", err.Msg, err.chain())
			return
		}
	case EvalLimit:
		msg = fmt.Sprintf("%s; compute less at build time, or declare %s with let to compute it at start-up", err.Msg, name)
	default:
		msg = fmt.Sprintf("%s; declare %s with let to compute it at start-up", err.Msg, name)
	}
	c.fixf(vd.Value.Pos(), toLet, "%s is not a constant: %s%s", name, msg, err.chain())
}

// callsFunc reports whether e may call a function or a method declared
// with a body: the initialisers that only the evaluator can make
// constants of. A block, an if or a match may, and is tried.
func callsFunc(info *Info, e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.CallExpr:
		if ci := info.Calls[x]; ci != nil && (ci.Kind == CallFunc || ci.Kind == CallMethod) && ci.Fn != nil && ci.Fn.Decl != nil && ci.Fn.Decl.Body != nil {
			return true
		}
		for _, a := range x.Args {
			if callsFunc(info, a.Value) {
				return true
			}
		}
		return false
	case *ast.ParenExpr:
		return callsFunc(info, x.X)
	case *ast.UnaryExpr:
		return info.OpCalls[x] != nil || callsFunc(info, x.X)
	case *ast.BinaryExpr:
		return info.OpCalls[x] != nil || callsFunc(info, x.X) || callsFunc(info, x.Y)
	case *ast.TupleLit:
		return anyCalls(info, x.Elems)
	case *ast.ArrayLit:
		return anyCalls(info, x.Elems)
	case *ast.CollectionLit:
		return anyCalls(info, x.Elems) || anyCalls(info, x.Values)
	case *ast.StructLit:
		for _, f := range x.Fields {
			if callsFunc(info, f.Value) {
				return true
			}
		}
		return false
	case *ast.IndexExpr:
		return callsFunc(info, x.X) || anyCalls(info, x.Index)
	case *ast.SelectorExpr:
		return callsFunc(info, x.X)
	case *ast.IfExpr, *ast.MatchExpr, *ast.BlockExpr:
		return true
	}
	return false
}

func anyCalls(info *Info, es []ast.Expr) bool {
	for _, e := range es {
		if callsFunc(info, e) {
			return true
		}
	}
	return false
}

// global evaluates the package-level value v, once: a value read by
// another evaluation is computed with a budget of its own, so that its
// result does not depend on who asked first.
func (ev *evaluator) global(v *types.Var) (*Value, *EvalError) {
	return ev.globalAs(v, false)
}

// globalAs is global, and with own the value of v's own initialiser
// though v is a let mut: what a value @export or @section places in the
// object holds before any code runs (#2271). Another let mut it reads
// is no constant still.
func (ev *evaluator) globalAs(v *types.Var, own bool) (*Value, *EvalError) {
	if g := ev.globals[v]; g != nil {
		if g.busy {
			return nil, &EvalError{Pos: v.Pos(), Msg: fmt.Sprintf("%s reads itself", v.Name())}
		}
		return g.val, g.err
	}
	vd := ev.decls[v]
	if vd == nil || vd.Value == nil || (vd.Mutable || v.Mutable) && !own || v.Type == nil {
		return nil, &EvalError{Pos: v.Pos(), Msg: fmt.Sprintf("%s is not a constant", v.Name())}
	}
	g := &evalGlobal{busy: true}
	ev.globals[v] = g
	saved := *ev
	ev.maxSteps = evalMaxSteps
	if vd.Const {
		ev.maxSteps = evalConstSteps
		for _, a := range vd.Attrs {
			if n, ok := stepsBudget(a); ok && a.Name == "steps" {
				ev.maxSteps = n
			}
		}
	}
	ev.steps, ev.mem, ev.err, ev.ctl, ev.ret, ev.frames = 0, 0, nil, ctlNone, nil, []*evalFrame{{vars: map[*types.Var]*Value{}, at: vd.Value.Pos()}}
	val := ev.expr(vd.Value, v.Type)
	if ev.err == nil && ev.ctl != ctlNone {
		ev.fail(vd.Value, "the initialiser leaves")
	}
	if why := heapFree(v.Type); ev.err == nil && why != "" {
		ev.failAs(EvalImpure, vd.Value, "%s", why)
	}
	g.err, g.steps = ev.err, ev.steps
	if g.err == nil {
		g.val = val
	}
	g.busy = false
	globals := ev.globals
	*ev = saved
	ev.globals = globals
	return g.val, g.err
}

// EvalExpr evaluates e, an expression of the program info is the check
// of, within steps, where locals holds the values of the local
// variables it may read: the fast path of `deox repl` (docs/repl.md).
// What the evaluator cannot compute is an error, as for a package-level
// value.
func EvalExpr(info *Info, e ast.Expr, locals map[*types.Var]*Value, steps int64) (*Value, *EvalError) {
	ev := newEvaluator(info)
	ev.maxSteps = steps
	vars := map[*types.Var]*Value{}
	for v, x := range locals {
		vars[v] = x
	}
	ev.frames = []*evalFrame{{vars: vars, at: e.Pos()}}
	val := ev.expr(e, info.Types[e])
	if ev.err == nil && ev.ctl != ctlNone {
		ev.fail(e, "the expression leaves")
	}
	if ev.err != nil {
		return nil, ev.err
	}
	return val, nil
}

// callsAny reports whether e is a call of a function or a method, with
// a body or not.
func (ev *evaluator) callsAny(e ast.Expr) bool {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	x, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	ci := ev.info.Calls[x]
	return ci != nil && (ci.Kind == CallFunc || ci.Kind == CallMethod)
}

// hostedBuiltin reports whether the builtin fn reads or changes what
// only the running program has: the system, the clock, the tasks, the
// memory, the hash key. Any other builtin is a pure function the
// evaluator has no Go implementation of yet.
func hostedBuiltin(fn *types.Func) bool {
	if fn.Pkg == nil {
		return false
	}
	switch fn.Pkg.Path {
	case "os", "io", "net", "time", "task", "sync", "atomic", "arena", "runtime", "volatile", "ffi", "web",
		"math/random", "crypto/rand", "internal/cpu", "hash", "runtime/sim":
		return true
	case "prelude":
		return fn.Recv == nil && (fn.Name() == "print" || fn.Name() == "println" || fn.Name() == "eprint" || fn.Name() == "eprintln" || fn.Name() == "close")
	}
	return strings.HasPrefix(fn.Pkg.Path, "os/")
}

// evalFuncName is how an error names fn: with its package, os.read_file,
// unless it is the prelude's.
func evalFuncName(fn *types.Func) string {
	name := funcDisplay(fn)
	if fn.Recv == nil && fn.Pkg != nil && fn.Pkg.Path != "prelude" && !fn.Pkg.IsMain {
		name = fn.Pkg.Name + "." + name
	}
	return name
}

// fail stops the evaluation at n, with the chain of calls that led there.
func (ev *evaluator) fail(n ast.Node, format string, args ...any) *Value {
	if ev.err != nil {
		return nil
	}
	e := &EvalError{Msg: fmt.Sprintf(format, args...)}
	if n != nil {
		e.Pos = n.Pos()
	}
	for _, f := range ev.frames[1:] {
		e.Chain = append(e.Chain, EvalCall{Func: f.fn.Name(), File: ev.files[f.fn.Decl], Pos: f.at})
	}
	ev.err = e
	return nil
}

// failAs is fail, for a reason of the kind k.
func (ev *evaluator) failAs(k EvalKind, n ast.Node, format string, args ...any) *Value {
	if ev.err == nil {
		ev.fail(n, format, args...)
		ev.err.Kind = k
	}
	return nil
}

// stopped says the evaluation is not going on in sequence: it failed,
// or a break, continue or return is on its way out.
func (ev *evaluator) stopped() bool { return ev.err != nil || ev.ctl != ctlNone }

func (ev *evaluator) frame() *evalFrame { return ev.frames[len(ev.frames)-1] }

func (ev *evaluator) step(n ast.Node) bool {
	ev.steps++
	if ev.steps > ev.maxSteps {
		ev.failAs(EvalSteps, n, "the evaluation took more than %d steps", ev.maxSteps)
		return false
	}
	ev.frame().at = n.Pos()
	return true
}

// alloc makes an aggregate of n elements, counted against the budget.
func (ev *evaluator) alloc(n ast.Node, elems int) []*Value {
	ev.mem += int64(elems) * 32
	if ev.mem > evalMaxMem {
		ev.failAs(EvalLimit, n, "the evaluation used more than %d bytes", evalMaxMem)
		return nil
	}
	return make([]*Value, elems)
}

// copyOf is a value of its own, equal to v: what a binding or a store
// holds, so that changing it in place changes nothing else.
func (ev *evaluator) copyOf(n ast.Node, v *Value) *Value {
	c := &Value{Bits: v.Bits, Hi: v.Hi, Tag: v.Tag, S: v.S, Ref: v.Ref}
	if v.Map != nil {
		if c.Map = v.Map.copyWith(ev, n); c.Map == nil {
			return nil
		}
	}
	if v.Elems != nil {
		c.Elems = ev.alloc(n, len(v.Elems))
		if c.Elems == nil {
			return nil
		}
		for i, el := range v.Elems {
			if c.Elems[i] = ev.copyOf(n, el); c.Elems[i] == nil {
				return nil
			}
		}
	}
	return c
}

// store writes v into the place dst, in place, so that every name of
// the place sees it.
func (ev *evaluator) store(n ast.Node, dst, v *Value) {
	c := ev.copyOf(n, v)
	if c != nil {
		*dst = *c
	}
}

func (ev *evaluator) typeOf(e ast.Expr, want types.Type) types.Type {
	t := ev.info.Types[e]
	if b, ok := t.(*types.Basic); (ok && b.IsUntyped() || t == nil) && want != nil {
		t = want
	}
	return ev.subst(t)
}

func (ev *evaluator) subst(t types.Type) types.Type {
	if b := ev.frame().binds; len(b) > 0 && t != nil {
		return types.Subst(t, b)
	}
	return t
}

// Integers.

type intKind struct {
	bits   uint
	signed bool
}

func intKindOf(t types.Type) (intKind, bool) {
	// A secret is evaluated as the integer it holds: at build time there
	// is no time to keep it out of. Only its comparisons differ, which
	// give masks (compare).
	if e := types.SecretElem(t); e != nil {
		t = e
	}
	if t == nil {
		return intKind{}, false
	}
	b, ok := types.Underlying(t).(*types.Basic)
	if !ok {
		return intKind{}, false
	}
	switch b.Kind {
	case types.Int, types.Offset, types.I64:
		return intKind{64, true}, true
	case types.Uint, types.Size, types.U64:
		return intKind{64, false}, true
	case types.I8:
		return intKind{8, true}, true
	case types.I16:
		return intKind{16, true}, true
	case types.I32:
		return intKind{32, true}, true
	case types.U8:
		return intKind{8, false}, true
	case types.U16:
		return intKind{16, false}, true
	case types.U32, types.Rune:
		return intKind{32, false}, true
	}
	return intKind{}, false
}

// constKindOf is intKindOf for a value that is only made: a constant
// or a default, which a Secret[T] of an integer may be too.
func constKindOf(t types.Type) (intKind, bool) {
	return intKindOf(t)
}

func evalBool(t types.Type) bool {
	b, ok := types.Underlying(t).(*types.Basic)
	return ok && b.Kind == types.Bool && !types.IsSecret(t)
}

// norm cuts u to the kind's width and extends it back to 64 bits.
func (k intKind) norm(u uint64) uint64 {
	if k.bits == 64 {
		return u
	}
	mask := uint64(1)<<k.bits - 1
	u &= mask
	if k.signed && u>>(k.bits-1)&1 == 1 {
		u |= ^mask
	}
	return u
}

// fitsSigned and fitsUnsigned say whether a number fits the kind.
func (k intKind) fitsSigned(s int64) bool {
	if !k.signed {
		return s >= 0 && k.fitsUnsigned(uint64(s))
	}
	if k.bits == 64 {
		return true
	}
	return s >= -(1<<(k.bits-1)) && s < 1<<(k.bits-1)
}

func (k intKind) fitsUnsigned(u uint64) bool {
	if k.signed {
		return u <= uint64(1)<<(k.bits-1)-1
	}
	return k.bits == 64 || u < uint64(1)<<k.bits
}

func (k intKind) fits(u uint64, signed bool) bool {
	if signed {
		return k.fitsSigned(int64(u))
	}
	return k.fitsUnsigned(u)
}

func (k intKind) big(u uint64) *big.Int {
	if k.signed {
		return big.NewInt(int64(u))
	}
	return new(big.Int).SetUint64(u)
}

// fromBig is n in the kind, false when it does not fit.
func (k intKind) fromBig(n *big.Int) (uint64, bool) {
	if n.IsInt64() && k.fitsSigned(n.Int64()) {
		return uint64(n.Int64()), true
	}
	if n.IsUint64() && k.fitsUnsigned(n.Uint64()) {
		return n.Uint64(), true
	}
	return 0, false
}

// cmpInt compares two integers by value, of any kinds (SPEC §4.3).
func cmpInt(a uint64, as bool, b uint64, bs bool) int {
	switch {
	case as && int64(a) < 0 && !(bs && int64(b) < 0):
		return -1
	case bs && int64(b) < 0 && !(as && int64(a) < 0):
		return 1
	case as && bs:
		x, y := int64(a), int64(b)
		if x < y {
			return -1
		} else if x > y {
			return 1
		}
		return 0
	}
	if a < b {
		return -1
	} else if a > b {
		return 1
	}
	return 0
}

// arith is a op b in the kind; false when it traps.
func (k intKind) arith(op token.Kind, a, b uint64) (uint64, string) {
	var r uint64
	switch op {
	case token.ADD:
		if k.signed {
			x, y := int64(a), int64(b)
			s := x + y
			if (y > 0 && s < x) || (y < 0 && s > x) || !k.fitsSigned(s) {
				return 0, "an addition overflows"
			}
			return uint64(s), ""
		}
		s, carry := bits.Add64(a, b, 0)
		if carry != 0 || !k.fitsUnsigned(s) {
			return 0, "an addition overflows"
		}
		return s, ""
	case token.SUB:
		if k.signed {
			x, y := int64(a), int64(b)
			s := x - y
			if (y > 0 && s > x) || (y < 0 && s < x) || !k.fitsSigned(s) {
				return 0, "a subtraction overflows"
			}
			return uint64(s), ""
		}
		s, borrow := bits.Sub64(a, b, 0)
		if borrow != 0 {
			return 0, "a subtraction overflows"
		}
		return s, ""
	case token.MUL:
		if k.signed {
			x, y := int64(a), int64(b)
			if x == 0 || y == 0 {
				return 0, ""
			}
			p := x * y
			if p/y != x || (x == -1 && y == math.MinInt64) || (y == -1 && x == math.MinInt64) || !k.fitsSigned(p) {
				return 0, "a multiplication overflows"
			}
			return uint64(p), ""
		}
		hi, lo := bits.Mul64(a, b)
		if hi != 0 || !k.fitsUnsigned(lo) {
			return 0, "a multiplication overflows"
		}
		return lo, ""
	case token.QUO, token.REM:
		if b == 0 {
			return 0, "a division by zero"
		}
		if k.signed {
			x, y := int64(a), int64(b)
			if y == -1 {
				if op == token.REM {
					return 0, ""
				}
				if !k.fitsSigned(-x) || x == math.MinInt64 {
					return 0, "a division overflows"
				}
				return uint64(-x), ""
			}
			if op == token.QUO {
				return uint64(x / y), ""
			}
			return uint64(x % y), ""
		}
		if op == token.QUO {
			return a / b, ""
		}
		return a % b, ""
	case token.AND:
		r = a & b
	case token.OR:
		r = a | b
	case token.XOR:
		r = a ^ b
	default:
		return 0, "an operator the evaluator does not hold"
	}
	return k.norm(r), ""
}

// intOp is T.wrapping_add(a, b) and its kin, nil and ok for a checked
// one that does not fit.
func (k intKind) intOp(name string, a, b uint64) (r uint64, fits bool) {
	mode, op, _ := IntOp(name)
	if op == "pow" {
		return k.pow(mode, a, b)
	}
	if mode == "wrapping" {
		// The low bits of the true result, whatever the signedness.
		switch op {
		case "add":
			return k.norm(a + b), true
		case "sub":
			return k.norm(a - b), true
		case "mul":
			return k.norm(a * b), true
		}
	}
	x, y := k.big(a), k.big(b)
	n := new(big.Int)
	switch op {
	case "add":
		n.Add(x, y)
	case "sub":
		n.Sub(x, y)
	case "mul":
		n.Mul(x, y)
	}
	if r, ok := k.fromBig(n); ok {
		return r, true
	}
	switch mode {
	case "wrapping":
		lo := new(big.Int).And(n, new(big.Int).SetUint64(math.MaxUint64))
		return k.norm(lo.Uint64()), true
	case "saturating":
		if n.Sign() < 0 {
			if k.signed {
				return k.norm(uint64(1) << (k.bits - 1)), true
			}
			return 0, true
		}
		if k.signed {
			return uint64(1)<<(k.bits-1) - 1, true
		}
		return k.norm(math.MaxUint64), true
	}
	return 0, false
}

// pow is T.pow(a, e) and its kin, with e a u64: false when it does
// not fit, or when the trapping one traps.
func (k intKind) pow(mode string, a, e uint64) (uint64, bool) {
	x := k.big(a)
	mod := new(big.Int).Lsh(big.NewInt(1), uint(k.bits))
	// The low bits, from an exponentiation modulo 2^bits.
	low := new(big.Int).Exp(new(big.Int).Mod(x, mod), new(big.Int).SetUint64(e), mod)
	wrapped := k.norm(low.Uint64())
	fits := true
	if x.CmpAbs(big.NewInt(1)) > 0 {
		// |x| >= 2: past 2^64 the true power fits none of the kinds.
		if e > 64 {
			fits = false
		} else {
			_, fits = k.fromBig(new(big.Int).Exp(x, new(big.Int).SetUint64(e), nil))
		}
	}
	if fits {
		return wrapped, true
	}
	switch mode {
	case "wrapping":
		return wrapped, true
	case "saturating":
		if x.Sign() < 0 && e%2 == 1 {
			return k.norm(uint64(1) << (k.bits - 1)), true
		}
		if k.signed {
			return uint64(1)<<(k.bits-1) - 1, true
		}
		return k.norm(math.MaxUint64), true
	}
	return 0, false
}

// Expressions.

// expr evaluates e, which the context wants as a want: the type an
// untyped literal takes. It returns nil when the evaluation stopped.
func (ev *evaluator) expr(e ast.Expr, want types.Type) *Value {
	if !ev.step(e) {
		return nil
	}
	if lit := ev.info.Literals[e]; lit != nil {
		v, err := ev.literal(lit)
		if err != nil {
			return ev.fail(e, "%s is not a %s: %s", lit.Text, lit.Type, err.Msg)
		}
		return ev.copyOf(e, v)
	}
	if f := ev.info.Consts[e]; f != nil {
		t := ev.typeOf(e, want)
		if f.IsFloat {
			bits, ok := floatKindOf(t)
			if !ok {
				return ev.fail(e, "a constant of type %s is not evaluated at build time yet", t)
			}
			return floatValue(f.Float, bits)
		}
		return ev.intConst(e, f.Int, t)
	}
	if op := ev.info.FieldOps[e]; op != nil {
		return ev.fieldOp(e, op)
	}
	if op := ev.info.VariantOps[e]; op != nil {
		return ev.variantOp(e, op)
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return ev.expr(x.X, want)
	case *ast.BasicLit:
		return ev.lit(x, ev.typeOf(x, want))
	case *ast.Ident:
		if vi := ev.info.Variants[x]; vi != nil {
			return ev.variant(x, vi, nil)
		}
		if v, ok := ev.info.Uses[x].(*types.Var); ok {
			return ev.varValue(x, v)
		}
		// A constant parameter, N in [N: int], is the number the
		// instance binds it to, as the checker types it (SPEC §3.1).
		if tn, ok := ev.info.Uses[x].(*types.TypeName); ok {
			if tp, ok := tn.Type.(*types.TypeParam); ok && tp.IsConst() {
				if cv, ok := ev.subst(tp).(*types.ConstValue); ok {
					return ev.intConst(x, cv.Int(), tp.Bounds[0])
				}
			}
		}
		return ev.fail(x, "%s is not a value the evaluator holds", x.Name)
	case *ast.SelectorExpr:
		return ev.selector(x, want)
	case *ast.IndexExpr:
		return ev.place(x)
	case *ast.UnaryExpr:
		return ev.unary(x, want)
	case *ast.BinaryExpr:
		return ev.binary(x, want)
	case *ast.CallExpr:
		return ev.call(x, want)
	case *ast.TupleLit:
		t, ok := types.Underlying(ev.typeOf(x, want)).(*types.Tuple)
		if !ok || len(t.Elems) != len(x.Elems) {
			return ev.fail(x, "a tuple of an unknown type")
		}
		v := &Value{Elems: ev.alloc(x, len(x.Elems))}
		for i, el := range x.Elems {
			if v.Elems == nil || !ev.elem(v, i, el, t.Elems[i]) {
				return nil
			}
		}
		return v
	case *ast.ArrayLit:
		if inner := ev.info.Erased[x]; inner != nil {
			return ev.expr(inner, want) // [] where a List is wanted: [T][]
		}
		t, ok := ev.typeOf(x, want).(*types.Array)
		if !ok {
			return ev.fail(x, "only arrays are evaluated at build time yet")
		}
		if x.Type != nil && len(x.Elems) == 0 {
			return ev.zero(x, t)
		}
		if int64(len(x.Elems)) > t.Len || (x.Type == nil && int64(len(x.Elems)) != t.Len) {
			return ev.fail(x, "an array literal of the wrong length")
		}
		v := &Value{Elems: ev.alloc(x, int(t.Len))}
		for i, el := range x.Elems {
			if v.Elems == nil || !ev.elem(v, i, el, t.Elem) {
				return nil
			}
		}
		// [4]u8{1, 2}: the elements left out take the default.
		for i := len(x.Elems); i < len(v.Elems); i++ {
			if v.Elems[i] = ev.zero(x, t.Elem); v.Elems[i] == nil {
				return nil
			}
		}
		return v
	case *ast.StructLit:
		return ev.structLit(x)
	case *ast.CollectionLit:
		if inner := ev.info.Erased[x]; inner != nil {
			return ev.expr(inner, want) // the block that builds the collection
		}
		return ev.fail(x, "a collection literal that was not checked")
	case *ast.FString:
		return ev.fstring(x)
	case *ast.RefExpr:
		return ev.refExpr(x)
	case *ast.IfExpr:
		return ev.ifStmt(x.If, true)
	case *ast.BlockExpr:
		return ev.blockValue(x.Block)
	case *ast.MatchExpr:
		return ev.match(x)
	case *ast.ControlExpr:
		switch x.Kind {
		case token.RETURN:
			ev.doReturn(x, x.Value)
		case token.BREAK:
			ev.ctl, ev.label = ctlBreak, x.Label
		case token.CONTINUE:
			ev.ctl, ev.label = ctlContinue, x.Label
		}
		return nil
	case *ast.TryExpr:
		return ev.try(x)
	case *ast.OrExpr:
		return ev.orExpr(x)
	}
	return ev.fail(e, "this expression is not evaluated at build time yet")
}

// elem evaluates el into v.Elems[i], a value of its own.
func (ev *evaluator) elem(v *Value, i int, el ast.Expr, t types.Type) bool {
	x := ev.expr(el, t)
	if x == nil {
		return false
	}
	v.Elems[i] = ev.copyOf(el, x)
	return v.Elems[i] != nil
}

func (ev *evaluator) intConst(e ast.Expr, n *big.Int, t types.Type) *Value {
	if k, ok := wideKindOf(t); ok {
		v, ok := k.bigValue(n)
		if !ok {
			return ev.fail(e, "%s does not fit %s", n, t)
		}
		return v
	}
	k, ok := constKindOf(t)
	if !ok {
		return ev.fail(e, "a constant of type %s is not evaluated at build time yet", t)
	}
	u, ok := k.fromBig(n)
	if !ok {
		return ev.fail(e, "%s does not fit %s", n, t)
	}
	return &Value{Bits: u}
}

func (ev *evaluator) lit(x *ast.BasicLit, t types.Type) *Value {
	if bits, ok := floatKindOf(t); ok && (x.Kind == token.INT || x.Kind == token.FLOAT) {
		return ev.floatLit(x, bits)
	}
	if x.Kind == token.STRING || x.Kind == token.RAWSTRING {
		if !evalString(t) {
			return ev.fail(x, "a string literal of type %s is not evaluated at build time yet", t)
		}
		return stringLitValue(x)
	}
	switch x.Kind {
	case token.INT:
		n := ev.lits[x]
		if n == nil {
			var ok bool
			if n, ok = new(big.Int).SetString(strings.ReplaceAll(x.Lit, "_", ""), 0); !ok {
				return ev.fail(x, "a malformed literal")
			}
			ev.lits[x] = n
		}
		return ev.intConst(x, n, t)
	case token.RUNE:
		r := []rune(lexer.Unescape(x.Lit))
		if len(r) == 0 {
			return ev.fail(x, "a malformed rune")
		}
		return ev.intConst(x, big.NewInt(int64(r[0])), t)
	case token.TRUE, token.FALSE:
		if !evalBool(t) {
			return ev.fail(x, "a bool of type %s", t)
		}
		if x.Kind == token.TRUE {
			return &Value{Bits: 1}
		}
		return &Value{}
	}
	return ev.fail(x, "a literal of type %s is not evaluated at build time yet", t)
}

func boolValue(b bool) *Value {
	if b {
		return &Value{Bits: 1}
	}
	return &Value{}
}

// varValue reads a variable: a local of a frame, or a package-level
// value that is itself a constant.
func (ev *evaluator) varValue(n ast.Node, v *types.Var) *Value {
	if x, ok := ev.frame().vars[v]; ok {
		if x == nil {
			return ev.fail(n, "%s is read before it is assigned", v.Name())
		}
		return x
	}
	if _, ok := ev.decls[v]; !ok && ev.ensureVar != nil {
		if d := ev.ensureVar(v); d != nil {
			ev.decls[v] = d
		}
	}
	if _, ok := ev.decls[v]; !ok {
		return ev.fail(n, "%s is not a value the evaluator holds", v.Name())
	}
	if vd := ev.decls[v]; vd.Mutable || v.Mutable {
		return ev.failAs(EvalImpure, n, "it reads %s, a package-level let mut, which may change while the program runs", v.Name())
	}
	x, err := ev.global(v)
	if err != nil {
		return ev.failAs(err.Kind, n, "%s is not a constant: %s", v.Name(), err.Msg)
	}
	return x
}

func (ev *evaluator) selector(x *ast.SelectorExpr, want types.Type) *Value {
	if vi := ev.info.Variants[x]; vi != nil {
		return ev.variant(x, vi, nil)
	}
	sel := ev.info.Selections[x]
	if sel == nil {
		return ev.fail(x, "an unresolved selector")
	}
	switch sel.Kind {
	case SelConst:
		return ev.expr(sel.Const, ev.typeOf(x, want))
	case SelPkgMember:
		if v, ok := sel.Obj.(*types.Var); ok {
			return ev.varValue(x, v)
		}
	case SelField:
		return ev.place(x)
	}
	return ev.fail(x, "this selector is not evaluated at build time yet")
}

// place evaluates an expression that names storage: a local, an
// element, a field. The value returned is the storage itself, which an
// assignment changes in place.
func (ev *evaluator) place(e ast.Expr) *Value {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return ev.place(x.X)
	case *ast.Ident:
		if v, ok := ev.info.Uses[x].(*types.Var); ok {
			return ev.varValue(x, v)
		}
	case *ast.SelectorExpr:
		sel := ev.info.Selections[x]
		if sel == nil || sel.Kind != SelField {
			return ev.expr(x, nil)
		}
		if sel.Raw {
			return ev.fail(x, "a field reached through a raw pointer is not evaluated at build time")
		}
		base := ev.deref(x, ev.place(x.X), sel.Derefs)
		if base == nil {
			return nil
		}
		if sel.Index < 0 || sel.Index >= len(base.Elems) {
			return ev.fail(x, "a field the evaluator did not lay out")
		}
		return base.Elems[sel.Index]
	case *ast.IndexExpr:
		if len(x.Index) != 1 {
			return ev.fail(x, "an index of more than one value")
		}
		if v, ok := ev.indexValue(x); ok {
			return v
		}
		xt := ev.typeOf(x.X, nil)
		if !evalSeq(xt) {
			return ev.fail(x, "only arrays, lists, slices, strings and maps are indexed at build time yet")
		}
		base := ev.place(x.X)
		if base == nil {
			return nil
		}
		if r, ok := x.Index[0].(*ast.RangeExpr); ok {
			return ev.sliceOf(x, base, r)
		}
		it := ev.typeOf(x.Index[0], types.Typ[types.Size])
		k, ok := intKindOf(it)
		if !ok {
			return ev.fail(x, "an index of type %s", it)
		}
		i := ev.expr(x.Index[0], it)
		if i == nil {
			return nil
		}
		if cmpInt(i.Bits, k.signed, 0, false) < 0 || cmpInt(i.Bits, k.signed, uint64(len(base.Elems)), false) >= 0 {
			return ev.failAs(EvalTrap, x, "an index out of bounds")
		}
		return base.Elems[i.Bits]
	}
	return ev.expr(e, nil)
}

func (ev *evaluator) unary(x *ast.UnaryExpr, want types.Type) *Value {
	if call := ev.info.OpCalls[x]; call != nil {
		return ev.expr(call, want)
	}
	t := ev.typeOf(x, want)
	switch x.Op {
	case token.NOT:
		if !evalBool(t) {
			break
		}
		v := ev.expr(x.X, t)
		if v == nil {
			return nil
		}
		return boolValue(v.Bits == 0)
	case token.SUB, token.TILDE:
		if bits, ok := floatKindOf(t); ok && x.Op == token.SUB {
			v := ev.expr(x.X, t)
			if v == nil {
				return nil
			}
			return floatValue(-v.float(), bits)
		}
		if k, ok := wideKindOf(t); ok {
			if lit, isLit := unparen(x.X).(*ast.BasicLit); isLit && lit.Kind == token.INT && x.Op == token.SUB && k.signed {
				n, ok := new(big.Int).SetString(strings.ReplaceAll(lit.Lit, "_", ""), 0)
				if !ok {
					return ev.fail(x, "a malformed literal")
				}
				return ev.intConst(x, n.Neg(n), t)
			}
			return ev.wideUnary(x, k, t)
		}
		k, ok := intKindOf(t)
		if !ok {
			break
		}
		if lit, isLit := unparen(x.X).(*ast.BasicLit); isLit && lit.Kind == token.INT && x.Op == token.SUB && k.signed {
			// -128 written as an i8 is a constant, not a negation
			// (SPEC §4.3): the literal may be one past the maximum.
			n, ok := new(big.Int).SetString(strings.ReplaceAll(lit.Lit, "_", ""), 0)
			if !ok {
				return ev.fail(x, "a malformed literal")
			}
			return ev.intConst(x, n.Neg(n), t)
		}
		v := ev.expr(x.X, t)
		if v == nil {
			return nil
		}
		if x.Op == token.TILDE {
			return &Value{Bits: k.norm(^v.Bits)}
		}
		if !k.signed {
			break
		}
		r, trap := k.arith(token.SUB, 0, v.Bits)
		if trap != "" {
			return ev.failAs(EvalTrap, x, "a negation overflows")
		}
		return &Value{Bits: r}
	}
	return ev.fail(x, "the operator %s on %s is not evaluated at build time yet", x.Op, t)
}

func (ev *evaluator) binary(x *ast.BinaryExpr, want types.Type) *Value {
	if call := ev.info.OpCalls[x]; call != nil {
		return ev.expr(call, want)
	}
	if inner := ev.info.Erased[x]; inner != nil {
		return ev.expr(inner, want)
	}
	t := ev.typeOf(x, want)
	switch x.Op {
	case token.LAND, token.LOR:
		a := ev.expr(x.X, t)
		if a == nil {
			return nil
		}
		if (a.Bits != 0) == (x.Op == token.LOR) {
			return a
		}
		return ev.expr(x.Y, t)
	}
	if tt := ev.info.TagTests[x]; tt != nil {
		v := ev.expr(tt.Value, nil)
		if v == nil {
			return nil
		}
		return boolValue((v.Tag == tt.Variant.Variant.Index) == (x.Op == token.EQL))
	}
	switch x.Op {
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
		return ev.compare(x)
	}
	if evalBool(t) && (x.Op == token.AND || x.Op == token.OR || x.Op == token.XOR) {
		a, b := ev.expr(x.X, t), ev.expr(x.Y, t)
		if a == nil || b == nil {
			return nil
		}
		r, _ := intKind{8, false}.arith(x.Op, a.Bits, b.Bits)
		return &Value{Bits: r}
	}
	if evalString(t) && x.Op == token.ADD {
		a := ev.expr(x.X, t)
		if a == nil {
			return nil
		}
		b := ev.expr(x.Y, t)
		if b == nil {
			return nil
		}
		if ev.alloc(x, (len(a.S)+len(b.S))/32+1) == nil {
			return nil
		}
		return &Value{S: a.S + b.S}
	}
	if bits, ok := floatKindOf(t); ok {
		a := ev.expr(x.X, t)
		if a == nil {
			return nil
		}
		b := ev.expr(x.Y, t)
		if b == nil {
			return nil
		}
		if r, ok := floatArith(x.Op, a.float(), b.float(), bits); ok {
			return r
		}
		return ev.fail(x, "the operator %s on %s is not evaluated at build time yet", x.Op, t)
	}
	if k, ok := wideKindOf(t); ok {
		return ev.wideBinary(x, k, t)
	}
	k, ok := intKindOf(t)
	if !ok {
		return ev.fail(x, "the operator %s on %s is not evaluated at build time yet", x.Op, t)
	}
	a := ev.expr(x.X, t)
	if a == nil {
		return nil
	}
	if x.Op == token.SHL || x.Op == token.SHR {
		ct := ev.typeOf(x.Y, types.Typ[types.Int])
		ck, ok := intKindOf(ct)
		if !ok {
			return ev.fail(x, "a shift count of type %s", ct)
		}
		c := ev.expr(x.Y, ct)
		if c == nil {
			return nil
		}
		r, trap := k.shift(x.Op, a.Bits, c.Bits, ck.signed)
		if trap != "" {
			return ev.failAs(EvalTrap, x, "%s", trap)
		}
		return &Value{Bits: r}
	}
	b := ev.expr(x.Y, t)
	if b == nil {
		return nil
	}
	r, trap := k.arith(x.Op, a.Bits, b.Bits)
	if trap != "" {
		return ev.failAs(EvalTrap, x, "%s", trap)
	}
	return &Value{Bits: r}
}

func (k intKind) shift(op token.Kind, a, c uint64, csigned bool) (uint64, string) {
	if cmpInt(c, csigned, 0, false) < 0 || cmpInt(c, csigned, uint64(k.bits), false) >= 0 {
		return 0, "a shift count out of range"
	}
	if op == token.SHL {
		return k.norm(a << c), ""
	}
	if k.signed {
		return uint64(int64(a) >> c), ""
	}
	return a >> c, ""
}

func (ev *evaluator) compare(x *ast.BinaryExpr) *Value {
	ot := ev.typeOf(x.X, nil)
	if b, ok := ot.(*types.Basic); ok && b.IsUntyped() || ot == nil {
		ot = ev.typeOf(x.Y, nil)
	}
	at, bt := ot, ot
	if ev.info.MixedCompares[x] {
		at, bt = ev.typeOf(x.X, nil), ev.typeOf(x.Y, nil)
	}
	// A comparison of secrets is a mask of the secret's type: all ones
	// when it holds, zero when it does not.
	mask := types.SecretElem(at)
	if mask == nil {
		mask = types.SecretElem(bt)
	}
	_, named := ot.(*types.Named)
	named = named && mask == nil
	if evalString(ot) && !named {
		a := ev.expr(x.X, ot)
		if a == nil {
			return nil
		}
		b := ev.expr(x.Y, ot)
		if b == nil {
			return nil
		}
		return boolValue(stringCompare(x.Op, a.S, b.S))
	}
	if _, ok := floatKindOf(ot); ok && !named && !ev.info.MixedCompares[x] {
		a := ev.expr(x.X, ot)
		if a == nil {
			return nil
		}
		b := ev.expr(x.Y, ot)
		if b == nil {
			return nil
		}
		return boolValue(floatCompare(x.Op, a.float(), b.float()))
	}
	ak, aok := anyIntKindOf(at)
	bk, bok := anyIntKindOf(bt)
	if named || !(aok && bok || evalBool(ot) && (x.Op == token.EQL || x.Op == token.NEQ)) {
		return ev.fail(x, "comparing values of type %s is not evaluated at build time yet", ot)
	}
	a := ev.expr(x.X, at)
	if a == nil {
		return nil
	}
	b := ev.expr(x.Y, bt)
	if b == nil {
		return nil
	}
	if ak.bits == 128 || bk.bits == 128 {
		return maskValue(mask, wideCompare(x.Op, ak.toBig(a), bk.toBig(b)))
	}
	c := cmpInt(a.Bits, ak.signed, b.Bits, bk.signed)
	var r bool
	switch x.Op {
	case token.EQL:
		r = c == 0
	case token.NEQ:
		r = c != 0
	case token.LSS:
		r = c < 0
	case token.LEQ:
		r = c <= 0
	case token.GTR:
		r = c > 0
	case token.GEQ:
		r = c >= 0
	}
	return maskValue(mask, r)
}

// maskValue is r as a bool, or as a mask of type mask when that is not
// nil: the value of a comparison of secrets.
func maskValue(mask types.Type, r bool) *Value {
	if mask == nil {
		return boolValue(r)
	}
	if !r {
		return &Value{}
	}
	k, _ := anyIntKindOf(mask)
	if k.bits == 128 {
		return &Value{Bits: ^uint64(0), Hi: ^uint64(0)}
	}
	return &Value{Bits: k.norm(^uint64(0))}
}

func (ev *evaluator) variant(n ast.Node, vi *VariantInfo, args []ast.Expr) *Value {
	en, ok := ev.subst(vi.Enum).(*types.Named)
	if !ok {
		return ev.fail(n, "a variant of an unknown enum")
	}
	u, ok := en.Underlying().(*types.Enum)
	if !ok || vi.Variant.Index >= len(u.Variants) {
		return ev.fail(n, "a variant of an unknown enum")
	}
	fields := u.Variants[vi.Variant.Index].Fields
	v := &Value{Tag: vi.Variant.Index}
	if len(args) == 0 && len(fields) == 1 {
		// Ok alone, for Ok(()): the payload is the empty tuple.
		if t, ok := types.Underlying(fields[0].Type).(*types.Tuple); ok && len(t.Elems) == 0 {
			v.Elems = []*Value{{}}
			return v
		}
	}
	if len(fields) != len(args) {
		return ev.fail(n, "a variant with the wrong payload")
	}
	if len(args) > 0 {
		if v.Elems = ev.alloc(n, len(args)); v.Elems == nil {
			return nil
		}
		for i, a := range args {
			if !ev.elem(v, i, a, fields[i].Type) {
				return nil
			}
		}
	}
	return v
}

func (ev *evaluator) structLit(x *ast.StructLit) *Value {
	if x.Fill != nil || ev.info.VariantLits[x] != nil {
		return ev.fail(x, "a struct filled by a loop is not evaluated at build time yet")
	}
	n, ok := ev.subst(ev.info.StructLits[x]).(*types.Named)
	if !ok {
		return ev.fail(x, "a struct of an unknown type")
	}
	st, ok := n.Underlying().(*types.Struct)
	if !ok {
		return ev.fail(x, "a struct of an unknown type")
	}
	v := &Value{Elems: ev.alloc(x, len(st.Fields))}
	if v.Elems == nil {
		return nil
	}
	for i, f := range st.Fields {
		var init ast.Expr
		for _, fi := range x.Fields {
			if fi.Name == f.Name {
				init = fi.Value
			}
		}
		if init == nil {
			return ev.fail(x, "the field %s is left out", f.Name)
		}
		if !ev.elem(v, i, init, f.Type) {
			return nil
		}
	}
	return v
}

// zero is the default value of t (SPEC §11.2): zeros for the numbers,
// an empty string or collection, None for an Option, and an array's,
// a tuple's or a struct's made of its members'.
func (ev *evaluator) zero(n ast.Node, t types.Type) *Value {
	if nt, ok := t.(*types.Named); ok {
		// An Option, the one enum with a default: None, as the backends
		// write it (#1136).
		if o := nt.Origin().Obj; o != nil && o.Name() == "Option" && o.Pkg != nil && o.Pkg.Name == "prelude" {
			if en, ok := nt.Underlying().(*types.Enum); ok {
				if vr := en.Lookup("None"); vr != nil {
					return &Value{Tag: vr.Index}
				}
			}
		}
	}
	switch u := types.Underlying(t).(type) {
	case *types.Basic:
		if _, ok := constKindOf(t); ok || evalBool(t) {
			return &Value{}
		}
		if _, ok := floatKindOf(t); ok {
			return &Value{} // +0.0
		}
		if _, ok := wideKindOf(t); ok || evalString(t) {
			return &Value{}
		}
	case *types.Array:
		v := &Value{Elems: ev.alloc(n, int(u.Len))}
		if v.Elems == nil && u.Len > 0 {
			return nil
		}
		for i := range v.Elems {
			if v.Elems[i] = ev.zero(n, u.Elem); v.Elems[i] == nil {
				return nil
			}
		}
		return v
	case *types.Opaque:
		switch u.Name {
		case "List", "Map":
			return &Value{}
		}
	case *types.Tuple:
		v := &Value{Elems: ev.alloc(n, len(u.Elems))}
		for i, et := range u.Elems {
			if v.Elems == nil || ev.err != nil {
				return nil
			}
			if v.Elems[i] = ev.zero(n, et); v.Elems[i] == nil {
				return nil
			}
		}
		return v
	case *types.Struct:
		// Each field's default, an Option's None among them.
		v := &Value{Elems: ev.alloc(n, len(u.Fields))}
		for i, f := range u.Fields {
			if v.Elems == nil || ev.err != nil {
				return nil
			}
			if v.Elems[i] = ev.zero(n, ev.subst(f.Type)); v.Elems[i] == nil {
				return nil
			}
		}
		return v
	}
	return ev.fail(n, "the default value of %s is not evaluated at build time yet", t)
}

// Calls.

func (ev *evaluator) call(x *ast.CallExpr, want types.Type) *Value {
	ci := ev.info.Calls[x]
	if ci == nil {
		return ev.fail(x, "an unresolved call")
	}
	switch ci.Kind {
	case CallVariant:
		return ev.variant(x, ci.Variant, ci.Args)
	case CallConversion:
		return ev.conversion(x, ci)
	case CallIntOp:
		return ev.intOpCall(x, ci)
	case CallCarry:
		return ev.carryCall(x, ci)
	case CallDefault:
		return ev.zero(x, ev.subst(ci.ConvType))
	case CallFunc, CallMethod:
		return ev.callFunc(x, ci)
	case CallBuiltin:
		// The receiver first, as the program evaluates it: os.args().len()
		// is impure before it is a builtin.
		return ev.builtinCall(x, ci)
	}
	return ev.fail(x, "this call is not evaluated at build time")
}

func (ev *evaluator) conversion(x *ast.CallExpr, ci *CallInfo) *Value {
	t := ev.subst(ci.ConvType)
	if len(ci.Args) != 1 {
		return ev.fail(x, "a conversion of more than one value")
	}
	if ci.Conv == "downcast" {
		return ev.fail(x, "a downcast reads a box, which is made at run time")
	}
	if ci.Conv == "rename" || ci.Conv == "view" {
		return ev.expr(ci.Args[0], nil)
	}
	if r, done := ev.floatConversion(x, ci, t); done {
		return r
	}
	if k, ok := anyIntKindOf(t); ok {
		at := ev.typeOf(ci.Args[0], nil)
		if b, ok := at.(*types.Basic); ok && b.IsUntyped() {
			if k.bits == 128 && ci.Conv == "" {
				return ev.expr(ci.Args[0], t)
			}
			at = types.Typ[types.Int]
		}
		if r, done := ev.wideConversion(x, ci, k, at); done {
			return r
		}
	}
	k, ok := intKindOf(t)
	if !ok || (ci.Conv != "" && ci.Conv != "truncate" && ci.Conv != "saturate") {
		return ev.fail(x, "a conversion to %s is not evaluated at build time yet", t)
	}
	at := ev.typeOf(ci.Args[0], nil)
	if b, ok := at.(*types.Basic); ok && b.IsUntyped() {
		if b.Kind != types.UntypedInt && b.Kind != types.UntypedRune {
			return ev.fail(x, "a conversion of an untyped %s", b)
		}
		// A constant the checker found representable in t, unless a
		// truncate or a saturate makes it fit: computed in int.
		if ci.Conv == "" {
			return ev.expr(ci.Args[0], t)
		}
		at = types.Typ[types.Int]
	}
	v := ev.expr(ci.Args[0], at)
	if v == nil {
		return nil
	}
	if evalBool(at) {
		if ci.Conv != "" {
			return ev.fail(x, "a bool converts only with as")
		}
		return &Value{Bits: v.Bits}
	}
	ak, ok := intKindOf(at)
	if !ok {
		return ev.fail(x, "a conversion from %s is not evaluated at build time yet", at)
	}
	if k.fits(v.Bits, ak.signed) {
		return &Value{Bits: v.Bits}
	}
	switch ci.Conv {
	case "truncate":
		return &Value{Bits: k.norm(v.Bits)}
	case "saturate":
		if ak.signed && int64(v.Bits) < 0 {
			if k.signed {
				return &Value{Bits: k.norm(uint64(1) << (k.bits - 1))}
			}
			return &Value{}
		}
		if k.signed {
			return &Value{Bits: uint64(1)<<(k.bits-1) - 1}
		}
		return &Value{Bits: k.norm(math.MaxUint64)}
	}
	return ev.failAs(EvalTrap, x, "a conversion to %s does not fit", t)
}

func (ev *evaluator) intOpCall(x *ast.CallExpr, ci *CallInfo) *Value {
	t := ev.subst(ci.ConvType)
	if k, ok := wideKindOf(t); ok && len(ci.Args) == 2 {
		return ev.wideIntOpCall(x, ci, k, t)
	}
	k, ok := intKindOf(t)
	if !ok || len(ci.Args) != 2 {
		return ev.fail(x, "%s.%s is not evaluated at build time yet", t, ci.Conv)
	}
	mode, op, _ := IntOp(ci.Conv)
	bt := t
	if op == "pow" {
		bt = types.Typ[types.U64]
	}
	a, b := ev.expr(ci.Args[0], t), ev.expr(ci.Args[1], bt)
	if a == nil || b == nil {
		return nil
	}
	r, fits := k.intOp(ci.Conv, a.Bits, b.Bits)
	if mode == "" && !fits {
		return ev.fail(x, "a power overflows")
	}
	if mode != "checked" {
		return &Value{Bits: r}
	}
	return ev.checkedOption(x, &Value{Bits: r}, fits)
}

// carryCall is T.add_carry(a, b, c) or T.sub_borrow(a, b, c): the
// result and the carry out, c's low bit the one that counts.
func (ev *evaluator) carryCall(x *ast.CallExpr, ci *CallInfo) *Value {
	t := ev.subst(ci.ConvType)
	k, ok := intKindOf(t)
	if !ok || len(ci.Args) != 3 {
		return ev.fail(x, "%s.%s is not evaluated at build time yet", t, ci.Conv)
	}
	a, b, c := ev.expr(ci.Args[0], t), ev.expr(ci.Args[1], t), ev.expr(ci.Args[2], t)
	if a == nil || b == nil || c == nil {
		return nil
	}
	r, out := carryWord(ci.Conv, k.bits, a.Bits, b.Bits, c.Bits)
	v := &Value{Elems: ev.alloc(x, 2)}
	if v.Elems == nil {
		return nil
	}
	v.Elems[0], v.Elems[1] = &Value{Bits: r}, &Value{Bits: out}
	return v
}

// carryWord is add_carry or sub_borrow on words of bits bits, 32 or
// 64: the result and the carry or borrow out.
func carryWord(op string, bits uint, a, b, c uint64) (uint64, uint64) {
	c &= 1
	if bits == 32 {
		if op == "add_carry" {
			s := a + b + c
			return s & 0xffffffff, s >> 32
		}
		d := a - b - c
		return d & 0xffffffff, (d >> 32) & 1
	}
	if op == "add_carry" {
		s := a + b
		o := uint64(0)
		if s < a {
			o = 1
		}
		r := s + c
		if r < s {
			o = 1
		}
		return r, o
	}
	d := a - b
	o := uint64(0)
	if a < b {
		o = 1
	}
	r := d - c
	if d < c {
		o = 1
	}
	return r, o
}

// checkedOption is the Option a checked operation gives: Some(r) when
// the result fits.
func (ev *evaluator) checkedOption(x *ast.CallExpr, r *Value, fits bool) *Value {
	opt, ok := ev.typeOf(x, nil).(*types.Named)
	if !ok {
		return ev.fail(x, "an Option of an unknown type")
	}
	en, ok := opt.Underlying().(*types.Enum)
	if !ok {
		return ev.fail(x, "an Option of an unknown type")
	}
	name := "None"
	if fits {
		name = "Some"
	}
	vr := en.Lookup(name)
	if vr == nil {
		return ev.fail(x, "an Option without %s", name)
	}
	v := &Value{Tag: vr.Index}
	if fits {
		if v.Elems = ev.alloc(x, 1); v.Elems == nil {
			return nil
		}
		v.Elems[0] = r
	}
	return v
}

// concreteMethod is the method name of the type recv has in this frame,
// when that is a named type of its own and not an interface: what a
// call through a type parameter's bound reaches once the parameter is
// bound. It is nil otherwise.
func (ev *evaluator) concreteMethod(recv ast.Expr, name string) *types.Func {
	t := ev.typeOf(recv, nil)
	n, ok := t.(*types.Named)
	if !ok {
		return nil
	}
	if _, iface := n.Underlying().(*types.Interface); iface {
		return nil
	}
	m := n.Method(name)
	if m == nil || m.Decl == nil || m.Decl.Body == nil || m.Decl.Receiver == nil {
		return nil
	}
	return m
}

// callFunc calls a function or a method with a body, in a frame of its
// own, its type parameters bound.
func (ev *evaluator) callFunc(x *ast.CallExpr, ci *CallInfo) *Value {
	fn := ci.Fn
	if sel, ok := x.Fun.(*ast.SelectorExpr); ok && ci.Dynamic && ci.Static == nil && ci.Kind == CallMethod && ci.Recv != nil {
		// A method of a type parameter's bound, e.message() with E: Error,
		// is the method of the type the parameter is bound to here.
		if m := ev.concreteMethod(ci.Recv, sel.Sel); m != nil {
			direct := *ci
			direct.Fn, direct.Dynamic, direct.Binds = m, false, nil
			ci, fn = &direct, m
		}
	}
	if ci.Dynamic || ci.Static != nil || fn == nil {
		return ev.fail(x, "a call dispatched by type is not evaluated at build time yet")
	}
	if ev.ensureFunc != nil && fn.Decl != nil && fn.Decl.Body != nil && !ev.ensureFunc(fn) {
		return ev.fail(x, "%s is being checked", fn.Name())
	}
	if fn.Builtin || fn.Extern != "" || fn.Decl == nil || fn.Decl.Body == nil {
		if fn.Builtin && fn.Recv == nil && fn.Pkg != nil && fn.Pkg.Path == "math" {
			return ev.mathCall(x, ci, fn.Name())
		}
		if fn.Builtin && fn.Recv == nil && fn.Pkg != nil && fn.Pkg.Path == "prelude" && (fn.Name() == "assert" || fn.Name() == "panic") {
			return ev.assertCall(x, ci, fn.Name())
		}
		// A value barrier is the value itself: it keeps a compiler from
		// seeing through a mask, and the build has no compiler to keep;
		// declassify gives its argument, a secret being its value here.
		if fn.Builtin && fn.Recv == nil && fn.Pkg != nil && len(ci.Args) == 1 &&
			(fn.Pkg.Path == "crypto/subtle" && fn.Name() == "barrier" || fn.Pkg.Path == "prelude" && fn.Name() == "declassify") {
			return ev.expr(ci.Args[0], nil)
		}
		if fn.Builtin && fn.Recv == nil && fn.Pkg != nil && fn.Pkg.Path == "strings" && fn.Name() == "parse_float" && len(ci.Args) == 1 {
			return ev.parseFloat(x, ci)
		}
		if fn.Builtin && fn.Recv != nil && fn.Pkg != nil && fn.Pkg.Path == "prelude" {
			switch opaqueName(fn.Recv) {
			case "List", "Map":
				return ev.preludeMethod(x, ci, fn)
			}
		}
		if fn.Builtin && fn.Recv == nil && fn.Sig != nil && fn.Sig.Recv != nil && fn.Pkg != nil && fn.Pkg.Path == "prelude" {
			if b, ok := fn.Sig.Recv.Type.(*types.Basic); ok && b.Kind == types.String && fn.Name() != "as_bytes" {
				return ev.preludeMethod(x, ci, fn)
			}
		}
		// What the arguments call runs first, as in the program, so
		// that os.args().len() is refused for os.args.
		if ci.Recv != nil && ev.callsAny(ci.Recv) && ev.expr(ci.Recv, nil) == nil {
			return nil
		}
		for _, a := range x.Args {
			if ev.callsAny(a.Value) && ev.expr(a.Value, nil) == nil {
				return nil
			}
		}
		switch {
		case fn.Extern != "":
			return ev.failAs(EvalImpure, x, "it calls %s, a foreign function, which only the running program can call", funcDisplay(fn))
		case fn.Builtin && hostedBuiltin(fn):
			return ev.failAs(EvalImpure, x, "it calls %s, which asks the running program's system or process", evalFuncName(fn))
		}
		return ev.fail(x, "%s is a builtin, which is not evaluated at build time yet", evalFuncName(fn))
	}
	if hasAttr(fn.Decl.Attrs, "naked") || fn.Sig == nil || fn.Sig.Variadic {
		return ev.fail(x, "%s cannot be evaluated at build time", fn.Name())
	}
	if len(ev.frames) > evalMaxDepth {
		return ev.failAs(EvalLimit, x, "calls nest more than %d deep", evalMaxDepth)
	}
	// A function that is not generic has no bindings, and most calls
	// are of one: the map is made only when there is one to keep.
	var binds map[*types.TypeParam]types.Type
	for tp, t := range ci.Binds {
		if binds == nil {
			binds = map[*types.TypeParam]types.Type{}
		}
		binds[tp] = ev.subst(t)
	}
	d := fn.Decl
	f := &evalFrame{fn: fn, binds: binds, vars: make(map[*types.Var]*Value, len(d.Params)+8), at: d.Pos()}
	if ci.Kind == CallMethod {
		if d.Receiver == nil || (ci.Derefs > 0 && d.Receiver.Mode == ast.Mut) {
			return ev.fail(x, "a method called through a handle is not evaluated at build time yet")
		}
		rt := ev.typeOf(ci.Recv, nil)
		if n, ok := rt.(*types.Named); ok {
			for i, tp := range n.Origin().TypeParams {
				if i < len(n.Args) {
					if binds == nil {
						binds = map[*types.TypeParam]types.Type{}
						f.binds = binds
					}
					binds[tp] = n.Args[i]
				}
			}
		}
		rv := ev.arg(ci.Recv, d.Receiver.Mode)
		if ci.Derefs > 0 {
			rv = ev.deref(x, rv, ci.Derefs)
		}
		if rv == nil {
			return nil
		}
		v := ev.info.Defs[d.Receiver]
		if v == nil {
			return ev.fail(x, "a receiver the checker did not declare")
		}
		f.vars[v] = rv
	}
	if len(ci.Args) < len(d.Params) {
		return ev.fail(x, "a call with arguments left out")
	}
	for i, p := range d.Params {
		if p.Variadic {
			return ev.fail(x, "a variadic call is not evaluated at build time yet")
		}
		av := ev.arg(ci.Args[i], p.Mode)
		if av == nil {
			return nil
		}
		v := ev.info.Defs[p]
		if v == nil {
			return ev.fail(x, "a parameter the checker did not declare")
		}
		f.vars[v] = av
	}
	ev.frames = append(ev.frames, f)
	ev.block(d.Body)
	ev.frames = ev.frames[:len(ev.frames)-1]
	if ev.err != nil {
		return nil
	}
	if ev.ctl == ctlReturn {
		ev.ctl = ctlNone
		r := ev.ret
		ev.ret = nil
		return r
	}
	if ev.ctl != ctlNone {
		return ev.fail(x, "a break or continue left %s", fn.Name())
	}
	if fn.Sig.Result != nil && !types.Identical(fn.Sig.Result, types.Unit) {
		return ev.fail(x, "%s ends without a return", fn.Name())
	}
	return &Value{}
}

// arg evaluates an argument for a parameter of the mode: a mut one is
// the caller's storage, changed in place; an owned one a copy; a
// borrowed one the value itself, which the callee cannot change.
func (ev *evaluator) arg(e ast.Expr, mode ast.Mode) *Value {
	switch mode {
	case ast.Mut:
		if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.AND {
			e = u.X
		}
		return ev.place(e)
	case ast.Own:
		v := ev.expr(e, nil)
		if v == nil {
			return nil
		}
		return ev.copyOf(e, v)
	}
	return ev.expr(e, nil)
}

// Statements.

func (ev *evaluator) block(b *ast.Block) {
	for _, s := range b.Stmts {
		ev.stmt(s)
		if ev.stopped() {
			return
		}
	}
}

// blockValue runs a block whose last statement, an expression, is its
// value.
func (ev *evaluator) blockValue(b *ast.Block) *Value {
	if len(b.Stmts) == 0 {
		return &Value{}
	}
	for _, s := range b.Stmts[:len(b.Stmts)-1] {
		ev.stmt(s)
		if ev.stopped() {
			return nil
		}
	}
	last := b.Stmts[len(b.Stmts)-1]
	if es, ok := last.(*ast.ExprStmt); ok {
		return ev.expr(es.X, nil)
	}
	ev.stmt(last)
	if ev.stopped() {
		return nil
	}
	return &Value{}
}

func (ev *evaluator) stmt(s ast.Stmt) {
	if !ev.step(s) {
		return
	}
	switch s := s.(type) {
	case *ast.ExprStmt:
		ev.expr(s.X, nil)
	case *ast.DiscardStmt:
		ev.expr(s.X, nil)
	case *ast.Block:
		ev.block(s)
	case *ast.LetStmt:
		ev.let(s)
	case *ast.AssignStmt:
		ev.assign(s)
	case *ast.ReturnStmt:
		ev.doReturn(s, s.Value)
	case *ast.BreakStmt:
		ev.ctl, ev.label = ctlBreak, s.Label
	case *ast.ContinueStmt:
		ev.ctl, ev.label = ctlContinue, s.Label
	case *ast.IfStmt:
		ev.ifStmt(s, false)
	case *ast.ForStmt:
		ev.forStmt(s)
	case *ast.WhileStmt:
		ev.while(s)
	case *ast.LoopStmt:
		for !ev.stopped() {
			ev.block(s.Body)
			if ev.loopDone(s.Label) {
				return
			}
		}
	default:
		ev.fail(s, "this statement is not evaluated at build time")
	}
}

func (ev *evaluator) doReturn(n ast.Node, e ast.Expr) {
	r := &Value{}
	if e != nil {
		var want types.Type
		if f := ev.frame().fn; f != nil && f.Sig != nil {
			want = ev.subst(f.Sig.Result)
		}
		if r = ev.expr(e, want); r == nil {
			return
		}
	}
	ev.ctl, ev.ret = ctlReturn, r
}

// loopDone handles a break or a continue at the end of a loop's body:
// true when the loop is over.
func (ev *evaluator) loopDone(label string) bool {
	switch {
	case ev.err != nil || ev.ctl == ctlReturn:
		return true
	case ev.ctl == ctlNone:
		return false
	case ev.label != "" && ev.label != label:
		return true // for an outer loop
	case ev.ctl == ctlBreak:
		ev.ctl, ev.label = ctlNone, ""
		return true
	}
	ev.ctl, ev.label = ctlNone, ""
	return false
}

func (ev *evaluator) let(s *ast.LetStmt) {
	var t types.Type
	if s.Value == nil {
		bp, ok := s.Pattern.(*ast.BindPat)
		if !ok || ev.info.Defs[bp] == nil {
			ev.fail(s, "a declaration without a value")
			return
		}
		ev.frame().vars[ev.info.Defs[bp]] = nil
		return
	}
	if bp, ok := s.Pattern.(*ast.BindPat); ok && ev.info.Defs[bp] != nil {
		t = ev.subst(ev.info.Defs[bp].Type)
	}
	v := ev.expr(s.Value, t)
	if v == nil {
		return
	}
	if !ev.bind(s.Pattern, v, ev.typeOf(s.Value, t), true) {
		ev.fail(s, "a pattern that does not match")
	}
}

// bind binds the names of an irrefutable pattern to the parts of v, of
// type t when it is known, a copy of each when own.
func (ev *evaluator) bind(p ast.Pattern, v *Value, t types.Type, own bool) bool {
	switch p := p.(type) {
	case *ast.WildcardPat:
		return true
	case *ast.BindPat:
		vr := ev.info.Defs[p]
		if vr == nil || ev.info.Patterns[p] != nil {
			ev.fail(p, "a pattern the evaluator does not bind")
			return false
		}
		if own {
			if v = ev.copyOf(p, v); v == nil {
				return false
			}
		}
		ev.frame().vars[vr] = v
		return true
	case *ast.TuplePat:
		if len(p.Elems) != len(v.Elems) {
			ev.fail(p, "a tuple pattern of the wrong length")
			return false
		}
		tt, _ := types.Underlying(ev.subst(t)).(*types.Tuple)
		for i, el := range p.Elems {
			var et types.Type
			if tt != nil && i < len(tt.Elems) {
				et = tt.Elems[i]
			}
			if !ev.bind(el, v.Elems[i], et, own) {
				return false
			}
		}
		return true
	case *ast.StructPat:
		// Let Name{ a, b: x } = v: each field named, by its index in
		// the struct.
		var st *types.Struct
		if t != nil {
			st, _ = types.Underlying(ev.subst(t)).(*types.Struct)
		}
		if st == nil || len(v.Elems) != len(st.Fields) {
			ev.fail(p, "a struct pattern of a type the evaluator does not know")
			return false
		}
		for _, fp := range p.Fields {
			i := slices.IndexFunc(st.Fields, func(f *types.Field) bool { return f.Name == fp.Name })
			if i < 0 {
				ev.fail(p, "a struct pattern of the wrong shape")
				return false
			}
			if !ev.bind(fp.Pat, v.Elems[i], st.Fields[i].Type, own) {
				return false
			}
		}
		return true
	}
	ev.fail(p, "this pattern is not evaluated at build time yet")
	return false
}

func (ev *evaluator) assign(s *ast.AssignStmt) {
	if call := ev.info.StrAppends[s]; call != nil {
		ev.expr(call, nil) // s += t on a string: s.push(t)
		return
	}
	if plain := ev.info.OpAssigns[s]; plain != nil {
		ev.assign(plain)
		return
	}
	if ix, ok := s.LHS.(*ast.IndexExpr); ok && s.Op == token.ASSIGN && len(ix.Index) == 1 {
		if mt := ev.typeOf(ix.X, nil); opaqueName(mt) == "Map" {
			ev.mapAssign(s, ix, mt)
			return
		}
	}
	dst := ev.place(s.LHS)
	if dst == nil {
		return
	}
	t := ev.typeOf(s.LHS, nil)
	if id, ok := s.LHS.(*ast.Ident); ok && t == nil {
		if v, ok := ev.info.Uses[id].(*types.Var); ok {
			t = ev.subst(v.Type)
		}
	}
	if s.Op == token.ASSIGN {
		v := ev.expr(s.RHS, t)
		if v != nil {
			ev.store(s, dst, v)
		}
		return
	}
	op := map[token.Kind]token.Kind{
		token.ADD_ASSIGN: token.ADD, token.SUB_ASSIGN: token.SUB, token.MUL_ASSIGN: token.MUL,
		token.QUO_ASSIGN: token.QUO, token.REM_ASSIGN: token.REM, token.SHL_ASSIGN: token.SHL,
		token.SHR_ASSIGN: token.SHR, token.AND_ASSIGN: token.AND, token.OR_ASSIGN: token.OR,
		token.XOR_ASSIGN: token.XOR,
	}[s.Op]
	if evalBool(t) && (op == token.AND || op == token.OR || op == token.XOR) {
		v := ev.expr(s.RHS, t)
		if v != nil {
			dst.Bits, _ = intKind{8, false}.arith(op, dst.Bits, v.Bits)
		}
		return
	}
	if bits, ok := floatKindOf(t); ok {
		v := ev.expr(s.RHS, t)
		if v == nil {
			return
		}
		r, ok := floatArith(op, dst.float(), v.float(), bits)
		if !ok {
			ev.fail(s, "the assignment %s on %s is not evaluated at build time yet", s.Op, t)
			return
		}
		dst.Bits = r.Bits
		return
	}
	if k, ok := wideKindOf(t); ok {
		ev.wideAssign(s, op, k, t, dst)
		return
	}
	k, ok := intKindOf(t)
	if !ok {
		ev.fail(s, "the assignment %s on %s is not evaluated at build time yet", s.Op, t)
		return
	}
	var r uint64
	var trap string
	if op == token.SHL || op == token.SHR {
		ct := ev.typeOf(s.RHS, types.Typ[types.Int])
		ck, ok := intKindOf(ct)
		if !ok {
			ev.fail(s, "a shift count of type %s", ct)
			return
		}
		c := ev.expr(s.RHS, ct)
		if c == nil {
			return
		}
		r, trap = k.shift(op, dst.Bits, c.Bits, ck.signed)
	} else {
		v := ev.expr(s.RHS, t)
		if v == nil {
			return
		}
		r, trap = k.arith(op, dst.Bits, v.Bits)
	}
	if trap != "" {
		ev.failAs(EvalTrap, s, "%s", trap)
		return
	}
	dst.Bits = r
}

// ifStmt runs an if, and gives the value of the branch taken when it
// is an expression.
func (ev *evaluator) ifStmt(s *ast.IfStmt, value bool) *Value {
	var taken bool
	if s.Let != nil {
		if s.Mut || ev.info.MatchArena[s.Cond] || ev.info.MatchMut[s.Cond] {
			return ev.fail(s, "this if let is not evaluated at build time yet")
		}
		v, t := ev.subject(s.Cond)
		if v == nil {
			return nil
		}
		taken = ev.match1(s.Let, v, t)
	} else {
		c := ev.expr(s.Cond, types.Typ[types.Bool])
		if c == nil {
			return nil
		}
		taken = c.Bits != 0
	}
	if ev.err != nil {
		return nil
	}
	if taken {
		if value {
			return ev.blockValue(s.Then)
		}
		ev.block(s.Then)
		return nil
	}
	switch e := s.Else.(type) {
	case nil:
		if value {
			return &Value{}
		}
	case *ast.Block:
		if value {
			return ev.blockValue(e)
		}
		ev.block(e)
	case *ast.IfStmt:
		return ev.ifStmt(e, value)
	default:
		return ev.fail(s, "an else the evaluator does not know")
	}
	return nil
}

func (ev *evaluator) while(s *ast.WhileStmt) {
	if s.Let != nil && (s.Mut || ev.info.MatchArena[s.Cond] || ev.info.MatchMut[s.Cond]) {
		ev.fail(s, "this while let is not evaluated at build time yet")
		return
	}
	for {
		if !ev.step(s) {
			return
		}
		var c *Value
		if s.Let != nil {
			v, t := ev.subject(s.Cond)
			if v == nil {
				return
			}
			c = boolValue(ev.match1(s.Let, v, t))
		} else {
			c = ev.expr(s.Cond, types.Typ[types.Bool])
		}
		if c == nil || ev.err != nil || c.Bits == 0 {
			return
		}
		ev.block(s.Body)
		if ev.loopDone(s.Label) {
			return
		}
	}
}

// bindWalked binds the element el, the i-th of an array or a list a
// loop walks, and, for enumerate's walk, its index before it.
func (ev *evaluator) bindWalked(s *ast.ForStmt, it *IterInfo, i int, el *Value) bool {
	if !it.Enumerated {
		return ev.bind(s.Pattern, el, nil, !it.Borrowed)
	}
	tp := s.Pattern.(*ast.TuplePat)
	return ev.bind(tp.Elems[0], &Value{Bits: uint64(i)}, nil, true) && ev.bind(tp.Elems[1], el, nil, !it.Borrowed)
}

func (ev *evaluator) forStmt(s *ast.ForStmt) {
	it := ev.info.Iters[s]
	if it == nil {
		ev.fail(s, "a loop the checker did not resolve")
		return
	}
	switch it.Kind {
	case IterRange:
		r, ok := s.Iter.(*ast.RangeExpr)
		et := ev.subst(it.Elem)
		k, kok := intKindOf(et)
		if !ok || !kok || r.Lo == nil || r.Hi == nil {
			ev.fail(s, "this range is not evaluated at build time yet")
			return
		}
		lo, hi := ev.expr(r.Lo, et), ev.expr(r.Hi, et)
		if lo == nil || hi == nil {
			return
		}
		for i := lo.Bits; ; i++ {
			c := cmpInt(i, k.signed, hi.Bits, k.signed)
			if c > 0 || (c == 0 && !r.Inclusive) {
				return
			}
			if !ev.step(s) || !ev.bind(s.Pattern, &Value{Bits: i}, nil, false) {
				return
			}
			ev.block(s.Body)
			if ev.loopDone(s.Label) || (c == 0 && r.Inclusive) {
				return
			}
		}
	case IterArray:
		if _, ok := types.Underlying(ev.typeOf(s.Iter, nil)).(*types.Array); !ok {
			ev.fail(s, "a loop over an array of an unknown type")
			return
		}
		a := ev.expr(s.Iter, nil)
		if a == nil {
			return
		}
		for i, el := range a.Elems {
			if !ev.step(s) || !ev.bindWalked(s, it, i, el) {
				return
			}
			ev.block(s.Body)
			if ev.loopDone(s.Label) {
				return
			}
		}
	case IterList:
		l := ev.expr(s.Iter, nil)
		if l == nil {
			return
		}
		items := append([]*Value(nil), l.Elems...)
		for i, el := range items {
			if !ev.step(s) || !ev.bindWalked(s, it, i, el) {
				return
			}
			ev.block(s.Body)
			if ev.loopDone(s.Label) {
				return
			}
		}
	case IterFields:
		ev.fieldsFor(s, it)
	case IterVariants:
		ev.variantsFor(s, it)
	case IterMap, IterSet:
		ev.fail(s, "iterating over a Map or a Set gives its entries in the order of the table, which depends on the hash key of the process (SPEC §8.2), so it is not evaluated at build time; keep the keys in a List, or a sorted array")
	default:
		ev.fail(s, "this loop is not evaluated at build time yet")
	}
}

func (ev *evaluator) match(x *ast.MatchExpr) *Value {
	if x.Type && !x.Param && !x.Mut {
		return ev.matchType(x)
	}
	if x.Type || x.Param || x.Mut || ev.info.MatchArena[x.Subject] || ev.info.MatchMut[x.Subject] {
		return ev.fail(x, "this match is not evaluated at build time yet")
	}
	v, t := ev.subject(x.Subject)
	if v == nil {
		return nil
	}
	for _, arm := range x.Arms {
		if !ev.match1(arm.Pattern, v, t) {
			if ev.err != nil {
				return nil
			}
			continue
		}
		if arm.Guard != nil {
			g := ev.expr(arm.Guard, types.Typ[types.Bool])
			if g == nil {
				return nil
			}
			if g.Bits == 0 {
				continue
			}
		}
		if b, ok := arm.Body.(*ast.BlockExpr); ok {
			return ev.blockValue(b.Block)
		}
		return ev.expr(arm.Body, ev.typeOf(x, nil))
	}
	return ev.fail(x, "no arm matches")
}

// subject evaluates what a match, an if let or a while let matches,
// and its type: through a handle to an enum, the enum behind it.
func (ev *evaluator) subject(e ast.Expr) (*Value, types.Type) {
	v := ev.expr(e, nil)
	t := ev.typeOf(e, nil)
	if v == nil || !ev.info.MatchDeref[e] {
		return v, t
	}
	r, ok := t.(*types.Ref)
	if !ok || v.Ref == nil {
		return ev.fail(e, "a match through a handle the evaluator does not hold"), nil
	}
	if ev.info.DerefCopies[e] {
		// A shared T of a value is matched on a copy of its object
		// (#608 step 12, part 3), which the arms' changes do not reach.
		return ev.copyOf(e, v.Ref), r.Elem
	}
	return v.Ref, r.Elem
}

// match1 matches v, of type t, against p, binding its names.
func (ev *evaluator) match1(p ast.Pattern, v *Value, t types.Type) bool {
	if ev.err != nil {
		return false
	}
	switch p := p.(type) {
	case *ast.WildcardPat:
		return true
	case *ast.BindPat:
		if vi := ev.info.Patterns[p]; vi != nil {
			return v.Tag == vi.Variant.Index
		}
		vr := ev.info.Defs[p]
		if vr == nil || vr.MutBind {
			ev.fail(p, "a binding the evaluator does not make")
			return false
		}
		ev.frame().vars[vr] = v
		return true
	case *ast.AtPat:
		return ev.match1(p.Pat, v, t) && ev.match1(p.Bind, v, t)
	case *ast.OrPat:
		for _, a := range p.Alts {
			if ev.match1(a, v, t) {
				return true
			}
			if ev.err != nil {
				return false
			}
		}
		return false
	case *ast.LitPat:
		c, ok := ev.litPat(p, t)
		if !ok {
			return false
		}
		k, _ := intKindOf(t)
		return cmpInt(c, k.signed, v.Bits, k.signed) == 0
	case *ast.RangePat:
		lo, ok1 := ev.litPat(p.Lo, t)
		hi, ok2 := ev.litPat(p.Hi, t)
		if !ok1 || !ok2 {
			return false
		}
		k, _ := intKindOf(t)
		if cmpInt(v.Bits, k.signed, lo, k.signed) < 0 {
			return false
		}
		c := cmpInt(v.Bits, k.signed, hi, k.signed)
		return c < 0 || (c == 0 && p.Inclusive)
	case *ast.TuplePat:
		tt, ok := types.Underlying(t).(*types.Tuple)
		if !ok || len(tt.Elems) != len(p.Elems) || len(v.Elems) != len(p.Elems) {
			ev.fail(p, "a tuple pattern of the wrong shape")
			return false
		}
		for i, el := range p.Elems {
			if !ev.match1(el, v.Elems[i], tt.Elems[i]) {
				return false
			}
		}
		return true
	case *ast.VariantPat:
		if use := ev.info.PatConsts[p]; use != nil {
			k, ok := intKindOf(t)
			if !ok && !evalBool(t) {
				ev.fail(p, "a pattern constant of type %s", t)
				return false
			}
			c := ev.expr(use, t)
			return c != nil && cmpInt(c.Bits, k.signed, v.Bits, k.signed) == 0
		}
		vi := ev.info.Patterns[p]
		if vi == nil {
			ev.fail(p, "an unresolved variant pattern")
			return false
		}
		if v.Tag != vi.Variant.Index {
			return false
		}
		en, ok := ev.subst(vi.Enum).(*types.Named)
		var fields []*types.Field
		if ok {
			if u, ok := en.Underlying().(*types.Enum); ok && vi.Variant.Index < len(u.Variants) {
				fields = u.Variants[vi.Variant.Index].Fields
			}
		}
		if len(p.Args) > len(fields) || len(p.Args) > len(v.Elems) {
			ev.fail(p, "a variant pattern of the wrong shape")
			return false
		}
		for i, a := range p.Args {
			if !ev.match1(a, v.Elems[i], ev.subst(fields[i].Type)) {
				return false
			}
		}
		return true
	case *ast.StructPat:
		st, ok := types.Underlying(ev.subst(t)).(*types.Struct)
		if !ok || len(v.Elems) != len(st.Fields) {
			ev.fail(p, "a struct pattern of the wrong shape")
			return false
		}
		for _, fp := range p.Fields {
			i := slices.IndexFunc(st.Fields, func(f *types.Field) bool { return f.Name == fp.Name })
			if i < 0 {
				ev.fail(p, "a struct pattern of the wrong shape")
				return false
			}
			if !ev.match1(fp.Pat, v.Elems[i], ev.subst(st.Fields[i].Type)) {
				return false
			}
		}
		return true
	}
	ev.fail(p, "this pattern is not evaluated at build time yet")
	return false
}

// litPat is the value of a literal pattern in the type t.
func (ev *evaluator) litPat(p *ast.LitPat, t types.Type) (uint64, bool) {
	var n *big.Int
	switch p.Lit.Kind {
	case token.INT:
		var ok bool
		if n, ok = new(big.Int).SetString(strings.ReplaceAll(p.Lit.Lit, "_", ""), 0); !ok {
			ev.fail(p, "a malformed literal")
			return 0, false
		}
	case token.RUNE:
		r := []rune(lexer.Unescape(p.Lit.Lit))
		if len(r) == 0 {
			ev.fail(p, "a malformed rune")
			return 0, false
		}
		n = big.NewInt(int64(r[0]))
	case token.TRUE, token.FALSE:
		if p.Lit.Kind == token.TRUE {
			return 1, true
		}
		return 0, true
	default:
		ev.fail(p, "a pattern of type %s is not evaluated at build time yet", t)
		return 0, false
	}
	if p.Neg {
		n.Neg(n)
	}
	k, ok := intKindOf(t)
	if !ok {
		ev.fail(p, "a pattern of type %s is not evaluated at build time yet", t)
		return 0, false
	}
	u, ok := k.fromBig(n)
	if !ok {
		// Out of the type's range: matches nothing.
		return 0, false
	}
	return u, true
}

func unparen(e ast.Expr) ast.Expr {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			return e
		}
		e = p.X
	}
}
