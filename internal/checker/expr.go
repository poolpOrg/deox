package checker

import (
	"bytes"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// ---------------------------------------------------------------------------
// Function state and operands

// funcState is the per-function checking context.
type funcState struct {
	outer *funcState
	fn    *types.Func
	sig   *types.Signature
	scope *types.Scope
	depth int // closure nesting depth; package level is 0
	// sliceResultSaid: a closure was told once that its result cannot
	// be a slice (checkReturnOwnership).
	sliceResultSaid bool
	// takeApart is set while a let takes a parameter apart whole, and
	// takenApart are the variables it bound (lendsPart).
	takeApart  bool
	takenApart map[*types.Var]bool

	moved        map[*types.Var]token.Pos
	deferMoved   map[*types.Var]token.Pos
	captures     map[*types.Var]token.Pos // outer variables used by this closure
	captureOrder []*types.Var
	varLoop      map[*types.Var]int // loop depth at declaration
	// lets are the lets of a name this function's body binds, for
	// Info.InPlace (settleInPlace).
	lets      []*ast.LetStmt
	loops     []*loopFrame // the loops around the current statement, innermost last
	loopDepth int
	labels    map[string]bool
	// cpuProven are the CPU's features the code being checked is
	// under an if cpu.X() for, closures within included (cpu.go).
	cpuProven  uint64
	unsafe     int
	terminated bool // control cannot continue past this point
	// inferResult lets the first return with a value fix the result type
	// of a closure whose signature did not state one.
	inferResult bool
	// resultHint is the result the closure is wanted to have while it is
	// being inferred, type parameters of the callee included: what it
	// says outright (the error of a Result[T, Fail]) settles what the
	// first return leaves open.
	resultHint types.Type
	// openReturns are the returns of a closure being inferred that said
	// only part of its result, a bare Err("no") with no T, and
	// openResult what they say together: the first return that says
	// the rest fixes the result, Err("no") then Ok(1.5) a
	// Result[f64, string], and the open ones are then checked against it.
	openReturns []*operand
	openResult  *types.Named
	// runOnce marks a spawned closure, which may move its captures.
	runOnce bool
	// borrows are the live borrow locals, innermost scope last;
	// borrowMarks records the length at each scope entry (SPEC §2.9,
	// exclusivity).
	borrows     []activeBorrow
	borrowMarks []int
	// sources are the places each borrow local of this function holds
	// (borrow.go); mutated are the outer variables a closure mutates,
	// and copyChanged those of them it changes in its own copy: not
	// through a shared handle, whose object every copy names (#2155).
	// varDerefs are the ref mut boxes each borrow local was read
	// through (xl.go).
	sources     map[*types.Var][]borrowPlace
	varDerefs   map[*types.Var][]xlDeref
	mutated     map[*types.Var]bool
	copyChanged map[*types.Var]bool
	// guardVars are the bindings of the arm whose guard is being
	// checked: borrows until the guard holds.
	guardVars map[*types.Var]bool
	inGuard   bool
	// The copies of values (#608 step 9c) that may be the last use of
	// their variable, which the backends then move: copies are the
	// candidates, lastUse the furthest use of each variable seen, and
	// pinned the variables an onexit or onerror reads, at an exit
	// after any of them. inDefer counts the deferred statements being
	// checked (valuecopy.go).
	copies  []*copySite
	lastUse map[*types.Var]int
	pinned  map[*types.Var]bool
	inDefer int
	// Where the function's value result lies (#608 step 11), read from
	// its returns: lies is the parameter every return so far gave a
	// part of, at the line of the first; liesNot is set by a return of
	// anything else, a value made here or a part of another parameter
	// (lies.go).
	lies     *types.Var
	liesLine int
	liesNot  bool
	// liesOther is a second parameter a return is a part of, and
	// liesLocal a value made here that one is: why a slice or a lent
	// result has no parameter to take (lies.go, part 7).
	liesOther *types.Var
	liesLocal *types.Var
}

func newFuncState(outer *funcState, sig *types.Signature, scope *types.Scope, fn *types.Func) *funcState {
	fs := &funcState{outer: outer, sig: sig, scope: scope, fn: fn,
		moved: map[*types.Var]token.Pos{}, deferMoved: map[*types.Var]token.Pos{},
		captures: map[*types.Var]token.Pos{}, varLoop: map[*types.Var]int{},
		labels: map[string]bool{}}
	if outer != nil {
		fs.depth = outer.depth + 1
		fs.unsafe = outer.unsafe
		fs.cpuProven = outer.cpuProven
	}
	return fs
}

type opMode int

const (
	invalid opMode = iota
	novalue
	value
	typexpr
	pkgname
	variant
	funcref
	builtinfn
	convfn // T.truncate or T.saturate, a conversion awaiting its argument
)

// operand is the result of checking an expression: a type plus the
// ownership facts the rest of the checker needs.
type operand struct {
	mode opMode
	typ  types.Type
	pos  token.Pos
	// sel is the selector a method value was read from, for the error
	// that says to call it.
	sel *ast.SelectorExpr
	// mmio is set on a register on the way to its read() or write(v)
	// (mmio.go).
	mmio *mmioRef

	// Ownership.
	borrowed bool       // the value is a borrow
	tempRef  bool       // borrowed from a temporary (dies at statement end)
	v        *types.Var // the variable this is, or is rooted at
	field    bool       // a field path under v (partial move is refused)
	place    bool       // addressable: a variable, field path, or element
	mutable  bool       // the place may be assigned through
	mutRef   bool       // produced by &x for a mut argument
	rawPtr   bool       // &x in unsafe code: usable as a raw pointer
	viaRef   bool       // reached through a ref handle

	// A mut field of an arena's value (docs/arenas.md), or a part of
	// one: arenaMut names the field, arenaWhole says this is all of it,
	// which is what an assignment may replace.
	arenaMut   string
	arenaWhole bool

	expr ast.Expr // the expression this operand came from

	// For where a value result lies (lies.go), what x or fallback's
	// fallback is: the places it borrows, or that it is a value it
	// makes. Read by nothing else: the result's ownership is x's.
	lieAlso []borrowPlace
	lieOwns bool

	// Non-value operands.
	mixed    bool   // a borrow from an if or match that also yields a value of its own
	boxed    bool   // a plain value boxed into an interface value that is kept: a value of its own
	conv     string // for convfn: "truncate" or "saturate"
	pkg      *pkg
	enum     *types.Named
	variant  *types.Variant
	fn       *types.Func
	binds    map[*types.TypeParam]types.Type // explicit instantiation
	sig      *types.Signature                // for funcref: the (possibly generic) signature
	static   *StaticRef                      // for funcref: T.name, a function an interface asks T to declare
	recv     *operand                        // bound method receiver
	method   *methodRef
	builtin  string
	untyped  bool
	isUnit   bool
	nilConst bool

	// For a match or an if that yields nothing: the arm that is why.
	noval *noValue

	// A bare variant a branch ends in, its enum still to come from
	// another branch (barevariant.go).
	pending []*pendingVariant

	// The place under v, for borrow tracking (borrow.go).
	path   []string        // the fields selected under v, while every step was a field
	closed bool            // the static path ended: an index, a call or a payload was reached
	srcs   []borrowPlace   // a borrow joined from several branches: every place it may borrow
	derefs []xlDeref       // the ref mut boxes the value was read through (xl.go)
	xlNode ast.Expr        // for a place: the selection through the innermost ref mut handle
	xlKey  string          // and that handle's place
	roots  [][]borrowPlace // for a tuple of borrows: the places each element borrows from
}

// noValue says why a match or an if has no value: the first arm or
// branch that yields none, what it is, and what the others yield.
type noValue struct {
	pos    token.Pos
	branch string     // "arm" or "branch"
	what   string     // "an assignment", "an empty block", ...
	others types.Type // what an arm with a value yields; nil when none does
	fix    string     // what to write instead, when there is more to say
}

// noValueOf describes the body of an arm or a branch that yields nothing.
func noValueOf(pos token.Pos, branch string, body ast.Expr) *noValue {
	nv := &noValue{pos: pos, branch: branch, what: "an expression without a value"}
	switch b := body.(type) {
	case *ast.CallExpr:
		nv.what = "a call that returns nothing"
	case *ast.MatchExpr:
		nv.what = "a match that yields no value"
	case *ast.IfExpr:
		nv.what = "an if that yields no value"
	case *ast.BlockExpr:
		n := len(b.Block.Stmts)
		if n == 0 {
			nv.what = "an empty block"
			break
		}
		ends := "a block that ends in "
		if b.Bare {
			ends = ""
		}
		switch last := b.Block.Stmts[n-1].(type) {
		case *ast.AssignStmt:
			nv.what = ends + "an assignment"
		case *ast.SendStmt:
			nv.what = ends + "a send"
		case *ast.ForStmt, *ast.WhileStmt, *ast.LoopStmt:
			// An arm's loop (#1466), or a block's last statement.
			nv.what = ends + "a loop, which is not an expression"
			whole := "match"
			if branch != "arm" {
				whole = "if"
			}
			nv.fix = "put the loop in a block that ends in the " + branch + "'s value, { for ...; v }, or use the " + whole + " as a statement"
		case *ast.ExprStmt:
			inner := noValueOf(pos, branch, last.X)
			nv.what = ends + inner.what
		default:
			nv.what = "a block that ends in a statement, not in a value"
		}
	}
	return nv
}

func (c *Checker) invalidOp(pos token.Pos) *operand {
	return &operand{mode: invalid, typ: types.Typ[types.Invalid], pos: pos}
}

func (op *operand) isUntyped() bool {
	b, ok := op.typ.(*types.Basic)
	return ok && b.IsUntyped()
}

// ---------------------------------------------------------------------------
// Ownership helpers

// consume uses op in a position that takes ownership: a let, an own
// argument, a struct field, a return, a send. Trivial values copy;
// borrowed values and fields cannot be moved.
func (c *Checker) consume(op *operand, what string) {
	if op.mode != value || op.typ == nil || types.IsTrivial(op.typ) {
		return
	}
	if types.IsCopiedWhereTaken(op.typ) && (op.borrowed || op.v != nil) && (!op.mixed || !isView(op.typ)) {
		// A value is copied where it is taken (valuecopy.go), and what
		// is taken is the copy, owned as a temporary is. So is the
		// value of an if or a match one branch of which borrows and
		// another makes: the copy is taken, and the statement drops
		// what the branch made.
		c.valueCopy(op, what)
		op.borrowed, op.tempRef, op.v, op.field, op.mixed = false, false, nil, false, false
		op.path, op.closed, op.srcs, op.roots = nil, false, nil, nil
		return
	}
	if op.borrowed {
		if op.v != nil && c.fn != nil && c.fn.guardVars[op.v] {
			c.errorf(op.pos, "cannot %s in a guard: the arm owns %s only once its guard holds, and until then it is a borrow; %s", what, op.v.Name(),
				copyOr(op.typ, fmt.Sprintf("call %s.copy(), or do this in the arm's body", op.v.Name()), fmt.Sprintf("%s: do this in the arm's body", cannotCopy(op.typ))))
			c.needsCopy(op.typ)
		} else if op.v != nil {
			c.errorf(op.pos, "cannot %s with a borrow of %s; %s", what, op.v.Name(),
				copyOr(op.typ, fmt.Sprintf("call %s.copy() to get an owned value, or pass ownership of %s with own", op.v.Name(), op.v.Name()),
					fmt.Sprintf("%s: pass ownership of %s with own, or borrow it where it is used", cannotCopy(op.typ), op.v.Name())))
			if !op.field {
				c.keeps(op.v)
			}
			c.needsCopy(op.typ)
		} else {
			c.errorf(op.pos, "cannot %s with a borrowed value; %s", what,
				copyOr(op.typ, "call .copy() to get an owned one", cannotCopy(op.typ)+": give its owner's value, moved, or borrow it where it is used"))
			c.needsCopy(op.typ)
		}
		return
	}
	if op.v != nil {
		if op.field {
			part := partOf(op.v.Type)
			instead := strings.Replace(takeApart(op.v), ", or take", ": take", 1)
			if instead == "" {
				instead = ": borrow it where it is used"
			}
			c.errorf(op.pos, "cannot move %s out of %s to %s; %s", withArticle(part), op.v.Name(), what,
				copyOr(op.typ, fmt.Sprintf("call .copy() on the %s%s", part, takeApart(op.v)), cannotCopy(op.typ)+instead))
			c.needsCopy(op.typ)
			return
		}
		if op.v.Pkg != nil {
			c.errorf(op.pos, "cannot move the package-level value %s; %s", op.v.Name(),
				copyOr(op.v.Type, fmt.Sprintf("call %s.copy()", op.v.Name()),
					fmt.Sprintf("%s: borrow %s where it is used, share it through a ref, or make it a local that one owner moves", cannotCopy(op.v.Type), op.v.Name())))
			return
		}
		c.markMoved(op.v, op.pos)
	}
}

// hasDestructor reports whether t is a type that declares a drop method.
func hasDestructor(t types.Type) bool {
	n, ok := t.(*types.Named)
	return ok && n.Method("drop") != nil
}

// partOf names what is selected inside a value of type t: an element
// of a tuple or a collection, a field of anything else.
func partOf(t types.Type) string {
	switch types.Underlying(t).(type) {
	case *types.Tuple, *types.Array, *types.Slice, *types.Opaque:
		return "element"
	}
	return "field"
}

// withArticle puts "a" or "an" before a noun.
func withArticle(noun string) string {
	if strings.ContainsRune("aeiou", rune(noun[0])) {
		return "an " + noun
	}
	return "a " + noun
}

// takeApart is the other way to get an owned part of the variable v,
// for the error that refuses to move one out: the pattern that takes a
// tuple or a struct apart, written for v's type. It is "" for a type
// no pattern takes apart.
func takeApart(v *types.Var) string {
	switch u := types.Underlying(v.Type).(type) {
	case *types.Tuple:
		names := make([]string, len(u.Elems))
		for i := range names {
			names[i] = string(rune('a' + i%26))
		}
		return fmt.Sprintf(", or take %s apart with let (%s) = %s", v.Name(), strings.Join(names, ", "), v.Name())
	case *types.Struct:
		name := "Name"
		if n, ok := v.Type.(*types.Named); ok && n.Obj != nil {
			if n.Method("drop") != nil {
				return "" // a type with a destructor is taken apart only by its package
			}
			name = n.Obj.Name()
		}
		return fmt.Sprintf(", or take %s apart with let %s{ field, ... } = %s", v.Name(), name, v.Name())
	}
	return ""
}

// yieldOwned moves an owned value out of the branch, the match arm or
// the block it is the value of. The value of `if c { a } else { b }` owns
// what it holds, so a variable named there is moved on that path, and a
// field of one cannot be: the variable is dropped whole when its scope
// ends, the field with it. What remains is a value with no place.
func (c *Checker) yieldOwned(op *operand) {
	if op != nil && op.mode == value && op.borrowed && (op.mixed || op.tempRef) && op.typ != nil && types.IsCopiedWhereTaken(op.typ) && !isView(op.typ) {
		// A value that borrows from something this branch made and
		// drops where it ends: a temporary it reads into (f()[0]), or
		// the result of an if or a match inside it one branch of which
		// borrows and another makes. The branch yields a copy, not a
		// borrow of what is about to be dropped.
		c.consume(op, "be the value of this branch")
		return
	}
	c.yieldVar(op)
}

// yieldVar is yieldOwned for a branch that yields a variable it owns.
func (c *Checker) yieldVar(op *operand) {
	if op == nil || op.mode != value || op.borrowed || op.v == nil || op.typ == nil || types.IsTrivial(op.typ) {
		return
	}
	c.consume(op, "be the value of this branch")
	op.v, op.field, op.place, op.mutable = nil, false, false, false
	op.path, op.closed, op.srcs = nil, false, nil
}

// ownedRoot reports whether a place rooted at v may be mutated through:
// v is a mut parameter, or a variable that owns its value. An element
// or a field reached from one is a borrow in name only.
func ownedRoot(v *types.Var) bool {
	if v == nil {
		return false
	}
	if v.IsParam {
		return v.Mode == ast.Mut || v.Mode == ast.Own
	}
	// A slice variable holds a borrow and is still a variable of its
	// own: it may be passed by & and written through.
	return !v.Borrowed || isView(v.Type)
}

// capture records that the current closure uses an outer variable.
func (c *Checker) capture(v *types.Var, pos token.Pos) {
	if _, ok := c.fn.captures[v]; !ok {
		c.fn.captureOrder = append(c.fn.captureOrder, v)
	}
	c.fn.captures[v] = pos
}

func (c *Checker) markMoved(v *types.Var, pos token.Pos) {
	if v.Mode == ast.Borrow && v.IsParam {
		c.errorf(pos, "%s is a borrowed parameter and cannot be moved; %s", v.Name(),
			copyOr(v.Type, fmt.Sprintf("declare it 'own %s' to take ownership, or call %s.copy()", v.Name(), v.Name()),
				fmt.Sprintf("declare it 'own %s' to take ownership (%s)", v.Name(), cannotCopy(v.Type))))
		c.keeps(v)
		c.needsCopy(v.Type)
		return
	}
	if v.MutBind {
		c.errorf(pos, "%s names a part of the subject of a match mut and cannot be moved out of it; assign it a new value, exchange it with replace(&%s, ...), or match own to take the parts", v.Name(), v.Name())
		return
	}
	if v.Mode == ast.Mut && v.IsParam {
		c.errorf(pos, "%s is a mut parameter and cannot be moved out of; assign a new value to it instead", v.Name())
		return
	}
	if !c.checkMutable(v, "move", pos) {
		return
	}
	if v.Depth < c.fn.depth && c.fn.depth > 0 {
		// Moving a captured variable: only a spawned closure runs once and
		// may consume what it captured. Any other closure may be called
		// again, so its captures are borrows.
		c.capture(v, pos)
		if !c.fn.runOnce {
			c.errorf(pos, "cannot move %s out of a closure that may be called again; %s", v.Name(), c.secondUse(v, "here"))
			c.needsCopy(v.Type)
			return
		}
	}
	c.fn.moved[v] = pos
	if v.IsParam {
		c.info.MovedParams[v] = true
	}
}

// copyOr is the fix a message offers: copy when t can be copied, and
// what to do instead when it cannot (a type with a drop, a handle that
// is made only by asking, a type parameter not bound copyable), where
// telling the reader to call .copy() would send them to a second error.
func copyOr(t types.Type, copy, instead string) string {
	if t == nil || types.IsCopyable(t) {
		return copy
	}
	return instead
}

// cannotCopy names why t cannot be copied, for an instead of copyOr.
func cannotCopy(t types.Type) string {
	if tp, ok := t.(*types.TypeParam); ok {
		return fmt.Sprintf("%s is not known to be copyable (bound it [%s: copyable] to copy it)", tp, tp)
	}
	return fmt.Sprintf("%s cannot be copied", t)
}

// freshOf is the method fresh of t, when t is a type that cannot be
// copied and says how to make another of itself instead: fresh() by
// borrow, with no parameter, giving a t, as hmac.Mac's gives another
// Mac with the same key and nothing written. nil otherwise. fresh's
// receiver mode is read once its body has said it (ensureModes): a
// fresh that consumes its receiver without writing own is declared
// later in the file than the use being checked, as often as not.
func (c *Checker) freshOf(t types.Type) *types.Func {
	n, ok := t.(*types.Named)
	if !ok || types.IsCopyable(t) {
		return nil
	}
	f := n.Method("fresh")
	if f == nil || f.Sig == nil || f.Sig.Recv == nil {
		return nil
	}
	c.ensureModes(f)
	if f.Sig.Recv.Mode != ast.Borrow || len(f.Sig.Params) != 0 || f.Sig.ResultBorrow || f.Sig.ResultMut {
		return nil
	}
	r, ok := f.Sig.Result.(*types.Named)
	if !ok || r.Origin() != n.Origin() {
		return nil
	}
	return f
}

// secondUse says how to use v where it was moved (at, as "at line 3" or
// "here") and still have it afterwards, by what its type allows: a
// copy for a copyable type, which for a ref is another handle to the
// same object; a borrow or another order of things for a type that
// cannot be copied, where telling the reader to call .copy() would
// send them to a second error.
func (c *Checker) secondUse(v *types.Var, at string) string {
	name, t := v.Name(), v.Type
	if _, ok := t.(*types.Ref); ok {
		return fmt.Sprintf("call %s.copy() %s to pass a second handle: copying a ref copies the handle, and both name the same object", name, at)
	}
	if t == nil || types.IsCopyable(t) {
		return fmt.Sprintf("call %s.copy() %s if both uses are needed", name, at)
	}
	why := fmt.Sprintf("%s cannot be copied", t)
	if tp, ok := t.(*types.TypeParam); ok {
		why = fmt.Sprintf("%s is not known to be copyable (bound it [%s: copyable] to copy it)", tp, tp)
	}
	s := fmt.Sprintf("%s, so %s can be used once: borrow it %s instead, or restructure so that the move is its last use", why, name, at)
	if c.freshOf(t) != nil {
		// A keyed type says how to have another (#1399 follow-up):
		// each use takes one of its own.
		s += fmt.Sprintf(", or pass %s.fresh() %s, another %s made from %s, which keeps %s", name, at, t, name, name)
	}
	if n, ok := t.(*types.Named); ok && n.Obj != nil && n.Method("drop") == nil {
		if _, isStruct := n.Underlying().(*types.Struct); isStruct {
			s += fmt.Sprintf(", or take it apart with let %s{ ... } = %s and move the fields", n.Obj.Name(), name)
		}
	}
	return s
}

// checkNotMoved reports a use after move.
func (c *Checker) checkNotMoved(v *types.Var, pos token.Pos) {
	c.noteValueUse(v, pos)
	if mp, ok := c.fn.moved[v]; ok {
		moved, advice := c.movedText(v, mp)
		c.errorf(pos, "%s was %s and cannot be used again; %s", v.Name(), moved, advice)
		c.needsCopy(v.Type)
		return
	}
	if mp, ok := c.fn.deferMoved[v]; ok {
		_ = mp
	}
}

// ---------------------------------------------------------------------------
// Assignability

// assignTo checks that op can be used where a value of type want is
// expected and returns the resulting type. A nil want accepts anything and
// defaults untyped constants.
func (c *Checker) assignTo(op *operand, want types.Type, what string, pos token.Pos) types.Type {
	if op.mode == invalid || want == types.Typ[types.Invalid] {
		// An invalid type was reported where it was written.
		return types.Typ[types.Invalid]
	}
	if op.mode == funcref && want != nil {
		// A C function pointer type, or a named type over one.
		if ws, ok := types.Underlying(want).(*types.Signature); ok && ws.Extern != "" {
			if c.cFunctionPointer(op, ws) {
				c.info.FuncRefs[op.expr] = op.fn
				c.recordType(op, want)
				op.mode = value
				if ws.Effects != 0 {
					// Held to the type's effects once the package's
					// are known (fneffects.go).
					c.fnPtrConvs = append(c.fnPtrConvs, fnPtrConv{file: c.file, at: op.pos, fn: op.fn, to: want, effects: Effect(ws.Effects)})
				}
				return want
			}
			return types.Typ[types.Invalid]
		}
	}
	if op.mode == funcref && c.funcValue(op, want) {
		if op.mode == invalid {
			return types.Typ[types.Invalid]
		}
		return op.typ
	}
	if ws, ok := want.(*types.Signature); ok && ws.Plain {
		// A type parameter bound to a plain fn type: only a value
		// without an environment may stand in for it.
		if os, ok := op.typ.(*types.Signature); ok && !os.Plain && os.Extern == "" {
			c.errorf(pos, "a closure with captures cannot be given in %s: a function value that crosses tasks or is copied must be a named function or a closure without captures", what)
			return types.Typ[types.Invalid]
		}
	}
	if ws, ok := want.(*types.Signature); ok && ws.Shares && !ws.Plain {
		// A variable or type parameter whose closure's environment may
		// cross tasks: only such a value may stand in for it (#2222).
		if os, ok := op.typ.(*types.Signature); ok && !os.Plain && !os.Shares && os.Extern == "" {
			c.errorf(pos, "this closure cannot be given in %s: what it is given for crosses tasks, and a closure crosses only when everything it captures is shareable and it changes none of it (SPEC §6.3)", what)
			return types.Typ[types.Invalid]
		}
	}
	if _, isSig := want.(*types.Signature); !isSig && want != nil && op.typ != nil && types.Identical(op.typ, want) && !types.FnFlagsCover(want, c.flagsOf(op)) {
		// A closure with captures inside the value, an Option's or a
		// tuple's, where the wanted type says it has none (#2249), or
		// one that may not cross where it says it may (#2222).
		c.errorf(pos, "this %s cannot be given in %s: a function value in it has captures, where %s holds only one with none, which is copied as it is (SPEC §2.9), or may not cross tasks where it holds one that may (SPEC §6.3)", op.typ, what, want)
		return types.Typ[types.Invalid]
	}
	if op.mode != value {
		c.describeNonValue(op, what)
		return types.Typ[types.Invalid]
	}
	if ws, ok := want.(*types.Signature); ok {
		// A function value that lends what the wanted type keeps.
		if os, ok := op.typ.(*types.Signature); ok && lendsFor(ws, os) && c.adaptFn(op, ws) {
			return op.typ
		}
	}
	if want == nil {
		if b, ok := op.typ.(*types.Basic); ok && b.IsUntyped() {
			if b.Kind == types.UntypedNil {
				c.errorf(pos, "nil has no type here; it is only a raw pointer value in unsafe code")
				return types.Typ[types.Invalid]
			}
			d := types.Default(b)
			c.recordType(op, d)
			return d
		}
		return op.typ
	}
	if c.assignable(op, want) {
		if op.isUntyped() {
			c.recordType(op, want)
		}
		if op.expr != nil && boxesInto(op.typ, want) {
			c.info.IfaceBoxes[op.expr] = want.(*types.Named)
		}
		return want
	}
	if literalAdapts(op, want) {
		return want
	}
	if c.secretOutOf(op, want, what, pos) {
		return want
	}
	hint, handled := c.literalHint(op, want)
	if handled {
		if hint == "" {
			n := want.(*types.Named)
			fn := n.Origin().AssocFunc("from_literal")
			c.literalOf(op, n, fn, c.literalShape(fn.Sig.Params[0].Type))
		} else {
			c.errorf(pos, "%s", hint)
		}
		return want
	}
	if hint == "" && !op.isUntyped() {
		if sh := scaleHint(want, op.typ); sh != "" {
			// f64[km] where f64[m] is wanted (docs/units.md).
			hint = ": " + sh
		} else if uh := unitOnlyHint(op, want); uh != "" {
			// f64[m] for a C parameter that has none, or the reverse.
			hint = "; " + uh
		} else {
			hint = floatHint(op, want)
		}
	}
	if n, ok := want.(*types.Named); ok && hint == "" && op.typ != nil {
		if _, isIface := n.Underlying().(*types.Interface); isIface {
			// A method that lends cannot stand for one that gives
			// (lies.go, part 5): say which.
			if why, ok := c.implements(op.typ, n); !ok && strings.Contains(why, "lends its result") {
				hint = ": " + why
			}
		}
	}
	if tp, ok := want.(*types.TypeParam); ok && hint == "" && types.IsNumeric(tp) && op.isUntyped() && op.typ.(*types.Basic).Kind == types.UntypedFloat {
		hint = fmt.Sprintf(": %s may be an integer type, which a fraction does not fit; bound it by floating, [%s: floating]", tp.Name, tp.Name)
	}
	c.errorf(pos, "cannot use %s as %s in %s%s%s%s", c.describe(op), want, what, c.sliceHint(op, want), staticsHint(want), hint)
	c.needsLiteral(op, want)
	return want
}

// staticsHint says why nothing is boxed into an interface with functions
// on Self.
func staticsHint(want types.Type) string {
	if n, ok := want.(*types.Named); ok {
		if it, ok := n.Underlying().(*types.Interface); ok && len(it.Statics) > 0 {
			return fmt.Sprintf("; %s asks for fn Self.%s, which is called on a type, so it bounds a type parameter, [T: %s], and is not the type of a value", n, it.Statics[0].Name, n)
		}
	}
	return ""
}

// cFunctionPointer checks that a referenced function can be handed to C
// as a pointer of type want: a top-level, non-generic function whose
// parameters are borrowed scalars of C's representation and whose result
// is such a scalar or nothing, with the signature want spells.
func (c *Checker) cFunctionPointer(op *operand, want *types.Signature) bool {
	f := op.fn
	if f == nil || op.recv != nil || f.Recv != nil || f.Sig.Recv != nil {
		c.errorf(op.pos, "only a top-level function can be passed to C as a function pointer")
		return false
	}
	if len(f.Sig.TypeParams) > 0 {
		c.errorf(op.pos, "%s is generic and cannot be passed to C; instantiate it in a wrapper function", f.Name())
		return false
	}
	if f.Extern != "" {
		// A C function handed back to C: fine as long as the types agree.
	}
	if len(f.Sig.Params) != len(want.Params) {
		c.errorf(op.pos, "%s takes %d parameter(s), the C function pointer type takes %d", f.Name(), len(f.Sig.Params), len(want.Params))
		return false
	}
	if f.Sig.Variadic != want.Variadic {
		c.errorf(op.pos, "%s and the C function pointer type disagree on being variadic", f.Name())
		return false
	}
	for i, p := range f.Sig.Params {
		if !types.Identical(p.Type, want.Params[i].Type) || !types.IsTrivial(p.Type) {
			c.errorf(op.pos, "parameter %s of %s has type %s, the C function pointer wants %s with C's representation", p.Name, f.Name(), p.Type, want.Params[i].Type)
			return false
		}
		if p.Mode != ast.Borrow && p.Mode != ast.Own {
			c.errorf(op.pos, "parameter %s of %s is mut; C passes by value", p.Name, f.Name())
			return false
		}
	}
	switch {
	case f.Sig.Result == nil && want.Result == nil:
	case f.Sig.Result == nil || want.Result == nil:
		c.errorf(op.pos, "%s returns %s, the C function pointer type returns %s", f.Name(), resultString(f.Sig.Result), resultString(want.Result))
		return false
	case !types.Identical(f.Sig.Result, want.Result) || !types.IsTrivial(f.Sig.Result) || f.Sig.ResultBorrow:
		c.errorf(op.pos, "%s returns %s, the C function pointer type returns %s with C's representation", f.Name(), f.Sig.Result, want.Result)
		return false
	}
	return true
}

func (c *Checker) describe(op *operand) string {
	if b, ok := op.typ.(*types.Basic); ok && b.IsUntyped() {
		return b.String() + " constant"
	}
	return "a value of type " + op.typ.String()
}

func (c *Checker) describeNonValue(op *operand, what string) {
	switch op.mode {
	case novalue:
		if nv := op.noval; nv != nil {
			rest := "no " + nv.branch + " yields one"
			if nv.others != nil {
				rest = fmt.Sprintf("the others yield %s", nv.others)
			}
			fix := ""
			if nv.fix != "" {
				fix = "; " + nv.fix
			}
			c.errorf(nv.pos, "this %s yields no value: it is %s, and %s; used as a value in %s, every %s must yield one%s", nv.branch, nv.what, rest, what, nv.branch, fix)
			return
		}
		c.errorf(op.pos, "this call returns nothing and cannot be used as a value in %s", what)
	case typexpr:
		c.errorf(op.pos, "%s is a type, not a value", op.typ)
	case pkgname:
		c.errorf(op.pos, "%s is a package, not a value", op.pkg.Name)
	case variant:
		c.errorf(op.pos, "%s.%s needs arguments to construct a value: %s.%s(...)", op.enum, op.variant.Name, op.enum, op.variant.Name)
	case funcref:
		if op.method != nil || op.recv != nil {
			if op.sig != nil && len(op.sig.Params) == 0 {
				// xs.len where xs.len() was meant.
				call := op.fn.Name() + "()"
				var fix *token.Fix
				if op.sel != nil {
					call = exprText(op.sel.X, "x") + "." + call
					// The name's end, found in the source from where the
					// selector is said to be.
					if src := c.srcs[c.file]; src != nil && op.sel.At.Offset < len(src) {
						if i := bytes.Index(src[op.sel.At.Offset:], []byte(op.sel.Sel)); i >= 0 && i <= 2 {
							end := op.sel.At.Offset + i + len(op.sel.Sel)
							fix = c.edit("Call "+op.fn.Name(), end, end, "()")
						}
					}
				}
				c.fixf(op.pos, fix, "%s is a method: call it, %s", op.fn.Name(), call)
				return
			}
			c.errorf(op.pos, "%s is a method: call it with its arguments, or wrap it in a closure to pass it", op.fn.Name())
			return
		}
		if op.static != nil {
			c.errorf(op.pos, "%s.%s is a function; call it", op.static.Of, op.static.Name)
			return
		}
		if c.checkPointerValue(op.fn, op.pos, c.opQualifier(op)) {
			// One of ffi's pointer builtins, where a named fn type is
			// wanted: refused as a value, as it is everywhere (#2331).
			return
		}
		c.errorf(op.pos, "%s is a function; call it, or declare the parameter with a fn type to pass it", op.fn.Name())
	case builtinfn:
		c.errorf(op.pos, "%s is a method; call it", op.builtin)
	case convfn:
		c.errorf(op.pos, "%s.%s is a conversion; call it", op.typ, op.conv)
	}
}

// opQualifier is the name op's reference is written with, X of X.name,
// for ffi's messages (ffiQualifier): from the selector when op has it,
// else from the source where op is, X. before the function's name.
func (c *Checker) opQualifier(op *operand) string {
	if op.sel != nil {
		return ffiQualifier(op.sel)
	}
	src := c.srcs[c.file]
	if op.fn == nil || src == nil || op.pos.Offset >= len(src) {
		return "ffi"
	}
	name := op.fn.Name()
	ident := func(b byte) bool {
		return b == '_' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b >= 0x80
	}
	// The operand is at X of X.name, at the dot, or at name itself,
	// with X before it.
	at := op.pos.Offset
	if src[at] == '.' {
		at++
	}
	j := at
	for j < len(src) && ident(src[j]) {
		j++
	}
	if j > at && j < len(src) && src[j] == '.' && bytes.HasPrefix(src[j+1:], []byte(name)) {
		return string(src[at:j])
	}
	if !bytes.HasPrefix(src[at:], []byte(name)) || at == 0 || src[at-1] != '.' {
		return "ffi"
	}
	j = at - 1
	for j > 0 && ident(src[j-1]) {
		j--
	}
	if j == at-1 {
		return "ffi"
	}
	return string(src[j : at-1])
}

// letNameFor is a name for a let of the function name in a message:
// its first letter, past any leading underscores, which alone would bind
// nothing (_hidden gives h), or f where there is none.
func letNameFor(name string) string {
	for _, r := range name {
		if r == '_' {
			continue
		}
		if unicode.IsLetter(r) {
			return string(r)
		}
		break
	}
	return "f"
}

// funcValue turns a reference to a named function into a value of its
// fn type where one is wanted, or where nothing in particular is: a let
// without a type, an argument whose parameter type is still being
// inferred. The backends wrap the function as a closure with an empty
// environment. It reports whether it applied (a method, a C function
// pointer target or an unrelated wanted type leave the operand alone),
// and leaves op invalid with an error when the function cannot be one.
func (c *Checker) funcValue(op *operand, want types.Type) bool {
	if op.recv != nil || op.method != nil || op.fn == nil {
		return false
	}
	ws, isSig := want.(*types.Signature)
	if want != nil && (!isSig || ws.Extern != "") {
		return false
	}
	c.lendRead(op.fn)
	c.checkPointerValue(op.fn, op.pos, c.opQualifier(op))
	switch {
	case op.fn.LiesLent:
		c.errorf(op.pos, "%s lends its result, a part of %s, which no function value can: what holds the value would read it as its own; call %s where its result is used, or wrap the call in a closure that uses it", op.fn.Name(), op.fn.Sig.From, op.fn.Name())
	case arenaParams(op.fn.Sig) > 1:
		c.errorf(op.pos, "%s takes what one arena made in two or more parameters, which each call is checked to give it; it cannot be a function value. Wrap the call in a closure", op.fn.Name())
	case len(op.fn.Sig.TypeParams) > 0:
		c.errorf(op.pos, "%s is generic; wrap it in a closure to pass it", op.fn.Name())
	case c.cpuValue(op.fn, op.pos):
	case MemOp(op.fn) != "":
		c.errorf(op.pos, "%s is compiled at each call, with the order written there, and is not a value: call it where it is needed", MemOp(op.fn))
	case op.fn.Extern != "":
		// Where nothing gives a type, a let's or an inferred argument's:
		// the value's type is to be written (#2331).
		t := op.sig.String()
		if !strings.HasPrefix(t, "extern") {
			t = `extern "c" ` + t
		}
		c.errorf(op.pos, "%s is a C function: what takes it as a value says so in its type, as in let %s: %s = %s, or a parameter of that type", op.fn.Name(), letNameFor(op.fn.Name()), t, op.fn.Name())
	case op.fn.LiesInferred:
		// A function whose result lies by its body is, as a value, the
		// closure that calls it and returns the result as its own (#608
		// step 11, part 2b-ii): what holds the value reads the
		// signature without the borrow, which is all a caller saw when
		// the result was owned.
		owned := types.OwnedResult(op.sig)
		target := owned
		if want != nil {
			target = ws
		}
		if want != nil && !types.Identical(owned, ws) && !lendsFor(ws, owned) {
			c.errorf(op.pos, "%s has type %s, not %s%s", op.fn.Name(), owned, ws, keepsWhereLent(ws, owned))
			break
		}
		if c.adaptFn(op, target) {
			return true
		}
		c.errorf(op.pos, "%s returns a part of its argument by its body, and no closure could stand for it here; wrap it in one, fn(...) => %s(...)", op.fn.Name(), op.fn.Name())
	case want != nil && lendsFor(ws, op.sig) && c.adaptFn(op, ws):
		return true
	case want != nil && !types.Identical(op.sig, ws):
		c.errorf(op.pos, "%s has type %s, not %s%s", op.fn.Name(), op.sig, ws, keepsWhereLent(ws, op.sig))
	default:
		t := op.sig
		if want != nil {
			t = ws
		}
		c.info.FuncRefs[op.expr] = op.fn
		c.recordType(op, t.AsPlain())
		op.mode = value
		return true
	}
	op.mode = invalid
	return true
}

// boxes reports whether a value of type from used as want is boxed into
// an interface value.
func boxes(from, want types.Type) bool {
	wn, ok := want.(*types.Named)
	if !ok || from == nil {
		return false
	}
	if _, isIface := wn.Underlying().(*types.Interface); !isIface {
		return false
	}
	if fn, ok := from.(*types.Named); ok && fn.Origin() == wn.Origin() {
		return false
	}
	if b, ok := from.(*types.Basic); ok && (b.Kind == types.Never || b.Kind == types.Invalid) {
		return false
	}
	return true
}

// keepBoxed checks a plain value that becomes an interface value where
// the interface value is kept, a let, the value of a branch, a result:
// the box owns the value (SPEC §3.1), so a borrowed one cannot go in,
// and what comes out is owned whatever the value was read from. Only an
// argument of a borrowed parameter lends instead, for the call. It
// reports whether there was an error.
func (c *Checker) keepBoxed(op *operand, want types.Type, what string) bool {
	if op.mode != value || !boxes(op.typ, want) {
		return false
	}
	if !op.borrowed {
		op.boxed = true
		return false
	}
	if types.IsCopiedWhereTaken(op.typ) && !types.IsTrivial(op.typ) && !isView(op.typ) && !op.mixed {
		// A value is copied where it is taken (SPEC §2.1): the box
		// owns the copy, and what it was read from stays.
		c.consume(op, "be "+what+", kept as "+withArticle(want.String()))
		op.boxed = true
		return false
	}
	if !types.IsTrivial(op.typ) {
		c.errorf(op.pos, "cannot use a borrowed %s as %s: a %s kept there owns its value, and this one is only borrowed; call .copy() on it, or pass it where a function borrows a %s, which lends it for the call", op.typ, what, want, want)
		if !op.field {
			// A parameter boxed into an interface value that is kept is
			// kept (SPEC §2.9).
			c.keeps(op.v)
		}
		c.needsCopy(op.typ)
		return true
	}
	// A copy of a scalar, owned like any other.
	op.boxed = true
	op.borrowed = false
	op.v, op.field, op.place, op.mutable = nil, false, false, false
	op.path, op.closed, op.srcs = nil, false, nil
	return false
}

// boxesInto reports whether a value of type from used as want is boxed
// into an interface value, as the backends' coerce does.
func boxesInto(from, want types.Type) bool {
	wn, ok := want.(*types.Named)
	if !ok {
		return false
	}
	if _, isIface := wn.Underlying().(*types.Interface); !isIface {
		return false
	}
	if fn, ok := from.(*types.Named); ok && fn.Origin() == wn.Origin() {
		return false
	}
	if b, ok := from.(*types.Basic); ok && b.Kind == types.Never {
		return false
	}
	return true
}

// assignable reports whether op may be used as type want, converting
// untyped constants and boxing into interfaces.
func (c *Checker) assignable(op *operand, want types.Type) bool {
	if b, ok := op.typ.(*types.Basic); ok {
		if b.Kind == types.Never {
			return true
		}
		if b.IsUntyped() {
			if types.IsSecret(want) {
				return c.secretConstFits(op, want)
			}
			if tp, ok := want.(*types.TypeParam); ok {
				if tp.Narrow != nil {
					// In an arm of match type T, T is the type the arm
					// names, and the constant is given as that type.
					return types.Representable(b, tp.Narrow)
				}
				return constGivenParam(b, tp)
			}
			return types.Representable(b, want)
		}
	}
	if types.Identical(op.typ, want) {
		// Not a closure with captures where a type says it has none
		// (#2249), or one that may not cross tasks where it says it may
		// (#2222): a join takes the type that covers the other.
		return types.FnFlagsCover(want, c.flagsOf(op))
	}
	// A public value is taken as secret where a secret is wanted: going
	// up loses nothing (docs/secrets.md).
	if elem := types.SecretElem(want); elem != nil && types.Identical(op.typ, elem) {
		return true
	}
	// So is a vector of them: Simd[u32, 4] where a Simd[Secret[u32], 4]
	// is wanted.
	if types.SecretLanes(want) && types.Identical(op.typ, types.PublicLanes(want)) {
		return true
	}
	// So is an array of them, which is copied: [32]u8 where a
	// [32]Secret[u8] is wanted. Not a slice, which views memory that
	// stays public.
	if wa, ok := want.(*types.Array); ok {
		if oa, ok := op.typ.(*types.Array); ok && wa.LenParam == nil && oa.LenParam == nil && wa.Len == oa.Len {
			if elem := types.SecretElem(wa.Elem); elem != nil && types.Identical(oa.Elem, elem) {
				return true
			}
		}
	}
	// A mutable raw pointer may be used where an immutable one is wanted.
	if wp, ok := want.(*types.Ptr); ok {
		if op.rawPtr && types.Identical(wp.Elem, op.typ) && (!wp.Mut || op.mutable) {
			return true
		}
		if ap, ok := op.typ.(*types.Ptr); ok && ap.Mut && !wp.Mut && types.Identical(ap.Elem, wp.Elem) {
			return true
		}
	}
	// Boxing into an interface: not one with functions on Self, which
	// a value cannot carry.
	if wn, ok := want.(*types.Named); ok {
		if it, isIface := wn.Underlying().(*types.Interface); isIface && len(it.Statics) == 0 {
			if _, ok := c.implements(op.typ, wn); ok {
				if _, isIf := types.IsInterface(op.typ); op.expr != nil && !isIf {
					if _, tp := op.typ.(*types.TypeParam); !tp {
						c.info.Boxes[op.expr] = wn
						c.recordBoxInstances(op.typ, it, op.expr.Pos())
					}
				}
				return true
			}
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Expressions

// expr checks e with an optional expected type.
func (c *Checker) expr(e ast.Expr, want types.Type) *operand {
	if op, ok := c.prechecked[e]; ok {
		delete(c.prechecked, e)
		return op
	}
	if lit := c.info.Literals[e]; lit != nil {
		// Checked again, as an operator's operand is in the call it
		// becomes: the type it took through its from_literal.
		return &operand{mode: value, typ: lit.Type, pos: e.Pos(), expr: e}
	}
	op := c.expr0(e, want)
	if op.pos.Line == 0 {
		op.pos = e.Pos()
	}
	op.expr = e
	if op.mode == value && op.typ != nil {
		c.info.Types[e] = op.typ
		if op.borrowed {
			c.info.Borrowed[e] = true
			c.info.Lent[e] = LentYes
			if op.mixed {
				c.info.Lent[e] = LentMaybe
			}
		}
	} else if op.mode == novalue {
		c.info.Types[e] = types.Unit
	}
	return op
}

// recordType overrides the recorded type of op's expression, after an
// untyped constant took its type from context.
func (c *Checker) recordType(op *operand, t types.Type) {
	if op.expr != nil && t != nil {
		if op.isUntyped() {
			c.checkConstant(op.expr, t)
			if tp, ok := t.(*types.TypeParam); ok && tp.Narrow != nil {
				// An arm of match type T: checked as its own type.
				c.checkConstant(op.expr, tp.Narrow)
			} else if ok && op.typ.(*types.Basic).Kind == types.UntypedInt {
				c.recordConstParam(op.expr, tp)
			}
		}
		c.info.Types[op.expr] = t
		op.typ = t
	}
}

// valueExpr checks e and requires a value.
func (c *Checker) valueExpr(e ast.Expr, want types.Type, what string) *operand {
	op := c.expr(e, want)
	if op.mode == invalid {
		return op
	}
	if op.mode == funcref {
		// A function name becomes a value where a C function pointer is
		// wanted; assignTo does the conversion.
		if ws, ok := types.Underlying(want).(*types.Signature); ok && ws.Extern != "" {
			return op
		}
		if c.funcValue(op, want) {
			if op.mode == invalid {
				return c.invalidOp(e.Pos())
			}
			return op
		}
	}
	if op.mode != value {
		c.describeNonValue(op, what)
		return c.invalidOp(e.Pos())
	}
	return op
}

func (c *Checker) expr0(e ast.Expr, want types.Type) *operand {
	// A call under a prefix or postfix operator: rewritten from T(x) to
	// x as T, it needs parentheses, -(x as T) and (x as T).f.
	switch x := e.(type) {
	case *ast.UnaryExpr:
		c.markTight(x.X)
	case *ast.RefExpr:
		c.markTight(x.X)
	case *ast.SelectorExpr:
		c.markTight(x.X)
	case *ast.IndexExpr:
		c.markTight(x.X)
	case *ast.TryExpr:
		c.markTight(x.X)
	case *ast.CallExpr:
		if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
			c.markTight(sel.X)
		}
	}
	switch e := e.(type) {
	case *ast.Ident:
		return c.ident(e, want)
	case *ast.BasicLit:
		return c.basicLit(e)
	case *ast.FString:
		return c.fstring(e)
	case *ast.CmdLit:
		return c.cmdLit(e, want)
	case *ast.CollectionLit:
		return c.collectionLit(e, want)
	case *ast.ParenExpr:
		return c.expr(e.X, want)
	case *ast.UnaryExpr:
		return c.unary(e, want)
	case *ast.BinaryExpr:
		return c.binary(e, want)
	case *ast.RangeExpr:
		return c.rangeExpr(e)
	case *ast.SelectorExpr:
		return c.selector(e)
	case *ast.IndexExpr:
		return c.index(e, want)
	case *ast.CallExpr:
		return c.call(e, want)
	case *ast.StructLit:
		return c.structLit(e, want)
	case *ast.TupleLit:
		return c.tupleLit(e, want)
	case *ast.ArrayLit:
		return c.arrayLit(e, want)
	case *ast.FuncLit:
		return c.funcLit(e, want)
	case *ast.IfExpr:
		return c.ifExpr(e, want)
	case *ast.MatchExpr:
		return c.matchExpr(e, want)
	case *ast.BlockExpr:
		return c.blockValue(e.Block, want)
	case *ast.TryExpr:
		return c.tryExpr(e)
	case *ast.OrExpr:
		return c.orExpr(e, want)
	case *ast.ControlExpr:
		return c.controlExpr(e)
	case *ast.ChanExpr:
		c.hosted(e.At, "a channel")
		return c.chanExpr(e)
	case *ast.RefExpr:
		if e.Mut && !e.Shared {
			c.refuseRefMut(e.At)
		}
		var elem types.Type
		if r, ok := want.(*types.Ref); ok {
			elem = r.Elem
		}
		x := c.valueExpr(e.X, elem, "ref")
		if x.mode == invalid {
			return x
		}
		if elem != nil {
			c.fixOpen(x, elem)
		}
		t := c.assignTo(x, nil, "ref", x.pos)
		if !c.noViewIn(t, "a counted object", x.pos) {
			return c.invalidOp(e.At)
		}
		if isHandle(t) {
			c.errorf(e.At, "%s of a handle, %s, makes a handle to a handle, which is refused: nothing is reached through it; use the handle itself", refKeyword(e.Mut, e.Shared), t)
			return c.invalidOp(e.At)
		}
		c.noteRefParam(t, refKeyword(e.Mut, e.Shared), e.At)
		c.consume(x, "box with ref")
		if x.borrowed && !types.IsTrivial(t) {
			return c.invalidOp(e.At)
		}
		return &operand{mode: value, typ: &types.Ref{Mut: e.Mut, Elem: t}, pos: e.At}
	case *ast.TypeExpr:
		return &operand{mode: typexpr, typ: c.typeOf(e.T, c.fn.scope), pos: e.Pos()}
	}
	c.errorf(e.Pos(), "unsupported expression")
	return c.invalidOp(e.Pos())
}

func (c *Checker) ident(e *ast.Ident, want types.Type) *operand {
	if e.Name == "_" {
		c.errorf(e.At, "_ is not a value; it only discards in patterns")
		return c.invalidOp(e.At)
	}
	var obj types.Object
	if vn := wantedVariant(e.Name, want); vn != nil {
		obj = vn
	} else if c.trapIdents[e] {
		obj = c.prelude.Scope.LookupLocal(e.Name)
	} else {
		obj = c.fn.scope.Lookup(e.Name)
	}
	if obj == nil {
		if op := c.bareTail(e, e, nil); op != nil {
			return op
		}
	}
	if obj == nil && c.scriptLets[e.Name] && !c.inScriptMain() {
		c.errorf(e.At, "%s is a let of the script's top level, a local of its main, which a function does not see; pass it to the function as a parameter", e.Name)
		return c.invalidOp(e.At)
	}
	if obj == nil {
		if e.Name == "strbuf" {
			c.errorf(e.At, "undefined: strbuf: %s", strbufGone)
			return c.invalidOp(e.At)
		}
		if why := intGone[e.Name]; why != "" {
			c.errorf(e.At, "undefined: %s: %s", e.Name, why)
			return c.invalidOp(e.At)
		}
		if is := foreignNames[e.Name]; is != "" {
			var fix *token.Fix
			if word := foreignWords[e.Name]; word != "" {
				fix = c.edit("Write "+word+" for "+e.Name, e.At.Offset, e.At.Offset+len(e.Name), word)
			}
			c.fixf(e.At, fix, "undefined: %s; deox writes %s", e.Name, is)
			return c.invalidOp(e.At)
		}
		if !c.undefinedVariant(e, want) {
			c.errorf(e.At, "undefined: %s", e.Name)
		}
		return c.invalidOp(e.At)
	}
	c.info.Uses[e] = obj
	c.noteUse(obj)
	switch o := obj.(type) {
	case *types.Var:
		if o.Type == nil {
			// A body checked early reads a value its own pass has not
			// reached: for a const that is a length (evallen.go), or
			// for a method that a claim of an interface looks up while
			// the package's declarations are resolved (ensureMethod).
			if vd, p := c.valueDeclOf(o); vd != nil {
				c.ensureValue(p, vd)
			}
		}
		if o.Type == nil {
			c.errorf(e.At, "%s is used before its declaration is complete", e.Name)
			return c.invalidOp(e.At)
		}
		if o.Type == types.Typ[types.Invalid] {
			// What made it invalid was reported where it was declared.
			return c.invalidOp(e.At)
		}
		if len(c.scopes.holds) > 0 {
			c.scopeUse(o, e.At, false)
		}
		if _, ok := o.Type.(*types.FieldHandle); ok {
			c.errorf(e.At, "%s is a field handle, not a value: use %s.name, %s.index, %s.get(v) or %s.tag(key)", e.Name, e.Name, e.Name, e.Name, e.Name)
			return c.invalidOp(e.At)
		}
		if _, ok := o.Type.(*types.VariantHandle); ok {
			c.errorf(e.At, "%s is a variant handle, not a value: use %s.name, %s.index, %s.is(x), fields[%s] or %s{ for p in fields[%s] { ... } }", e.Name, e.Name, e.Name, e.Name, e.Name, e.Name, e.Name)
			return c.invalidOp(e.At)
		}
		if o.Depth < c.fn.depth && o.Pkg == nil {
			c.capture(o, e.At)
		} else {
			c.checkNotMoved(o, e.At)
		}
		return &operand{mode: value, typ: o.Type, pos: e.At, v: o, place: true,
			mutable:  o.Mutable || (o.IsParam && o.Mode == ast.Mut),
			borrowed: o.Borrowed || (o.IsParam && o.Mode != ast.Own && !types.IsTrivial(o.Type)),
			derefs:   c.fn.varDerefs[o]}
	case *types.Func:
		// What uses the function reads its modes: its body says them.
		c.ensureModes(o)
		return &operand{mode: funcref, fn: o, sig: o.Sig, typ: o.Sig, pos: e.At}
	case *types.TypeName:
		if tp, ok := o.Type.(*types.TypeParam); ok && tp.IsConst() {
			// A constant parameter is a number as well as a length: where
			// a value is wanted, N is the constant it stands for, of the
			// type it was declared with (SPEC §3.1).
			return &operand{mode: value, typ: tp.Bounds[0], pos: e.At}
		}
		return &operand{mode: typexpr, typ: o.Type, pos: e.At}
	case *types.PkgName:
		return &operand{mode: pkgname, pkg: c.pkgs[o.Pkg.Path], pos: e.At}
	case *types.UnitSym:
		return c.unitValue(o, e.At)
	case *types.VariantName:
		op := &operand{mode: variant, enum: o.Enum, variant: o.Variant, pos: e.At}
		if len(o.Variant.Fields) == 0 {
			v := c.variantValue(op, nil, nil)
			c.info.Variants[e] = &VariantInfo{Enum: v.enum, Variant: v.variant}
			return v
		}
		if o.Enum == c.resultType && o.Variant.Name == "Ok" {
			return c.unitOk(e, o.Variant, want)
		}
		return op
	}
	c.errorf(e.At, "unexpected object %s", e.Name)
	return c.invalidOp(e.At)
}

func (c *Checker) basicLit(e *ast.BasicLit) *operand {
	switch e.Kind {
	case token.INT:
		return &operand{mode: value, typ: types.Typ[types.UntypedInt], pos: e.At, untyped: true}
	case token.FLOAT:
		return &operand{mode: value, typ: types.Typ[types.UntypedFloat], pos: e.At, untyped: true}
	case token.STRING, token.RAWSTRING:
		return &operand{mode: value, typ: types.Typ[types.String], pos: e.At}
	case token.RUNE:
		if asciiRune(e.Lit) {
			// Text is scanned by byte as often as by rune, so a
			// literal that is one byte is either.
			return &operand{mode: value, typ: types.Typ[types.UntypedRune], pos: e.At, untyped: true}
		}
		return &operand{mode: value, typ: types.Typ[types.Rune], pos: e.At}
	case token.TRUE, token.FALSE:
		return &operand{mode: value, typ: types.Typ[types.Bool], pos: e.At}
	case token.NIL:
		if c.fn.unsafe == 0 {
			c.fixf(e.At, c.edit("Write None for nil", e.At.Offset, e.At.Offset+len("nil"), "None"), "nil exists only for raw pointers inside unsafe; an absent value is an Option's None: write None")
			return c.invalidOp(e.At)
		}
		return &operand{mode: value, typ: types.Typ[types.UntypedNil], pos: e.At, nilConst: true}
	}
	return c.invalidOp(e.At)
}

func (c *Checker) fstring(e *ast.FString) *operand {
	for pi, part := range e.Parts {
		if part.X == nil {
			continue
		}
		// Each part is formatted before the next is evaluated; a
		// format() method is handed the value and nothing else.
		self := XlOp{Expr: e, Part: pi + 1}
		c.openXl(self)
		op := c.valueExpr(part.X, nil, "f-string")
		if op.mode == value {
			_, basic := op.typ.(*types.Basic)
			c.holdOps(self, []xlItem{{op: op, expr: part.X, typ: op.typ}}, false, basic)
		}
		c.closeXl()
		if op.mode == invalid {
			continue
		}
		t := op.typ
		if b, ok := t.(*types.Basic); ok && b.IsUntyped() {
			t = types.Default(b)
		}
		if text, ok := c.cmdArgs[part.X]; ok && c.isCollection(t) {
			c.errorf(part.X.Pos(), "%s is a %s, which is several arguments; write {..%s}", text, t, text)
		} else if types.HoldsSecret(t) {
			c.errorf(part.X.Pos(), "%s is a %s, and formatting it writes the secret out; declassify(%s) first, where it is meant to be seen", secretText(part.X), t, secretText(part.X))
		} else if _, ok := c.cmdArgs[part.X]; ok && !c.formattable(t) {
			c.errorf(part.X.Pos(), "cannot pass a value of type %s as an argument; an argument is a number, a string, or a value with a format() -> string method", t)
		} else if why := c.whyNotFormattable(t); why != "" {
			c.needf(t, "formattable", part.X.Pos(), "cannot format a value of type %s in an f-string%s; %s", t, fmtReason(t, why), fmtHint(t))
		} else if b, ok := types.Underlying(t).(*types.Basic); ok && part.Spec != "" && (b.Kind == types.I128 || b.Kind == types.U128) {
			// The runtime formats 64 bits under a spec: a wider value
			// would lose its top half without a word.
			c.errorf(part.X.Pos(), "a format spec is not applied to a 128-bit integer; write it without one, f\"{x}\", or convert the part to format with x as u64")
		}
		if what, n := specPastBound(part.Spec); what != "" {
			c.errorf(part.X.Pos(), "the format spec's %s is %s, past the %d a %s may be (SYNTAX §19)", what, n, maxSpecNumber, what)
		} else if why := specProblem(part.Spec, t); why != "" {
			c.errorf(part.X.Pos(), "the format spec %q %s (SYNTAX §19: [0|-][width][.prec][type])", part.Spec, why)
		}
	}
	return &operand{mode: value, typ: types.Typ[types.String], pos: e.At}
}

// maxSpecNumber is the largest width or precision a format spec may
// give (SYNTAX §19), as in Go: it keeps the runtime's arithmetic on
// them in range, and no text is meant to be padded or a float printed
// to a million places.
const maxSpecNumber = 1000000

// specPastBound is which number of an f-string's spec, "width" or
// "precision", is past maxSpecNumber, and its digits; "" when none is.
func specPastBound(spec string) (what, digits string) {
	i := 0
	for i < len(spec) && (spec[i] == '0' || spec[i] == '-') {
		i++
	}
	number := func() string {
		j := i
		for i < len(spec) && spec[i] >= '0' && spec[i] <= '9' {
			i++
		}
		return spec[j:i]
	}
	over := func(d string) bool {
		d = strings.TrimLeft(d, "0")
		return len(d) > 7 || (len(d) == 7 && d > "1000000")
	}
	if w := number(); over(w) {
		return "width", w
	}
	if i < len(spec) && spec[i] == '.' {
		i++
		if p := number(); over(p) {
			return "precision", p
		}
	}
	return "", ""
}

// specProblem says what is wrong with an f-string's spec for a value of
// type t, or "" when nothing is. A spec is [0|-][width][.prec][type]
// (SYNTAX §19): zeros pad a number, a minus aligns left, a precision
// gives a float's digits or a string's length, and the type is x, X, o
// or b for an integer, e, f or g for a float. The runtime read anything
// else as far as it could and dropped the rest without a word: {1.5:^8.2f}
// printed 1.5. "?" alone is left as it was, accepted and without
// effect, until it is given a meaning or refused.
func specProblem(spec string, t types.Type) string {
	if spec == "" || spec == "?" {
		return ""
	}
	b, _ := types.Underlying(t).(*types.Basic)
	integer := b != nil && b.IsInteger()
	float := b != nil && b.IsFloat()
	i := 0
	zero := false
	if spec[0] == '0' || spec[0] == '-' {
		zero = spec[0] == '0'
		i++
	}
	for i < len(spec) && spec[i] >= '0' && spec[i] <= '9' {
		i++
	}
	if i < len(spec) && spec[i] == '.' {
		i++
		j := i
		for i < len(spec) && spec[i] >= '0' && spec[i] <= '9' {
			i++
		}
		if i == j {
			return "has a dot with no precision after it"
		}
		if integer {
			return fmt.Sprintf("gives a precision to %s, an integer, which has none: a precision is a float's digits or a string's length", t)
		}
	}
	if i < len(spec) {
		switch c := spec[i]; {
		case strings.IndexByte("xXob", c) >= 0:
			if !integer {
				return fmt.Sprintf("writes %s in base %c, which is for an integer", t, c)
			}
		case strings.IndexByte("efg", c) >= 0:
			if !float {
				return fmt.Sprintf("writes %s as a float (%c); convert it, x as float", t, c)
			}
		default:
			return fmt.Sprintf("has %q where a type is, and the type is one of x, X, o, b (integers) or e, f, g (floats); an alignment other than the minus, a fill or a sign is not a spec", string(c))
		}
		i++
	}
	if i < len(spec) {
		return fmt.Sprintf("goes on after its type, with %q", spec[i:])
	}
	if zero && !integer && !float {
		return fmt.Sprintf("pads %s with zeros, which pad a number", t)
	}
	return ""
}

// isCollection reports whether t is a List, an array or a slice.
func (c *Checker) isCollection(t types.Type) bool {
	if r, ok := t.(*types.Ref); ok {
		t = r.Elem
	}
	switch types.Underlying(t).(type) {
	case *types.Array, *types.Slice:
		return true
	}
	return c.isList(t)
}

func (c *Checker) formattable(t types.Type) bool { return c.whyNotFormattable(t) == "" }

// whyNotFormattable says why a value of type t does not format in an
// f-string, naming the field in the way when t would derive its format,
// or "" when it formats. A number, a bool, a rune, a string and bytes
// format; so does a type with a format() or message() method, and a
// struct, an enum, a tuple, an array, a slice, a List, a Set or a Map
// whose parts all format, which derives its format (SPEC §3, #608 step
// 13): Point{x: 1, y: 2}, Circle(1), (1, "a"), [1, 2], {1, 2} and
// {"a": 1}, a string or a rune inside quoted and bytes in hex.
func (c *Checker) whyNotFormattable(t types.Type) string {
	return c.whyNotFmt(t, map[*types.Named]bool{})
}

func (c *Checker) whyNotFmt(t types.Type, seen map[*types.Named]bool) string {
	if tp, ok := t.(*types.TypeParam); ok && (hasMarkerBound(tp, "formattable") || hasMarkerBound(tp, "numeric")) {
		// Every type that is numeric is a number, which formats.
		return ""
	}
	parts := func(what string, ts []types.Type, names []string) string {
		for i, pt := range ts {
			if why := c.whyNotFmt(pt, seen); why != "" {
				name := fmt.Sprint(i)
				if names != nil && i < len(names) && names[i] != "" {
					name = names[i]
				}
				return fmt.Sprintf("%s %s: %s", what, name, why)
			}
		}
		return ""
	}
	switch x := t.(type) {
	case *types.Basic:
		if x.Kind != types.Never {
			return ""
		}
	case *types.Ref:
		return c.whyNotFmt(x.Elem, seen)
	case *types.Tuple:
		return parts("element", x.Elems, nil)
	case *types.Array:
		return parts("element", []types.Type{x.Elem}, []string{"type"})
	case *types.Slice:
		return parts("element", []types.Type{x.Elem}, []string{"type"})
	case *types.Named:
		if types.IsSecret(x) || types.SecretLanes(x) {
			// Formatting writes the bits out.
			return fmt.Sprintf("%s is secret", x)
		}
		if x.Method("format") != nil || x.Method("message") != nil || seen[x] {
			return ""
		}
		switch u := x.Underlying().(type) {
		case *types.Basic:
			return c.whyNotFmt(u, seen)
		case *types.Struct:
			if c.isPreludeSet(x) {
				return parts("element", x.Args, []string{"type"})
			}
			seen[x] = true
			var ts []types.Type
			var names []string
			for _, f := range u.Fields {
				if f.Secret {
					// A key or a secret: its derived format would write
					// it out (SPEC §3.8). A format() method of the type's
					// own says what to show instead.
					return fmt.Sprintf("its field %s is @secret, which formatting does not write out", f.Name)
				}
				ts, names = append(ts, f.Type), append(names, f.Name)
			}
			return parts("its field", ts, names)
		case *types.Enum:
			seen[x] = true
			for _, v := range u.Variants {
				for i, f := range v.Fields {
					if why := c.whyNotFmt(f.Type, seen); why != "" {
						name := f.Name
						if name == "" {
							name = fmt.Sprint(i)
						}
						return fmt.Sprintf("its variant %s's field %s: %s", v.Name, name, why)
					}
				}
			}
			return ""
		case *types.Tuple, *types.Array:
			return c.whyNotFmt(u, seen)
		case *types.Opaque:
			if (u.Name == "List" && len(x.Args) == 1) || (u.Name == "Map" && len(x.Args) == 2) {
				return parts("element", x.Args, []string{"type", "type"})
			}
		}
	}
	if c.formattableType != nil {
		if _, ok := c.implements(t, c.formattableType); ok {
			return ""
		}
	}
	if c.errorType != nil {
		if _, ok := c.implements(t, c.errorType); ok {
			return ""
		}
	}
	return fmt.Sprintf("%s does not format", t)
}

// isPreludeSet reports whether n is the prelude's Set[T], which formats
// as its members, {1, 2}, rather than as the map it keeps them in.
func (c *Checker) isPreludeSet(n *types.Named) bool {
	return n.Obj != nil && n.Obj.Name() == "Set" && n.Obj.Pkg != nil && n.Obj.Pkg.Name == "prelude" && len(n.Args) == 1
}

// isPreludeClose reports whether fn is the prelude's close(ch).
func isPreludeClose(fn *types.Func) bool {
	return fn != nil && fn.Builtin && fn.Recv == nil && fn.Pkg != nil && fn.Pkg.Name == "prelude" && fn.Name() == "close"
}

// fmtReason is why a type that would derive its format does not, as a
// clause after the error: the part in the way (#608 step 13).
func fmtReason(t types.Type, why string) string {
	switch types.Underlying(t).(type) {
	case *types.Struct, *types.Enum, *types.Tuple, *types.Array, *types.Slice, *types.Opaque:
		return ": " + why
	}
	return ""
}

// fmtHint says what would make a value of type t format: a format()
// method, which a tuple, an array or a slice cannot have.
func fmtHint(t types.Type) string {
	switch t.(type) {
	case *types.Tuple, *types.Array, *types.Slice:
		return "format its elements one by one"
	}
	return fmt.Sprintf("give %s a format() -> string method", t)
}

func (c *Checker) unary(e *ast.UnaryExpr, want types.Type) *operand {
	switch e.Op {
	case token.AND:
		x := c.valueExpr(e.X, nil, "mutable borrow")
		if x.mode == invalid {
			return x
		}
		c.checkPackedAddr(e.X, e.At)
		if c.bitsAddrError(e.X, e.At) {
			return c.invalidOp(e.At)
		}
		if x.arenaMut != "" {
			c.chapterf(chapterArenas, e.At, "cannot borrow into %s, a mut field of what an arena made: it is replaced whole by assignment, and reading it copies it. Copy it into a variable, change that, and assign it back", x.arenaMut)
			return c.invalidOp(e.At)
		}
		if !x.place || !x.mutable {
			if x.v != nil && !x.mutable {
				c.fixf(e.At, c.mutFix(x.v), "cannot borrow %s mutably: it is immutable; declare it with let mut", x.v.Name())
			} else if call, ok := unparen(e.X).(*ast.CallExpr); ok && c.info.Calls[call] != nil && c.info.Calls[call].Conv == "view" {
				c.errorf(e.At, "&(x as %s) is taken of a mutable slice that has a name: bind the slice first, let mut w = ..., and pass &(w as %s)", x.typ, x.typ)
			} else {
				c.errorf(e.At, "& needs a mutable variable, field, or element")
			}
		}
		if x.borrowed && !x.viaRef && x.v != nil && !ownedRoot(x.v) {
			c.errorf(e.At, "cannot borrow %s mutably through a shared borrow", x.v.Name())
		}
		c.changeIndex(e.X, "borrowed mutably")
		if x.v != nil || x.srcs != nil {
			c.checkMutableOp(x, "borrow mutably", e.At)
		}
		c.changeThrough(x)
		x.mutRef = true
		x.pos = e.At
		if c.fn.unsafe > 0 {
			// In unsafe code &x is also a raw pointer to x (SPEC §2.7).
			x.rawPtr = true
		}
		return x
	case token.LARROW:
		c.hosted(e.At, "a receive")
		x := c.valueExpr(e.X, nil, "receive")
		if x.mode == invalid {
			return x
		}
		ch, ok := types.Underlying(x.typ).(*types.Chan)
		if !ok {
			c.errorf(e.At, "cannot receive from %s; <- needs a channel", x.typ)
			return c.invalidOp(e.At)
		}
		return &operand{mode: value, typ: c.optionType.Instantiate([]types.Type{ch.Elem}), pos: e.At}
	case token.MUL:
		x := c.valueExpr(e.X, nil, "dereference")
		if x.mode == invalid {
			return x
		}
		// Through a name, as a receive is: a named pointer type keeps
		// its dereference (SPEC §3.3, #2150).
		p, ok := types.Underlying(x.typ).(*types.Ptr)
		if !ok {
			c.errorf(e.At, "cannot dereference %s; * needs a raw pointer", x.typ)
			return c.invalidOp(e.At)
		}
		if c.fn.unsafe == 0 {
			c.errorf(e.At, "dereferencing a raw pointer needs an unsafe block")
		}
		return &operand{mode: value, typ: p.Elem, pos: e.At, place: true, mutable: p.Mut, borrowed: !types.IsTrivial(p.Elem)}
	}
	before := c.snapshot()
	x := c.valueExpr(e.X, want, "operand")
	if x.mode == invalid {
		return x
	}
	if types.IsSecret(x.typ) {
		return c.secretUnary(e, x)
	}
	if op, done := c.simdUnary(e, x, before, want); done {
		return op
	}
	switch e.Op {
	case token.SUB:
		if op := c.userOperator(e, e.X, nil, x.typ, "neg", before, want); op != nil {
			return op
		}
		if types.IsRingParam(x.typ, false) && !types.IsNumeric(x.typ) {
			return c.ringCall(e, e.X, nil, x.typ, "neg")
		}
		if !types.IsNumeric(x.typ) {
			c.errorf(e.At, "cannot negate %s%s", x.typ, c.operatorHint(x.typ, "neg", "-"))
			c.needsBare(x.typ, "ring")
		}
		if b, ok := x.typ.(*types.Basic); ok && b.IsUnsigned() {
			c.errorf(e.At, "cannot negate an unsigned %s", x.typ)
		}
	case token.NOT:
		if !isBool(x.typ) {
			c.errorf(e.At, "! needs a bool, not %s", x.typ)
		}
	case token.TILDE:
		if !types.IsInteger(x.typ) {
			c.errorf(e.At, "~ needs an integer, not %s", x.typ)
		}
	}
	return &operand{mode: value, typ: x.typ, pos: e.At, untyped: x.untyped}
}

func isBool(t types.Type) bool {
	b, ok := types.Underlying(t).(*types.Basic)
	return ok && b.Kind == types.Bool
}

func (c *Checker) binary(e *ast.BinaryExpr, want types.Type) *operand {
	switch e.Op {
	case token.POW:
		return c.power(e, want)
	case token.LAND, token.LOR:
		x := c.valueExpr(e.X, nil, "operand")
		y := c.valueExpr(e.Y, nil, "operand")
		for _, op := range []*operand{x, y} {
			if op.mode == value && !isBool(op.typ) && !c.secretBranch(op, e.Op.String()) {
				c.errorf(op.pos, "%s needs bool operands, not %s", e.Op, op.typ)
			}
		}
		return &operand{mode: value, typ: types.Typ[types.Bool], pos: e.At}
	case token.SHL, token.SHR:
		before := c.snapshot()
		x := c.valueExpr(e.X, want, "operand")
		y := c.valueExpr(e.Y, nil, "shift count")
		if x.mode == invalid || y.mode == invalid {
			return c.invalidOp(e.At)
		}
		if op, done := c.simdShift(e, x, y, before, want); done {
			return op
		}
		if types.IsSecret(x.typ) || types.IsSecret(y.typ) {
			return c.secretShift(e, x, y)
		}
		if !types.IsInteger(x.typ) {
			c.errorf(x.pos, "cannot shift %s", x.typ)
		}
		if !types.IsInteger(y.typ) {
			c.errorf(y.pos, "shift count must be an integer, not %s", y.typ)
		} else if types.HasUnit(y.typ) {
			c.errorf(y.pos, "a shift count has no unit, and this one is %s; strip it with n as %s", y.typ, types.WithUnit(types.Underlying(y.typ).(*types.Basic), nil))
		}
		return &operand{mode: value, typ: x.typ, pos: e.At, untyped: x.untyped}
	}
	// Arithmetic, bitwise, comparison: operands must have the same type
	// after untyped constants adapt.
	var opWant types.Type
	if e.Op.Precedence() >= 7 { // arithmetic
		opWant = want
	}
	before := c.snapshot()
	c.openXl(XlOp{Expr: e})
	defer c.closeXl()
	m0 := c.xlMark()
	x := c.valueExpr(e.X, opWant, "operand")
	m1 := c.xlMark()
	y := c.valueExpr(e.Y, nil, "operand")
	m2 := c.xlMark()
	if x.mode == invalid || y.mode == invalid {
		return c.invalidOp(e.At)
	}
	if types.IsSecret(x.typ) || types.IsSecret(y.typ) {
		return c.secretBinary(e, x, y)
	}
	if op, done := c.simdBinary(e, x, y, before, want); done {
		// A vector's operator: the call of its method (simd.go).
		return op
	}
	// A literal beside a value of a type that takes literals takes the
	// value's type first: big * 3 is big.mul(<3 as a bigint.Int>).
	if !c.literalBeside(x, y) || !c.literalBeside(y, x) {
		return c.invalidOp(e.At)
	}
	if name := OperatorMethod(e.Op); name != "" && !x.isUntyped() && !y.isUntyped() && types.Identical(x.typ, y.typ) {
		// Arithmetic on a type of the program's own is a call of its
		// method, and is checked as that call and nothing else.
		if op := c.userOperator(e, e.X, []ast.Expr{e.Y}, x.typ, name, before, want); op != nil {
			return op
		}
	}
	if op, done := c.ringBinary(e, x, y); done {
		return op
	}
	if e.Op == token.MUL || e.Op == token.QUO || e.Op == token.REM {
		// v * k, k * v and v / k on a type with a scalar: a call of its
		// scale or unscale method.
		if op, done := c.scalarOperator(e, x, y, before, want); done {
			return op
		}
	}
	if e.Op == token.MUL || e.Op == token.QUO {
		// A product or a quotient of numbers with units combines the
		// units (docs/units.md).
		if op, done := c.unitBinary(e, x, y); done {
			return op
		}
	}
	c.checkHeldAcross(x, "the left operand", e.Y)
	// None, Ok(x) or Err(e) beside a value takes its type from it:
	// opt == None compares two Option[T] of the left side's T.
	c.fixOpen(y, x.typ)
	c.fixOpen(x, y.typ)
	if e.Op == token.EQL || e.Op == token.NEQ {
		// Some(65) beside an Option[u8]: the literal inside is as untyped
		// as one written bare, and takes its type from the other side.
		c.fixLiteralPayload(y, x.typ)
		c.fixLiteralPayload(x, y.typ)
	}
	isCmp := e.Op == token.EQL || e.Op == token.NEQ || e.Op == token.LSS || e.Op == token.LEQ || e.Op == token.GTR || e.Op == token.GEQ
	if isCmp && mixedIntegers(x.typ, y.typ) {
		// Two integers of different types compare as values: nothing is
		// converted, so -1 < xs.len() is true (SPEC §4.3).
		c.info.MixedCompares[e] = true
		c.holdOps(XlOp{Expr: e}, []xlItem{
			{op: x, expr: e.X, typ: x.typ, chg: [2]int{m0, m1}},
			{op: y, expr: e.Y, typ: y.typ, chg: [2]int{m1, m2}},
		}, false, true)
		return &operand{mode: value, typ: types.Typ[types.Bool], pos: e.At}
	}
	if arith := e.Op == token.ADD || e.Op == token.SUB || e.Op == token.MUL || e.Op == token.QUO || e.Op == token.REM; arith {
		// first + 1 with first an int?: the Option is the mistake, not
		// the literal beside it. (Options compare, and order, as they
		// are.)
		for _, side := range []struct {
			op *operand
			x  ast.Expr
		}{{x, e.X}, {y, e.Y}} {
			n, ok := side.op.typ.(*types.Named)
			if !ok || n.Origin() != c.optionType || len(n.Args) != 1 {
				continue
			}
			name := exprText(side.x, "it")
			alt := "a default"
			if types.IsNumeric(n.Args[0]) {
				alt = "0"
			}
			c.errorf(side.op.pos, "%s is of type %s, which may be None, and %s needs the %s inside: take it with %s or %s, or with if let Some(v) = %s", name, n, e.Op, n.Args[0], name, alt, name)
			return c.invalidOp(e.At)
		}
	}
	t, ok := c.sameType(x, y, e)
	if !ok {
		return c.invalidOp(e.At)
	}
	// An operator on a basic type calls nothing; equals() and compare()
	// of anything else are handed both operands.
	_, basic := t.(*types.Basic)
	c.holdOps(XlOp{Expr: e}, []xlItem{
		{op: x, expr: e.X, typ: x.typ, chg: [2]int{m0, m1}},
		{op: y, expr: e.Y, typ: y.typ, chg: [2]int{m1, m2}},
	}, false, basic)
	if isCmp && c.secretCompare(e, t) {
		return &operand{mode: value, typ: types.Typ[types.Bool], pos: e.At}
	}
	if isCmp {
		switch e.Op {
		case token.EQL, token.NEQ:
			if c.ioCompare(e, t) {
				return &operand{mode: value, typ: types.Typ[types.Bool], pos: e.At}
			}
			if !types.IsEquatable(t) && !c.tagTest(e, t) {
				c.needf(t, "equatable", e.At, "cannot compare values of type %s with %s; %s", t, e.Op, c.howToCompare(t, "equatable", "an equals(other) -> bool"))
			}
		default:
			if why := types.WhyNotOrdered(t); why != "" {
				c.needf(t, "ordered", e.At, "cannot order values of type %s with %s%s; %s", t, e.Op, orderReason(t, why), c.howToCompare(t, "ordered", "a compare(other) -> int"))
			}
		}
		return &operand{mode: value, typ: types.Typ[types.Bool], pos: e.At}
	}
	switch e.Op {
	case token.ADD:
		if b, ok := types.Underlying(t).(*types.Basic); ok && (b.Kind == types.String || b.Kind == types.Bytes) {
			break
		}
		if !types.IsNumeric(t) {
			c.needf(t, "ring", e.At, "cannot add values of type %s%s", t, c.operatorHint(t, "add", "+"))
		}
	case token.SUB, token.MUL, token.QUO, token.REM:
		if !types.IsNumeric(t) && e.Op == token.REM {
			// No bound gives a T %: a ring and a field have none, and a
			// numeric T may be a float (#608 step 14).
			c.errorf(e.At, "cannot apply %s to values of type %s%s", e.Op, t, c.operatorHint(t, OperatorMethod(e.Op), e.Op.String()))
		} else if !types.IsNumeric(t) {
			c.needf(t, arithMarker(e.Op), e.At, "cannot apply %s to values of type %s%s", e.Op, t, c.operatorHint(t, OperatorMethod(e.Op), e.Op.String()))
		} else if e.Op == token.REM && !types.IsInteger(t) {
			c.errorf(e.At, "%% needs integers, not %s%s", t, fmodHint(t))
		}
	case token.AND, token.OR, token.XOR:
		if !types.IsInteger(t) {
			c.errorf(e.At, "%s needs integers, not %s", e.Op, t)
		}
	}
	untyped := false
	if b, ok := t.(*types.Basic); ok && b.IsUntyped() {
		untyped = true
	}
	return &operand{mode: value, typ: t, pos: e.At, untyped: untyped}
}

// OperatorMethod is the name of the method an arithmetic operator calls
// on a type that is not a number: + is add, - is sub, * is mul, / is
// div and % is rem; unary minus is neg. It is "" for any other operator.
func OperatorMethod(op token.Kind) string {
	switch op {
	case token.ADD, token.ADD_ASSIGN:
		return "add"
	case token.SUB, token.SUB_ASSIGN:
		return "sub"
	case token.MUL, token.MUL_ASSIGN:
		return "mul"
	case token.QUO, token.QUO_ASSIGN:
		return "div"
	case token.REM, token.REM_ASSIGN:
		return "rem"
	}
	return ""
}

// operatorMethod finds the method that defines an operator on t, and
// says whether it has the shape an operator needs: both operands of
// the type and borrowed, and a new value of the type returned, so that
// a + b has one type whatever the operands are, as it has on numbers.
func (c *Checker) operatorMethod(t types.Type, name string, operands int) (fn *types.Func, ok bool) {
	n, isNamed := t.(*types.Named)
	if !isNamed || types.IsNumeric(t) {
		return nil, false
	}
	if b, isBasic := types.Underlying(t).(*types.Basic); isBasic && (b.Kind == types.String || b.Kind == types.Bytes) && name == "add" {
		return nil, false // concatenation
	}
	m := c.lookupMethod(n, name)
	if m == nil || m.fn == nil || m.dynamic || m.sig == nil {
		return nil, false
	}
	sig := m.sig
	if sig.Recv == nil || sig.Recv.Mode != ast.Borrow || len(sig.TypeParams) != 0 || len(sig.Params) != operands-1 ||
		sig.Result == nil || sig.ResultBorrow || !types.Identical(sig.Result, t) {
		return m.fn, false
	}
	for _, p := range sig.Params {
		if p.Mode != ast.Borrow || !types.Identical(p.Type, t) {
			return m.fn, false
		}
	}
	return m.fn, true
}

// userOperator checks node, an operator applied to operands of the
// type t that is no number, as the call of the method that defines it:
// recv.name(args). The operands were checked once already, to find
// their type; what that moved is undone (before) and the call is
// checked in full, so that its borrows, its moves and its run-time
// counts are those of any call. It returns nil when t has no such
// method, and the caller reports the operator.
func (c *Checker) userOperator(node, recv ast.Expr, args []ast.Expr, t types.Type, name string, before moveState, want types.Type) *operand {
	fn, ok := c.operatorMethod(t, name, len(args)+1)
	if fn == nil {
		return nil
	}
	if !ok {
		shape := fmt.Sprintf("fn (a: %s) %s(b: %s) -> %s", t, name, t, t)
		if len(args) == 0 {
			shape = fmt.Sprintf("fn (a: %s) %s() -> %s", t, name, t)
		}
		if res := c.fallibleOperator(fn, t, len(args)); res != nil && c.traps(fn, res) {
			return c.trapOperator(node, recv, args, t, name, before, want)
		}
		if res := c.fallibleOperator(fn, t, len(args)); res != nil {
			// The one difference is that the method can fail: say so,
			// and say what is written instead.
			call := fmt.Sprintf("%s.%s(%s)", exprString(recv), name, strings.Join(exprStrings(args), ", "))
			c.errorf(node.Pos(), "%s.%s returns %s, and the method behind an operator returns the type itself, -> %s: an operator has nowhere to put a failure. The method stays available; call it and handle the result: %s?, or %s or ...", t, name, res, t, call, call)
			return c.invalidOp(node.Pos())
		}
		c.errorf(node.Pos(), "%s has a method %s, declared at %s, that an operator cannot call: the method behind an operator is %s, its operands borrowed and of the one type, its result a new value; call this one by name", t, name, fn.Pos(), shape)
		return c.invalidOp(node.Pos())
	}
	c.restore(before)
	call := &ast.CallExpr{At: node.Pos(), Fun: &ast.SelectorExpr{At: node.Pos(), X: recv, Sel: name}, End: node.Pos()}
	for _, a := range args {
		call.Args = append(call.Args, &ast.Arg{At: a.Pos(), Value: a})
	}
	c.info.OpCalls[node] = call
	return c.expr(call, want)
}

// scaledType reports whether t is a type that may have a scalar: a
// named type that is no number, so that v * k beside a number k is
// read as its scale (SPEC §3.1). A number has the built-in *.
func scaledType(t types.Type) bool {
	_, named := t.(*types.Named)
	return named && !types.IsNumeric(t)
}

// numberOperand reports whether o is a number: a value of a numeric
// type, or an integer or float constant, which takes the scalar's type.
func numberOperand(o *operand) bool {
	if b, ok := o.typ.(*types.Basic); ok && b.IsUntyped() {
		return b.Kind == types.UntypedInt || b.Kind == types.UntypedFloat
	}
	return types.IsNumeric(o.typ)
}

// scalarMethod finds scale or unscale on t, and says whether it has the
// shape of the method behind v * k: the receiver and k borrowed, k a
// number, no type parameter, and a new value of t returned. The scalar
// is k's type.
func (c *Checker) scalarMethod(t types.Type, name string) (fn *types.Func, scalar types.Type, ok bool) {
	n, isNamed := t.(*types.Named)
	if !isNamed {
		return nil, nil, false
	}
	m := c.lookupMethod(n, name)
	if m == nil || m.fn == nil || m.dynamic || m.sig == nil {
		return nil, nil, false
	}
	sig := m.sig
	if sig.Recv == nil || sig.Recv.Mode != ast.Borrow || len(sig.TypeParams) != 0 || len(sig.Params) != 1 ||
		sig.Result == nil || sig.ResultBorrow || !types.Identical(sig.Result, t) {
		return m.fn, nil, false
	}
	p := sig.Params[0]
	if p.Mode != ast.Borrow || !types.IsNumeric(p.Type) {
		return m.fn, nil, false
	}
	return m.fn, p.Type, true
}

// scalarOperator checks v * k, k * v and v / k, where v has a type that
// is no number and k is a number: the type's one scale(k) method makes
// k's type its scalar and defines the products, and unscale(k) the
// quotient (SPEC §3.1). The operator is checked and compiled as that
// call, as userOperator does for a + b; k * v is v.scale(k) with k
// evaluated first, which the call's ArgsFirst records for the backends.
// It returns false when neither operand is such a type beside a number,
// and the caller goes on as for any operator.
func (c *Checker) scalarOperator(e *ast.BinaryExpr, x, y *operand, before moveState, want types.Type) (*operand, bool) {
	var v, k *operand
	var vExpr, kExpr ast.Expr
	switch {
	case scaledType(x.typ) && numberOperand(y):
		v, k, vExpr, kExpr = x, y, e.X, e.Y
	case scaledType(y.typ) && numberOperand(x):
		v, k, vExpr, kExpr = y, x, e.Y, e.X
	default:
		return nil, false
	}
	t := v.typ
	kFirst := k == x
	// The number's type, for the messages: a constant's default type.
	var kt types.Type = k.typ
	if kb, ok := k.typ.(*types.Basic); ok && kb.IsUntyped() {
		kt = types.Typ[types.Int]
		if kb.Kind == types.UntypedFloat {
			kt = types.Typ[types.Float]
		}
	}
	written := fmt.Sprintf("%s %s %s", exprString(e.X), e.Op, exprString(e.Y))
	switch {
	case e.Op == token.REM:
		c.errorf(e.At, "%s: a number scales a %s with * and divides it with /, and %% has no one meaning between them; call a method for the remainder you mean", written, t)
		return c.invalidOp(e.At), true
	case e.Op == token.QUO && kFirst:
		c.errorf(e.At, "%s: unscale divides a %s by a number, %s / %s, and nothing divides a number by a %s; call the method %s stands for", written, t, exprString(vExpr), exprString(kExpr), t, written)
		return c.invalidOp(e.At), true
	}
	fn, scalar, ok := c.scalarMethod(t, "scale")
	if fn == nil {
		c.errorf(e.At, "%s has no scale(k: %s), which %s calls; a method fn (v: %s) scale(k: %s) -> %s defines v * k and k * v on it", t, kt, written, t, kt, t)
		return c.invalidOp(e.At), true
	}
	if !ok {
		c.errorf(e.At, "%s has a method scale, declared at %s, that %s cannot call: the method behind v * k is fn (v: %s) scale(k: %s) -> %s, its receiver and k borrowed, k a number, its result a new value; call this one by name", t, fn.Pos(), written, t, kt, t)
		return c.invalidOp(e.At), true
	}
	name := "scale"
	if e.Op == token.QUO {
		name = "unscale"
		ufn, uscalar, uok := c.scalarMethod(t, "unscale")
		switch {
		case ufn == nil:
			c.errorf(e.At, "%s has scale but no unscale, so %s is not defined on it; a method fn (v: %s) unscale(k: %s) -> %s defines v / k, a division in each part", t, written, t, scalar, t)
			return c.invalidOp(e.At), true
		case !uok || !types.Identical(uscalar, scalar):
			c.errorf(e.At, "%s has a method unscale, declared at %s, that %s cannot call: the method behind v / k is fn (v: %s) unscale(k: %s) -> %s, with the parameter of scale; call this one by name", t, ufn.Pos(), written, t, scalar, t)
			return c.invalidOp(e.At), true
		}
	}
	if kb, ok := k.typ.(*types.Basic); ok && kb.IsUntyped() {
		if !types.Representable(kb, scalar) {
			c.errorf(k.pos, "%s constant cannot be used as %s, which scales %s", kb, scalar, t)
			return c.invalidOp(e.At), true
		}
	} else if !types.Identical(k.typ, scalar) {
		conv := fmt.Sprintf("%s %s %s as %s", exprString(vExpr), e.Op, exprString(kExpr), scalar)
		if kFirst {
			conv = fmt.Sprintf("%s as %s %s %s", exprString(kExpr), scalar, e.Op, exprString(vExpr))
		}
		c.errorf(k.pos, "%s is scaled by %s, its scale's parameter, not %s; convert the number: %s", t, scalar, k.typ, conv)
		return c.invalidOp(e.At), true
	}
	c.restore(before)
	call := &ast.CallExpr{At: e.At, Fun: &ast.SelectorExpr{At: e.At, X: vExpr, Sel: name}, End: e.At}
	call.Args = append(call.Args, &ast.Arg{At: kExpr.Pos(), Value: kExpr})
	c.info.OpCalls[e] = call
	op := c.expr(call, want)
	if ci := c.info.Calls[call]; ci != nil && kFirst {
		ci.ArgsFirst = true
	}
	return op, true
}

// fallibleOperator reports the result type of fn when fn has the shape
// of the method behind an operator on t in everything but its result,
// which is a Result or an Option of t: arithmetic that can fail, as on
// a decimal of bounded precision. It is nil for any other shape.
func (c *Checker) fallibleOperator(fn *types.Func, t types.Type, nargs int) types.Type {
	sig := fn.Sig
	if sig == nil || sig.Recv == nil || sig.Recv.Mode != ast.Borrow || len(sig.TypeParams) != 0 || len(sig.Params) != nargs || sig.ResultBorrow {
		return nil
	}
	for _, p := range sig.Params {
		if p.Mode != ast.Borrow || !types.Identical(p.Type, t) {
			return nil
		}
	}
	rn, ok := sig.Result.(*types.Named)
	if !ok || len(rn.Args) == 0 || !types.Identical(rn.Args[0], t) {
		return nil
	}
	if o := rn.Origin(); o != c.optionType && o != c.resultType {
		return nil
	}
	return rn
}

// exprStrings is exprString of each.
func exprStrings(xs []ast.Expr) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = exprString(x)
	}
	return out
}

// operatorHint says how an operator comes to exist on a type of the
// program's own, for the error that finds none.
func (c *Checker) operatorHint(t types.Type, name, op string) string {
	n, ok := t.(*types.Named)
	if !ok || name == "" {
		return ""
	}
	if why := c.unmetMethod(t, name); why != "" {
		return "; " + why
	}
	if !c.sameOwner(n) {
		if alts := operationsByKind(n, t, name); alts != "" {
			return fmt.Sprintf("; it has no %s, and names the operation by its kind: %s", name, alts)
		}
		return ""
	}
	if name == "neg" {
		return fmt.Sprintf("; a method fn (a: %s) neg() -> %s defines %s on it", t, t, op)
	}
	return fmt.Sprintf("; a method fn (a: %s) %s(b: %s) -> %s defines %s on it", t, name, t, t, op)
}

// operationsByKind lists the public methods of n, of another package,
// that do what the operator's method would and say how in their name:
// bigint.Int has no div, and div_trunc, div_floor, div_euclid and
// div_ceil, each of the operator's shape. "" when it has none.
func operationsByKind(n *types.Named, t types.Type, name string) string {
	var alts []string
	for mn, f := range n.Methods() {
		sig := n.MethodSig(f)
		if f.Pub && strings.HasPrefix(mn, name+"_") && sig != nil && len(sig.Params) <= 1 && sig.Result != nil && types.Identical(sig.Result, t) {
			alts = append(alts, mn)
		}
	}
	slices.Sort(alts)
	return strings.Join(alts, ", ")
}

// tagTest reports whether e compares a value with a variant that
// carries nothing, as in opt == None: that asks which variant the value
// is and looks at no payload, so it needs none of them to be
// equatable. It is recorded for the backends, which test the tag.
func (c *Checker) tagTest(e *ast.BinaryExpr, t types.Type) bool {
	n, ok := t.(*types.Named)
	if !ok {
		return false
	}
	if _, isEnum := n.Underlying().(*types.Enum); !isEnum {
		return false
	}
	for _, p := range [][2]ast.Expr{{e.X, e.Y}, {e.Y, e.X}} {
		lit := p[1]
		for {
			par, ok := lit.(*ast.ParenExpr)
			if !ok {
				break
			}
			lit = par.X
		}
		if vi := c.info.Variants[lit]; vi != nil && len(vi.Variant.Fields) == 0 {
			c.info.TagTests[e] = &TagTest{Value: p[0], Variant: &VariantInfo{Enum: n, Variant: vi.Variant}}
			return true
		}
	}
	return false
}

// howToCompare says what would make == or < work on t: a bound on a
// type parameter, a method on anything else.
func (c *Checker) howToCompare(t types.Type, marker, method string) string {
	if tp, ok := t.(*types.TypeParam); ok {
		return fmt.Sprintf("bound it: [%s: %s]", tp, marker)
	}
	if _, ok := t.(*types.Tuple); ok {
		// A tuple has no methods: its elements are compared one by one.
		return "compare its elements one by one"
	}
	if n, ok := t.(*types.Named); ok && marker == "equatable" && (n.Origin() == c.optionType || n.Origin() == c.resultType) {
		// No method can be added to the prelude's types: say what can
		// be asked of one whose payload has no ==.
		return fmt.Sprintf("%s is compared through what it holds, which has no ==; ask which variant it is with a match, or with == None, is_none() and is_some() on an Option", t)
	}
	if why := c.noMethodCompare(t, marker, method); why != "" {
		return why
	}
	return fmt.Sprintf("give %s %s method", t, method)
}

// orderReason is why a struct, an enum or a tuple derives no order, as
// a clause after the error: the field in the way (#608 step 13).
func orderReason(t types.Type, why string) string {
	switch types.Underlying(t).(type) {
	case *types.Struct, *types.Enum, *types.Tuple:
		return ": " + why
	}
	return ""
}

// mixedIntegers reports whether a and b are two different predeclared
// integer types, which a comparison takes as they are. A type declared
// over an integer is its own type, and compares only with itself.
func mixedIntegers(a, b types.Type) bool {
	x, ok1 := a.(*types.Basic)
	y, ok2 := b.(*types.Basic)
	return ok1 && ok2 && x.IsInteger() && y.IsInteger() && !x.IsUntyped() && !y.IsUntyped() && x.Kind != y.Kind
}

// constGivenParam reports whether the untyped constant b may be given
// as the type parameter tp, assigned to a T or beside one in an
// operator: an integer to a numeric T, and a float, which is no
// integer's, to a floating T only (#1634, #608 step 14 Q4b).
func constGivenParam(b *types.Basic, tp *types.TypeParam) bool {
	return types.IsNumeric(tp) && b.Kind != types.UntypedNil && b.Kind != types.UntypedRune &&
		(b.Kind != types.UntypedFloat || types.IsFloatMarker(tp))
}

// constBesideParam gives the untyped constant op, beside other of the
// type parameter tp in a binary operator, the type tp, as an assignment
// would (x * 2, 0.5 * x): each instance then checks it as a constant of
// its own type. It reports false, with the error, where tp takes no
// such constant; on a bare T being inferred, that error asks numeric,
// or floating for a float (#608 step 14 Q4b).
func (c *Checker) constBesideParam(op *operand, b *types.Basic, tp *types.TypeParam) bool {
	if tp.Narrow != nil {
		// In an arm of match type T: the type the arm names.
		if !types.Representable(b, tp.Narrow) {
			c.errorf(op.pos, "%s constant cannot be used as %s", b, tp.Narrow)
			return false
		}
		c.recordType(op, tp)
		return true
	}
	if constGivenParam(b, tp) {
		c.recordType(op, tp)
		return true
	}
	hint := ""
	switch {
	case b.Kind == types.UntypedFloat && types.IsNumeric(tp):
		hint = fmt.Sprintf(": %s may be an integer type, which a fraction does not fit; bound it by floating, [%s: floating]", tp.Name, tp.Name)
	case b.Kind == types.UntypedInt || b.Kind == types.UntypedFloat:
		bound := "numeric"
		if b.Kind == types.UntypedFloat {
			bound = "floating"
		}
		hint = fmt.Sprintf(": a constant beside a %s takes its type, which needs %s to be a number; bound it, [%s: %s]", tp.Name, tp.Name, tp.Name, bound)
	}
	c.errorf(op.pos, "%s constant cannot be used as %s%s", b, tp, hint)
	c.needsLiteral(op, tp)
	return false
}

// sameType unifies the operand types of a binary expression.
func (c *Checker) sameType(x, y *operand, e *ast.BinaryExpr) (types.Type, bool) {
	xb, xu := x.typ.(*types.Basic)
	yb, yu := y.typ.(*types.Basic)
	xu = xu && xb.IsUntyped()
	yu = yu && yb.IsUntyped()
	switch {
	case xu && yu:
		if xb.Kind == types.UntypedFloat || yb.Kind == types.UntypedFloat {
			return types.Typ[types.UntypedFloat], true
		}
		return xb, true
	case xu:
		if tp, ok := y.typ.(*types.TypeParam); ok && len(xb.Unit) == 0 {
			if !c.constBesideParam(x, xb, tp) {
				return nil, false
			}
			return y.typ, true
		}
		if !types.Representable(xb, y.typ) {
			if hint, handled := c.literalHint(x, y.typ); handled {
				if c.literalBeside(x, y) {
					return y.typ, true
				}
			} else if len(xb.Unit) > 0 && types.IsNumeric(y.typ) {
				c.chapterf(chapterUnits, e.At, "%s", c.unitMismatch(e.Op, x.typ, y.typ))
			} else {
				c.errorf(x.pos, "%s constant cannot be used as %s%s", xb, y.typ, hint)
			}
			return nil, false
		}
		c.recordType(x, y.typ)
		return y.typ, true
	case yu:
		if tp, ok := x.typ.(*types.TypeParam); ok && len(yb.Unit) == 0 {
			if !c.constBesideParam(y, yb, tp) {
				return nil, false
			}
			return x.typ, true
		}
		if !types.Representable(yb, x.typ) {
			if hint, handled := c.literalHint(y, x.typ); handled {
				if c.literalBeside(y, x) {
					return x.typ, true
				}
			} else if len(yb.Unit) > 0 && types.IsNumeric(x.typ) {
				c.chapterf(chapterUnits, e.At, "%s", c.unitMismatch(e.Op, x.typ, y.typ))
			} else {
				c.errorf(y.pos, "%s constant cannot be used as %s%s", yb, x.typ, hint)
			}
			return nil, false
		}
		c.recordType(y, x.typ)
		return x.typ, true
	}
	if !types.Identical(x.typ, y.typ) && (types.HasUnit(x.typ) || types.HasUnit(y.typ)) && types.IsNumeric(x.typ) && types.IsNumeric(y.typ) {
		xb, _ := types.Underlying(x.typ).(*types.Basic)
		yb, _ := types.Underlying(y.typ).(*types.Basic)
		if xb != nil && yb != nil && xb.Kind == yb.Kind {
			c.chapterf(chapterUnits, e.At, "%s", c.unitMismatch(e.Op, x.typ, y.typ))
			return nil, false
		}
	}
	if !types.Identical(x.typ, y.typ) {
		// A literal on one side takes the other side's type (SPEC §4.2).
		if c.literalTakes(y, x.typ) {
			return x.typ, true
		}
		if c.literalTakes(x, y.typ) {
			return y.typ, true
		}
		if hint := floatPairHint(x, y, e.Op); hint != "" {
			c.errorf(e.At, "mismatched types %s and %s; there are no implicit conversions: %s", x.typ, y.typ, hint)
			return nil, false
		}
		c.errorf(e.At, "mismatched types %s and %s; there are no implicit conversions, convert one side explicitly", x.typ, y.typ)
		return nil, false
	}
	return x.typ, true
}

func (c *Checker) rangeExpr(e *ast.RangeExpr) *operand {
	var lo, hi *operand
	if e.Lo != nil {
		lo = c.valueExpr(e.Lo, nil, "range bound")
	}
	if e.Hi != nil {
		hi = c.valueExpr(e.Hi, nil, "range bound")
	}
	var elem types.Type
	for _, b := range []*operand{lo, hi} {
		if b == nil || b.mode == invalid || c.secretRangeBound(b) {
			continue
		}
		if !types.IsInteger(b.typ) {
			c.errorf(b.pos, "range bounds must be integers, not %s", b.typ)
			continue
		}
		if bb, ok := b.typ.(*types.Basic); ok && bb.IsUntyped() {
			continue
		}
		if elem == nil {
			elem = b.typ
		} else if !types.Identical(elem, b.typ) {
			c.errorf(b.pos, "range bounds have different types %s and %s", elem, b.typ)
		}
	}
	if elem == nil {
		// Both bounds untyped or absent: an index range by default.
		elem = types.Typ[types.Size]
		if e.Lo != nil && e.Hi != nil {
			elem = types.Typ[types.Int]
		}
	}
	return &operand{mode: value, typ: &types.Range{Elem: elem}, pos: e.At}
}

// ---------------------------------------------------------------------------
// Selectors

func (c *Checker) selector(e *ast.SelectorExpr) *operand {
	// x.name(...) asks for a method first: a field and a method may
	// share a name, and the call means the method (SPEC §3).
	called := c.calleeSel == e
	c.calleeSel = nil
	if called && (e.Sel == "read" || e.Sel == "write") {
		c.markMmioRecv(e.X)
	}
	if op, ok := c.fieldSelector(e); ok {
		return op
	}
	if op, ok := c.variantSelector(e); ok {
		return op
	}
	x := c.expr(e.X, nil)
	switch x.mode {
	case invalid:
		return x
	case pkgname:
		obj := x.pkg.Scope.LookupLocal(e.Sel)
		if obj == nil || !isExported(obj) {
			if obj != nil || !c.checkCStrdupTarget(x.pkg.Package, e.Sel, e.At) {
				c.errorf(e.At, "package %s has no exported %s", x.pkg.Name, e.Sel)
			}
			return c.invalidOp(e.At)
		}
		c.info.Selections[e] = &Selection{Kind: SelPkgMember, Obj: obj}
		switch o := obj.(type) {
		case *types.Func:
			return &operand{mode: funcref, fn: o, sig: o.Sig, typ: o.Sig, pos: e.At}
		case *types.TypeName:
			c.info.Selections[e].Kind = SelType
			return &operand{mode: typexpr, typ: o.Type, pos: e.At}
		case *types.Var:
			return &operand{mode: value, typ: o.Type, pos: e.At, v: o, place: true, mutable: o.Mutable}
		case *types.UnitSym:
			return c.unitValue(o, e.At)
		case *types.VariantName:
			op := &operand{mode: variant, enum: o.Enum, variant: o.Variant, pos: e.At}
			if len(o.Variant.Fields) == 0 {
				v := c.variantValue(op, nil, nil)
				c.info.Variants[e] = &VariantInfo{Enum: v.enum, Variant: v.variant}
				return v
			}
			return op
		}
		c.errorf(e.At, "%s.%s is not a value", x.pkg.Name, e.Sel)
		return c.invalidOp(e.At)
	case typexpr:
		if tp, ok := x.typ.(*types.TypeParam); ok {
			if op := c.staticRef(tp, e); op != nil {
				return op
			}
		}
		n, ok := x.typ.(*types.Named)
		if ok && n.AssocFunc(e.Sel) != nil {
			return c.assocRef(n, n.AssocFunc(e.Sel), e)
		}
		if b, isBasic := x.typ.(*types.Basic); isBasic && c.basicAssoc[b.Kind][e.Sel] != nil {
			fn := c.basicAssoc[b.Kind][e.Sel]
			if fn.Sig == nil {
				return c.invalidOp(e.At)
			}
			c.info.Selections[e] = &Selection{Kind: SelPkgMember, Obj: fn}
			return &operand{mode: funcref, fn: fn, sig: fn.Sig, typ: fn.Sig, pos: e.At}
		}
		if ok && e.Sel == "from_bits" && types.IsSimd(n) {
			// The float lanes whose encodings a Simd of integers holds.
			return &operand{mode: convfn, typ: n, conv: "simd_from_bits", pos: e.At}
		}
		if ok && e.Sel == "wire_size" && c.wireOf(n) != nil {
			return c.wireSize(n, e)
		}
		if ok && e.Sel == "from_bits" && c.bitsOf(n) != nil {
			return &operand{mode: convfn, typ: n, conv: e.Sel, pos: e.At}
		}
		if ok && c.ioCtor(n, e) {
			return c.invalidOp(e.At)
		}
		if ok {
			if en, ok := n.Underlying().(*types.Enum); ok {
				v := en.Lookup(e.Sel)
				if v == nil && EnumOp(e.Sel) {
					if _, ok := c.ordinalEnum(n, e.At); !ok {
						return c.invalidOp(e.At)
					}
					return &operand{mode: convfn, typ: n, conv: e.Sel, pos: e.At}
				}
				if v == nil {
					c.errorf(e.At, "%s has no variant %s", n, e.Sel)
					return c.invalidOp(e.At)
				}
				op := &operand{mode: variant, enum: n, variant: v, pos: e.At}
				c.info.Selections[e] = &Selection{Kind: SelVariant, Variant: &VariantInfo{Enum: n, Variant: v}}
				if len(v.Fields) == 0 {
					// Option[string].None is of the type written: its
					// arguments are not left to be inferred.
					var want types.Type
					if len(n.Args) > 0 {
						want = n
					}
					val := c.variantValue(op, nil, want)
					c.info.Variants[e] = &VariantInfo{Enum: val.enum, Variant: val.variant}
					return val
				}
				return op
			}
		}
		if e.Sel == "rescale" {
			// A change of scale between units (docs/units.md).
			return &operand{mode: convfn, typ: x.typ, conv: e.Sel, pos: e.At}
		}
		if b, ok := x.typ.(*types.Basic); ok && b.IsFloat() && !b.IsUntyped() && len(b.Unit) == 0 && (e.Sel == "to_bits" || e.Sel == "from_bits") {
			// A float's encoding, as the unsigned integer of its
			// width (SPEC §4.4).
			return &operand{mode: convfn, typ: x.typ, conv: "float_" + e.Sel, pos: e.At}
		}
		if e.Sel == "truncate" || e.Sel == "saturate" {
			// The non-trapping narrowing conversions (SPEC §4.4).
			if !types.IsInteger(x.typ) {
				c.errorf(e.At, "%s.%s: only integer types have a %s conversion", x.typ, e.Sel, e.Sel)
				return c.invalidOp(e.At)
			}
			return &operand{mode: convfn, typ: x.typ, conv: e.Sel, pos: e.At}
		}
		if e.Sel == "add_carry" || e.Sel == "sub_borrow" {
			// Multi-word arithmetic on the carry flag (SPEC §4.3).
			if b, ok := types.Underlying(x.typ).(*types.Basic); !ok || (b.Kind != types.U32 && b.Kind != types.U64) {
				c.errorf(e.At, "%s.%s: only u32 and u64 have %s; a word of a multi-word number is one of them", x.typ, e.Sel, e.Sel)
				return c.invalidOp(e.At)
			}
			return &operand{mode: convfn, typ: x.typ, conv: e.Sel, pos: e.At}
		}
		if _, _, ok := IntOp(e.Sel); ok {
			// The arithmetic that does not trap (SPEC §4.3).
			if !types.IsInteger(x.typ) {
				c.errorf(e.At, "%s.%s: only integer types have %s", x.typ, e.Sel, e.Sel)
				return c.invalidOp(e.At)
			}
			return &operand{mode: convfn, typ: x.typ, conv: e.Sel, pos: e.At}
		}
		if lim := c.typeLimit(x.typ, e); lim != nil {
			return lim
		}
		if (e.Sel == "zero" || e.Sel == "one") && types.IsNumericMarker(x.typ) {
			// A number's T.zero() and T.one(), which a ring asks of
			// every type it takes (docs/operators.md).
			return &operand{mode: convfn, typ: x.typ, conv: e.Sel, pos: e.At}
		}
		if ok {
			if m := n.Method(e.Sel); m != nil {
				c.errorf(e.At, "%s is a method of %s and is called on a value, x.%s(...); %s has no function %s of its own", e.Sel, n, e.Sel, n, e.Sel)
				return c.invalidOp(e.At)
			}
			c.errorf(e.At, "%s has no function %s; one is declared as fn %s.%s(...) in the package of %s", n, e.Sel, n.Obj.Name(), e.Sel, n.Obj.Name())
			return c.invalidOp(e.At)
		}
		if tp, ok := x.typ.(*types.TypeParam); ok {
			c.errorf(e.At, "%s.%s calls a function %s declares on itself, and none of %s's bounds asks for one; bound it by an interface that declares fn Self.%s(...)", tp.Name, e.Sel, tp.Name, tp.Name, e.Sel)
			if e.Sel == "zero" || e.Sel == "one" {
				// A ring's T.zero() and T.one() (docs/operators.md).
				c.needsBare(tp, "ring")
			}
			return c.invalidOp(e.At)
		}
		c.errorf(e.At, "%s.%s: %s is not an enum", x.typ, e.Sel, x.typ)
		return c.invalidOp(e.At)
	case value:
	default:
		c.describeNonValue(x, "selector")
		return c.invalidOp(e.At)
	}
	if x.mmio != nil {
		if called && (e.Sel == "read" || e.Sel == "write") {
			return c.mmioMethod(e, x)
		}
		c.errorf(e.At, "%s is a register, reached by %s.read() and %s.write(v) and nothing else", exprString(x.mmio.sel), exprString(x.mmio.sel), exprString(x.mmio.sel))
		return c.invalidOp(e.At)
	}
	if dev := types.RegsOf(x.typ); dev != nil {
		if op := c.mmioSelector(e, x, dev); op != nil {
			return op
		}
	}
	if called && types.IsSimd(x.typ) && simdLaneOp(e.Sel) {
		// A shuffle, or a float's encoding, whose result type the
		// call's argument or the lane type decides (simd.go).
		return &operand{mode: convfn, typ: x.typ, conv: "simd_" + e.Sel, recv: x, pos: e.At}
	}
	// Field access, through ref or, in unsafe code, through a raw pointer.
	t := x.typ
	viaRef := false
	viaPtr := false
	viaArena := false
	if r, ok := t.(*types.Ref); ok {
		t = r.Elem
		viaRef = true
	} else if pt := types.ArenaPtr(t); pt != nil {
		// borrow T: read through, no unsafe; what is read views what the
		// borrow views.
		t = pt.Elem
		viaArena = true
	} else if pt, ok := t.(*types.Ptr); ok {
		if c.fn.unsafe == 0 {
			c.errorf(e.At, "reading through a raw pointer needs an unsafe block")
		}
		t = pt.Elem
		viaPtr = true
	}
	var fields []*types.Field
	if st, ok := types.Underlying(t).(*types.Struct); ok {
		fields = st.Fields
	}
	if isTuplePos(e.Sel) {
		// t.0: an element of a tuple is a field named by its position.
		f, fi, ok := c.tupleField(t, e)
		if !ok {
			return c.invalidOp(e.At)
		}
		fields = make([]*types.Field, fi+1)
		fields[fi] = f
	}
	if called && !isTuplePos(e.Sel) && (c.lookupMethod(x.typ, e.Sel) != nil || c.builtinMethod(x.typ, e.Sel) != "") {
		fields = nil
	}
	// A field of a @bits struct is read from the struct's word, which
	// is what the selection selects; v.bits() is the word (bits.go).
	var bitf *types.BitField
	wordCall := false
	if bl := c.bitsOf(t); bl != nil {
		word := fields
		fields = nil
		method := c.lookupMethod(x.typ, e.Sel) != nil
		if bf := bl.Field(e.Sel); bf != nil && !(called && method) {
			bitf, fields = bf, word
		} else if e.Sel == types.BitsWord && !method {
			if !called {
				c.errorf(e.At, "bits is a method of a @bits struct; call it: %s.bits()", exprString(e.X))
				return c.invalidOp(e.At)
			}
			wordCall, fields = true, word
		} else if e.Sel == "_" {
			c.errorf(e.At, "_ is a gap in %s: its bits are kept and never named; read %s.bits() for every bit", t, exprString(e.X))
			return c.invalidOp(e.At)
		}
	}
	if op := func() *operand {
		for fi, f := range fields {
			if f == nil || (bitf == nil && f.Name != e.Sel && !isTuplePos(e.Sel)) {
				continue
			}
			if !f.Pub && !(bitf != nil && bitf.Pub) && !wordCall && !c.sameOwner(t) {
				c.errorf(e.At, "field %s of %s is not exported; it can be read only inside its package", e.Sel, t)
			}
			c.info.Selections[e] = &Selection{Kind: SelField, Recv: x.typ, Index: fi, Field: f, Derefs: boolToInt(viaRef || viaPtr || viaArena), Raw: viaPtr || viaArena, Bits: bitf}
			if viaArena {
				op := *x
				op.typ = f.Type
				op.pos = e.At
				op.expr = nil
				op.borrowed = isView(f.Type) || !types.IsTrivial(f.Type)
				op.mutable = false
				op.mutRef = false
				op.closed = true
				op.arenaMut, op.arenaWhole = "", false
				if f.Mut {
					// Assigned through any borrow of the value: reading it
					// copies, and nothing borrows into it.
					op.arenaMut, op.arenaWhole = f.Name, true
					op.place = false
				}
				return &op
			}
			op := &operand{mode: value, typ: f.Type, pos: e.At, v: x.v, field: true, place: x.place}
			if viaPtr {
				op.place = true
				op.mutable = x.typ.(*types.Ptr).Mut
				op.borrowed = !types.IsTrivial(f.Type)
				op.viaRef = true
				op.field = false
				op.v = nil
				return op
			}
			if viaRef {
				op.borrowed = !types.IsTrivial(f.Type)
				op.viaRef = true
				op.mutable = x.typ.(*types.Ref).Mut
				op.field = false
				op.v = nil
				// What is read through a handle lives as long as the
				// handle stays where it is: the value holds the place
				// of the handle, and the field under it (SPEC §2.9).
				// It is rooted at no variable, since it is never moved
				// and may be assigned through whatever the variable is.
				op.srcs = fieldPlaces(c.throughOf(x), f.Name)
				if isMutHandle(x.typ) {
					for i := range op.srcs {
						op.srcs[i].mutHop = true
					}
				}
				op.tempRef = x.tempRef || x.mixed || (op.borrowed && op.srcs == nil && !x.borrowed)
				op.derefs = x.derefs
				if isMutHandle(x.typ) {
					c.throughMut(op, x, e)
				}
			} else {
				op.selectField(x, e.Sel)
				op.borrowed = x.borrowed && !types.IsTrivial(f.Type)
				op.mutable = x.mutable
				op.arenaMut = x.arenaMut
				op.tempRef = x.tempRef || (x.v == nil && !x.borrowed && !types.IsTrivial(f.Type))
				if x.v == nil && !x.borrowed && x.srcs == nil && !types.IsTrivial(f.Type) {
					// A field of a temporary. Moving it out takes the
					// temporary apart: the backends drop the fields that
					// stay behind one by one. A type with a destructor
					// is never taken apart, so its field is a borrow of
					// the temporary and lasts for the statement.
					if hasDestructor(x.typ) {
						op.borrowed = true
					} else {
						c.info.Selections[e].FromTemp = true
					}
				}
			}
			return op
		}
		return nil
	}(); op != nil {
		if wordCall {
			return &operand{mode: convfn, typ: t, conv: "bits()", pos: e.At}
		}
		if bitf != nil {
			op.typ = bitf.Type
		}
		return op
	}
	// Methods: declared, builtin, or through an interface.
	if m := c.lookupMethod(x.typ, e.Sel); m != nil {
		if m.fn != nil && !m.fn.Pub && m.fn.Pkg != nil && m.fn.Pkg != c.currentPkg() {
			// The selection goes on as if it were allowed, so that one
			// error is reported and not those that would follow it.
			c.errorf(e.At, "method %s of %s is not exported by package %s; it can be called only there. Declare it pub fn, or call an exported method that does this", e.Sel, t, m.fn.Pkg.Name)
		}
		c.info.Selections[e] = &Selection{Kind: SelMethod, Recv: x.typ, Method: m.fn, Sig: m.sig, Dynamic: m.dynamic, Derefs: m.derefs}
		return &operand{mode: funcref, fn: m.fn, sig: m.sig, typ: m.sig, recv: x, method: m, pos: e.At, sel: e}
	}
	if b := c.builtinMethod(x.typ, e.Sel); b != "" {
		c.info.Selections[e] = &Selection{Kind: SelBuiltin, Recv: x.typ, Builtin: b}
		return &operand{mode: builtinfn, builtin: b, recv: x, pos: e.At}
	}
	if msg := c.handleDeep(x.typ, e.Sel, secretText(e.X), "write c."+e.Sel); msg != "" {
		c.errorf(e.At, "%s", msg)
	} else if c.printDests[e] {
		c.errorf(e.At, "print writes its line with the destination's write(data: string), as an io.Writer has, and %s has no write; os.stderr(), a file and a socket have one", x.typ)
	} else if n, ok := x.typ.(*types.Named); ok && n.Origin() == c.optionType && (e.Sel == "unwrap" || e.Sel == "expect" || e.Sel == "unwrap_or" || e.Sel == "get" || e.Sel == "value") {
		c.errorf(e.At, "%s has no method %s: an Option gives its value with or, x or a default, x or panic(\"why\"), or with if let Some(v) = x", x.typ, e.Sel)
	} else if why := c.unmetMethod(x.typ, e.Sel); why != "" {
		c.errorf(e.At, "%s has no method %s: %s", x.typ, e.Sel, why)
	} else if _, ok := types.Underlying(t).(*types.Struct); ok {
		c.errorf(e.At, "%s has no field or method %s", t, e.Sel)
	} else {
		c.errorf(e.At, "%s has no method %s", x.typ, e.Sel)
	}
	return c.invalidOp(e.At)
}

// bracesFix is the edit that makes P(x: 1, y: 2) the literal it means,
// P{ x: 1, y: 2 }, or nil when the parentheses are not where the call
// says.
func (c *Checker) bracesFix(e *ast.CallExpr) *token.Fix {
	src := c.srcs[c.file]
	end := e.End.Offset
	if src == nil || end >= len(src) || src[end] != ')' {
		return nil
	}
	open := e.Args[0].At.Offset - 1
	for open > 0 && (src[open] == ' ' || src[open] == '\t') {
		open--
	}
	if open < 0 || src[open] != '(' {
		return nil
	}
	return &token.Fix{Title: "Write the struct literal", Edits: []token.Edit{
		{File: c.file, Off: open, End: open + 1, New: "{ "},
		{File: c.file, Off: end, End: end + 1, New: " }"},
	}}
}

// foreignWords are those of foreignNames that are one word in deox,
// the edit deox fix makes.
var foreignWords = map[string]string{
	"null": "None", "NULL": "None", "nullptr": "None", "undefined": "None",
	"True": "true", "False": "false",
}

// foreignNames are names other languages have for what deox writes
// another way, as a newcomer types them: the word to write, for the
// undefined-name error. Only exact spellings: a program's own name of
// the same spelling is found before this is read.
var foreignNames = map[string]string{
	"null":      "None for an absent value (an Option)",
	"NULL":      "None for an absent value (an Option)",
	"nullptr":   "None for an absent value (an Option)",
	"undefined": "None for an absent value (an Option)",
	"True":      "true",
	"False":     "false",
	"self":      "the receiver's name, as fn (p: Point) norm() names p",
	"this":      "the receiver's name, as fn (p: Point) norm() names p",
}

// isTuplePos reports whether the name of a selector is a tuple
// position, as the parser writes one: decimal digits.
func isTuplePos(sel string) bool {
	return sel != "" && sel[0] >= '0' && sel[0] <= '9'
}

// tupleField resolves t.N on a value of type t (a handle already looked
// through): the element as a field under the name the backends give it,
// and its index.
func (c *Checker) tupleField(t types.Type, e *ast.SelectorExpr) (*types.Field, int, bool) {
	tt, ok := types.Underlying(t).(*types.Tuple)
	if !ok {
		c.errorf(e.At, "%s is not a tuple; .%s selects an element of one", t, e.Sel)
		return nil, 0, false
	}
	n, err := strconv.Atoi(e.Sel)
	if err != nil || n >= len(tt.Elems) {
		c.errorf(e.At, "%s has %d elements, numbered from 0; there is no .%s", t, len(tt.Elems), e.Sel)
		return nil, 0, false
	}
	return &types.Field{Name: "_" + e.Sel, Type: tt.Elems[n], Pub: true}, n, true
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// sameOwner reports whether t is declared in the package being checked.
func (c *Checker) sameOwner(t types.Type) bool {
	n, ok := t.(*types.Named)
	if !ok {
		return true
	}
	return c.fn != nil && c.fn.scope != nil && n.Obj.Pkg != nil && c.currentPkg() == n.Obj.Pkg
}

func (c *Checker) currentPkg() *types.Package {
	for s := c.fn.scope; s != nil; s = s.Parent {
		for _, p := range c.pkgs {
			if p.Scope == s {
				return p.Package
			}
		}
	}
	return nil
}

// builtinMethod names the universal methods: len on strings, bytes, arrays
// and slices; copy on everything copyable.
func (c *Checker) builtinMethod(t types.Type, name string) string {
	switch name {
	case "copy":
		return "copy"
	case "upgrade":
		// Refused (handlespell.go): on any handle, so that a former
		// weak link, now written as one, is told what to write.
		switch t.(type) {
		case *types.Ref:
			return "upgrade"
		}
	case "len":
		switch u := types.Underlying(t).(type) {
		case *types.Basic:
			if u.Kind == types.String || u.Kind == types.Bytes {
				return "len"
			}
		case *types.Array, *types.Slice:
			return "len"
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// Index

// indexedLiteralWant is the type to expect of an array literal that is
// indexed or sliced where it is written, given the type wanted of the
// result: `[[1, 2], [3, 4]][..]` wanted as a [][2]u32 is a literal of
// [2]u32, and its numbers are typed by that rather than defaulting to
// int. It is nil when e is not such a literal or want says nothing.
func indexedLiteralWant(e *ast.IndexExpr, want types.Type) types.Type {
	if want == nil || len(e.Index) != 1 {
		return nil
	}
	x := e.X
	for {
		p, ok := x.(*ast.ParenExpr)
		if !ok {
			break
		}
		x = p.X
	}
	lit, ok := x.(*ast.ArrayLit)
	if !ok || lit.Type != nil {
		return nil
	}
	n := int64(len(lit.Elems))
	if _, ok := e.Index[0].(*ast.RangeExpr); ok {
		if s, ok := types.Underlying(want).(*types.Slice); ok {
			return &types.Array{Len: n, Elem: s.Elem}
		}
		return nil
	}
	// Only where the element must have exactly the wanted type: nothing
	// converts into a number, an array or a tuple.
	switch u := types.Underlying(want).(type) {
	case *types.Basic:
		if u.Kind == types.Invalid || u.IsUntyped() {
			return nil
		}
		return &types.Array{Len: n, Elem: want}
	case *types.Array, *types.Tuple:
		return &types.Array{Len: n, Elem: want}
	}
	return nil
}

func (c *Checker) index(e *ast.IndexExpr, want types.Type) *operand {
	// The collection is located, then the index is evaluated: a borrow
	// read through a ref mut handle may have to count itself meanwhile.
	before := c.snapshot()
	c.openXl(XlOp{Expr: e})
	defer c.closeXl()
	x := c.expr(e.X, indexedLiteralWant(e, want))
	switch x.mode {
	case invalid:
		return x
	case typexpr:
		return c.instantiateType(x, e)
	case funcref:
		return c.instantiateFunc(x, e)
	case value:
	default:
		c.describeNonValue(x, "index")
		return c.invalidOp(e.At)
	}
	if x.mmio != nil {
		return c.mmioIndex(e, x)
	}
	if op, done := c.userIndex(e, x, before, want); done {
		return op
	}
	if len(e.Index) != 1 {
		c.errorf(e.At, "indexing takes one index")
		return c.invalidOp(e.At)
	}
	if c.isMap(x.typ) {
		return c.mapIndex(e, x)
	}
	m0 := c.xlMark()
	ix := c.valueExpr(e.Index[0], nil, "index")
	if ix.mode == invalid {
		return ix
	}
	if c.secretIndex(e, ix) {
		return c.invalidOp(e.At)
	}
	c.checkHeldAcross(x, "the collection being indexed", e.Index[0])
	c.holdOps(XlOp{Expr: e}, []xlItem{
		{op: x, expr: e.X, typ: x.typ},
		{op: ix, expr: e.Index[0], typ: ix.typ, chg: [2]int{m0, c.xlMark()}},
	}, false, true)
	var elem types.Type
	switch u := types.Underlying(x.typ).(type) {
	case *types.Array:
		elem = u.Elem
	case *types.Slice:
		elem = u.Elem
	case *types.Basic:
		if u.Kind == types.String || u.Kind == types.Bytes {
			elem = types.Typ[types.U8]
		}
	}
	if elem == nil && c.isList(x.typ) {
		elem = x.typ.(*types.Named).Args[0]
	}
	if elem == nil {
		// A lane of a Simd, to read or to assign (docs/simd.md).
		elem = vecIndexElem(x.typ)
		if _, isRange := ix.typ.(*types.Range); isRange && elem != nil {
			c.errorf(e.At, "a %s is not sliced; convert it to an array of its lanes first", x.typ)
			return c.invalidOp(e.At)
		}
	}
	if elem == nil {
		if n, ok := x.typ.(*types.Named); ok && n.Method("update") != nil {
			c.errorf(e.At, "cannot index %s; read with get(k), and change a value in place with update(k, fn(v) { ... })", x.typ)
			return c.invalidOp(e.At)
		}
		if _, ok := x.typ.(*types.Named); ok {
			it := ix.typ
			if b, ok := it.(*types.Basic); ok && b.IsUntyped() {
				it = types.Typ[types.Size]
			}
			c.errorf(e.At, "cannot index %s; a method fn (m: %s) index(i: %s) -> borrow E defines m[i] on it", x.typ, x.typ, it)
			return c.invalidOp(e.At)
		}
		c.errorf(e.At, "cannot index %s", x.typ)
		return c.invalidOp(e.At)
	}
	if r, ok := ix.typ.(*types.Range); ok {
		if !types.Identical(r.Elem, types.Typ[types.Size]) && !types.Identical(r.Elem, types.Typ[types.Int]) && !types.Identical(r.Elem, types.Typ[types.Offset]) {
			c.errorf(ix.pos, "slice bounds must be size, not %s", r.Elem)
		}
		var st types.Type = &types.Slice{Elem: elem}
		if b, ok := types.Underlying(x.typ).(*types.Basic); ok {
			st = b // a substring shares the buffer and stays a string
		}
		op := &operand{mode: value, typ: st, pos: e.At, borrowed: true, v: x.v, tempRef: x.tempRef || (x.v == nil && !x.borrowed), place: x.place, mutable: x.mutable}
		op.endPath(x)
		return op
	}
	if !types.Identical(ix.typ, types.Typ[types.Offset]) {
		// An offset indexes too: a negative one is out of range, and the
		// one check that catches an index past the end catches it.
		c.assignTo(ix, types.Typ[types.Size], "index", ix.pos)
	}
	op := &operand{mode: value, typ: elem, pos: e.At, place: true, mutable: x.mutable,
		borrowed: !types.IsTrivial(elem), v: x.v, field: true, tempRef: !types.IsTrivial(elem) && isTemp(x)}
	// Two indices cannot be told apart: an element is all of x.
	op.endPath(x)
	return op
}

// builtinIndexed reports whether t is indexed by the language itself:
// an array, a slice, a string, a List, a Map or a Simd, whose elements
// are places. Any other named type is indexed by its index method.
func (c *Checker) builtinIndexed(t types.Type) bool {
	switch u := types.Underlying(t).(type) {
	case *types.Array, *types.Slice:
		return true
	case *types.Basic:
		return u.Kind == types.String || u.Kind == types.Bytes
	}
	return c.isList(t) || c.isMap(t) || vecIndexElem(t) != nil
}

// indexMethod finds index on t, and says whether it has the shape of
// the method behind m[i, j] (docs/operators.md): the receiver and the
// indices borrowed, no type parameter, at least one index, and a
// borrow returned, derived from the receiver as a returned borrow is
// (SPEC §2.9).
func (c *Checker) indexMethod(t types.Type) (fn *types.Func, sig *types.Signature, ok bool) {
	n, isNamed := t.(*types.Named)
	if !isNamed {
		return nil, nil, false
	}
	m := c.lookupMethod(n, "index")
	if m == nil || m.fn == nil || m.dynamic || m.sig == nil {
		return nil, nil, false
	}
	sig = m.sig
	if sig.Recv == nil || sig.Recv.Mode != ast.Borrow || len(sig.TypeParams) != 0 || len(sig.Params) == 0 ||
		sig.Result == nil || !sig.ResultBorrow {
		return m.fn, sig, false
	}
	for _, p := range sig.Params {
		if p.Mode != ast.Borrow {
			return m.fn, sig, false
		}
	}
	return m.fn, sig, true
}

// userIndex checks m[i, j] on a named type that the language does not
// index, as the call m.index(i, j) of the type's index method, as
// userOperator does for a + b: the call is recorded in OpCalls and the
// backends compile it. The result is the method's returned borrow, so
// a let of it borrows from m. It is read only: an element assigned
// needs index_mut. It returns false for a type the language indexes.
func (c *Checker) userIndex(e *ast.IndexExpr, x *operand, before moveState, want types.Type) (*operand, bool) {
	t := x.typ
	if r, isRef := t.(*types.Ref); isRef {
		t = r.Elem // h[i, j] through a handle: the object's index
	}
	if _, ok := t.(*types.Named); !ok || c.builtinIndexed(t) {
		return nil, false
	}
	fn, sig, ok := c.indexMethod(t)
	if fn == nil {
		return nil, false // cannot index, said by index
	}
	written := exprString(e.X) + "[" + strings.Join(exprStrings(e.Index), ", ") + "]"
	if !ok {
		c.errorf(e.At, "%s has a method index, declared at %s, that %s cannot call: the method behind m[i, j] is fn (m: %s) index(i: I, j: J) -> borrow E, its receiver and indices borrowed, its result a borrow of m; call this one by name", t, fn.Pos(), written, t)
		return c.invalidOp(e.At), true
	}
	for _, ix := range e.Index {
		if _, isRange := ix.(*ast.RangeExpr); isRange {
			c.errorf(ix.Pos(), "a range slices an array, a slice, a string or a List, and %s's index takes %s; call a method of %s for a part of it", t, indexParams(sig), t)
			return c.invalidOp(e.At), true
		}
	}
	if len(e.Index) != len(sig.Params) {
		what := "indices"
		if len(sig.Params) == 1 {
			what = "index"
		}
		c.errorf(e.At, "%s: %s's index takes %d %s, %s, not %d", written, t, len(sig.Params), what, indexParams(sig), len(e.Index))
		return c.invalidOp(e.At), true
	}
	c.restore(before)
	call := &ast.CallExpr{At: e.At, Fun: &ast.SelectorExpr{At: e.At, X: e.X, Sel: "index"}, End: e.At}
	for _, ix := range e.Index {
		call.Args = append(call.Args, &ast.Arg{At: ix.Pos(), Value: ix})
	}
	c.info.OpCalls[e] = call
	op := c.expr(call, want)
	if r, isRef := x.typ.(*types.Ref); isRef && r.Mut && op.mode == value {
		// An element of the object behind a ref mut handle is a place
		// to change, as a field through the handle is.
		op.place, op.mutable, op.viaRef = true, true, true
	}
	return op, true
}

// changeIndex is told that the place e is about to be changed: what
// says how, for the message. Where e is reached through m[i, j] on a
// user type, by fields and built-in indexing, that index changes an
// element and is the call of index_mut instead of index: it is
// recorded in IndexMuts, the call typed as the address it returns, and
// its arguments are the ones the index call was checked with, so
// nothing is evaluated or moved twice. It reports false, having said
// why, when the type has no index_mut.
func (c *Checker) changeIndex(e ast.Expr, what string) bool {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
			continue
		case *ast.SelectorExpr:
			sel := c.info.Selections[x]
			if sel == nil || sel.Kind != SelField || sel.Raw {
				return true
			}
			e = x.X
			continue
		case *ast.IndexExpr:
			if call := c.info.OpCalls[x]; call != nil {
				return c.useIndexMut(x, call, what)
			}
			if len(x.Index) != 1 {
				return true
			}
			if _, isRange := x.Index[0].(*ast.RangeExpr); isRange {
				return true
			}
			e = x.X
			continue
		}
		return true
	}
}

// useIndexMut makes x, m[i, j] read by the call index of a user type,
// the call m.index_mut(i, j) because its element is changed.
func (c *Checker) useIndexMut(x *ast.IndexExpr, read *ast.CallExpr, what string) bool {
	if c.info.IndexMuts[x] != nil {
		return true
	}
	ci := c.info.Calls[read]
	rt := c.info.Types[x.X]
	if ci == nil || ci.Fn == nil || rt == nil {
		return true
	}
	written := exprString(x.X) + "[" + strings.Join(exprStrings(x.Index), ", ") + "]"
	m := c.lookupMethod(rt, "index_mut")
	if m == nil || m.fn == nil || m.sig == nil || !m.sig.ResultMut {
		t := types.Type(rt)
		if r, ok := t.(*types.Ref); ok {
			t = r.Elem
		}
		is := ci.Sig
		c.errorf(x.At, "%s has index but no index_mut, so %s is read and not %s; declare fn (m: mut %s) index_mut%s -> mut %s", t, written, what, t, indexParams(is), is.Result)
		return false
	}
	if r, ok := rt.(*types.Ref); ok && !r.Mut {
		c.errorf(x.At, "cannot change %s through ref %s: index_mut takes its receiver by mut and the object is immutable; use shared for a mutable object", written, r.Elem)
		return false
	}
	sig := *m.sig
	sig.Result = &types.Ptr{Elem: m.sig.Result, Mut: true}
	sig.ResultBorrow, sig.ResultMut, sig.From = false, false, ""
	call := &ast.CallExpr{At: x.At, Fun: &ast.SelectorExpr{At: x.At, X: x.X, Sel: "index_mut"}, End: x.At}
	for _, ix := range x.Index {
		call.Args = append(call.Args, &ast.Arg{At: ix.Pos(), Value: ix})
	}
	mci := *ci
	mci.Fn, mci.Sig = m.fn, &sig
	c.info.Calls[call] = &mci
	c.info.Types[call] = sig.Result
	c.info.IndexMuts[x] = call
	return true
}

// placeReturn checks what an index_mut returns: a place reached from
// its mut receiver by fields and built-in indexing, or through another
// type's index_mut, which the backends return as its address. The
// borrow ends with the statement that indexes, so nothing else (a
// local, a temporary, another parameter) can be what it points to.
func (c *Checker) placeReturn(e ast.Expr, op *operand) {
	recv := ""
	if c.fn.fn != nil && c.fn.fn.Decl != nil && c.fn.fn.Decl.Receiver != nil {
		recv = c.fn.fn.Decl.Receiver.Name
	}
	if !c.changeIndex(e, "returned") {
		return
	}
	bad := func() {
		c.errorf(e.Pos(), "index_mut returns a place in its receiver, a field or an element reached from %s, and not a local, a temporary or another parameter: the place is changed where m[i, j] is written, after index_mut has returned", recv)
	}
	for x := e; ; {
		switch y := x.(type) {
		case *ast.ParenExpr:
			x = y.X
			continue
		case *ast.SelectorExpr:
			sel := c.info.Selections[y]
			if sel == nil || sel.Kind != SelField || sel.Raw || sel.Derefs > 0 {
				bad()
				return
			}
			x = y.X
			continue
		case *ast.IndexExpr:
			if c.info.OpCalls[y] != nil && c.info.IndexMuts[y] == nil {
				bad()
				return
			}
			if len(y.Index) == 1 {
				if _, isRange := y.Index[0].(*ast.RangeExpr); isRange {
					bad()
					return
				}
			}
			if b, ok := types.Underlying(c.info.Types[y.X]).(*types.Basic); ok && (b.Kind == types.String || b.Kind == types.Bytes) {
				bad()
				return
			}
			x = y.X
			continue
		case *ast.Ident:
			v, ok := c.info.Uses[y].(*types.Var)
			if !ok || !v.IsParam || y.Name != recv || recv == "" {
				bad()
				return
			}
		default:
			bad()
			return
		}
		break
	}
	if !op.place || !op.mutable {
		bad()
		return
	}
	c.checkMutableOp(op, "return a mutable borrow of", e.Pos())
	c.info.PlaceReturns[e] = true
}

// indexParams writes the indices an index method takes, for messages:
// (i: size, j: size).
func indexParams(sig *types.Signature) string {
	params := make([]string, len(sig.Params))
	for i, p := range sig.Params {
		params[i] = fmt.Sprintf("%s: %s", p.Name, p.Type)
	}
	return "(" + strings.Join(params, ", ") + ")"
}

// isTemp reports whether what is reached inside x dies with the
// statement: x is a temporary, or is rooted at no variable and holds no
// place, as a call's result is.
func isTemp(x *operand) bool {
	return x.tempRef || x.mixed || (x.v == nil && x.srcs == nil)
}

// isMap reports whether t is an instance of the prelude Map.
func (c *Checker) isMap(t types.Type) bool {
	n, ok := t.(*types.Named)
	return ok && c.mapType != nil && n.Origin() == c.mapType && len(n.Args) == 2
}

// mapIndex checks m[k]. Where it reads, or names a place to change, the
// key is borrowed for the lookup and the result is the stored value
// under the rules of a list element; a key that is absent traps when
// the program runs. As the whole target of a plain assignment it is
// m.insert(k, v) instead: the key moves in.
func (c *Checker) mapIndex(e *ast.IndexExpr, x *operand) *operand {
	mt := x.typ.(*types.Named)
	kt, vt := mt.Args[0], mt.Args[1]
	store := c.storeIndex == e
	if _, ok := e.Index[0].(*ast.RangeExpr); ok {
		c.errorf(e.At, "a map has no ranges; index it with one key")
		return c.invalidOp(e.At)
	}
	m0 := c.xlMark()
	k := c.valueExpr(e.Index[0], kt, "key")
	if k.mode == invalid {
		return k
	}
	c.fixOpen(k, kt)
	c.assignTo(k, kt, "key", k.pos)
	c.checkHeldAcross(x, "the map being indexed", e.Index[0])
	// The lookup hashes and compares keys, which a key type may do
	// with methods of its own.
	c.holdOps(XlOp{Expr: e}, []xlItem{
		{op: x, expr: e.X, typ: x.typ},
		{op: k, expr: e.Index[0], typ: k.typ, chg: [2]int{m0, c.xlMark()}},
	}, false, false)
	if store {
		c.consume(k, "store the key of this assignment")
		c.info.MapStores[e] = mt
	}
	op := &operand{mode: value, typ: vt, pos: e.At, place: true, mutable: x.mutable,
		borrowed: !types.IsTrivial(vt), v: x.v, field: true, tempRef: !types.IsTrivial(vt) && isTemp(x)}
	// As with a list element, a value in the map is all of the map: an
	// insert may move every one of them.
	op.endPath(x)
	return op
}

// isList reports whether t is an instance of the prelude List.
func (c *Checker) isList(t types.Type) bool {
	n, ok := t.(*types.Named)
	return ok && c.listType != nil && n.Origin() == c.listType && len(n.Args) == 1
}

func (c *Checker) typeArgs(e *ast.IndexExpr) []types.Type {
	var args []types.Type
	for _, ix := range e.Index {
		args = append(args, c.typeArg(ix))
	}
	return args
}

// typeArg reads one explicit type argument, which the parser hands over
// as an expression: a type, an integer constant, or a parenthesised
// tuple of types such as List[(u8, u8)].with_capacity(n), whose
// elements are read the same way.
func (c *Checker) typeArg(ix ast.Expr) types.Type {
	switch a := ix.(type) {
	case *ast.TypeExpr:
		return c.typeOf(a.T, c.fn.scope)
	case *ast.BasicLit:
		if a.Kind == token.INT {
			v, ok := bigConst(a.Lit)
			if !ok {
				c.errorf(a.Pos(), "%s", notConstArg(a.Lit))
				v = new(big.Int)
			}
			c.info.Types[a] = types.Typ[types.Size] // for hover
			return types.NewConst(v)
		}
		c.errorf(a.Pos(), "a type argument must be a type or an integer constant")
		return types.Typ[types.Invalid]
	case *ast.ParenExpr:
		return c.typeArg(a.X)
	case *ast.TryExpr:
		// f[int?](x): T? where a type is parsed as an expression.
		return c.preludeInst(c.optionType, []types.Type{c.typeArg(a.X)}, []token.Pos{a.X.Pos()})
	case *ast.TupleLit:
		// As typeOf reads a TupleType: what a tuple may not hold is
		// refused at the element.
		t := &types.Tuple{}
		for _, el := range a.Elems {
			et := c.typeArg(el)
			c.noViewIn(et, "a tuple", el.Pos())
			t.Elems = append(t.Elems, et)
		}
		return t
	case *ast.RefExpr, *ast.UnaryExpr:
		// G[*T], and in a tuple G[(int, shared N)]: the parser leaves
		// an expression, which is a value where the brackets index,
		// xs[*p] or m[(1, *p)] (parseBracketArg), and here is the type
		// it spells.
		if t := parser.ExprAsType(ix); t != nil {
			typ := c.typeOf(t, c.fn.scope)
			if typ != types.Typ[types.Invalid] {
				// The names in it as the tree has them, for hover and
				// rename: typeOf saw only the type spelled from them.
				switch a := ix.(type) {
				case *ast.RefExpr:
					c.typeArg(a.X)
				case *ast.UnaryExpr:
					c.typeArg(a.X)
				}
			}
			return typ
		}
	}
	if id, ok := ix.(*ast.Ident); ok {
		// A type argument is a place where only a type can stand: a
		// function or a variable of the same name does not hide it.
		// So does a constant parameter passed on, zeroed[N](), which is
		// a value anywhere else.
		if obj, _ := typeNamed(c.fn.scope, id.Name); obj != nil {
			tn := obj.(*types.TypeName)
			tp, _ := tn.Type.(*types.TypeParam)
			if c.fn.scope.Lookup(id.Name) != obj || (tp != nil && tp.IsConst()) {
				c.info.Uses[id] = obj
				return tn.Type
			}
		}
	}
	op := c.expr(ix, nil)
	if op.mode != typexpr {
		c.errorf(ix.Pos(), "expected a type argument")
		return types.Typ[types.Invalid]
	}
	return op.typ
}

// typeLimit handles the constants of a numeric type: T.max and T.min,
// the largest and the smallest value of an integer type and the
// largest and the most negative finite value of a float type, and
// T.epsilon, the gap between 1 and the next float. Each is the literal
// it stands for, so it costs what a literal costs. It returns nil for
// anything else.
func (c *Checker) typeLimit(t types.Type, e *ast.SelectorExpr) *operand {
	b, ok := types.Underlying(t).(*types.Basic)
	if !ok || b.IsUntyped() {
		return nil
	}
	text, neg, kind := "", false, token.INT
	switch {
	case b.IsInteger() && e.Sel == "max":
		text = intMax(b).String()
	case b.IsInteger() && e.Sel == "min" && b.IsUnsigned():
		text = "0"
	case b.IsInteger() && e.Sel == "min":
		lo := intMax(b)
		text, neg = lo.Add(lo, big.NewInt(1)).String(), true
	case b.IsFloat() && (e.Sel == "max" || e.Sel == "min" || e.Sel == "epsilon"):
		kind = token.FLOAT
		wide := b.IsDouble()
		switch {
		case b.IsHalf() && e.Sel == "epsilon":
			text = strconv.FormatFloat(types.HalfEpsilon(b.Kind), 'g', -1, 64)
		case b.IsHalf():
			text = strconv.FormatFloat(types.HalfMax(b.Kind), 'g', -1, 64)
		case e.Sel == "epsilon" && wide:
			text = "2.220446049250313e-16"
		case e.Sel == "epsilon":
			text = "1.1920928955078125e-7"
		case wide:
			text = "1.7976931348623157e308"
		default:
			text = "3.4028234663852886e38"
		}
		neg = e.Sel == "min"
	case b.IsInteger() && e.Sel == "epsilon":
		c.errorf(e.At, "%s.epsilon: only a float type has an epsilon; an integer type has %s.min and %s.max", t, t, t)
		return c.invalidOp(e.At)
	default:
		return nil
	}
	var lit ast.Expr = &ast.BasicLit{At: e.At, Kind: kind, Lit: text}
	if neg {
		lit = &ast.UnaryExpr{At: e.At, Op: token.SUB, X: lit}
	}
	op := c.expr(lit, t)
	if op.mode == invalid {
		return op
	}
	c.recordType(op, t)
	c.info.Selections[e] = &Selection{Kind: SelConst, Recv: t, Const: lit}
	return &operand{mode: value, typ: t, pos: e.At}
}

// funcDisplay is the name a message gives fn: a function declared on a
// type goes by both names, Type.name.
func funcDisplay(fn *types.Func) string {
	if fn.Recv != nil && fn.Sig != nil && fn.Sig.Recv == nil {
		return fn.Recv.Obj.Name() + "." + fn.Name()
	}
	return fn.Name()
}

// assocRef is the function fn declared on the type n, reached as
// n.name. Type arguments written on the type, List[int].filled, bind
// the parameters the function shares with it; the rest are inferred at
// the call like those of any generic function.
func (c *Checker) assocRef(n *types.Named, fn *types.Func, e *ast.SelectorExpr) *operand {
	if !fn.Pub && fn.Pkg != c.currentPkg() {
		c.errorf(e.At, "%s.%s is not exported by package %s", n.Obj.Name(), e.Sel, fn.Pkg.Name)
		return c.invalidOp(e.At)
	}
	if fn.Sig == nil {
		return c.invalidOp(e.At) // its declaration has its own error
	}
	c.info.Selections[e] = &Selection{Kind: SelPkgMember, Obj: fn}
	c.ensureModes(fn)
	op := &operand{mode: funcref, fn: fn, sig: fn.Sig, typ: fn.Sig, pos: e.At}
	if len(n.Args) == 0 {
		return op
	}
	if len(n.Args) > len(fn.Sig.TypeParams) {
		// A type built with more arguments than it takes, as a list
		// literal naming two element types: that has its own error.
		return c.invalidOp(e.At)
	}
	op.binds = map[*types.TypeParam]types.Type{}
	for i, a := range n.Args {
		// The function may ask more of a parameter than the type does.
		c.checkTypeArg(fn.Sig.TypeParams[i], a, e.At)
		op.binds[fn.Sig.TypeParams[i]] = a
	}
	if len(n.Args) == len(fn.Sig.TypeParams) {
		inst := types.Subst(fn.Sig, op.binds).(*types.Signature)
		inst.TypeParams = nil
		op.sig, op.typ = inst, inst
	}
	return op
}

func (c *Checker) instantiateType(x *operand, e *ast.IndexExpr) *operand {
	n, ok := x.typ.(*types.Named)
	if !ok || len(n.TypeParams) == 0 {
		c.errorf(e.At, "%s is not generic", x.typ)
		return c.invalidOp(e.At)
	}
	if len(e.Index) != len(n.TypeParams) {
		c.errorf(e.At, "%s takes %d type argument(s), %d given", n, len(n.TypeParams), len(e.Index))
		return c.invalidOp(e.At)
	}
	args := make([]types.Type, len(e.Index))
	for i, ix := range e.Index {
		if tp := n.TypeParams[i]; tp.Unit != nil {
			// Vec3[m / s]{...}: a unit, read as one.
			if args[i] = c.unitArg(tp, ix); args[i] == nil {
				return c.invalidOp(e.At)
			}
			continue
		}
		args[i] = c.typeArg(ix)
		c.checkTypeArg(n.TypeParams[i], args[i], ix.Pos())
	}
	inst := n.Instantiate(args)
	if !c.checkSimdShape(inst, e.At) {
		return c.invalidOp(e.At)
	}
	for i, tp := range n.TypeParams {
		c.noteHandleArg(tp, args[i], inst.String, e.At)
	}
	return &operand{mode: typexpr, typ: inst, pos: e.At}
}

func (c *Checker) instantiateFunc(x *operand, e *ast.IndexExpr) *operand {
	sig := x.sig
	if len(sig.TypeParams) == 0 {
		c.errorf(e.At, "%s is not generic", funcDisplay(x.fn))
		return c.invalidOp(e.At)
	}
	// A function declared on a generic type already has the type's
	// arguments: List[int].convert[string] gives it its own.
	m := map[*types.TypeParam]types.Type{}
	var open []*types.TypeParam
	for _, tp := range sig.TypeParams {
		if b, ok := x.binds[tp]; ok {
			m[tp] = b
		} else {
			open = append(open, tp)
		}
	}
	// A unit parameter takes a unit, mean[m / s](xs), read as one.
	var args []types.Type
	for i, ix := range e.Index {
		if i < len(open) && open[i].Unit != nil {
			a := c.unitArg(open[i], ix)
			if a == nil {
				return c.invalidOp(e.At)
			}
			args = append(args, a)
		} else {
			args = append(args, c.typeArg(ix))
		}
	}
	if len(args) != len(open) {
		c.errorf(e.At, "%s takes %d type argument(s), %d given", funcDisplay(x.fn), len(open), len(args))
		return c.invalidOp(e.At)
	}
	for i, a := range args {
		c.checkTypeArg(open[i], a, e.Index[i].Pos())
		m[open[i]] = a
	}
	inst := types.Subst(sig, m).(*types.Signature)
	inst.TypeParams = nil
	return &operand{mode: funcref, fn: x.fn, sig: inst, typ: inst, recv: x.recv, method: x.method, pos: e.At, binds: m}
}

// ---------------------------------------------------------------------------
// Calls

func (c *Checker) call(e *ast.CallExpr, want types.Type) *operand {
	// A borrow an operand reads through a ref mut handle may have to
	// count itself until the call returns (holdOps).
	c.openXl(XlOp{Expr: e})
	defer c.closeXl()
	// println(a, b) becomes println of one string, and print(x, to: w)
	// the call it stands for (printto.go).
	// The calls that stand for the arguments left to their defaults
	// are built by each check of the call (defaultArg): a body checked
	// again must not leave the first check's in the tree.
	e.Defaults = nil
	c.printArgs(e)
	printed := c.printTo(e)
	op := c.call0(e, want)
	if printed {
		c.printDest(e)
	}
	c.checkSimdCall(e)
	c.checkCpuCall(e)
	return op
}

func (c *Checker) call0(e *ast.CallExpr, want types.Type) *operand {
	if op, ok := c.variantIs(e); ok {
		return op
	}
	if op, ok := c.commandArg(e); ok {
		return op
	}
	if op, ok := c.fieldGet(e); ok {
		return op
	}
	if op, ok := c.arenaMake(e, want); ok {
		return op
	}
	if t := c.tupleType(e.Fun); t != nil {
		// (int, string)(p): a tuple type written as a conversion.
		return c.conversion(&operand{mode: typexpr, typ: t, pos: e.Fun.Pos()}, e, want)
	}
	if id, ok := e.Fun.(*ast.Ident); ok {
		if vn := wantedVariant(id.Name, want); vn != nil {
			// Str(s) where a Reply is wanted: Reply.Str(s).
			c.info.Uses[id] = vn
			return c.variantValue(&operand{mode: variant, enum: vn.Enum, variant: vn.Variant, pos: id.At}, e, want)
		}
		if vn, ok := c.fn.scope.Lookup(id.Name).(*types.VariantName); ok && len(vn.Variant.Fields) > 0 {
			// Ok(x) is the variant called, where a bare Ok is a value.
			c.info.Uses[id] = vn
			return c.variantValue(&operand{mode: variant, enum: vn.Enum, variant: vn.Variant, pos: id.At}, e, want)
		}
		if c.fn.scope.Lookup(id.Name) == nil {
			if op := c.bareTail(e, id, e); op != nil {
				return op
			}
			if want != nil && c.undefinedVariant(id, want) {
				// A(x) where another type is expected: the variant's
				// enum is named, and the arguments still checked.
				for _, a := range e.Args {
					c.expr(a.Value, nil)
				}
				return c.invalidOp(id.At)
			}
		}
		if op, ok := c.enumerateValue(e, id); ok {
			return op
		}
	}
	if sel, ok := e.Fun.(*ast.SelectorExpr); ok {
		c.calleeSel = sel
	}
	callee := c.expr(e.Fun, nil)
	c.calleeSel = nil
	switch callee.mode {
	case invalid:
		for _, a := range e.Args {
			c.expr(a.Value, nil)
		}
		return callee
	case typexpr, convfn:
		return c.conversion(callee, e, want)
	case variant:
		return c.variantValue(callee, e, want)
	case builtinfn:
		return c.builtinCall(callee, e)
	case funcref:
		if isGPU(callee.fn, "Device", "run") && callee.recv != nil {
			return c.kernelRun(callee, e, want)
		}
		if f := callee.fn; f != nil && f.Builtin && f.Pkg != nil && f.Pkg.Path == "units" && f.Name() == "name" {
			return c.unitName(e)
		}
		if op, ok := c.ctInstrCall(callee, e, want); ok {
			return op
		}
		if f := callee.fn; f != nil && f.Builtin && f.Pkg != nil && f.Pkg.Name == "prelude" && f.Recv == nil && f.Name() == "declassify" {
			if op, ok := c.declassifyLanes(e); ok {
				return op
			}
		}
		op := c.callSig(callee, e, want)
		c.scopeCall(callee, e, op)
		return op
	case value:
		sig, ok := types.Underlying(callee.typ).(*types.Signature)
		if tp, isParam := callee.typ.(*types.TypeParam); isParam && !ok {
			// A type parameter bounded by a fn type is called as one.
			sig, ok = tp.SignatureBound(), tp.SignatureBound() != nil
		}
		if !ok {
			if note := c.hidesNote(e.Fun); note != "" {
				c.errorf(e.At, "cannot call a value of type %s: %s", callee.typ, note)
			} else {
				c.errorf(e.At, "cannot call a value of type %s", callee.typ)
			}
			return c.invalidOp(e.At)
		}
		callee.sig = sig
		return c.callSig(callee, e, want)
	}
	c.describeNonValue(callee, "call")
	return c.invalidOp(e.At)
}

// IntOp splits the name of an integer operation named on the type,
// such as wrapping_add, into its mode (wrapping, saturating or checked)
// and its operator (add, sub, mul or pow). pow alone is the power that
// traps, and its mode is "".
func IntOp(name string) (mode, op string, ok bool) {
	if name == "pow" {
		return "", "pow", true
	}
	mode, op, ok = strings.Cut(name, "_")
	if !ok {
		return "", "", false
	}
	switch mode {
	case "wrapping", "saturating", "checked":
	default:
		return "", "", false
	}
	switch op {
	case "add", "sub", "mul", "pow":
		return mode, op, true
	}
	return "", "", false
}

// intOp handles T.wrapping_add(a, b) and its kin: both operands are of
// type T, and the result is a T, or an Option[T] for the checked ones.
// The powers, T.pow(x, n) and its kin, take the exponent as a u64.
func (c *Checker) intOp(callee *operand, e *ast.CallExpr) *operand {
	t := callee.typ
	mode, op, _ := IntOp(callee.conv)
	if len(e.Args) != 2 || e.Args[0].Name != "" || e.Args[1].Name != "" {
		c.errorf(e.At, "%s.%s takes two operands", t, callee.conv)
		for _, a := range e.Args {
			c.expr(a.Value, nil)
		}
		return c.invalidOp(e.At)
	}
	if b, ok := types.Underlying(t).(*types.Basic); ok && op == "pow" && len(b.Unit) > 0 {
		// The power of a number with a unit has another unit.
		c.errorf(e.At, "%s.%s would keep the unit of its base, which a power changes; multiply, x * x", t, callee.conv)
		return c.invalidOp(e.At)
	}
	args := make([]ast.Expr, 2)
	secret := false
	for i, a := range e.Args {
		want, what := t, "operand"
		if op == "pow" && i == 1 {
			want, what = types.Typ[types.U64], "exponent"
		}
		x := c.valueExpr(a.Value, want, what)
		if x.mode == invalid {
			return x
		}
		if op == "pow" && types.IsSecret(x.typ) {
			// A loop over the exponent's bits, which is no straight-line
			// code.
			c.errorf(x.pos, "%s.%s is a loop, a branch on a secret; multiply with %s.wrapping_mul", t, callee.conv, t)
			return c.invalidOp(e.At)
		}
		if op == "pow" && i == 1 {
			if !types.Identical(x.typ, want) && !x.isUntyped() {
				n := secretText(a.Value)
				if _, bin := a.Value.(*ast.BinaryExpr); bin {
					n = "(" + n + ")"
				}
				c.errorf(x.pos, "the exponent of %s.%s is a u64, not %s; convert it, %s as u64, which traps on a negative %s", t, callee.conv, x.typ, n, n)
				return c.invalidOp(e.At)
			}
			c.assignTo(x, want, fmt.Sprintf("exponent of %s.%s", t, callee.conv), x.pos)
			if x.isUntyped() {
				c.recordType(x, want)
			}
			args[i] = a.Value
			continue
		}
		if types.IsSecret(x.typ) {
			// Straight-line code, which a secret goes through.
			if !c.secretIntOp(callee, e, mode, x) {
				return c.invalidOp(e.At)
			}
			secret = true
			args[i] = a.Value
			continue
		}
		c.assignTo(x, t, fmt.Sprintf("operand of %s.%s", t, callee.conv), x.pos)
		if x.isUntyped() {
			c.recordType(x, t)
		}
		args[i] = a.Value
	}
	c.info.Calls[e] = &CallInfo{Kind: CallIntOp, ConvType: t, Args: args, Conv: callee.conv}
	if secret {
		return &operand{mode: value, typ: c.secretOf(t), pos: e.At}
	}
	if mode == "checked" {
		return &operand{mode: value, typ: c.optionType.Instantiate([]types.Type{t}), pos: e.At}
	}
	return &operand{mode: value, typ: t, pos: e.At}
}

// carryOp handles T.add_carry(a, b, carry) and T.sub_borrow(a, b,
// borrow), T a u32 or a u64: three operands of type T, the carry's low
// bit the one that counts, and a pair (T, T) of the result and the
// carry out, 0 or 1. They are straight-line code, so a secret operand
// gives a pair of secrets.
func (c *Checker) carryOp(callee *operand, e *ast.CallExpr) *operand {
	t := callee.typ
	if len(e.Args) != 3 || e.Args[0].Name != "" || e.Args[1].Name != "" || e.Args[2].Name != "" {
		c.errorf(e.At, "%s.%s takes three operands: two words and a carry of 0 or 1", t, callee.conv)
		for _, a := range e.Args {
			c.expr(a.Value, nil)
		}
		return c.invalidOp(e.At)
	}
	args := make([]ast.Expr, 3)
	secret := false
	for i, a := range e.Args {
		x := c.valueExpr(a.Value, t, "operand")
		if x.mode == invalid {
			return x
		}
		if types.IsSecret(x.typ) {
			if !types.Identical(types.SecretElem(x.typ), t) {
				c.errorf(x.pos, "cannot use %s as an operand of %s.%s: the operands are %s, or %s", x.typ, t, callee.conv, t, c.secretOf(t))
				return c.invalidOp(e.At)
			}
			secret = true
			args[i] = a.Value
			continue
		}
		c.assignTo(x, t, fmt.Sprintf("operand of %s.%s", t, callee.conv), x.pos)
		if x.isUntyped() {
			c.recordType(x, t)
		}
		args[i] = a.Value
	}
	c.info.Calls[e] = &CallInfo{Kind: CallCarry, ConvType: t, Args: args, Conv: callee.conv}
	elem := t
	if secret {
		elem = c.secretOf(t)
	}
	return &operand{mode: value, typ: &types.Tuple{Elems: []types.Type{elem, elem}}, pos: e.At}
}

// conversion handles T(x) and T(), and T.truncate(x) and T.saturate(x).
func (c *Checker) conversion(callee *operand, e *ast.CallExpr, want types.Type) *operand {
	if e.Downcast {
		return c.downcast(callee, e)
	}
	if callee.conv == "rescale" {
		return c.rescale(callee, e)
	}
	if _, _, ok := IntOp(callee.conv); ok {
		return c.intOp(callee, e)
	}
	if callee.conv == "add_carry" || callee.conv == "sub_borrow" {
		return c.carryOp(callee, e)
	}
	if EnumOp(callee.conv) {
		return c.enumOp(callee, e)
	}
	switch callee.conv {
	case "mmio_read", "mmio_write":
		return c.mmioCall(callee, e)
	case "zero", "one":
		return c.numberUnit(callee, e)
	case "from_bits":
		return c.fromBits(callee, e)
	case "bits()":
		return c.wordOf(callee, e)
	case "float_to_bits", "float_from_bits":
		return c.floatBits(callee, e)
	case "simd_shuffle", "simd_shuffle_with", "simd_to_bits", "simd_from_bits":
		return c.simdLaneCall(callee, e)
	}
	t := callee.typ
	if len(e.Args) == 0 && callee.conv == "" {
		// Default value.
		if n, ok := t.(*types.Named); ok && len(n.TypeParams) > 0 && len(n.Args) == 0 {
			// Infer the instantiation from the expected type.
			if wn, ok := want.(*types.Named); ok && wn.Origin() == n {
				t = wn
			} else {
				c.errorf(e.At, "cannot infer the type arguments of %s here; write %s[...]() or annotate the variable", n, n)
				return c.invalidOp(e.At)
			}
		}
		if lit := c.collectionCtor(e, t); lit != "" {
			// The constructor calls of the collections are gone: an
			// empty one is its literal, [T][] (SPEC §4.2).
			c.errorf(ctorStart(e), "%s is gone: an empty %s is written %s", c.ctorText(e, t), c.collKindOf(t), lit)
			return c.invalidOp(e.At)
		}
		if tp, ok := t.(*types.TypeParam); ok && !c.hasDefault(t) {
			c.needf(tp, "numeric", e.At, "%s has no default value: only a numeric type parameter has one, its zero; bound it, %s: numeric, or take the value as an argument", tp, tp)
			return c.invalidOp(e.At)
		}
		if !c.hasDefault(t) {
			if n, ok := t.(*types.Named); ok && c.hiddenFields(n) {
				c.errorf(e.At, "%s has no default value, and its fields are not exported outside package %s; %s", t, n.Obj.Pkg.Name, c.makeAdvice(n, false))
				return c.invalidOp(e.At)
			}
			c.errorf(e.At, "%s has no default value; construct it with its fields", t)
			return c.invalidOp(e.At)
		}
		if why := c.droppedDefault(t); why != "" {
			c.errorf(e.At, "%s() has no default value: %s; write the value out", t, why)
			return c.invalidOp(e.At)
		}
		c.info.Calls[e] = &CallInfo{Kind: CallDefault, ConvType: t}
		return &operand{mode: value, typ: t, pos: e.At}
	}
	if len(e.Args) != 1 || e.Args[0].Name != "" {
		if _, ok := types.Underlying(t).(*types.Struct); ok && len(e.Args) > 0 && e.Args[0].Name != "" {
			// P(x: 1, y: 2): a struct is built with braces.
			c.fixf(e.At, c.bracesFix(e), "a struct is built with braces, %s{ %s: ... }; %s(...) converts one value", t, e.Args[0].Name, t)
			return c.invalidOp(e.At)
		}
		c.errorf(e.At, "a conversion takes exactly one argument")
		return c.invalidOp(e.At)
	}
	if !e.As && callee.conv == "" {
		// The conversion is checked on: the rewrite is only spelling.
		c.fixf(e.At, c.asFix(e), "a conversion is written x as %s, not %s(x): it is not a call", t, t)
	}
	if callee.conv == "" {
		if op, done := c.simdConversion(callee, e); done {
			return op
		}
	}
	if !types.IsNumeric(t) && !isRuneType(t) {
		// Not a number: a named type and what it is declared over.
		return c.namedConversion(callee, e)
	}
	x := c.valueExpr(e.Args[0].Value, nil, "conversion")
	if x.mode == invalid {
		return x
	}
	if types.IsSecret(x.typ) {
		return c.secretConversion(callee, e, x)
	}
	if ux, ut := types.UnitOf(x.typ), types.UnitOf(t); len(ux) > 0 && len(ut) > 0 && !ux.Equal(ut) {
		// A conversion changes the number, never a unit into another:
		// f64[m](x) attaches m to a plain x or converts a number that
		// has m, and nothing turns seconds into metres.
		if hint := scaleHint(t, x.typ); hint != "" {
			c.errorf(x.pos, "cannot convert %s to %s: a conversion does not change a scale, and %s", x.typ, t, hint)
			return c.invalidOp(e.At)
		}
		c.chapterf(chapterUnits, x.pos, "cannot convert %s to %s: the units differ by %s; a conversion keeps a unit or attaches one to a plain number, so strip it first, x as %s", x.typ, t, ux.Div(ut), types.WithUnit(types.Underlying(x.typ).(*types.Basic), nil))
		return c.invalidOp(e.At)
	}
	switch {
	case isBool(x.typ) && callee.conv != "":
		c.errorf(x.pos, "%s.%s takes a number, not a bool; a bool is converted with b as %s, 0 for false and 1 for true", t, callee.conv, t)
	case callee.conv == "truncate":
		// Chops bits: an integer source only; a float has no bits to keep.
		if !types.IsInteger(x.typ) && !(x.isUntyped() && x.typ.(*types.Basic).Kind == types.UntypedInt) {
			c.errorf(x.pos, "%s.truncate takes an integer, not %s; use %s.saturate or %s for a float", t, x.typ, t, t)
		}
	case callee.conv == "saturate":
		if !types.IsNumeric(x.typ) {
			c.errorf(x.pos, "%s.saturate takes a number, not %s", t, x.typ)
		}
	case x.isUntyped() && x.typ.(*types.Basic).Kind != types.UntypedRune:
		if !types.Representable(x.typ.(*types.Basic), t) {
			c.errorf(x.pos, "%s constant cannot be converted to %s", x.typ, t)
		} else if _, basic := types.Underlying(t).(*types.Basic); basic {
			// The constant takes the type it is converted to, and is
			// folded and checked in it (SPEC §4.2, §4.4).
			c.recordType(x, t)
		}
	case isEnumType(x.typ) && callee.conv == "":
		// An enum's ordinal (SPEC §3.2).
		if !c.ordinalConversion(x, t, e) {
			return c.invalidOp(e.At)
		}
		return &operand{mode: value, typ: t, pos: e.At}
	case isBool(x.typ) && types.IsInteger(t) && callee.conv == "":
		// false is 0 and true is 1 (SPEC §4.4): a comparison becomes a
		// number, and from there a mask, without a branch.
	case isBool(x.typ):
		c.errorf(x.pos, "cannot convert bool to %s; a bool converts to an integer type only, 0 for false and 1 for true: b as %s", t, intOf(t))
	case !types.IsNumeric(x.typ) && !isRuneType(x.typ):
		c.errorf(x.pos, "cannot convert %s to %s", x.typ, t)
		c.needsConversion(t, x.typ)
	case isRuneType(x.typ) && !types.IsInteger(t) && !isRuneType(t), isRuneType(t) && !types.IsInteger(x.typ) && !isRuneType(x.typ):
		c.errorf(x.pos, "cannot convert %s to %s; a rune converts to and from an integer", x.typ, t)
	}
	c.info.Calls[e] = &CallInfo{Kind: CallConversion, ConvType: t, Args: []ast.Expr{e.Args[0].Value}, Conv: callee.conv}
	return &operand{mode: value, typ: t, pos: e.At}
}

// leftmost is where the text of e begins: the start of the operand
// that a selector, an index or a call is written after.
func leftmost(e ast.Expr) token.Pos {
	for {
		switch x := e.(type) {
		case *ast.SelectorExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.CallExpr:
			e = x.Fun
		default:
			return e.Pos()
		}
	}
}

func (c *Checker) markTight(x ast.Expr) {
	if call, ok := x.(*ast.CallExpr); ok {
		c.tightConv[call] = true
	}
}

// asFix is the fix that rewrites the conversion T(x) as x as T, from
// the source: T's text and x's, x in parentheses where as would bind
// tighter than it (a + b, a..b), and the whole in parentheses where it
// is the operand of a prefix or postfix operator. It is nil where the
// text is not there to take, as in a documentation example.
func (c *Checker) asFix(e *ast.CallExpr) *token.Fix {
	// A call's At is its parenthesis, and a selector's its dot: the
	// text starts at the type's first token.
	start := leftmost(e.Fun)
	src, ok := c.srcs[c.file]
	if !ok || !e.End.IsValid() || !start.IsValid() || start.Offset < 0 || e.End.Offset >= len(src) || start.Offset >= e.End.Offset {
		return nil
	}
	if _, isTuple := e.Fun.(*ast.ParenExpr); isTuple {
		return nil
	}
	if _, isTuple := e.Fun.(*ast.TupleLit); isTuple {
		return nil
	}
	call := string(src[start.Offset : e.End.Offset+1])
	lp := strings.IndexByte(call, '(')
	if lp <= 0 || call[len(call)-1] != ')' {
		return nil
	}
	typ := strings.TrimSpace(call[:lp])
	arg := strings.TrimSpace(call[lp+1 : len(call)-1])
	arg = strings.TrimSpace(strings.TrimSuffix(arg, ","))
	if typ == "" || arg == "" {
		return nil
	}
	switch e.Args[0].Value.(type) {
	case *ast.BinaryExpr, *ast.RangeExpr, *ast.OrExpr, *ast.IfExpr, *ast.MatchExpr, *ast.FuncLit, *ast.ControlExpr:
		arg = "(" + arg + ")"
	}
	text := arg + " as " + typ
	if c.tightConv[e] {
		text = "(" + text + ")"
	}
	return c.edit("Write "+text, start.Offset, e.End.Offset+1, text)
}

// intOf names an integer type to convert a bool to, in an error about
// a conversion that is not one: t itself when it is an integer.
func intOf(t types.Type) string {
	if types.IsInteger(t) {
		return t.String()
	}
	return "u8"
}

// isRuneType reports whether t is rune: a 32-bit code point that
// converts to and from the integer types.
func isRuneType(t types.Type) bool {
	b, ok := types.Underlying(t).(*types.Basic)
	return ok && (b.Kind == types.Rune || b.Kind == types.UntypedRune)
}

// asciiRune reports whether the text of a rune literal, without its
// quotes, names a code point below 128.
func asciiRune(lit string) bool {
	if !strings.HasPrefix(lit, `\`) {
		return len(lit) == 1 && lit[0] < 0x80
	}
	var digits string
	switch {
	case strings.HasPrefix(lit, `\u{`):
		digits = strings.TrimSuffix(lit[3:], "}")
	case strings.HasPrefix(lit, `\x`):
		digits = lit[2:]
	default:
		return true // \n, \t and the like
	}
	v, err := strconv.ParseUint(digits, 16, 32)
	return err == nil && v < 0x80
}

// hasDefault reports whether T() is meaningful.
func (c *Checker) hasDefault(t types.Type) bool {
	if tp, ok := t.(*types.TypeParam); ok {
		return types.IsNumeric(tp)
	}
	switch u := types.Underlying(t).(type) {
	case *types.Basic:
		return u.Kind != types.Never
	case *types.Opaque:
		return true
	case *types.Array:
		return c.hasDefault(u.Elem)
	case *types.Tuple:
		for _, e := range u.Elems {
			if !c.hasDefault(e) {
				return false
			}
		}
		return true
	case *types.Struct:
		for _, f := range u.Fields {
			if !c.hasDefault(f.Type) {
				return false
			}
		}
		return true
	case *types.Enum:
		if n, ok := t.(*types.Named); ok && n.Origin() == c.optionType {
			return true
		}
	}
	return false
}

// droppedDefault says why t, whose parts each have a default, has
// none, or "" when it has one: it, or a field, element or tuple member
// of it, is of a type that declares a drop, which would run on a value
// nobody wrote (a file's drop closing descriptor 0, say). An Option's
// default is None and a collection's empty, which hold nothing to drop.
func (c *Checker) droppedDefault(t types.Type) string {
	return c.droppedIn(t, t, map[*types.Named]bool{})
}

func (c *Checker) droppedIn(top, t types.Type, seen map[*types.Named]bool) string {
	if n, ok := t.(*types.Named); ok {
		if n.Origin() == c.optionType || seen[n] {
			return ""
		}
		seen[n] = true
		if n.Method("drop") != nil {
			if types.Identical(n, top) {
				return fmt.Sprintf("%s has a drop, which would run on a %s nobody wrote", n, n)
			}
			return fmt.Sprintf("it holds a %s, which has a drop that would run on one nobody wrote", n)
		}
	}
	switch u := types.Underlying(t).(type) {
	case *types.Array:
		return c.droppedIn(top, u.Elem, seen)
	case *types.Tuple:
		for _, e := range u.Elems {
			if why := c.droppedIn(top, e, seen); why != "" {
				return why
			}
		}
	case *types.Struct:
		for _, f := range u.Fields {
			if why := c.droppedIn(top, f.Type, seen); why != "" {
				return why
			}
		}
	}
	return ""
}

// unitOk is a bare Ok: Ok(()), the success of a Result[(), E] (SYNTAX
// §9). Where a Result with a value is wanted it is refused, with the
// form that carries one.
func (c *Checker) unitOk(e *ast.Ident, v *types.Variant, want types.Type) *operand {
	var t *types.Named
	if wn, ok := want.(*types.Named); ok && wn.Origin() == c.resultType && len(wn.Args) == 2 {
		if !types.Identical(wn.Args[0], types.Unit) {
			c.errorf(e.At, "a bare Ok is Ok(()), and %s succeeds with a %s: write Ok(x)", wn, wn.Args[0])
			return c.invalidOp(e.At)
		}
		t = wn
	} else {
		// E is left open until the expected type settles it, as for
		// Ok(()) written out (fixOpen).
		t = c.resultType.Instantiate([]types.Type{types.Unit, c.resultType.TypeParams[1]})
	}
	c.info.Variants[e] = &VariantInfo{Enum: t, Variant: v}
	return &operand{mode: value, typ: t, pos: e.At, enum: t, variant: v}
}

// wantedVariant is the variant a bare name stands for where a value of
// an enum is wanted: Str is Reply.Str where a Reply is wanted, as it is
// in a pattern matched against one (SYNTAX §20). The variant is found
// before any other name, also as a pattern's is, and nil when want is
// not an enum or has no variant of that name.
func wantedVariant(name string, want types.Type) *types.VariantName {
	n, ok := want.(*types.Named)
	if !ok {
		return nil
	}
	o := n.Origin()
	en, ok := o.Underlying().(*types.Enum)
	if !ok {
		return nil
	}
	v := en.Lookup(name)
	if v == nil {
		return nil
	}
	return types.NewVariantName(o, v)
}

// variantValue constructs an enum value from a variant and a call (nil for
// a field-less variant used bare). When the expected type is an instance of
// the same enum, payloads are checked against it, which is what lets
// Err(e) box e into Error.
func (c *Checker) variantValue(callee *operand, e *ast.CallExpr, want types.Type) *operand {
	v, en := callee.variant, callee.enum
	pos := callee.pos
	if e != nil {
		pos = e.At
	}
	if params := en.Origin().TypeParams; len(params) > 0 && len(en.Args) == len(params) && en != en.Origin() {
		// Named through an instance, Result[int, string].Err("e"): the
		// arguments are written, not inferred.
		return c.variantValueWant(callee, e, en, pos)
	}
	if wn, ok := want.(*types.Named); ok && wn.Origin() == en.Origin() && len(wn.Args) == len(en.TypeParams) && len(en.TypeParams) > 0 {
		return c.variantValueWant(callee, e, wn, pos)
	}
	var args []*ast.Arg
	if e != nil {
		args = e.Args
	}
	if len(args) != len(v.Fields) {
		c.errorf(pos, "%s.%s takes %d value(s), %d given", en, v.Name, len(v.Fields), len(args))
		for _, a := range args {
			c.expr(a.Value, nil)
		}
		return c.invalidOp(pos)
	}
	// Generic enums infer their arguments from the payloads; what is not
	// determined stays a type parameter until the expected type fixes it.
	binds := map[*types.TypeParam]types.Type{}
	ops := make([]*operand, len(args))
	for i, a := range args {
		f := v.Fields[i]
		if a.Name != "" && a.Name != f.Name {
			c.errorf(a.At, "%s.%s has no field %s", en, v.Name, a.Name)
		}
		var fw types.Type
		if len(en.TypeParams) == 0 {
			// Nothing to infer: a literal payload is typed by its field.
			fw = f.Type
		}
		ops[i] = c.valueExpr(a.Value, fw, "variant field")
		if ops[i].mode == invalid {
			continue
		}
		// A payload of an interface type takes a value that implements it,
		// boxed as anywhere a value is kept; a generic enum infers instead.
		if !types.Unify(f.Type, ops[i].typ, binds) && !(len(en.TypeParams) == 0 && c.assignable(ops[i], f.Type)) {
			c.errorf(ops[i].pos, "cannot use %s as %s for %s.%s", c.describe(ops[i]), f.Type, en, v.Name)
		}
		c.consume(ops[i], "construct "+v.Name)
		if !(en == c.optionType && types.ArenaPtr(ops[i].typ) != nil) && !types.IsArenaType(en) {
			c.noViewIn(ops[i].typ, "an enum value", ops[i].pos)
		}
	}
	if types.IsArenaType(en) {
		c.arenaVariant(en, v, e, pos, ops)
	}
	var t types.Type = en
	if len(en.TypeParams) > 0 {
		targs := make([]types.Type, len(en.TypeParams))
		for i, tp := range en.TypeParams {
			if b, ok := binds[tp]; ok {
				targs[i] = b
			} else {
				targs[i] = tp // left open; see fixOpen
			}
		}
		t = en.Instantiate(targs)
	}
	op := &operand{mode: value, typ: t, pos: pos, enum: en, variant: v}
	if len(ops) == 1 {
		c.viewOfPayload(op, t, ops[0])
	}
	if e != nil {
		vi := &VariantInfo{Enum: t.(*types.Named), Variant: v}
		c.info.Calls[e] = &CallInfo{Kind: CallVariant, Variant: vi, Args: argExprs(args)}
		c.info.Variants[e] = vi
	}
	return op
}

func argExprs(args []*ast.Arg) []ast.Expr {
	out := make([]ast.Expr, len(args))
	for i, a := range args {
		out[i] = a.Value
	}
	return out
}

// variantValueWant constructs a variant of a known instance.
func (c *Checker) variantValueWant(callee *operand, e *ast.CallExpr, inst *types.Named, pos token.Pos) *operand {
	v := callee.variant
	var args []*ast.Arg
	if e != nil {
		args = e.Args
	}
	fields := inst.Underlying().(*types.Enum).Variants[v.Index].Fields
	if len(args) != len(fields) {
		c.errorf(pos, "%s.%s takes %d value(s), %d given", inst, v.Name, len(fields), len(args))
		for _, a := range args {
			c.expr(a.Value, nil)
		}
		return c.invalidOp(pos)
	}
	var payload *operand
	for i, a := range args {
		f := fields[i]
		if a.Name != "" && a.Name != f.Name {
			c.errorf(a.At, "%s.%s has no field %s", inst, v.Name, a.Name)
		}
		op := c.valueExpr(a.Value, f.Type, "variant field")
		if op.mode == invalid {
			continue
		}
		c.fixOpen(op, f.Type)
		c.assignTo(op, f.Type, types.LongString(inst)+"."+v.Name, op.pos)
		c.consume(op, "construct "+v.Name)
		payload = op
	}
	vi := &VariantInfo{Enum: inst, Variant: v}
	if e != nil {
		c.info.Calls[e] = &CallInfo{Kind: CallVariant, Variant: vi, Args: argExprs(args)}
		c.info.Variants[e] = vi
	}
	out := &operand{mode: value, typ: inst, pos: pos, enum: inst, variant: v}
	c.viewOfPayload(out, inst, payload)
	return out
}

// fixOpen resolves type parameters left open by a variant constructor
// (None, Ok(x), Err(e)) against the expected type.
func (c *Checker) fixOpen(op *operand, want types.Type) {
	if op.mode != value || op.variant == nil || want == nil {
		return
	}
	n, ok := op.typ.(*types.Named)
	if !ok || len(n.Args) == 0 {
		return
	}
	wn, ok := want.(*types.Named)
	if !ok || wn.Origin() != n.Origin() || len(wn.Args) != len(n.Args) {
		return
	}
	args := make([]types.Type, len(n.Args))
	for i, a := range n.Args {
		if tp, ok := a.(*types.TypeParam); ok && tp == n.Origin().TypeParams[i] {
			args[i] = wn.Args[i]
		} else {
			args[i] = a
		}
	}
	inst := n.Origin().Instantiate(args)
	op.typ = inst
	if op.expr != nil {
		c.info.Types[op.expr] = inst
		if vi := c.info.Variants[op.expr]; vi != nil {
			vi.Enum = inst
		}
	}
}

// fixLiteralPayload retypes a variant constructor whose type arguments
// were inferred from literals, Some(65) as Option[int], to want, the
// type of the other operand of == or !=, when each literal that decided
// an argument can be of the type want has there. It changes nothing
// unless the whole value then has the type want.
func (c *Checker) fixLiteralPayload(op *operand, want types.Type) {
	if op.mode != value || op.variant == nil || want == nil || op.expr == nil {
		return
	}
	if !c.literalPayload(op.expr, want, false) {
		return
	}
	c.literalPayload(op.expr, want, true)
	op.typ = want
}

// literalPayload reports whether the expression e, a literal or a
// variant constructor over such, can be retyped to want, and does so
// when apply is set.
func (c *Checker) literalPayload(e ast.Expr, want types.Type, apply bool) bool {
	have := c.info.Types[e]
	if have == nil {
		return false
	}
	if types.Identical(have, want) {
		return true
	}
	inner := e
	for {
		switch x := inner.(type) {
		case *ast.ParenExpr:
			inner = x.X
			continue
		case *ast.UnaryExpr:
			if x.Op == token.SUB {
				inner = x.X
				continue
			}
		}
		break
	}
	if lit, ok := inner.(*ast.BasicLit); ok {
		var kind types.BasicKind
		switch lit.Kind {
		case token.INT:
			kind = types.UntypedInt
		case token.FLOAT:
			kind = types.UntypedFloat
		case token.RUNE:
			kind = types.UntypedRune
		default:
			return false
		}
		if _, basic := want.(*types.Basic); !basic || !types.Representable(types.Typ[kind], want) {
			return false
		}
		if apply {
			c.checkConstant(e, want)
			for x := e; ; {
				c.info.Types[x] = want
				switch y := x.(type) {
				case *ast.ParenExpr:
					x = y.X
					continue
				case *ast.UnaryExpr:
					x = y.X
					continue
				}
				break
			}
		}
		return true
	}
	// A variant: Some(65), or a bare None inside one.
	var args []*ast.Arg
	if call, ok := e.(*ast.CallExpr); ok {
		args = call.Args
	}
	vi := c.info.Variants[e]
	n, isNamed := have.(*types.Named)
	wn, wantNamed := want.(*types.Named)
	if vi == nil || !isNamed || !wantNamed || wn.Origin() != n.Origin() || len(wn.Args) != len(n.Args) {
		return false
	}
	en, ok := n.Origin().Underlying().(*types.Enum)
	if !ok || vi.Variant.Index >= len(en.Variants) {
		return false
	}
	fields := en.Variants[vi.Variant.Index].Fields
	if len(args) != len(fields) {
		return false
	}
	// Every argument that differs must be one the constructor left open
	// or one decided by a payload that can change with it.
	decided := make([]bool, len(n.Args))
	for i := range n.Args {
		decided[i] = types.Identical(n.Args[i], wn.Args[i]) || n.Args[i] == types.Type(n.Origin().TypeParams[i])
	}
	binds := map[*types.TypeParam]types.Type{}
	for i, tp := range n.Origin().TypeParams {
		binds[tp] = wn.Args[i]
	}
	for i, f := range fields {
		ft := types.Subst(f.Type, binds)
		if !c.literalPayload(args[i].Value, ft, apply) {
			return false
		}
		if tp, ok := f.Type.(*types.TypeParam); ok {
			for k, p := range n.Origin().TypeParams {
				if p == tp {
					decided[k] = true
				}
			}
		}
	}
	for _, d := range decided {
		if !d {
			return false
		}
	}
	if apply {
		c.info.Types[e] = want
		vi.Enum = wn
	}
	return true
}

// fixOpenFrom settles the arguments a variant constructor left open
// from a hint that may itself hold type parameters of a callee being
// inferred: only what the hint says outright is taken. Ok(1) under the
// hint Result[T, Fail] becomes a Result[int, Fail], and T is then bound
// to int by the call.
func (c *Checker) fixOpenFrom(op *operand, hint types.Type) {
	if hint == nil || !isOpen(op) {
		return
	}
	n := op.typ.(*types.Named)
	hn, ok := hint.(*types.Named)
	if !ok || hn.Origin() != n.Origin() || len(hn.Args) != len(n.Args) {
		return
	}
	args := make([]types.Type, len(n.Args))
	changed := false
	for i, a := range n.Args {
		args[i] = a
		if tp, ok := a.(*types.TypeParam); ok && tp == n.Origin().TypeParams[i] && !c.hasFreeParam(hn.Args[i]) {
			args[i] = hn.Args[i]
			changed = true
		}
	}
	if !changed {
		return
	}
	inst := n.Origin().Instantiate(args)
	op.typ = inst
	if op.expr != nil {
		c.info.Types[op.expr] = inst
		if vi := c.info.Variants[op.expr]; vi != nil {
			vi.Enum = inst
		}
	}
}

// isOpen reports whether op is a variant constructor that left a type
// parameter of its enum open: None, or Ok(x) whose error type nothing
// has said yet.
func isOpen(op *operand) bool {
	if op == nil || op.mode != value || op.variant == nil {
		return false
	}
	n, ok := op.typ.(*types.Named)
	return ok && isOpenType(n)
}

// unifyOpen unifies a parameter type with an open variant during
// inference: the arguments the payload fixed are unified, and the open
// ones are left for the other arguments to decide, so that f(None, 1)
// binds T from the 1 and not to the T of Option's own declaration.
func unifyOpen(pt types.Type, op *operand, binds map[*types.TypeParam]types.Type) bool {
	n := op.typ.(*types.Named)
	wn, ok := pt.(*types.Named)
	if !ok {
		// A bare type parameter: this argument says nothing about it.
		_, isParam := pt.(*types.TypeParam)
		return isParam
	}
	if wn.Origin() != n.Origin() || len(wn.Args) != len(n.Args) {
		return false
	}
	for i, a := range n.Args {
		if tp, ok := a.(*types.TypeParam); ok && tp == n.Origin().TypeParams[i] {
			continue
		}
		if !types.Unify(wn.Args[i], a, binds) {
			return false
		}
	}
	return true
}

func (c *Checker) builtinCall(callee *operand, e *ast.CallExpr) *operand {
	if len(e.Args) != 0 {
		c.errorf(e.At, "%s() takes no arguments", callee.builtin)
	}
	recv := callee.recv
	c.info.Calls[e] = &CallInfo{Kind: CallBuiltin, Builtin: callee.builtin, Recv: recv.expr}
	switch callee.builtin {
	case "len":
		return &operand{mode: value, typ: types.Typ[types.Size], pos: e.At}
	case "copy":
		if !types.IsCopyable(recv.typ) {
			if c.freshOf(recv.typ) != nil {
				c.needf(recv.typ, "copyable", e.At, "%s cannot be copied; it owns a unique resource. %s has fresh() for another made from it: call .fresh() in place of .copy()", recv.typ, recv.typ)
			} else {
				c.needf(recv.typ, "copyable", e.At, "%s cannot be copied; it owns a unique resource", recv.typ)
			}
		}
		if recv.typ != types.Typ[types.Invalid] && types.IsValue(recv.typ) && !isView(recv.typ) {
			// A value is copied where it is taken (SPEC §2.1, #608
			// step 9e), one typed by a type parameter too (step 14):
			// the bound says the type is copyable, written on a pub
			// function and read from the use that keeps the value on
			// any other.
			var fix *token.Fix
			if sel, ok := e.Fun.(*ast.SelectorExpr); ok && e.End.IsValid() {
				// From the selector's . to the call's ), x.copy() is x.
				fix = c.edit("Drop .copy()", sel.At.Offset, e.End.Offset+1, "")
			}
			c.fixf(e.At, fix, "a %s is a value, which is copied where it is taken: drop .copy()", recv.typ)
		}
		if recv.v != nil {
			c.checkNotMoved(recv.v, recv.pos)
		}
		return &operand{mode: value, typ: recv.typ, pos: e.At}
	case "upgrade":
		c.refuseUpgrade(e, recv)
		var elem types.Type
		mut := false
		switch w := recv.typ.(type) {
		case *types.Ref:
			elem, mut = w.Elem, w.Mut
		}
		return &operand{mode: value, typ: c.optionType.Instantiate([]types.Type{&types.Ref{Mut: mut, Elem: elem}}), pos: e.At}
	}
	return c.invalidOp(e.At)
}

// callSig checks a call against a signature, inferring type arguments.
func (c *Checker) callSig(callee *operand, e *ast.CallExpr, want types.Type) *operand {
	sig := callee.sig
	name := "function"
	if callee.fn != nil {
		name = funcDisplay(callee.fn)
	}
	if sig == nil {
		c.errorf(e.At, "internal: the %s being called has no signature (%s)", name, exprString(e.Fun))
		return c.invalidOp(e.At)
	}
	// Receiver.
	recvChg := [2]int{c.xlMark(), c.xlMark()}
	if callee.recv != nil && sig.Recv != nil {
		c.checkReceiver(callee, sig.Recv)
		if sig.Recv.Mode == ast.Mut && callee.recv.expr != nil {
			c.bitsAddrError(callee.recv.expr, e.At)
		}
		if x := callee.recv; sig.Recv.Mode == ast.Mut && x.mode == value {
			if callee.method != nil && callee.method.derefs > 0 && isMutHandle(x.typ) {
				c.logChange(c.handleKey(x), handleBox(x.typ), e)
			} else if x.xlNode != nil {
				c.changeThrough(x, e)
			}
		}
		recvChg[1] = c.xlMark()
	}
	if callee.fn != nil && callee.fn.Extern == "interrupt" {
		c.errorf(e.At, "%s is an interrupt entry: the CPU enters it, and nothing calls it; name it in a vector table instead", name)
	} else if callee.fn != nil && callee.fn.Extern != "" && c.fn.unsafe == 0 {
		if callee.fn.Extern == "js" {
			c.errorf(e.At, "calling the JavaScript function %s needs an unsafe block: its JS can reach the whole of the program's memory (docs/js.md)", name)
		} else {
			c.errorf(e.At, "calling the C function %s needs an unsafe block (SPEC §9)", name)
		}
	}
	if callee.fn == nil && sig.Extern != "" && c.fn.unsafe == 0 {
		c.errorf(e.At, "calling through a C function pointer needs an unsafe block (SPEC §9)")
	}
	taskSpawn := isTaskSpawn(callee.fn)
	groupStart := isGroupStart(callee.fn)
	// Bind arguments to parameters.
	params := sig.Params
	bound := make([]ast.Expr, len(params))
	argPos := make([]token.Pos, len(params))
	var extra []ast.Expr // the variadic part, after every parameter
	// A variadic part of this language's (params.go): the trailing
	// arguments are packed, or one ..xs is spread there.
	// Both belong to the declaration, not to the function's type: a
	// call through a function value passes every argument, the
	// variadic part as a slice.
	direct := callee.fn != nil
	var vp *types.Param
	nfixed := len(params)
	if n := len(params); direct && n > 0 && params[n-1].Variadic {
		vp, nfixed = params[n-1], n-1
	}
	var pack []ast.Expr
	spread := false
	next := 0
	for _, a := range e.Args {
		if a.Spread {
			switch {
			case vp == nil:
				c.errorf(a.At, "%s has no variadic parameter to spread ..%s into; pass the slice itself", name, exprString(a.Value))
				c.expr(a.Value, nil)
			case a.Name != "" && a.Name != vp.Name:
				c.errorf(a.At, "..%s spreads into the variadic parameter %s, not into %s", exprString(a.Value), vp.Name, a.Name)
				c.expr(a.Value, nil)
			case spread || len(pack) > 0:
				c.errorf(a.At, "the variadic part of %s is the arguments written one by one or one ..%s, not both: build one list and spread it", name, exprString(a.Value))
				c.expr(a.Value, nil)
			default:
				spread = true
				bound[nfixed] = a.Value
				argPos[nfixed] = a.At
			}
			continue
		}
		if a.Name != "" {
			idx := -1
			for i, p := range params {
				if p.Name == a.Name {
					idx = i
				}
			}
			if idx < 0 {
				c.errorf(a.At, "%s has no parameter named %s", name, a.Name)
				c.expr(a.Value, nil)
				continue
			}
			if vp != nil && idx == nfixed {
				c.errorf(a.At, "the variadic parameter %s takes its arguments by position, after the others, %s(..., a, b), or one list spread there, %s(..., ..list)", a.Name, name, name)
				c.expr(a.Value, nil)
				continue
			}
			if bound[idx] != nil {
				c.errorf(a.At, "parameter %s is given twice", a.Name)
				continue
			}
			bound[idx] = a.Value
			argPos[idx] = a.At
			continue
		}
		for next < nfixed && bound[next] != nil {
			next++
		}
		if next >= nfixed {
			if sig.Variadic {
				extra = append(extra, a.Value)
				continue
			}
			if vp != nil {
				if spread {
					c.errorf(a.At, "the variadic part of %s is the arguments written one by one or one ..xs, not both: build one list and spread it", name)
					c.expr(a.Value, nil)
					continue
				}
				pack = append(pack, a.Value)
				continue
			}
			c.errorf(a.At, "too many arguments to %s: it takes %d%s", name, len(params), c.hidesType(e.Fun))
			c.expr(a.Value, nil)
			continue
		}
		bound[next] = a.Value
		argPos[next] = a.At
		next++
	}
	// What the call leaves out: a parameter's default, evaluated after
	// the arguments that are written, or an error.
	defaulted := map[int]*operand{}
	for i, p := range params[:nfixed] {
		if bound[i] != nil {
			continue
		}
		if p.Default == nil || !direct {
			hint := ""
			if p.Default != nil {
				hint = ": a default belongs to the function's declaration, and a call through a function value passes every argument"
			}
			c.errorf(e.At, "missing argument %s in call to %s%s", p.Name, name, hint)
			return c.invalidOp(e.At)
		}
		bound[i], defaulted[i] = c.defaultArg(e, p.Default)
		argPos[i] = e.End
	}
	packed := vp != nil && !spread
	if packed {
		// Checked as one borrowed parameter for each element.
		elem := vp.Type.(*types.Slice).Elem
		params = append([]*types.Param(nil), params[:nfixed]...)
		bound = bound[:nfixed:nfixed]
		argPos = argPos[:nfixed:nfixed]
		for _, x := range pack {
			params = append(params, &types.Param{Name: vp.Name, Mode: ast.Borrow, Type: elem})
			bound = append(bound, x)
			argPos = append(argPos, x.Pos())
		}
	}

	// Infer type arguments: non-closure arguments first, then closures with
	// what is known so far, so a closure's parameter types come from the
	// call.
	binds := map[*types.TypeParam]types.Type{}
	for k, v := range callee.binds {
		binds[k] = v
	}
	generic := len(sig.TypeParams) > 0
	ops := make([]*operand, len(params))
	opChg := make([][2]int, len(params))
	adapted := make([]bool, len(params))
	if generic && want != nil && sig.Result != nil && !c.resultBoxedInto(sig, want, params, bound) {
		types.Unify(sig.Result, want, binds)
	}
	unmatched := false
	// pending: inference's refusal of an argument against a parameter
	// type with no type parameter left in it, said only if the argument
	// check below says nothing at the argument: the check's message is
	// the one a call of a function that is not generic gives, with its
	// hint, a unit to rescale among them, so the argument gets one
	// message, that one (#2172). Against a type still open both are
	// said, the check's with the concrete types. What is left is said
	// when callSig returns, an early one included.
	pending := make([]*Error, len(params))
	defer func() {
		for i, pe := range pending {
			if pe != nil {
				c.errors = append(c.errors, pe)
				pending[i] = nil
			}
		}
	}()
	// writtenOnly: the closures pass takes, first, only the closures
	// whose parameter types are all written, which say the call's type
	// parameters wherever they stand (#2172).
	writtenOnly := false
	// fixedBy is how each type parameter was fixed by the arguments read
	// so far, for a public value beside a secret (secretBeside).
	fixedBy := map[*types.TypeParam]fixedHow{}
	pass := func(closures bool) {
		for i, p := range params {
			lit, isClosure := bound[i].(*ast.FuncLit)
			if isClosure != closures || ops[i] != nil {
				continue
			}
			if writtenOnly && !paramTypesWritten(lit) {
				continue
			}
			if op := defaulted[i]; op != nil {
				ops[i] = op
				opChg[i] = [2]int{c.xlMark(), c.xlMark()}
				continue
			}
			pt := p.Type
			if generic {
				pt = types.Subst(pt, binds)
			}
			argWant := pt
			if generic && containsParam(pt) && !isClosure && !c.paramsKnown(pt, sig, binds) {
				argWant = nil
				if wantsArray(pt) {
					// [a, b] for a [N]T or a []T parameter is the array
					// its elements make, which the inference reads N and
					// T from, not a List.
					if lit, ok := unparenExpr(bound[i]).(*ast.ArrayLit); ok {
						if c.arrayArgs == nil {
							c.arrayArgs = map[*ast.ArrayLit]bool{}
						}
						c.arrayArgs[lit] = true
					}
				}
			}
			if tp, ok := pt.(*types.TypeParam); ok && isClosure {
				// A closure for a parameter bounded by a fn type takes
				// its parameter types from the bound.
				if sb := tp.SignatureBound(); sb != nil {
					argWant = types.Subst(sb, binds)
				} else {
					argWant = nil
				}
			}
			c.escaping = p.Mode == ast.Own
			if tp, ok := pt.(*types.TypeParam); ok && isClosure && types.HasMarker(tp, "shareable") {
				// A closure for a parameter bounded shareable may cross
				// tasks: it owns its environment, whose descriptor shares
				// what it holds as it crosses (#2222), as a let of it does.
				// One that borrows its caller's frame has none, and pays
				// nothing where it never crosses.
				c.escaping = true
			}
			opChg[i][0] = c.xlMark()
			if isClosure && taskSpawn {
				// The closure is a task's body: it captures as a spawned
				// one does (spawn.go).
				spawning := c.spawning
				c.spawning, c.startingTask = true, true
				c.startScope, c.startInLoop = c.startedOn(callee)
				ops[i] = c.valueExpr(bound[i], argWant, "argument "+p.Name)
				c.spawning, c.startingTask = spawning, false
				c.startScope, c.startInLoop = nil, false
			} else if isClosure && groupStart {
				// A group's task outlives the call: its body captures by
				// move, and what it captures must be shareable, as a
				// spawned closure's (spawn.go). Like a scope's task, it
				// owns its captures until it ends and moves none of them
				// out: its environment drops them.
				spawning := c.spawning
				c.spawning, c.startingTask = true, true
				ops[i] = c.valueExpr(bound[i], argWant, "argument "+p.Name)
				c.spawning, c.startingTask = spawning, false
			} else {
				ops[i] = c.valueExpr(bound[i], argWant, "argument "+p.Name)
				if lit, ok := unparenExpr(bound[i]).(*ast.FuncLit); ok && isTaskLaunch(callee.fn) {
					// launch's closure is a task's body: its builder
					// marks what it captures shared.
					if ci := c.info.Closures[lit]; ci != nil {
						ci.Task = true
					}
				}
			}
			opChg[i][1] = c.xlMark()
			c.escaping = true
			if ops[i].mode == invalid {
				continue
			}
			if isPreludeClose(callee.fn) {
				// close() takes a named channel type as the channel it
				// names: a named type keeps its representation's
				// operations (SPEC §3.3), and a send, a receive, a select
				// and a for already look through the name (#2150). Both
				// backends pass the handle as it is.
				if ch, ok := types.Underlying(ops[i].typ).(*types.Chan); ok {
					ops[i].typ = ch
				}
			}
			if tp, ok := pt.(*types.TypeParam); ok && !isClosure && ops[i].mode == value {
				// A function that lends, for a parameter whose bound
				// is a fn type that keeps: the closure that stands for
				// it (fnadapt.go), as where the type is written.
				if sb := tp.SignatureBound(); sb != nil {
					if ws, ok := types.Subst(sb, binds).(*types.Signature); ok {
						if have, ok := ops[i].typ.(*types.Signature); ok && lendsFor(ws, have) {
							c.adaptFn(ops[i], ws)
						}
					}
				}
			}
			if generic {
				ok := false
				prior := map[*types.TypeParam]bool{}
				for _, tp := range sig.TypeParams {
					_, prior[tp] = binds[tp]
				}
				if isOpen(ops[i]) {
					ok = unifyOpen(pt, ops[i], binds)
				} else if ptr, isPtr := pt.(*types.Ptr); isPtr && ops[i].rawPtr {
					// &x in unsafe code is a pointer to x's type.
					ok = types.Unify(ptr.Elem, ops[i].typ, binds)
				} else {
					ok = c.unifyArg(p, pt, ops[i].typ, binds)
				}
				if !ok && literalForNamed(pt, ops[i]) {
					// A literal where a named type is wanted is of that
					// type, the call's type arguments written or not
					// (SPEC §3.3): the argument check below gives it the
					// type once the call's type arguments are known.
					ok = true
					adapted[i] = true
					if isClosure {
						// A closure literal for a KT[T] says T to the
						// closures after it, as one for an fn(T) -> T
						// does (#2169).
						c.literalBinds(pt, ops[i], binds)
					}
				}
				if !ok && secretBeside(p, ops[i], binds, fixedBy) {
					// A public value beside a secret is taken as one,
					// whatever the order (SPEC §4.6, #2229): the argument
					// check below widens it, as for a function not generic.
					ok = true
				}
				if ok {
					noteFixed(p, ops[i], sig.TypeParams, prior, binds, fixedBy)
				}
				if !ok && bindUnitsOnly(pt, ops[i].typ, binds) {
					// Another number: the argument check below says
					// which conversion, as for a function not generic.
					ok = true
				}
				if !ok {
					unmatched = true
					if hint := unitArgHint(exprString(e.Fun), pt, ops[i].typ, binds); hint != "" {
						c.errorf(ops[i].pos, "%s", hint)
					} else {
						if id, ok := e.Fun.(*ast.Ident); ok && c.printCalls[id] {
							c.errorf(ops[i].pos, "print's destination has a write that returns %s; it must return a Result, as an io.Writer's write does", ops[i].typ)
						} else {
							msg := fmt.Sprintf("cannot use %s as %s for parameter %s of %s", c.describe(ops[i]), pt, p.Name, name)
							if containsParam(pt) {
								c.errorf(ops[i].pos, "%s", msg)
							} else {
								pending[i] = &Error{File: c.file, Pos: ops[i].pos, Msg: msg}
							}
						}
					}
				}
			}
		}
	}
	pass(false)
	if generic {
		// A tuple or an array literal for a KT[T] says what is still
		// open before the closures are typed, as the same literal does
		// for a (T, int): an untyped closure beside it takes that T
		// (#2169). Every other argument that is no closure is read by
		// now, and keeps its T.
		for i, p := range params {
			if adapted[i] && ops[i] != nil && ops[i].mode != invalid {
				c.literalBinds(types.Subst(p.Type, binds), ops[i], binds)
			}
		}
	}
	if generic {
		// A closure's parameter types may name an associated type of a
		// parameter the other arguments bound, such as I.Item: resolve
		// them on the concrete type before typing the closure.
		for _, tp := range sig.TypeParams {
			if b, ok := binds[tp]; ok {
				if _, isTP := b.(*types.TypeParam); !isTP {
					for _, iface := range tp.InterfaceBounds() {
						c.implements(b, iface)
					}
					// where I.Item == T binds T from the concrete type.
					if bn, ok := b.(*types.Named); ok {
						for name, want := range tp.Assoc {
							if v := types.AssocOf(bn, name); v != nil {
								types.Unify(want, v, binds)
							}
						}
					}
				}
			}
		}
	}
	if generic {
		// A closure that writes its parameter types says T, wherever it
		// stands: one that does not, before it, is typed after it with
		// what it said (SPEC: type arguments are inferred from the value
		// arguments). Typed first against fn(T) -> T with T unknown, it
		// bound T to itself (#2172).
		writtenOnly = true
		pass(true)
		writtenOnly = false
	}
	pass(true)
	if generic {
		// A T fixed by one argument and given another of the same type
		// with weaker function flags takes the weaker: two closures for
		// one T, the first that may cross tasks and the second that may
		// not, make T one that may not, as a join of two branches does
		// (#2222, main's review of #2247). A bound asks of the T so
		// weakened, so that par(f) for F: shareable still asks it of each.
		for i, p := range params {
			tp, ok := p.Type.(*types.TypeParam)
			if !ok || ops[i] == nil || ops[i].mode == invalid || ops[i].typ == nil {
				continue
			}
			b, bound := binds[tp]
			if !bound || !types.Identical(b, ops[i].typ) {
				continue
			}
			if have := c.flagsOf(ops[i]); !types.FnFlagsCover(b, have) && types.FnFlagsCover(have, b) {
				binds[tp] = have
			}
		}
		// A closure that never says what a parameter is, one that only
		// returns Err say, takes a type that still has a parameter in it
		// from the call or from Err itself: T then stands for a type
		// parameter of no function being checked, which is no more
		// inferred than unbound.
		for _, tp := range sig.TypeParams {
			if b, ok := binds[tp]; ok && c.hasFreeParam(b) {
				delete(binds, tp)
			}
		}
		// A literal for a KT[T] says T where nothing else does: its type,
		// unified with what KT[T] is declared over, binds what is still
		// open, as the same literal does for a parameter with no name,
		// (T, int) or fn(T) -> T (#2169, the user's answer of 2026-12-29).
		for i, p := range params {
			if adapted[i] && ops[i] != nil && ops[i].mode != invalid {
				c.literalBinds(types.Subst(p.Type, binds), ops[i], binds)
			}
		}
		// A unit parameter only constants with no unit were passed for
		// is no unit: sqrt(2.0) is the sqrt of an f64.
		for _, tp := range sig.TypeParams {
			if _, ok := binds[tp]; ok || tp.Unit == nil {
				continue
			}
			for i, p := range params {
				if op := ops[i]; op != nil && op.mode != invalid && op.untyped && !types.HasUnit(op.typ) && mentionsUnitParam(p.Type, tp) {
					binds[tp] = &types.UnitArg{}
					break
				}
			}
		}
		for _, tp := range sig.TypeParams {
			if _, ok := binds[tp]; !ok {
				if tp.Unit != nil && unmatched {
					// The argument that should have said is refused.
					return c.invalidOp(e.At)
				}
				if tp.Unit != nil {
					mentioned := false
					for _, p := range params {
						mentioned = mentioned || mentionsUnitParam(p.Type, tp)
					}
					if !mentioned {
						c.errorf(e.At, "cannot infer %s in %s: no argument has it and nothing here wants a unit; write it, %s[m](...)", tp.Name, name, name)
					} else {
						c.errorf(e.At, "cannot infer %s in %s: the arguments' units do not say what it is by matching alone; write it, %s[m](...)", tp.Name, name, name)
					}
					return c.invalidOp(e.At)
				}
				if fn := callee.fn; fn != nil && fn.Recv != nil && fn.Sig != nil && fn.Sig.Recv == nil && tp.Index < len(fn.Recv.TypeParams) {
					c.errorf(e.At, "cannot infer %s for %s; write the type's arguments, %s[...].%s(...)", tp.Name, name, fn.Recv.Obj.Name(), fn.Name())
					return c.invalidOp(e.At)
				}
				if id, ok := e.Fun.(*ast.Ident); ok && c.printCalls[id] {
					// print(x, to: w) whose w.write is not a call that
					// returns a Result: said where it was found.
					return c.invalidOp(e.At)
				}
				c.errorf(e.At, "cannot infer %s for %s; write %s[...](...)", tp.Name, name, name)
				return c.invalidOp(e.At)
			}
			c.gpuBounds = callee.fn != nil && callee.fn.Pkg != nil && callee.fn.Pkg.Path == "gpu"
			c.checkTypeArg(tp, binds[tp], e.At)
			c.gpuBounds = false
		}
		sig = types.Subst(sig, binds).(*types.Signature)
		if packed {
			for i := nfixed; i < len(params); i++ {
				params[i] = &types.Param{Name: vp.Name, Mode: ast.Borrow, Type: types.Subst(params[i].Type, binds)}
			}
		}
	}
	// The signature the arguments are checked against: sig itself, or
	// sig with its variadic part written out, a parameter for each
	// element.
	asig := sig
	if packed {
		cp := *sig
		cp.Params = append(append([]*types.Param(nil), sig.Params[:nfixed]...), params[nfixed:]...)
		asig = &cp
	}
	// Check each argument against its (now concrete) parameter.
	checked := len(c.errors)
	for i, p := range asig.Params {
		op := ops[i]
		if op == nil || op.mode == invalid {
			continue
		}
		if packed && i >= nfixed && op.mode == value && op.typ != nil && !op.mutRef {
			// A list where its elements are wanted.
			el := c.sliceElem(op.typ)
			if st, ok := op.typ.(*types.Slice); ok {
				el = st.Elem
			}
			if el != nil && types.Identical(el, p.Type) {
				c.errorf(op.pos, "%s takes the elements of its variadic part %s one by one; spread the list there: ..%s", name, p.Name, exprString(bound[i]))
				continue
			}
		}
		c.fixOpen(op, p.Type)
		if adapted[i] && op.mode == value && !types.Identical(op.typ, p.Type) {
			// A tuple or an array literal checked before T was known,
			// or a closure, is given the KT[int] its parameter is now
			// (#2169).
			c.literalTakes(op, p.Type)
		}
		switch p.Mode {
		case ast.Mut:
			if !op.mutRef {
				c.errorf(op.pos, "parameter %s of %s is mut; pass it as &%s", p.Name, name, exprString(bound[i]))
			} else if !types.Identical(op.typ, p.Type) {
				hint := ""
				if isView(p.Type) && !isView(op.typ) {
					// An array or a List is not a view of itself where
					// the callee may narrow what it is given.
					hint = fmt.Sprintf("; pass a view of it, &%s[..]", exprString(bound[i]))
				}
				if pn, ok := p.Type.(*types.Named); ok {
					if _, isIface := pn.Underlying().(*types.Interface); isIface {
						if _, ok := c.implements(op.typ, pn); ok {
							// A mut interface parameter changes an interface
							// value where it lies; a plain value is not one
							// (SPEC §3.1).
							hint = fmt.Sprintf("; a mut %s is an interface value changed in place, and %s is a plain %s: declare it mut %s: %s, or give the function a type parameter, [T: %s](%s: mut T)", pn, exprString(bound[i]), op.typ, exprString(bound[i]), pn, pn, p.Name)
						}
					}
				}
				c.errorf(op.pos, "cannot pass &%s of type %s as mut %s%s", exprString(bound[i]), op.typ, p.Type, hint)
			}
		case ast.Borrow, ast.Own:
			if pt, isPtr := p.Type.(*types.Ptr); isPtr && op.rawPtr {
				// &x to a raw pointer parameter of a C function.
				if !types.Identical(pt.Elem, op.typ) && types.StoresSecret(op.typ) && !types.StoresSecret(pt.Elem) && i < len(e.Args) {
					// C would read the secrets as what the parameter says.
					c.errorf(op.pos, "%s points at a %s, and C reads parameter %s of %s, a %s, as public data; declare it *%s, which C is trusted with as its signature is, or declassify the values into a public buffer first, where they are meant to be seen", secretText(e.Args[i].Value), op.typ, p.Name, name, p.Type, op.typ)
				} else if !types.Identical(pt.Elem, op.typ) {
					c.errorf(op.pos, "cannot pass &%s of type %s as %s", exprString(bound[i]), op.typ, p.Type)
				} else if pt.Mut && !op.mutable {
					c.errorf(op.pos, "cannot pass &%s as %s: %s is immutable", exprString(bound[i]), p.Type, exprString(bound[i]))
				}
				continue
			}
			if p.Mode == ast.Own {
				c.assignTo(op, p.Type, c.argContext(bound[i], p.Name, name), op.pos)
				c.consume(op, c.ownContext(bound[i], p.Name))
				c.noteInto(op.v, op.pos, callee.fn, name, i)
				if c.spawning && !types.IsShareable(op.typ) {
					c.needf(op.typ, "shareable", op.pos, "cannot pass a value of type %s to a task started in a scope or group; it is not shareable (SPEC §6.3): tasks run on other threads at once", op.typ)
				} else if _, lit := unparenExpr(bound[i]).(*ast.FuncLit); taskSpawn && !lit && !types.IsShareable(op.typ) {
					c.errorf(op.pos, "%s starts a task on %s, a function value of type %s that is not shareable: it may carry an environment that belongs to this task (SPEC §6.3). Pass the closure itself: %s(fn() { ... })", name, exprString(bound[i]), op.typ, exprString(e.Fun))
				} else if sig, ok := op.typ.(*types.Signature); taskSpawn && !lit && ok && sig.Shares && !sig.Plain {
					// A closure that may cross, kept in a variable: the
					// task's start reads its parameter's written type,
					// which says nothing of the environment, and would
					// not mark what it holds shared (#2222).
					c.errorf(op.pos, "%s starts a task on %s, a closure kept in a variable, whose environment the task's start does not hand over; pass the closure itself: %s(fn() { ... }), or call %s in it", name, exprString(bound[i]), exprString(e.Fun), exprString(bound[i]))
				}
				continue
			}
			if op.mutRef {
				c.errorf(op.pos, "parameter %s of %s is a borrow; pass %s without &", p.Name, name, exprString(bound[i]))
			} else if whole := c.sliceArg(op, p.Type); whole != nil {
				// An array or a List borrowed as a slice (SPEC §3).
				bound[i] = whole
			} else {
				what := "argument " + p.Name + " of " + name
				if sel, ok := e.Fun.(*ast.SelectorExpr); ok && c.printDests[sel] {
					// print(x, to: w) is w.write(x): x is what is
					// printed, to the one who wrote it.
					what = "what is printed: write an f-string for anything but a string"
				}
				c.assignTo(op, p.Type, what, op.pos)
			}
			if c.spawning && (!types.IsTrivial(p.Type) || isView(p.Type)) {
				// A slice copies freely and is a borrow all the same.
				c.errorf(op.pos, "a task started in a scope or group passes %s to %s by borrow, but the task may outlive it; declare the parameter 'own %s' and pass an owned value", exprString(op.expr), name, p.Name)
			}
			continue
		}
	}
	// An argument the check refused keeps that refusal alone.
	for i, pe := range pending {
		if pe == nil {
			continue
		}
		for _, e := range c.errors[min(checked, len(c.errors)):] {
			if e.Pos == pe.Pos {
				pending[i] = nil
				break
			}
		}
	}
	// The variadic part of a C call: values with C's representation, each
	// with its own type (an untyped literal takes its default), passed by
	// value with C's promotions.
	for _, x := range extra {
		op := c.valueExpr(x, nil, "variadic argument")
		if op.mode == invalid {
			continue
		}
		if op.mutRef || op.rawPtr {
			c.errorf(op.pos, "cannot pass &%s in the variadic part of %s; take the pointer into a variable first", exprString(x), name)
			continue
		}
		if c.cSide(callee.fn, sig) && types.HoldsSecret(op.typ) {
			c.variadicCrossing(x, op.typ, name)
			continue
		}
		if !types.IsTrivial(op.typ) {
			c.errorf(op.pos, "cannot pass a value of type %s in the variadic part of %s: C takes only values with C's representation", op.typ, name)
		} else if b, ok := types.Underlying(op.typ).(*types.Basic); ok && b.IsHalf() {
			c.errorf(op.pos, "cannot pass %s, %s, in the variadic part of %s, where C promotes a 16-bit float to a double: write %s as f64", exprString(x), b, name, exprString(x))
		}
	}
	c.callCrossing(callee.fn, sig, name, e, bound, ops)
	if callee.fn != nil && callee.recv != nil && callee.fn.Pkg != nil && callee.fn.Pkg.Name == "prelude" {
		c.checkBuiltinNeeds(callee.recv.typ, name, e.At)
	}
	if op := MemOp(callee.fn); op != "" {
		c.checkMemOp(op, callee.fn, binds, bound, e.At)
	}
	if isDrop(callee.fn) && len(bound) == 1 {
		c.dropped(bound[0])
	}
	c.checkMmioAt(callee.fn, binds, e.At)
	c.checkFromRaw(callee.fn, binds, e.At)
	c.checkPointerBuiltin(callee.fn, e.At, ffiQualifier(e.Fun))
	if gpuAtomic(callee.fn) {
		c.checkGPUAtomic(callee.fn, binds, e.At)
	}
	if callee.fn != nil {
		noteClosures(c.recordInstance(callee.fn, c.instanceBinds(callee, binds), e.At), params, bound)
	}
	if gpuFast(callee.fn) {
		c.checkGPUFast(callee.fn, binds, e.At)
	}
	c.checkCallConflicts(callee, asig, ops, bound)
	c.holdCall(e, callee, asig, ops, bound, recvChg, opChg)
	if packed {
		// One argument again: the elements as an array of borrows.
		st := sig.Params[nfixed].Type.(*types.Slice)
		pop := c.packOperand(ops[nfixed:], st, e.End)
		if len(pack) > 0 {
			pop.pos = pack[0].Pos()
		}
		ops = append(ops[:nfixed:nfixed], pop)
		bound = append(bound[:nfixed:nfixed], c.packArg(e, pack, st.Elem))
	}
	ci := &CallInfo{Kind: CallFunc, Fn: callee.fn, Sig: sig, Binds: binds, Args: bound, Extra: extra}
	if callee.recv != nil && callee.method != nil {
		ci.Kind = CallMethod
		ci.Recv = callee.recv.expr
		ci.Dynamic = callee.method.dynamic
		ci.Derefs = callee.method.derefs
	} else if callee.static != nil {
		ci.Static = callee.static
	} else if callee.fn == nil {
		ci.Kind = CallValue
	}
	c.info.Calls[e] = ci
	if c.secretVoid(callee.fn, sig, e) {
		return c.invalidOp(e.At)
	}
	if arenaParams(sig) > 1 {
		name := "this function"
		if callee.fn != nil {
			name = callee.fn.Name()
		}
		c.arenaArgs(sig, ops, callee.recv, name)
	}
	if sig.Result == nil {
		return &operand{mode: novalue, typ: types.Unit, pos: e.At, isUnit: true}
	}
	res := &operand{mode: value, typ: sig.Result, pos: e.At}
	if sig.ResultMut {
		c.errorf(e.At, "index_mut is called by m[i, j] where an element is changed, and its result is a place for that statement alone; write the index, m[i] = x, rather than the call")
		return c.invalidOp(e.At)
	}
	if sig.ResultBorrow {
		res.borrowed = true
		src := c.borrowSource(callee, sig, ops)
		if src != nil {
			// The result may point anywhere into its source.
			res.endPath(src)
			if src == callee.recv && callee.method != nil && callee.method.derefs > 0 {
				// A method called through a handle: the result points
				// into the object behind it.
				res.srcs = endPlaces(c.throughOf(src))
				if isMutHandle(src.typ) && !callee.method.dynamic {
					c.throughMut(res, src, e)
				}
			}
			res.xlNode, res.xlKey = nil, ""
			if holdsHandle(src.typ, map[*types.Named]bool{}) {
				// The callee may have followed a handle of its own.
				if res.srcs == nil {
					res.srcs = c.placesOf(res)
				}
				res.srcs = deepPlaces(res.srcs)
			}
			res.tempRef = src.tempRef || src.mixed || (src.v == nil && src.srcs == nil && !src.borrowed)
			if packed && len(ops) > nfixed && src == ops[nfixed] {
				// It points into the array made for the call.
				res.tempRef = true
			}
			res.place = src.place
			res.mutable = src.mutable
		}
	}
	return res
}

// checkBuiltinNeeds checks the prelude methods that copy or compare
// what a collection holds, which the collection's own bounds do not
// promise can be done: keys() and values() of a Map and items() of a
// Set copy, contains() and index_of() of a List compare with ==. A
// builtin has no body for the checker to find the copy or the
// comparison in, and a method cannot narrow its receiver's parameter,
// so the call is where it is asked, of a type parameter as of a
// concrete type. The prelude's own wrappers over the builtins are let
// through: their callers are the ones asked.
func (c *Checker) checkBuiltinNeeds(rt types.Type, name string, pos token.Pos) {
	if p := c.currentPkg(); p != nil && p.Name == "prelude" {
		return
	}
	for {
		r, ok := rt.(*types.Ref)
		if !ok {
			break
		}
		rt = r.Elem
	}
	isSet := false
	if n, ok := rt.(*types.Named); ok && n.Obj != nil && n.Obj.Name() == "Set" && n.Obj.Pkg != nil && n.Obj.Pkg.Name == "prelude" && len(n.Args) == 1 {
		isSet = true
	}
	copied := func(what string, t types.Type) {
		if types.IsCopyable(t) {
			return
		}
		how := "walk the map with for (k, v) in m"
		if isSet {
			how = "walk the set with for x in s"
		}
		if tp, ok := t.(*types.TypeParam); ok {
			how = fmt.Sprintf("bound it [%s: copyable], or %s", tp, how)
		}
		c.errorf(pos, "%s() copies the %s, and %s cannot be copied; %s", name, what, t, how)
	}
	switch {
	case c.isMap(rt) && name == "keys":
		copied("keys", rt.(*types.Named).Args[0])
	case c.isMap(rt) && name == "values":
		copied("values", rt.(*types.Named).Args[1])
	case isSet && name == "items":
		copied("members", rt.(*types.Named).Args[0])
	case c.isList(rt) && (name == "contains" || name == "index_of"):
		if t := rt.(*types.Named).Args[0]; !types.IsEquatable(t) {
			c.errorf(pos, "%s() compares the elements with ==, and %s cannot be compared; %s", name, t, c.howToCompare(t, "equatable", "an equals(other) -> bool"))
		}
	}
}

// checkCallConflicts refuses a mutable borrow that overlaps another
// operand of the same call: f(&x, x), or x.grow(x) when grow takes its
// receiver by mut.
//
// The uses are compared by place: f(&x.a, &x.b) passes two disjoint
// fields and is allowed, f(&x.a, &x.a) and f(&x, &x.a) are not. A value
// passed by own may not be used again in the call. Then the operands
// are looked into (checkNestedConflicts), and last a closure handed to
// the call is held to what it captures, whole: a capture may not be
// moved into the call, nor mutated by the closure while the call uses
// it in any other way. One fault is reported once.
func (c *Checker) checkCallConflicts(callee *operand, sig *types.Signature, ops []*operand, bound []ast.Expr) {
	type use struct {
		pos    token.Pos
		places []borrowPlace
		mut    bool // exclusive: a mut use or a move
		moved  bool // passed by own: the callee may destroy it
		handle bool // a ref mut handle: the callee may change the object behind it
	}
	type capture struct {
		pos     token.Pos
		v       *types.Var
		mutates bool
	}
	var uses []use
	var captures []capture
	var nested []callUse
	if x := callee.recv; x != nil && sig.Recv != nil && x.mode == value {
		if ps := c.placesOf(x); ps != nil {
			if callee.method != nil && callee.method.derefs > 0 {
				ps = throughPlaces(ps)
			}
			moved := sig.Recv.Mode == ast.Own && !x.borrowed && !types.IsTrivial(x.typ)
			uses = append(uses, use{pos: x.pos, places: ps, mut: sig.Recv.Mode == ast.Mut || moved, moved: moved, handle: isMutHandle(x.typ) && !(callee.method != nil && callee.method.derefs > 0)})
			if x.expr != nil {
				nested = append(nested, callUse{expr: x.expr, mut: sig.Recv.Mode == ast.Mut, borrows: true, places: ps})
			}
		}
	}
	for i, op := range ops {
		if op == nil || bound[i] == nil {
			continue
		}
		arg := op.expr
		for {
			p, ok := arg.(*ast.ParenExpr)
			if !ok {
				break
			}
			arg = p.X
		}
		if fl, ok := arg.(*ast.FuncLit); ok && op.mode == value {
			if ci := c.info.Closures[fl]; ci != nil {
				for _, v := range ci.Captures {
					captures = append(captures, capture{pos: op.pos, v: v, mutates: ci.mutated[v]})
				}
			}
			nested = append(nested, callUse{expr: bound[i]})
			continue
		}
		// A number, a bool or a raw pointer is copied where it is
		// evaluated and uses nothing, unless it is passed by &. Any
		// other argument is handed to the callee where it lies, by
		// address, and is a use of its place until the call is made:
		// a struct, a tuple, an array or an enum, however small and
		// however trivial to copy (SPEC §2.9, §5.4). A slice is a
		// borrow of what it views.
		var ps []borrowPlace
		trivial, copied := true, true
		if op.mode == value {
			ps = c.placesOf(op)
			trivial = types.IsTrivial(op.typ)
			copied = copiedWhereRead(op.typ)
			if isView(op.typ) {
				trivial = false
			}
			if i < len(sig.Params) && isView(sig.Params[i].Type) {
				trivial, copied = false, false
			}
		}
		// A shared handle given to a parameter whose type is a type
		// parameter bounded by an interface with a mut method: the
		// callee can change the object through it, as through a
		// shared T parameter (#2012). The operand was converted to
		// the parameter's type and carries no place of its own; a
		// variable passed as it is lends its own. Only a bare variable
		// is seen here: a handle read from a field (s.h) is not, and the
		// runtime's exclusivity count traps a change made through it
		// while a borrow lives (boundmutxl.dx).
		throughBound := false
		if ps == nil && op.mode == value && isMutHandle(op.typ) && callee.fn != nil && callee.fn.Sig != nil && i < len(callee.fn.Sig.Params) {
			if tp, ok := callee.fn.Sig.Params[i].Type.(*types.TypeParam); ok && boundHasMutMethod(tp) {
				if v := c.boundVar(bound[i]); v != nil {
					ps = c.resolve(borrowPlace{root: v})
					throughBound = ps != nil
				}
			}
		}
		borrows := ps != nil && (!copied || op.mutRef)
		if borrows {
			moved := !throughBound && i < len(sig.Params) && sig.Params[i].Mode == ast.Own && !op.borrowed && !trivial
			uses = append(uses, use{pos: op.pos, places: ps, mut: op.mutRef || moved, moved: moved, handle: isMutHandle(op.typ) && !op.mutRef})
		}
		// Every argument is looked into; only one that borrows from a
		// variable is itself a use of it.
		nested = append(nested, callUse{expr: bound[i], mut: op.mutRef, borrows: borrows, places: ps})
	}
	for i, a := range uses {
		if !a.mut {
			continue
		}
		for j, b := range uses {
			if i == j {
				continue
			}
			for _, p := range a.places {
				for _, q := range b.places {
					if !p.disturbs(q) {
						continue
					}
					if a.moved {
						c.errorf(b.pos, "%s is moved into this call and used again in it; the callee may destroy it first. Call .copy() on the other use", p)
						c.needsCopy(p.root.Type)
						return
					}
					c.errorf(b.pos, "%s is borrowed mutably and used again in the same call; evaluate the other use into a variable first", p)
					return
				}
			}
		}
	}
	// A ref mut handle given to the callee lets it change the object
	// while another operand points into that same object through the
	// same handle. That much is seen here; another handle to the object
	// is what the count of a borrow made for a call is for (holdOps).
	for i, a := range uses {
		if !a.handle {
			continue
		}
		for j, b := range uses {
			if i == j {
				continue
			}
			for _, p := range a.places {
				for _, q := range b.places {
					if (q.depth > p.depth || q.deep) && p.conflicts(q) {
						c.errorf(b.pos, "this operand points into the object behind %s, and the call is also given that shared handle, through which it may change the object; pass a .copy() of what is read here", p)
						return
					}
				}
			}
		}
	}
	if c.checkNestedConflicts(nested) {
		return
	}
	// What looking into the operands does not see: a capture moved into
	// the call, and a capture the closure mutates by other means than
	// the ones mutationOf knows (a for loop over an iterator).
	for _, cap := range captures {
		whole := borrowPlace{root: cap.v}
		for _, u := range uses {
			for _, p := range u.places {
				if !p.conflicts(whole) {
					continue
				}
				switch {
				case u.moved:
					c.errorf(cap.pos, "%s is moved into this call and used again in it; the callee may destroy it first. Call .copy() on the other use", p)
					c.needsCopy(p.root.Type)
					return
				case cap.mutates:
					c.errorf(cap.pos, "%s is changed here while another operand of the same call borrows from it; evaluate this into a variable first", cap.v.Name())
					return
				}
			}
		}
	}
}

// isMutHandle reports whether t is a ref mut handle.
// boundHasMutMethod reports whether one of tp's interface bounds has
// a method that takes its receiver by mut.
func boundHasMutMethod(tp *types.TypeParam) bool {
	for _, b := range tp.Bounds {
		n, ok := b.(*types.Named)
		if !ok {
			continue
		}
		it, ok := n.Underlying().(*types.Interface)
		if !ok {
			continue
		}
		for _, m := range it.Methods {
			if m.Sig != nil && m.Sig.Recv != nil && m.Sig.Recv.Mode == ast.Mut {
				return true
			}
		}
	}
	return false
}

// boundVar is the variable an argument names, through parentheses,
// or nil.
func (c *Checker) boundVar(e ast.Expr) *types.Var {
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
	v, _ := c.info.Uses[id].(*types.Var)
	return v
}

// selfTyped reports whether e's type does not depend on the type wanted
// of it: a place rooted at a variable, or a call whose result type is
// fixed without it (fixedResult, #2073). Not None, a variant, a function
// named alone or an empty literal, which take theirs from what is
// wanted, nor a generic call.
func (c *Checker) selfTyped(e ast.Expr) bool {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	switch x := e.(type) {
	case *ast.Ident:
		if c.fn == nil || c.fn.scope == nil {
			return false
		}
		_, ok := c.fn.scope.Lookup(x.Name).(*types.Var)
		return ok
	case *ast.SelectorExpr:
		return c.selfTyped(x.X)
	case *ast.IndexExpr:
		return c.selfTyped(x.X)
	case *ast.CallExpr:
		return c.fixedResult(x)
	}
	return false
}

// fixedResult reports whether call's result type is fixed without the
// type wanted of it (#2073): a call of a function, a package's or a
// local, that is not generic, or of a method on a variable whose type
// binds the receiver's parameters, the method not generic itself; the
// result, with the receiver's arguments applied, names no type
// parameter. A generic call is not counted, even where its own
// arguments would fix its result: that would make the rule recursive,
// which #2073 chose not to.
func (c *Checker) fixedResult(call *ast.CallExpr) bool {
	if call.As || c.fn == nil || c.fn.scope == nil {
		return false
	}
	var sig *types.Signature
	switch f := unparenExpr(call.Fun).(type) {
	case *ast.Ident:
		if fn, ok := c.fn.scope.Lookup(f.Name).(*types.Func); ok {
			sig = fn.Sig
		}
	case *ast.SelectorExpr:
		id, ok := unparenExpr(f.X).(*ast.Ident)
		if !ok {
			return false
		}
		switch o := c.fn.scope.Lookup(id.Name).(type) {
		case *types.PkgName:
			if fn, ok := o.Pkg.Scope.Lookup(f.Sel).(*types.Func); ok {
				sig = fn.Sig
			}
		case *types.Var:
			// A method of the variable's type: xs.get(0), with xs a
			// List[Circle], gives an Option[Circle].
			if o.Type != nil && !containsParam(o.Type) {
				if m := c.lookupMethod(o.Type, f.Sel); m != nil {
					sig = m.sig
				}
			}
		}
	}
	if sig == nil || len(sig.TypeParams) > 0 || sig.Result == nil {
		return false
	}
	return !containsParam(sig.Result)
}

// resultBoxedInto reports whether a call's result, a bare type parameter,
// goes where an interface is wanted: the result is boxed into the
// interface, and the parameter is what the arguments say, not the
// interface (#2029). Binding it from the wanted type first would make
// first(cs), a List[Circle], a List[Named]. A parameter no argument
// mentions is still bound from the wanted type.
func (c *Checker) resultBoxedInto(sig *types.Signature, want types.Type, params []*types.Param, bound []ast.Expr) bool {
	tp, ok := sig.Result.(*types.TypeParam)
	if !ok {
		return false
	}
	// Only where the arguments say what it is: each argument given to
	// a parameter that mentions it is a place, a variable, a field or
	// an element, or a call whose result type is fixed (fixedResult,
	// #2073), each with its type without a wanted one. An empty literal
	// or a generic call types itself from what is wanted, so there the
	// wanted type still binds it, as it did (#2031's review).
	inArgs := false
	for i, p := range params {
		if !holdsParam(p.Type, tp) {
			continue
		}
		if i >= len(bound) || !c.selfTyped(bound[i]) {
			return false
		}
		inArgs = true
	}
	if !inArgs {
		return false
	}
	n, ok := want.(*types.Named)
	if !ok {
		return false
	}
	it, ok := n.Underlying().(*types.Interface)
	return ok && it.Marker == ""
}

func isMutHandle(t types.Type) bool {
	r, ok := t.(*types.Ref)
	return ok && r.Mut
}

// hasFreeParam reports whether t names a type parameter that is not in
// scope where it is checked: one of a callee still to be inferred, or
// of a generic type, as the T of a bare Err("no"). The type parameters
// of the functions being checked, the innermost and those around it,
// and of their receivers' types, are in scope: there T is a type like
// any other, so a closure written inside fn f[T] may return
// Result[T, E] as it is.
func (c *Checker) hasFreeParam(t types.Type) bool {
	if !containsParam(t) {
		return false
	}
	return mentionsParam(t, func(p *types.TypeParam) bool {
		for fs := c.fn; fs != nil; fs = fs.outer {
			if fs.sig != nil && slices.Contains(fs.sig.TypeParams, p) {
				return false
			}
			if fs.fn != nil && fs.fn.Recv != nil && slices.Contains(fs.fn.Recv.TypeParams, p) {
				return false
			}
		}
		return true
	})
}

// settleResult fixes the result of the closure being inferred, and
// checks against it the returns that left part of it open.
func (c *Checker) settleResult(t types.Type) {
	fs := c.fn
	fs.sig.Result = t
	fs.inferResult = false
	for _, op := range fs.openReturns {
		c.fixOpenFrom(op, t)
		c.assignTo(op, t, "return", op.pos)
	}
	fs.openReturns, fs.openResult = nil, nil
}

// mergeOpen is what two returns of an open variant say together, each
// argument the one of them that is not left open; nil when they are of
// different types or say different things. A nil a is b.
func mergeOpen(a, b *types.Named) *types.Named {
	if a == nil {
		return b
	}
	if a.Origin() != b.Origin() || len(a.Args) != len(b.Args) {
		return nil
	}
	params := a.Origin().TypeParams
	args := make([]types.Type, len(a.Args))
	for i := range a.Args {
		openA := a.Args[i] == types.Type(params[i])
		openB := b.Args[i] == types.Type(params[i])
		switch {
		case openA:
			args[i] = b.Args[i]
		case openB || types.Identical(a.Args[i], b.Args[i]):
			args[i] = a.Args[i]
		default:
			return nil
		}
	}
	return a.Origin().Instantiate(args)
}

// isOpenType reports whether an instance of a generic type leaves one of
// its own parameters open, as the Result of a bare Err does.
func isOpenType(n *types.Named) bool {
	if len(n.Origin().TypeParams) != len(n.Args) {
		return false
	}
	for i := range n.Args {
		if isOpenArg(n, i) {
			return true
		}
	}
	return false
}

// openParams names the parameters n leaves open, "T" or "T and E".
func openParams(n *types.Named) string {
	var names []string
	for i := range n.Args {
		if isOpenArg(n, i) {
			names = append(names, n.Origin().TypeParams[i].Name)
		}
	}
	return strings.Join(names, " and ")
}

// isOpenArg reports whether argument i of n is the type's own parameter,
// left open.
func isOpenArg(n *types.Named, i int) bool {
	params := n.Origin().TypeParams
	return i < len(n.Args) && i < len(params) && n.Args[i] == types.Type(params[i])
}

// mentionsParam reports whether t names a type parameter for which in
// holds, itself or through an associated type of it.
func mentionsParam(t types.Type, in func(*types.TypeParam) bool) bool {
	switch x := t.(type) {
	case *types.TypeParam:
		return in(x)
	case *types.AssocRef:
		return in(x.Param)
	case *types.Named:
		for _, a := range x.Args {
			if mentionsParam(a, in) {
				return true
			}
		}
	case *types.Slice:
		return mentionsParam(x.Elem, in)
	case *types.Array:
		return mentionsParam(x.Elem, in) || (x.LenParam != nil && in(x.LenParam))
	case *types.Ref:
		return mentionsParam(x.Elem, in)
	case *types.Chan:
		return mentionsParam(x.Elem, in)
	case *types.Tuple:
		for _, e := range x.Elems {
			if mentionsParam(e, in) {
				return true
			}
		}
	case *types.Signature:
		for _, p := range x.Params {
			if mentionsParam(p.Type, in) {
				return true
			}
		}
		return x.Result != nil && mentionsParam(x.Result, in)
	}
	return false
}

// paramsKnown reports whether the type parameters left in pt, the type
// of a parameter of a call of sig after what binds holds is put in, are
// all ones the call does not infer: those of the function the call is
// written in, which the wanted result gave. In
//
//	fn br[M]() -> Node[M] => el("br", [], [])
//
// the result binds el's M to br's, so el's lists are List[Attr[M]] and
// List[Node[M]] of br's M, and that is what an empty [] is to be (#865).
// A unit, a length or an associated type left open is still inferred.
func (c *Checker) paramsKnown(pt types.Type, sig *types.Signature, binds map[*types.TypeParam]types.Type) bool {
	given := map[*types.TypeParam]bool{}
	for _, v := range binds {
		mentionsParam(v, func(tp *types.TypeParam) bool {
			given[tp] = true
			return false
		})
	}
	return !awaitsParam(pt, func(tp *types.TypeParam) bool {
		if !given[tp] {
			return true
		}
		for _, sp := range sig.TypeParams {
			if sp == tp {
				// The function calls itself: its own parameter, known
				// only once this call has bound it.
				_, bound := binds[tp]
				return !bound
			}
		}
		return false
	})
}

// awaitsParam is containsParam for the type parameters open holds for:
// whether t has a parameter a call must still infer.
func awaitsParam(t types.Type, open func(*types.TypeParam) bool) bool {
	switch x := t.(type) {
	case *types.TypeParam:
		return open(x)
	case *types.AssocRef:
		return true
	case *types.Basic:
		return x.Unit.HasParam()
	case *types.UnitArg:
		return x.Vec.HasParam()
	case *types.Named:
		for _, a := range x.Args {
			if awaitsParam(a, open) {
				return true
			}
		}
	case *types.Slice:
		return awaitsParam(x.Elem, open)
	case *types.Array:
		return awaitsParam(x.Elem, open) || x.LenParam != nil
	case *types.Ref:
		return awaitsParam(x.Elem, open)
	case *types.Chan:
		return awaitsParam(x.Elem, open)
	case *types.Tuple:
		for _, e := range x.Elems {
			if awaitsParam(e, open) {
				return true
			}
		}
	case *types.Signature:
		for _, p := range x.Params {
			if awaitsParam(p.Type, open) {
				return true
			}
		}
		return x.Result != nil && awaitsParam(x.Result, open)
	}
	return false
}

func containsParam(t types.Type) bool {
	switch x := t.(type) {
	case *types.TypeParam, *types.AssocRef:
		return true
	case *types.Basic:
		return x.Unit.HasParam()
	case *types.UnitArg:
		return x.Vec.HasParam()
	case *types.Named:
		for _, a := range x.Args {
			if containsParam(a) {
				return true
			}
		}
	case *types.Slice:
		return containsParam(x.Elem)
	case *types.Array:
		return containsParam(x.Elem) || x.LenParam != nil
	case *types.Ref:
		return containsParam(x.Elem)
	case *types.Chan:
		return containsParam(x.Elem)
	case *types.Tuple:
		for _, e := range x.Elems {
			if containsParam(e) {
				return true
			}
		}
	case *types.Signature:
		for _, p := range x.Params {
			if containsParam(p.Type) {
				return true
			}
		}
		return x.Result != nil && containsParam(x.Result)
	}
	return false
}

// borrowSource finds the operand a borrowed result derives from.
func (c *Checker) borrowSource(callee *operand, sig *types.Signature, ops []*operand) *operand {
	if sig.Recv != nil && callee.recv != nil && sig.From == sig.Recv.Name {
		return callee.recv
	}
	for i, p := range sig.Params {
		if p.Name == sig.From {
			return ops[i]
		}
	}
	if callee.recv != nil {
		return callee.recv
	}
	return nil
}

// checkReceiver applies the receiver's mode to the bound receiver.
func (c *Checker) checkReceiver(callee *operand, recv *types.Param) {
	x := callee.recv
	if x.mode != value {
		return
	}
	mname := "this method"
	if callee.fn != nil {
		mname = callee.fn.Name()
	}
	if callee.method != nil && callee.method.derefs > 0 && recv.Mode != ast.Borrow {
		if r, ok := x.typ.(*types.Ref); ok && !r.Mut && recv.Mode == ast.Mut {
			c.errorf(x.pos, "cannot call a mut method through ref %s; the object is immutable. Use shared for a mutable object", r.Elem)
			return
		}
		if recv.Mode == ast.Own {
			c.errorf(x.pos, "cannot move the object out of a ref handle to call %s", mname)
			return
		}
	}
	switch recv.Mode {
	case ast.Mut:
		if callee.method != nil && callee.method.derefs > 0 {
			// The object behind the handle is changed, not the handle:
			// what borrows from inside it through this place is in
			// the way; another handle to it is the run-time check's.
			c.checkMutablePlaces(c.throughOf(x), "call "+mname+" on", x.pos)
			return
		}
		if x.arenaMut != "" {
			c.chapterf(chapterArenas, x.pos, "cannot call %s on %s, a mut field of what an arena made: the method takes its receiver by mut, and the field is replaced whole by assignment. Copy it into a variable, call %s there, and assign it back", mname, x.arenaMut, mname)
			return
		}
		if !x.place || !x.mutable {
			name := "this value"
			if x.v != nil {
				name = x.v.Name()
			}
			if x.v == nil && !x.borrowed {
				return // a temporary may be mutated by its own methods
			}
			c.fixf(x.pos, c.mutFix(x.v), "cannot call %s on %s: the method takes its receiver by mut and %s is immutable; declare it with let mut", mname, name, name)
			return
		}
		if x.borrowed && !x.viaRef && !ownedRoot(x.v) {
			c.errorf(x.pos, "cannot call %s through a shared borrow; the method takes its receiver by mut", mname)
		}
		if x.expr != nil {
			c.changeIndex(x.expr, "changed by "+mname)
		}
		if x.v != nil || x.srcs != nil {
			c.checkMutableOp(x, "call "+mname+" on", x.pos)
		}
	case ast.Own:
		c.consume(x, "call "+mname+" which takes its receiver by own")
		c.noteInto(x.v, x.pos, callee.fn, mname, recvIndex)
	}
}

func exprString(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return exprString(x.X) + "." + x.Sel
	case *ast.UnaryExpr:
		if x.Op == token.AND {
			return exprString(x.X)
		}
	case *ast.BasicLit:
		return x.Lit
	}
	return "value"
}

// ---------------------------------------------------------------------------
// Literals

func (c *Checker) structLit(e *ast.StructLit, want types.Type) *operand {
	if e.Fill != nil {
		if v, h := c.variantHandle(e.Type); v != nil {
			return c.variantFillLit(e, v, h)
		}
	}
	tx := c.expr(e.Type, nil)
	if tx.mode == invalid {
		return tx
	}
	if tx.mode != typexpr {
		c.errorf(e.At, "a struct literal needs a type before the brace")
		return c.invalidOp(e.At)
	}
	if e.Fill != nil {
		return c.fillLit(e, tx.typ)
	}
	n, ok := tx.typ.(*types.Named)
	var st *types.Struct
	if ok {
		st, _ = n.Underlying().(*types.Struct)
	}
	if msg := c.collLitAdvice(tx.typ); msg != "" {
		c.errorf(e.At, "%s", msg)
		return c.invalidOp(e.At)
	}
	if st == nil {
		c.errorf(e.At, "%s is not a struct", tx.typ)
		return c.invalidOp(e.At)
	}
	if bl := c.bitsOf(n); bl != nil {
		return c.bitsLit(e, n, bl)
	}
	if types.IsArenaType(n) && c.arenaLit != ast.Expr(e) {
		c.chapterf(chapterArenas, e.At, "%s is an @arena struct, which an arena makes: write the literal in a.make(%s{ ... }), for an arena a", n, n)
	}
	if c.hiddenFields(n) {
		// Each field it names would be refused, and each it leaves out
		// is missing: one refusal says what can be written instead.
		c.errorf(e.At, "%s", c.hiddenLit(n))
		// The values are still read, each as its field's type where the
		// field is known, so that an untyped one, [] for a List, adds
		// no line of its own (values' review of #2241).
		for _, fi := range e.Fields {
			if fi.Value == nil {
				continue
			}
			var want types.Type
			for _, sf := range st.Fields {
				if sf.Name == fi.Name && !containsParam(sf.Type) {
					want = sf.Type
				}
			}
			c.expr(fi.Value, want)
		}
		return c.invalidOp(e.At)
	}
	binds := map[*types.TypeParam]types.Type{}
	open := len(n.TypeParams) > 0 && len(n.Args) == 0
	if open {
		if wn, ok := want.(*types.Named); ok && wn.Origin() == n && len(wn.Args) == len(n.TypeParams) {
			for i, tp := range n.TypeParams {
				binds[tp] = wn.Args[i]
			}
		}
	}
	type pendingField struct {
		op   *operand
		f    *types.Field
		name string
	}
	var pending []pendingField
	seen := map[string]bool{}
	for _, fi := range e.Fields {
		var f *types.Field
		for _, sf := range st.Fields {
			if sf.Name == fi.Name {
				f = sf
			}
		}
		if f == nil {
			c.errorf(fi.At, "%s has no field %s", n, fi.Name)
			c.expr(fi.Value, nil)
			continue
		}
		if seen[fi.Name] {
			c.errorf(fi.At, "field %s is given twice", fi.Name)
		}
		seen[fi.Name] = true
		if !f.Pub && !c.sameOwner(n) {
			c.errorf(fi.At, "field %s of %s is not exported and cannot be set outside its package", fi.Name, n)
		}
		ft := f.Type
		var fwant types.Type = ft
		if open {
			ft = types.Subst(ft, binds)
			if containsParam(ft) {
				fwant = nil
			} else {
				fwant = ft
			}
		}
		op := c.valueExpr(fi.Value, fwant, "field "+fi.Name)
		if op.mode == invalid {
			continue
		}
		if open && isOpen(op) {
			// None for a field of a struct still being inferred: the
			// other fields decide what it holds.
			if !unifyOpen(ft, op, binds) {
				c.errorf(op.pos, "cannot use %s as %s for field %s", c.describe(op), ft, fi.Name)
			}
			pending = append(pending, pendingField{op, f, fi.Name})
		} else if open {
			if !types.Unify(ft, op.typ, binds) {
				c.errorf(op.pos, "cannot use %s as %s for field %s", c.describe(op), ft, fi.Name)
			}
		} else {
			c.fixOpen(op, ft)
			c.assignTo(op, ft, "field "+fi.Name, op.pos)
		}
		c.consume(op, "initialize field "+fi.Name)
		if op.mode == value && types.IsArenaType(n) && arenaView(op.typ) {
			// Checked by make, which says where it is not; a literal
			// written elsewhere has been refused already.
			if c.arenaLit == ast.Expr(e) {
				c.arenaLitPlaces = append(c.arenaLitPlaces, c.placesOf(op)...)
			}
		} else if op.mode == value {
			c.noViewIn(op.typ, "a struct", op.pos)
		}
	}
	for _, sf := range st.Fields {
		if !seen[sf.Name] {
			if _, io := ioErrorKind(n); io && sf.Name == "to" {
				// io.Error's to, added for rename's destination (#1480,
				// step 5): "" for every call of one path, which is what
				// a literal written before it meant.
				c.fixf(e.At, c.appendField(e.End, `to: ""`), "missing field to in %s literal; every field must be given: to is the destination of a rename, \"\" for any other error", n)
				continue
			}
			c.errorf(e.At, "missing field %s in %s literal; every field must be given", sf.Name, n)
		}
	}
	t := types.Type(n)
	if open {
		args := make([]types.Type, len(n.TypeParams))
		for i, tp := range n.TypeParams {
			b, ok := binds[tp]
			if !ok {
				c.errorf(e.At, "cannot infer %s for %s; write %s[...]{...}", tp.Name, n, n)
				return c.invalidOp(e.At)
			}
			args[i] = b
		}
		t = n.Instantiate(args)
		for i, tp := range n.TypeParams {
			c.noteHandleArg(tp, args[i], func() string { return t.String() }, e.At)
		}
		for _, pf := range pending {
			ft := types.Subst(pf.f.Type, binds)
			c.fixOpen(pf.op, ft)
			c.assignTo(pf.op, ft, "field "+pf.name, pf.op.pos)
		}
	}
	c.info.StructLits[e] = t.(*types.Named)
	return &operand{mode: value, typ: t, pos: e.At}
}

func (c *Checker) tupleLit(e *ast.TupleLit, want types.Type) *operand {
	if len(e.Elems) == 0 {
		return &operand{mode: value, typ: types.Unit, pos: e.At, isUnit: true}
	}
	var wt *types.Tuple
	if want != nil {
		wt, _ = types.Underlying(want).(*types.Tuple)
		if wt != nil && len(wt.Elems) != len(e.Elems) {
			wt = nil
		}
	}
	view := c.subjectTuple == e
	c.subjectTuple = nil
	tt := &types.Tuple{}
	var ops []*operand
	var gone []bool
	for i, el := range e.Elems {
		var ew types.Type
		if wt != nil {
			ew = wt.Elems[i]
		}
		op := c.valueExpr(el, ew, "tuple element")
		c.fixOpen(op, ew)
		if ew == nil && isOpen(op) {
			c.errorf(op.pos, "this %s does not say what it holds, and nothing here does; give the tuple a type, as in let t: (int, Option[int]) = ...", op.variant.Name)
			op = c.invalidOp(op.pos)
		}
		t := c.assignTo(op, ew, "tuple element", el.Pos())
		ops = append(ops, op)
		tt.Elems = append(tt.Elems, t)
		// gone are the elements whose variable had moved when it was
		// read, which reading it has said.
		was := false
		if op.v != nil {
			_, was = c.fn.moved[op.v]
		}
		gone = append(gone, was)
	}
	if view {
		// The subject of a match: when an element cannot be moved and
		// none is a temporary, nothing is moved and the bindings borrow,
		// each from the variable its element came from.
		anyBorrow, anyTemp := false, false
		for _, op := range ops {
			if op.mode != value || (types.IsTrivial(op.typ) && !isView(op.typ)) {
				continue
			}
			if op.borrowed || (op.v != nil && op.field) {
				// A borrow, or a field that cannot be moved out.
				anyBorrow = true
			} else if op.v == nil {
				anyTemp = true
			}
		}
		if anyBorrow && !anyTemp {
			roots := make([][]borrowPlace, len(ops))
			for i, op := range ops {
				roots[i] = c.placesOf(op)
				c.checkHeldAcross(op, "an earlier element of the tuple", e.Elems[i+1:]...)
			}
			view := &operand{mode: value, typ: tt, pos: e.At, borrowed: true, roots: roots}
			c.info.TupleViews[e] = true
			c.info.Lent[e] = LentYes
			for _, op := range ops {
				// Every element is read: what binds the tuple holds
				// the boxes each was read through.
				view.derefs = append(view.derefs, op.derefs...)
			}
			return view
		}
	}
	// The elements were all read before any is taken, so a variable
	// named twice was not yet moved when its mentions were read, here
	// or in an element that has since taken it: (c, c), (c, Some(c)).
	// Each is held to the rule where it is taken: one that has moved
	// since it was read cannot be taken again.
	for i, op := range ops {
		if v := op.v; v != nil && op.mode == value && !op.borrowed && !op.field && !gone[i] {
			if _, moved := c.fn.moved[v]; moved {
				c.checkNotMoved(v, op.pos)
				continue
			}
		}
		c.consume(op, "build a tuple")
		if op.mode == value {
			c.noViewIn(op.typ, "a tuple", op.pos)
		}
	}
	return &operand{mode: value, typ: literalType(want, tt), pos: e.At}
}

// subjectExpr checks the subject of a match, an if let or a while let.
// A tuple written there may be a view of borrows (see tupleLit) unless
// the subject is consumed with own.
func (c *Checker) subjectExpr(e ast.Expr, own bool, what string) *operand {
	inner := e
	for {
		p, ok := inner.(*ast.ParenExpr)
		if !ok {
			break
		}
		inner = p.X
	}
	if t, ok := inner.(*ast.TupleLit); ok && !own {
		c.subjectTuple = t
	}
	op := c.valueExpr(e, nil, what)
	c.subjectTuple = nil
	if isOpen(op) {
		op.typ = c.reportOpen(e.Pos(), op, bindOpenFix)
	}
	return op
}

// mutSubject checks the subject of a match mut, an if let or a
// while let written with mut: a place the function may change, as &
// asks of an argument, and one that lies in a variable, not behind a
// handle. It marks the subject for the backends and reports whether
// the bindings name its parts. They do when the subject is refused as
// well, so that it is one error; not when it is a handle to an enum,
// which is then matched as any handle is.
func (c *Checker) mutSubject(e ast.Expr, subj *operand, st types.Type, form string) bool {
	pos := e.Pos()
	if _, ok := c.enumBehindHandle(st); ok {
		c.errorf(pos, "%s cannot reach through a handle: the subject is a %s; match it without mut and change the object through the handle", form, st)
		return false
	}
	switch {
	case subj.viaRef || subj.xlNode != nil:
		c.errorf(pos, "%s cannot reach through a handle: the object may be reached by another handle while the arm runs; change its fields by assignment (h.field = value), or move the value out with replace(&h.field, ...), match it, and put it back", form)
		return true
	case subj.place && subj.v != nil && subj.borrowed && !ownedRoot(subj.v):
		c.errorf(pos, "%s cannot change %s through a shared borrow; take it as a mut parameter", form, subj.v.Name())
		return true
	case !subj.place || !subj.mutable:
		if subj.v != nil && subj.place && !subj.mutable {
			c.fixf(pos, c.mutFix(subj.v), "%s changes %s in place, and %s is immutable; declare it with let mut, or take it as a mut parameter", form, subj.v.Name(), subj.v.Name())
		} else {
			c.errorf(pos, "%s needs a place to change: a mutable variable, a field or an element of one; to take apart a value that is computed here, match it without mut and own what it binds", form)
		}
		return true
	}
	if subj.expr != nil && !c.changeIndex(subj.expr, "changed in place") {
		return true
	}
	if !c.checkMutableOp(subj, "change", pos) {
		return true
	}
	c.info.MatchMut[e] = true
	return true
}

// subjectPattern checks a pattern against a subject. The bindings of a
// tuple of borrows borrow from the variable of their own element.
func (c *Checker) subjectPattern(p ast.Pattern, t types.Type, borrowed bool, subj *operand) {
	// Only here may a pattern fail, so only here is a qualified name
	// that is a package-level constant compared.
	c.refutable = true
	defer func() { c.refutable = false }()
	defer func() { c.patDerefs = nil }()
	if subj.expr != nil {
		// A binding may take the name of the local the subject is
		// (hides.go).
		saved := c.hides
		c.hides.narrows, c.hides.near = narrowing(subj.expr), subj.expr
		defer func() { c.hides.narrows, c.hides.near = saved.narrows, saved.near }()
	}
	if subj.roots == nil {
		c.pattern(p, t, borrowed, c.placesOf(subj))
		return
	}
	tp, isTuple := p.(*ast.TuplePat)
	tt, _ := types.Underlying(t).(*types.Tuple)
	if !isTuple || tt == nil || len(tp.Elems) != len(tt.Elems) || len(tp.Elems) != len(subj.roots) {
		if c.pattern(p, t, borrowed, nil) > 0 {
			c.errorf(p.Pos(), "a tuple of borrows is matched element by element; write a tuple pattern here")
		}
		return
	}
	for i, el := range tp.Elems {
		c.pattern(el, tt.Elems[i], borrowed, subj.roots[i])
	}
}

func (c *Checker) arrayLit(e *ast.ArrayLit, want types.Type) *operand {
	if at, ok := simdArrayWant(want); ok && e.Type == nil {
		// [1.0, 2.0, 3.0, 4.0] where a Simd[f32, 4] is wanted: the
		// literal of its lanes, every one written (docs/simd.md).
		if int64(len(e.Elems)) != at.Len {
			c.errorf(e.At, "a %s literal has %d lanes, and this one has %d; write each lane, or %s.splat(x)", want, at.Len, len(e.Elems), want)
			return c.invalidOp(e.At)
		}
		op := c.arrayLit(e, at)
		if op.mode == invalid {
			return op
		}
		return &operand{mode: value, typ: want, pos: e.At}
	}
	if e.Type == nil && len(e.Elems) > 0 && !wantsArray(want) && !c.arrayArgs[e] {
		// [a, b] where no array or slice is wanted is a List (SPEC
		// §4.2), compiled as [T][a, b] with T from the elements or
		// from the List wanted.
		lit, ok := c.info.Erased[e].(*ast.CollectionLit)
		if !ok {
			lit = &ast.CollectionLit{At: e.At, Kind: ast.ListColl, Elems: e.Elems, Open: e.At, End: e.End}
			c.info.Erased[e] = lit
		}
		return c.collectionLit(lit, want)
	}
	if _, ok := c.info.Erased[e].(*ast.CollectionLit); ok && (len(e.Elems) > 0 || e.Type != nil || !c.isList(want)) {
		// A List made of it by a check that was undone, a probe for a
		// vector: it is an array where it is wanted as one.
		delete(c.info.Erased, e)
	}
	var elem types.Type
	var length int64 = -1
	var lenParam *types.TypeParam
	var pending *types.PendingLen
	if e.Type != nil {
		t := c.typeOf(e.Type, c.fn.scope)
		switch u := t.(type) {
		case *types.Array:
			elem, length, lenParam, pending = u.Elem, u.Len, u.LenParam, u.Pending
		case *types.Slice:
			c.errorf(e.At, "a slice is a borrow and cannot be built from a literal; use an array or a List")
			return c.invalidOp(e.At)
		default:
			c.errorf(e.At, "%s is not an array type", t)
			return c.invalidOp(e.At)
		}
	} else if want != nil {
		switch u := types.Underlying(want).(type) {
		case *types.Array:
			elem = u.Elem
			if len(e.Elems) == 0 && u.Len > 0 {
				c.fixf(e.At, c.emptyFix(e, fmt.Sprintf("%s{}", want)), "[] is the empty array, and a %s is wanted; write %s{} for one with every element zeroed", want, want)
				return c.invalidOp(e.At)
			}
		case *types.Slice:
			// An array literal where a slice is borrowed (sliceArg).
			elem = u.Elem
		}
		if len(e.Elems) == 0 && e.Type == nil && c.isList(want) {
			// [] where a List is wanted is the empty list, [T][] (SPEC
			// §4.2), and is compiled as that literal.
			lit, ok := c.info.Erased[e].(*ast.CollectionLit)
			if !ok {
				lit = &ast.CollectionLit{At: e.At, Kind: ast.ListColl, Open: e.At, End: e.End}
				c.info.Erased[e] = lit
			}
			return c.collectionLit(lit, want)
		}
	}
	if length >= 0 && int64(len(e.Elems)) > length && len(e.Elems) != 0 {
		c.errorf(e.At, "too many elements: the array holds %d", length)
	}
	if length >= 0 && len(e.Elems) == 0 && elem != nil && !c.hasDefault(elem) {
		c.errorf(e.At, "[%d]%s{} needs every element; %s has no default value", length, elem, elem)
	} else if length >= 0 && int64(len(e.Elems)) < length && elem != nil && !c.hasDefault(elem) {
		c.errorf(e.At, "this [%d]%s needs every element, and has %d; %s has no default value for the rest", length, elem, len(e.Elems), elem)
	} else if length >= 0 && int64(len(e.Elems)) < length && elem != nil {
		if why := c.droppedDefault(elem); why != "" {
			if len(e.Elems) == 0 {
				c.errorf(e.At, "[%d]%s{} gives every element its default, and %s has none: %s; write every element out", length, elem, elem, why)
			} else {
				c.errorf(e.At, "this [%d]%s gives %d of its elements their default, and %s has none: %s; write every element out", length, elem, length-int64(len(e.Elems)), elem, why)
			}
		}
	}
	// With nothing wanted the first element that has a type decides it.
	// A None before that one waits for it, and so does an untyped
	// number: numbers alone unify as the two sides of an operator do, to
	// a float when one of them is (SPEC §4.2).
	var waiting, numbers []*operand
	inferred := elem == nil
	for _, el := range e.Elems {
		op := c.valueExpr(el, elem, "array element")
		if elem == nil && isOpen(op) {
			waiting = append(waiting, op)
			continue
		}
		if elem == nil && untypedNumber(op) != types.Invalid {
			numbers = append(numbers, op)
			continue
		}
		if inferred && elem != nil && op.typ != nil && types.Identical(op.typ, elem) {
			// An element with weaker function flags than those before
			// it: the elements' type is the weaker, as a join's is
			// (#2222, main's review of #2247).
			if have := c.flagsOf(op); !types.FnFlagsCover(elem, have) && types.FnFlagsCover(have, elem) {
				elem = have
			}
		}
		c.fixOpen(op, elem)
		t := c.assignTo(op, elem, "array element", el.Pos())
		if elem == nil {
			elem = t
		}
		c.consume(op, "build an array")
		if op.mode == value {
			c.noViewIn(op.typ, "an array", op.pos)
		}
	}
	if elem == nil && len(numbers) > 0 {
		elem = types.Typ[types.Int]
		for _, op := range numbers {
			if untypedNumber(op) == types.UntypedFloat {
				elem = types.Typ[types.Float]
			}
		}
	}
	for _, op := range numbers {
		c.assignTo(op, elem, "array element", op.pos)
	}
	for _, op := range waiting {
		if elem == nil {
			c.errorf(op.pos, "this %s does not say what it holds, and no other element does; give the array a type, as in let xs: [2]Option[int] = ...", op.variant.Name)
			return c.invalidOp(e.At)
		}
		c.fixOpen(op, elem)
		c.assignTo(op, elem, "array element", op.pos)
		c.consume(op, "build an array")
	}
	if elem == nil {
		c.fixf(e.At, c.emptyFix(e, "[T][]"), "[] has no element type here: nothing says what it holds; write [T][] for an empty List[T], or use it where a list, an array or a slice of a known type is wanted")
		return c.invalidOp(e.At)
	}
	if lenParam != nil {
		if len(e.Elems) > 0 {
			c.errorf(e.At, "an array sized by a constant parameter can only be zeroed: [%s]%s{}", lenParam.Name, elem)
		}
		return &operand{mode: value, typ: &types.Array{Len: -1, LenParam: lenParam, Elem: elem}, pos: e.At}
	}
	if length < 0 {
		length = int64(len(e.Elems))
	}
	if pending != nil {
		// A length still being computed: only in the cycle that a
		// length's const reports (evallen.go).
		a := &types.Array{Elem: elem, Pending: pending}
		pending.Arrays = append(pending.Arrays, a)
		return &operand{mode: value, typ: a, pos: e.At}
	}
	if e.Type == nil {
		return &operand{mode: value, typ: literalType(want, &types.Array{Len: length, Elem: elem}), pos: e.At}
	}
	return &operand{mode: value, typ: &types.Array{Len: length, Elem: elem}, pos: e.At}
}

// untypedNumber is the kind of op when it is an untyped integer or
// float constant, and Invalid otherwise.
func untypedNumber(op *operand) types.BasicKind {
	if b, ok := op.typ.(*types.Basic); ok && op.mode == value && (b.Kind == types.UntypedInt || b.Kind == types.UntypedFloat) {
		return b.Kind
	}
	return types.Invalid
}

func (c *Checker) chanExpr(e *ast.ChanExpr) *operand {
	elem := c.typeOf(e.Elem, c.fn.scope)
	if !c.noViewIn(elem, "a channel", e.Elem.Pos()) {
		return c.invalidOp(e.At)
	}
	if !types.IsShareable(elem) {
		c.needf(elem, "shareable", e.Elem.Pos(), "chan %s: values of type %s are not shareable and cannot be sent between tasks (SPEC §6.3)", elem, elem)
	}
	if e.Cap != nil {
		cp := c.valueExpr(e.Cap, types.Typ[types.Size], "channel capacity")
		c.assignTo(cp, types.Typ[types.Size], "channel capacity", cp.pos)
	}
	return &operand{mode: value, typ: &types.Chan{Elem: elem}, pos: e.At}
}

// flagsOf is op's type as its function marks go: a named function
// written for a value has no environment, as funcValue will record.
func (c *Checker) flagsOf(op *operand) types.Type {
	if op.mode == funcref {
		if sig, ok := op.typ.(*types.Signature); ok {
			return sig.AsPlain()
		}
	}
	return op.typ
}

// ---------------------------------------------------------------------------
// Closures

func (c *Checker) funcLit(e *ast.FuncLit, want types.Type) *operand {
	escaping := c.escaping
	spawning := c.spawning
	startingTask := c.startingTask
	startScope, startInLoop := c.startScope, c.startInLoop
	c.escaping = true
	c.spawning = false
	c.startingTask = false
	c.startScope, c.startInLoop = nil, false
	var wsig *types.Signature
	if want != nil {
		wsig, _ = types.Underlying(want).(*types.Signature)
		if wsig != nil && len(wsig.Params) != len(e.Params) {
			c.errorf(e.At, "this closure takes %d parameter(s) but a %s is expected", len(e.Params), wsig)
			wsig = nil
		}
	}
	sig := &types.Signature{}
	scope := types.NewScope(c.fn.scope)
	outer := c.fn
	fs := newFuncState(outer, sig, scope, nil)
	fs.runOnce = spawning && !startingTask
	scope.Depth = fs.depth
	c.fn = fs
	for i, prm := range e.Params {
		var pt types.Type
		mode := prm.Mode
		if prm.Type != nil {
			pt = c.typeOf(prm.Type, scope)
		} else if wsig != nil {
			pt = wsig.Params[i].Type
			mode = wsig.Params[i].Mode
		} else {
			c.errorf(prm.At, "cannot infer the type of parameter %s; write %s: T", prm.Name, prm.Name)
			pt = types.Typ[types.Invalid]
		}
		v := types.NewVar(prm.Name, prm.At, pt)
		if mode == ast.Borrow && prm.Type != nil && !prm.Variadic {
			// No mode is written: it is the one the type the closure
			// is given to says, or else what the body does.
			if wsig != nil {
				if wsig.Params[i].Mode == ast.Own {
					mode = ast.Own
				}
			} else {
				mode = c.litMode(e, i, v)
			}
		}
		sig.Params = append(sig.Params, &types.Param{Name: prm.Name, Mode: mode, Type: pt})
		v.IsParam = true
		v.Mode = mode
		v.Depth = fs.depth
		v.Borrowed = isView(pt)
		c.declare(scope, prm.Name, v, prm.At)
		c.info.Defs[prm] = v
	}
	if e.Result != nil {
		sig.Result = c.typeOf(e.Result, scope)
	} else if wsig != nil && !c.hasFreeParam(wsig.Result) {
		sig.Result = wsig.Result
	} else {
		fs.inferResult = true
		if wsig != nil {
			fs.resultHint = wsig.Result
		}
	}
	if e.Expr != nil {
		op := c.valueExpr(e.Expr, sig.Result, "closure body")
		if sig.Result == nil {
			c.fixOpenFrom(op, fs.resultHint)
		}
		if sig.Result == nil && op.mode == value && !op.isUnit {
			if fs.resultHint == nil && isOpen(op) {
				c.errorf(op.pos, "cannot infer the %s of this closure's result; write the result type, fn(...) -> %s", openParams(op.typ.(*types.Named)), op.typ)
			}
			sig.Result = c.assignTo(op, nil, "closure body", op.pos)
		} else if sig.Result != nil {
			c.assignTo(op, sig.Result, "closure result", op.pos)
			c.keepBoxed(op, sig.Result, "the result of the closure")
		}
		c.checkReturnOwnership(op, e.Expr.Pos())
	} else {
		c.block(e.Body, scope)
		if sig.Result == nil && fs.openResult != nil {
			// Every return left part of the result open: it is what
			// they say, and the call infers the rest or says it cannot.
			// With no call to say it, nothing will.
			if fs.resultHint == nil {
				c.errorf(fs.openReturns[0].pos, "cannot infer the %s of this closure's result; write the result type, fn(...) -> %s", openParams(fs.openResult), fs.openResult)
			}
			c.settleResult(fs.openResult)
		}
		if sig.Result != nil && e.Body.Arrow && !c.terminates(e.Body) {
			// fn(...) => for ...: the result was wanted by where the
			// closure goes, and a loop yields none (#1466).
			c.errorf(e.Body.Stmts[0].Pos(), "this closure's body is a loop, which yields no value, but the closure returns %s; write its body in a block, fn(...) { for ... }, with the return after the loop", sig.Result)
		} else if sig.Result != nil && !c.terminates(e.Body) {
			c.errorf(e.Body.End, "closure must return a %s on every path; add a return", sig.Result)
		}
		if sig.Result == nil && wsig != nil && wsig.Result != nil && containsParam(wsig.Result) {
			// The call is inferring the result and the body returned no
			// value: the closure returns unit, which binds T = () in a
			// parameter of type fn() -> T. Its returns carry nothing and
			// the backends supply the unit.
			sig.Result = types.Unit
		}
	}
	c.lastUses(fs)
	c.fn = outer
	ci := &ClosureInfo{Sig: sig, Escapes: escaping, Task: spawning, mutated: fs.mutated, copyChanged: fs.copyChanged}
	for _, v := range fs.captureOrder {
		ci.Captures = append(ci.Captures, v)
		c.capturedVars[v] = true
	}
	c.settleInPlace(fs)
	for v := range fs.mutated {
		c.noteMutated(v) // a closure nested in a closure mutates for both
	}
	for v := range fs.copyChanged {
		c.noteCopyChanged(v) // and changes the outer closure's copy
	}
	c.info.Closures[e] = ci
	// Captures, in the order the body first names them: a capture of a
	// nested closure is added to the enclosing one's here, and the
	// enclosing closure's environment is laid out in that order, so a
	// map's order would change the emitted code from one build to the
	// next (#2248).
	for _, v := range fs.captureOrder {
		pos := fs.captures[v]
		if v.Depth < outer.depth && outer.depth > 0 {
			c.fn = outer
			c.capture(v, pos)
		}
		if !escaping {
			c.checkNotMoved(v, pos)
			continue
		}
		if startingTask && startScope != nil && c.scopeBorrow(ci, startScope, v, pos, fs.mutated[v], startInLoop, outer.depth) {
			continue
		}
		if !types.IsTrivial(v.Type) && types.IsCopiedWhereTaken(v.Type) && !isView(v.Type) {
			// A value: the closure keeps a copy, and v stays.
			c.checkNotMoved(v, pos)
			if spawning && !types.IsShareable(v.Type) {
				// A copy the task keeps asks shareable of a T being
				// inferred, as a borrow it keeps does (#608 step 14, G7).
				c.needf(v.Type, "shareable", pos, "a task started in a scope or group captures %s, of type %s, which is not shareable (SPEC §6.3): tasks run on other threads at once", v.Name(), v.Type)
			}
			if ci.Copies == nil {
				ci.Copies = map[*types.Var]bool{}
			}
			ci.Copies[v] = true
			continue
		}
		if v.Borrowed && types.IsTrivial(v.Type) && !isView(v.Type) {
			// A let of a trivial value read where it lies (#1775): a
			// copy for a closure that outlives it, never a refusal.
			c.copyLet(v, "to be captured by a closure that outlives this scope")
		}
		if v.Borrowed || (v.IsParam && v.Mode != ast.Own && !types.IsTrivial(v.Type)) {
			if arenaView(v.Type) {
				c.chapterf(chapterArenas, pos, "closure captures %s, a borrow of what an arena made, but the closure outlives this scope; read what it needs from %s into a variable before the closure", v.Name(), v.Name())
				continue
			}
			c.errorf(pos, "closure captures %s, which is a borrow, but the closure outlives this scope; %s", v.Name(),
				copyOr(v.Type, fmt.Sprintf("capture an owned copy: let %s = %s.copy() before the closure", v.Name(), v.Name()),
					fmt.Sprintf("%s: give the closure an owned value, moved into it, or keep the closure within this scope", cannotCopy(v.Type))))
			if v.IsParam && !v.Borrowed {
				// A parameter captured by a closure that outlives the
				// call is kept (SPEC §2.9).
				c.keeps(v)
			}
			c.needsCopy(v.Type)
			continue
		}
		if types.IsTrivial(v.Type) {
			c.checkNotMoved(v, pos)
			continue
		}
		c.checkNotMoved(v, pos)
		if spawning && !types.IsShareable(v.Type) {
			c.needf(v.Type, "shareable", pos, "a task started in a scope or group captures %s, of type %s, which is not shareable (SPEC §6.3): tasks run on other threads at once", v.Name(), v.Type)
		}
		c.markMoved(v, pos)
	}
	if ci := c.info.Closures[e]; ci != nil && len(ci.Captures) == 0 {
		// Without captures the value has no environment: it may cross
		// tasks and be copied, like a named function.
		return &operand{mode: value, typ: sig.AsPlain(), pos: e.At}
	}
	if ci := c.info.Closures[e]; ci != nil && !ci.Task && closureShares(ci) {
		// Its environment may cross tasks (SPEC §6.3, #2222). Not a
		// task's body given where it is written: it crosses as the
		// task, which its builder shares, never as a value, and it pays
		// nothing for what it would not use.
		ci.Shares = true
		return &operand{mode: value, typ: sig.AsShares(), pos: e.At}
	}
	return &operand{mode: value, typ: sig, pos: e.At}
}

// ---------------------------------------------------------------------------
// Control expressions

func (c *Checker) ifExpr(e *ast.IfExpr, want types.Type) *operand {
	prev := c.openBare(want, ifTails(e.If, nil))
	return c.closeBare(prev, c.ifExpr0(e, want))
}

func (c *Checker) ifExpr0(e *ast.IfExpr, want types.Type) *operand {
	s := e.If
	if s.Else == nil {
		c.errorf(s.At, "an if used as a value needs an else branch")
	}
	c.enterBorrowScope()
	defer c.leaveBorrowScope()
	c.ifHeader(s)
	saved := c.snapshot()
	proven := c.fn.cpuProven
	if s.Let == nil {
		c.fn.cpuProven |= c.cpuProves(s.Cond)
	}
	thenOp := c.blockValue(s.Then, want)
	c.fn.cpuProven = proven
	if thenOp.mode == novalue && thenOp.noval == nil {
		thenOp.noval = noValueOf(s.Then.At, "branch", &ast.BlockExpr{Block: s.Then})
	}
	c.yieldOwned(thenOp)
	m1 := c.fn.moved
	t1 := c.fn.terminated
	c.restore(saved)
	// The names an if let binds exist in the then branch only: the else
	// branch runs when the pattern did not match and nothing was bound.
	c.checkEscape(thenOp, c.fn.scope)
	c.popScope()
	var elseOp *operand
	if s.Else != nil {
		switch el := s.Else.(type) {
		case *ast.Block:
			elseOp = c.blockValue(el, want)
			if elseOp.mode == novalue && elseOp.noval == nil {
				elseOp.noval = noValueOf(el.At, "branch", &ast.BlockExpr{Block: el})
			}
		case *ast.IfStmt:
			elseOp = c.ifExpr0(&ast.IfExpr{If: el}, want)
		}
		if _, chain := s.Else.(*ast.IfStmt); chain {
			// else if: the backends give its branches this if's own
			// result, so nothing is yielded from one to the other.
			c.yieldVar(elseOp)
		} else {
			c.yieldOwned(elseOp)
		}
	}
	c.mergeMoves(m1, t1)
	if thenOp.mode == invalid || elseOp == nil || elseOp.mode == invalid {
		return c.invalidOp(s.At)
	}
	return c.joinValues(thenOp, elseOp, want, s.At)
}

// joinValues unifies the types of two branches of a value expression.
// borrowRoot follows a borrow local to the variable it ultimately
// borrows from.
func borrowRoot(v *types.Var) *types.Var {
	for v != nil && v.Root != nil && !v.IsParam {
		v = v.Root
	}
	return v
}

// joinedVar is the variable a joined value borrows from: the one the
// borrowed branch borrows, or the shared root when both do.
func joinedVar(a, b *operand) *types.Var {
	switch {
	case a.borrowed && !b.borrowed:
		return a.v
	case b.borrowed && !a.borrowed:
		return b.v
	case a.borrowed && b.borrowed:
		if a.v != nil && b.v != nil && borrowRoot(a.v) == borrowRoot(b.v) {
			return a.v
		}
	}
	return nil
}

func (c *Checker) joinValues(a, b *operand, want types.Type, pos token.Pos) *operand {
	if a.pending != nil || b.pending != nil {
		return c.joinPending(a, b, want, pos)
	}
	r := c.joinValues0(a, b, want, pos)
	// A borrow joined with a value made in the other branch lives only
	// as long as that value does: to the end of the statement.
	r.mixed = a.mixed || b.mixed || (r.borrowed && (ownsNew(a) || ownsNew(b)))
	// What is reached inside such a value, a field, an element or a
	// borrowed result, may lie in the temporary one branch made.
	r.tempRef = r.tempRef || r.mixed || (r.borrowed && (a.tempRef || b.tempRef))
	// For where a value result lies (lies.go): a branch that makes a
	// value owning a buffer, which a constant does not, and what each
	// branch's own or and joins recorded.
	for _, op := range []*operand{a, b} {
		if op.mode == value && !op.borrowed && op.typ != nil && !isNever(op.typ) && !types.IsTrivial(op.typ) && !ownsNothing(op) {
			r.lieOwns = true
		}
		r.lieOwns = r.lieOwns || op.lieOwns
		r.lieAlso = append(r.lieAlso, op.lieAlso...)
	}
	if r.mode == value && r.borrowed {
		// The value borrows from whichever branch ran, so it holds the
		// places of both: a mutation of either must be refused.
		for _, op := range []*operand{a, b} {
			if op.borrowed {
				r.srcs = append(r.srcs, c.placesOf(op)...)
				r.derefs = append(r.derefs, conditional(op.derefs)...)
			}
		}
	}
	return r
}

// ownsNew reports whether a branch yields a value it owns, other than a
// string literal, which is never freed.
func ownsNew(op *operand) bool {
	if op.mode == value && op.boxed {
		// Even a scalar: the box is new.
		return true
	}
	if op.mode != value || op.borrowed || op.typ == nil || types.IsTrivial(op.typ) || isNever(op.typ) {
		return false
	}
	e := op.expr
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	if lit, ok := e.(*ast.BasicLit); ok && (lit.Kind == token.STRING || lit.Kind == token.RAWSTRING) {
		return false
	}
	return true
}

func (c *Checker) joinValues0(a, b *operand, want types.Type, pos token.Pos) *operand {
	if want == nil {
		// A branch that names a function is that function's value, as a
		// let without a type makes it (#2305): the join knows values
		// and branches that yield nothing, and took a name for the
		// second. What is no value, a type, a generic function or a
		// method, says what it is, once.
		for _, op := range []*operand{a, b} {
			if op.mode == funcref {
				c.funcValue(op, nil)
			}
		}
		for _, op := range []*operand{a, b} {
			switch op.mode {
			case value, novalue, invalid:
			default:
				c.describeNonValue(op, "a branch")
				op.mode = invalid
			}
		}
		if a.mode == invalid || b.mode == invalid {
			return c.invalidOp(pos)
		}
	}
	if want != nil && a.mode != novalue && b.mode != novalue {
		c.fixOpen(a, want)
		c.fixOpen(b, want)
		ta := c.assignTo(a, want, "branch", a.pos)
		tb := c.assignTo(b, want, "branch", b.pos)
		if ta == types.Typ[types.Invalid] || tb == types.Typ[types.Invalid] {
			// The branch said what is wrong with it; the value is none,
			// and what it is given to says nothing more of it.
			return c.invalidOp(pos)
		}
		c.keepBoxed(a, want, "the value of this branch")
		c.keepBoxed(b, want, "the value of this branch")
		return &operand{mode: value, typ: ta, pos: pos, borrowed: a.borrowed || b.borrowed, v: joinedVar(a, b)}
	}
	if a.mode == value && b.mode == value {
		// A bare variant such as None takes its arguments from the other
		// branch.
		c.fixOpen(a, b.typ)
		c.fixOpen(b, a.typ)
	}
	switch {
	case a.mode == value && b.mode == value:
		// A branch that is an array or tuple literal takes its type
		// from one that has a type of its own, whichever comes first.
		if !c.literalTakes(b, a.typ) {
			c.literalTakes(a, b.typ)
		}
		if c.assignable(b, a.typ) && !a.isUntyped() {
			r := &operand{mode: value, typ: a.typ, pos: pos, borrowed: a.borrowed || b.borrowed, v: joinedVar(a, b)}
			c.joinedLits(r, a, b)
			return r
		}
		if c.assignable(a, b.typ) {
			r := &operand{mode: value, typ: b.typ, pos: pos, borrowed: a.borrowed || b.borrowed, v: joinedVar(a, b)}
			c.joinedLits(r, a, b)
			return r
		}
		c.errorf(pos, "branches have different types %s and %s", a.typ, b.typ)
		return c.invalidOp(pos)
	case a.mode == novalue && b.mode == novalue:
		nv := a.noval
		if nv == nil {
			nv = b.noval
		}
		return &operand{mode: novalue, typ: types.Unit, pos: pos, isUnit: true, noval: nv}
	}
	// One branch yields a value and the other nothing, so the whole
	// yields nothing and the value is dropped: a Result may not be.
	for _, op := range []*operand{a, b} {
		if op.mode == value && isResultType(op.typ, c.resultType) {
			c.errorf(op.pos, "this Result is unused: the other branches yield nothing; propagate it with ?, match on it, use or, or write discard in front of it")
		}
	}
	// Should the whole be used as a value, the error is the branch that
	// yields none, not the join: the one who uses it says so, once, with
	// what the others yield (#1471).
	without, with := a, b
	if a.mode != novalue {
		without, with = b, a
	}
	var nv *noValue
	if without.noval != nil {
		cp := *without.noval
		nv = &cp
		if nv.others == nil && with.mode == value && !isNever(with.typ) {
			nv.others = with.typ
			if b, ok := with.typ.(*types.Basic); ok && b.IsUntyped() {
				nv.others = types.Default(b)
			}
		}
	}
	return &operand{mode: novalue, typ: types.Unit, pos: pos, isUnit: true, noval: nv}
}

// armGuard checks the guard of a match arm. The guard runs after the
// pattern has matched and before the arm is chosen, and it may be
// false: so in it the bindings are borrows whatever the subject, and
// nothing is moved, since the arms below would find it gone.
func (c *Checker) armGuard(arm *ast.MatchArm) {
	var lent []*types.Var
	if c.fn.guardVars == nil {
		c.fn.guardVars = map[*types.Var]bool{}
	}
	patternBinds(arm.Pattern, func(b *ast.BindPat) {
		if v := c.info.Defs[b]; v != nil && !v.Borrowed && !types.IsTrivial(v.Type) {
			v.Borrowed = true
			lent = append(lent, v)
			c.fn.guardVars[v] = true
		}
	})
	before := c.snapshot()
	c.fn.inGuard = true
	cond := c.valueExpr(arm.Guard, types.Typ[types.Bool], "guard")
	c.fn.inGuard = false
	if cond.mode == value && !isBool(cond.typ) {
		if !c.secretBranch(cond, "a guard") {
			c.errorf(cond.pos, "a guard must be bool, not %s", cond.typ)
		}
	}
	for v, pos := range c.fn.moved {
		if _, was := before.moved[v]; !was {
			c.errorf(pos, "a guard cannot move %s: when the guard is false the arms below run, and they would find %s gone; move it in the arm's body, or before the match", v.Name(), v.Name())
		}
	}
	c.restore(before)
	for _, v := range lent {
		v.Borrowed = false
		delete(c.fn.guardVars, v)
	}
}

// patternBinds calls f for each name a pattern binds or compares.
func patternBinds(p ast.Pattern, f func(*ast.BindPat)) {
	switch p := p.(type) {
	case *ast.BindPat:
		f(p)
	case *ast.AtPat:
		f(p.Bind)
		patternBinds(p.Pat, f)
	case *ast.TuplePat:
		for _, el := range p.Elems {
			patternBinds(el, f)
		}
	case *ast.StructPat:
		for _, fp := range p.Fields {
			patternBinds(fp.Pat, f)
		}
	case *ast.VariantPat:
		for _, a := range p.Args {
			patternBinds(a, f)
		}
	case *ast.OrPat:
		for _, a := range p.Alts {
			patternBinds(a, f)
		}
	}
}

func (c *Checker) matchExpr(e *ast.MatchExpr, want types.Type) *operand {
	prev := c.openBare(want, matchTails(e))
	return c.closeBare(prev, c.matchExpr0(e, want))
}

func (c *Checker) matchExpr0(e *ast.MatchExpr, want types.Type) *operand {
	if e.Param {
		return c.matchTypeParam(e, want)
	}
	if e.Type {
		return c.matchType(e, want)
	}
	c.openXl(e.Subject)
	subj := c.subjectExpr(e.Subject, e.Own, "match subject")
	c.closeXl()
	if subj.mode != invalid && c.ioMatchSubject(e, subj.typ) {
		subj = c.invalidOp(e.Subject.Pos())
	}
	if subj.mode == invalid {
		for _, arm := range e.Arms {
			c.pushScope()
			c.declarePatternInvalid(arm.Pattern)
			if arm.Guard != nil {
				c.expr(arm.Guard, nil)
			}
			c.expr(arm.Body, nil)
			c.popScope()
		}
		return subj
	}
	st := subj.typ
	if subj.isUntyped() {
		st = types.Default(st.(*types.Basic))
	}
	if c.secretMatch(subj) {
		for _, arm := range e.Arms {
			c.expr(arm.Body, nil)
		}
		return c.invalidOp(e.At)
	}
	// Bindings borrow from a subject that is a place; only a temporary
	// subject hands its payloads over as owned values, and `match own x`
	// makes a variable one by moving it.
	bindBorrow := subj.borrowed || subj.v != nil
	if e.Own {
		c.consume(subj, "match own")
		bindBorrow = false
	}
	mut := e.Mut && c.mutSubject(e.Subject, subj, st, "match mut")
	c.enterBorrowScope()
	defer c.leaveBorrowScope()
	if mut {
		bindBorrow = false
	} else if inner, ok := arenaEnum(st); ok {
		// Matching what an arena made, through its borrow: the
		// payloads are borrows of the arena, as its fields are.
		st, bindBorrow = inner, true
		c.info.MatchArena[e.Subject] = true
	} else if inner, ok := c.enumBehindHandle(st); ok && c.copyBehindHandle(e.Subject, st, inner, "to be matched") {
		// A shared T of a value: the match takes a copy of the object,
		// whose parts the bindings own (#608 step 12, part 3).
		st, bindBorrow = inner, false
		subj = c.behindHandle(subj)
		c.info.MatchDeref[e.Subject] = true
	} else if inner, ok := c.enumBehindHandle(st); ok {
		// Matching through a handle: the object is shared, so its
		// payloads are never moved out, only borrowed.
		c.holdSubject(e.Subject, subj, isMutHandle(st), "this match")
		st, bindBorrow = inner, true
		subj = c.behindHandle(subj)
		c.info.MatchDeref[e.Subject] = true
	} else if bindBorrow && !types.IsTrivial(st) && c.copyThroughHandle(e.Subject, subj, st, "to be matched") {
		// Read through a shared T: the match takes a copy, and its
		// bindings own their parts of it (#608 step 12, part 3).
		bindBorrow = false
	} else if bindBorrow && !types.IsTrivial(st) {
		c.holdSubject(e.Subject, subj, false, "this match")
	}
	heldBoxes := c.patDerefs
	c.patDerefs = nil
	var result *operand
	saved := c.snapshot()
	var branchMoves []map[*types.Var]token.Pos
	var branchTerm []bool
	allTerm := true
	var pats []ast.Pattern
	for _, arm := range e.Arms {
		c.restore(saved)
		c.pushScope()
		pats = append(pats, arm.Pattern)
		c.patDerefs = heldBoxes
		c.patMut, c.patPart = mut, c.partID(e.Subject)
		c.subjectPattern(arm.Pattern, st, bindBorrow, subj)
		c.patMut = false
		catchAll := c.watchCatchAll(arm.Pattern)
		if arm.Guard != nil {
			c.armGuard(arm)
		}
		var op *operand
		if be, ok := arm.Body.(*ast.BlockExpr); ok {
			op = c.blockValue(be.Block, want)
		} else {
			op = c.expr(arm.Body, want)
		}
		c.unusedCatchAll(catchAll, st)
		c.yieldOwned(op)
		if op.mode == value && isResultType(op.typ, c.resultType) && want == nil {
			// A statement-position match that yields a Result silently is
			// the same mistake as an unused Result.
		}
		if op.mode == novalue && op.noval == nil {
			op.noval = noValueOf(arm.At, "arm", arm.Body)
		}
		c.checkEscape(op, c.fn.scope)
		c.popScope()
		branchMoves = append(branchMoves, c.fn.moved)
		branchTerm = append(branchTerm, c.fn.terminated)
		if !c.fn.terminated {
			allTerm = false
		}
		if result == nil {
			result = op
		} else if op.mode != invalid && result.mode != invalid {
			if op.mode == value && isNever(op.typ) {
				continue
			}
			if result.mode == value && isNever(result.typ) {
				result = op
				continue
			}
			result = c.joinValues(result, op, want, arm.At)
		}
	}
	c.restore(saved)
	for i, m := range branchMoves {
		if !branchTerm[i] {
			for v, p := range m {
				c.fn.moved[v] = p
			}
		}
	}
	c.fn.terminated = allTerm && len(e.Arms) > 0
	guarded := make([]bool, len(e.Arms))
	for i, arm := range e.Arms {
		guarded[i] = arm.Guard != nil
	}
	c.exhaustive(pats, guarded, st, e.At)
	if result == nil {
		return &operand{mode: novalue, typ: types.Unit, pos: e.At, isUnit: true}
	}
	return result
}

// enumBehindHandle returns the enum a ref or ref mut handle points at,
// so a match can look through the handle (SPEC §2.3).
func (c *Checker) enumBehindHandle(t types.Type) (types.Type, bool) {
	r, ok := t.(*types.Ref)
	if !ok {
		return nil, false
	}
	if n, ok := r.Elem.(*types.Named); ok {
		if _, isEnum := n.Underlying().(*types.Enum); isEnum {
			return n, true
		}
	}
	return nil, false
}

func isNever(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && b.Kind == types.Never
}

func isResultType(t types.Type, result *types.Named) bool {
	n, ok := t.(*types.Named)
	return ok && result != nil && n.Origin() == result
}

// boxedErrorName is how the prelude's Error interface is written where
// the current function stands: Error, or prelude.Error in a package
// that declares an Error of its own.
func (c *Checker) boxedErrorName() string {
	if tn, ok := c.fn.scope.Lookup("Error").(*types.TypeName); ok && c.errorType != nil && tn.Type != types.Type(c.errorType) {
		return "prelude.Error"
	}
	return "Error"
}

// ownError names t as package.Error when t is a type called Error that
// is not the prelude's, and returns "" otherwise.
func (c *Checker) ownError(t types.Type) string {
	n, ok := t.(*types.Named)
	if !ok || n.Obj == nil || n.Obj.Name() != "Error" || n.Origin() == c.errorType {
		return ""
	}
	if n.Obj.Pkg != nil && n.Obj.Pkg != c.currentPkg() {
		return n.Obj.Pkg.Name + ".Error"
	}
	return "this package's Error"
}

func isNamedOrigin(t types.Type, origin *types.Named) bool {
	n, ok := t.(*types.Named)
	return ok && origin != nil && n.Origin() == origin
}

// qualifyAgainst prints t, with its package when other would print the
// same: two types of one name are told apart in a message.
func (c *Checker) qualifyAgainst(t, other types.Type) string {
	s := t.String()
	if s != other.String() {
		return s
	}
	if n, ok := t.(*types.Named); ok && n.Obj != nil && n.Obj.Pkg != nil {
		return n.Obj.Pkg.Name + "." + s
	}
	return s
}

// guardExit refuses a way out of the function or the loop written in a
// guard: a guard answers yes or no, and the subject it was asked about
// is still to be matched by the arms below.
func (c *Checker) guardExit(pos token.Pos, what string) {
	if c.fn != nil && c.fn.inGuard {
		c.errorf(pos, "%s cannot be written in a guard: a guard only says whether its arm is taken; move it into the arm's body, or compute the condition before the match", what)
	}
}

func (c *Checker) tryExpr(e *ast.TryExpr) *operand {
	c.guardExit(e.Pos(), "?")
	x := c.valueExpr(e.X, nil, "?")
	if x.mode == invalid {
		return x
	}
	n, ok := x.typ.(*types.Named)
	if !ok || (n.Origin() != c.resultType && n.Origin() != c.optionType) {
		c.errorf(e.At, "? needs a Result or an Option, not %s", x.typ)
		return c.invalidOp(e.At)
	}
	fnRes := c.fn.sig.Result
	if fnRes == nil && c.fn.inferResult && c.fn.resultHint != nil {
		// A closure whose result is still being inferred, as one passed
		// for a fn(Tx) -> Result[T, Error]: a ? before its first return
		// propagates into what the closure is wanted to return, whose
		// error is known though T is not yet.
		if hn, ok := c.fn.resultHint.(*types.Named); ok && hn.Origin() == n.Origin() && (hn.Origin() == c.optionType || !c.hasFreeParam(hn.Args[1])) {
			fnRes = hn
		}
	}
	if fnRes == nil && c.fn.inferResult && c.fn.openResult != nil {
		// After a return that said only part of the result, Err("no")
		// before a ?: the error it says is the one the ? converts into.
		if pr := c.fn.openResult; pr.Origin() == n.Origin() && (pr.Origin() == c.optionType || !isOpenArg(pr, 1)) {
			fnRes = pr
		}
	}
	fr, _ := fnRes.(*types.Named)
	switch n.Origin() {
	case c.optionType:
		if fr == nil || fr.Origin() != c.optionType {
			c.errorf(e.At, "? on an Option needs the enclosing function to return an Option; it returns %s", resultString(fnRes))
		}
	case c.resultType:
		if fr == nil || fr.Origin() != c.resultType {
			c.errorf(e.At, "? on a Result needs the enclosing function to return a Result; it returns %s", resultString(fnRes))
		} else if conv := c.errorConversion(n.Args[1], fr.Args[1]); conv == nil {
			from, to := n.Args[1], fr.Args[1]
			if own := c.ownError(to); own != "" && isNamedOrigin(from, c.errorType) {
				// The usual case behind "Error into Error": a boxed
				// error, from .wrap() say, in a function whose
				// Result[T, Error] names the package's own type.
				c.errorf(e.At, "? cannot convert the prelude's boxed Error into %s: a package that declares its own Error means that type by the name, so that is what this function returns; write prelude.Error for the boxed interface, -> Result[T, prelude.Error]", own)
			} else if ar, ok := from.(*types.AssocRef); ok && isNamedOrigin(to, c.errorType) {
				// An associated type with no bound (#1441): nothing says
				// what it is, so nothing boxes it.
				c.errorf(e.At, "? cannot box %s into %s: nothing says %s is an error; bound it, `type %s: Error` in the interface, or `where %s: Error` on this function", ar, c.boxedErrorName(), ar, ar.Name, ar)
			} else {
				c.errorf(e.At, "? cannot convert the error type %s into %s; add a variant %s(%s) to %s, or return Result[T, %s] to box it", c.qualifyAgainst(from, to), c.qualifyAgainst(to, from), shortName(from), from, to, c.boxedErrorName())
			}
		} else {
			c.info.Conversions[e] = conv
		}
	}
	if !x.borrowed {
		c.consume(x, "unwrap with ?")
	}
	res := &operand{mode: value, typ: n.Args[0], pos: e.At, borrowed: x.borrowed && !types.IsTrivial(n.Args[0]), v: x.v, tempRef: x.tempRef}
	res.endPath(x) // a payload: assigning x would drop it
	return res
}

func resultString(t types.Type) string {
	if t == nil {
		return "nothing"
	}
	return t.String()
}

func shortName(t types.Type) string {
	if n, ok := t.(*types.Named); ok {
		return n.Obj.Name()
	}
	return "Inner"
}

// errorConversion implements the propagation conversions of SPEC §7.2:
// identical, lifted into a variant, or boxed into Error. It returns nil
// when none applies.
func (c *Checker) errorConversion(from, to types.Type) *ErrConversion {
	if types.Identical(from, to) {
		return &ErrConversion{Kind: ConvNone, From: from, To: to}
	}
	tn, ok := to.(*types.Named)
	if !ok {
		return nil
	}
	if _, isIface := tn.Underlying().(*types.Interface); isIface {
		if _, ok := c.implements(from, tn); ok {
			return &ErrConversion{Kind: ConvBox, From: from, To: to}
		}
		return nil
	}
	if en, ok := tn.Underlying().(*types.Enum); ok {
		for _, v := range en.Variants {
			if len(v.Fields) == 1 && types.Identical(v.Fields[0].Type, from) {
				return &ErrConversion{Kind: ConvLift, From: from, To: to, Variant: v}
			}
		}
	}
	return nil
}

func (c *Checker) orExpr(e *ast.OrExpr, want types.Type) *operand {
	x := c.valueExpr(e.X, nil, "or")
	if x.mode == invalid {
		c.expr(e.Fallback, nil)
		return x
	}
	n, ok := x.typ.(*types.Named)
	// An Option written without its argument is an error said where
	// it is written; here it has no payload to fall back for.
	if !ok || (n.Origin() != c.resultType && n.Origin() != c.optionType) || len(n.Args) == 0 {
		c.errorf(e.At, "or needs a Result or an Option on its left, not %s", x.typ)
		c.expr(e.Fallback, nil)
		return c.invalidOp(e.At)
	}
	inner := n.Args[0]
	// A fallback that leaves (return, break, continue, panic) moves
	// only on the path that leaves; what it moved is not moved on the
	// path that continues with the value.
	saved := c.snapshot()
	fb := c.expr(e.Fallback, inner)
	var lieAlso []borrowPlace
	lieOwns := false
	if fb.mode == value && !isNever(fb.typ) {
		if fb.borrowed {
			lieAlso = c.placesOf(fb)
			lieOwns = len(lieAlso) == 0
		} else {
			lieOwns = !ownsNothing(fb)
		}
	}
	var fbPlaces []borrowPlace
	if fb.mode == value && !isNever(fb.typ) && arenaView(inner) {
		fbPlaces = c.placesOf(fb)
	}
	switch fb.mode {
	case invalid:
	case value:
		c.fixOpen(fb, inner)
		if !isNever(fb.typ) {
			c.assignTo(fb, inner, "or fallback", fb.pos)
			c.keepBoxed(fb, inner, "the fallback of or")
			c.consume(fb, "use as a fallback")
		} else {
			c.restore(saved)
		}
	case novalue:
		c.errorf(fb.pos, "the fallback of or must produce a %s, return, break, continue, or panic", inner)
	default:
		c.describeNonValue(fb, "or fallback")
	}
	if !x.borrowed {
		c.consume(x, "unwrap with or")
	}
	res := &operand{mode: value, typ: inner, pos: e.At, borrowed: x.borrowed && (!types.IsTrivial(inner) || isView(inner)), v: x.v, tempRef: x.tempRef}
	res.endPath(x) // a payload: assigning x would drop it
	res.lieAlso, res.lieOwns = lieAlso, lieOwns
	if fbPlaces != nil {
		// A borrow of what an arena made, from x or from the fallback:
		// it views what either views.
		res.srcs = append(c.placesOf(x), fbPlaces...)
		res.borrowed = true
	}
	return res
}

func (c *Checker) controlExpr(e *ast.ControlExpr) *operand {
	c.guardExit(e.At, e.Kind.String())
	switch e.Kind {
	case token.RETURN:
		c.checkReturn(e.Value, e.At)
	case token.BREAK, token.CONTINUE:
		c.checkLoopControl(e.Kind, e.Label, e.At)
	}
	// The path ends here, as after the statement forms; a match arm
	// that is one of these keeps its moves off the other arms.
	c.fn.terminated = true
	return &operand{mode: value, typ: types.Typ[types.Never], pos: e.At}
}

// ---------------------------------------------------------------------------
// Patterns

// qualifiedConst reports whether a qualified name in a pattern,
// config.LIMIT or Self.LIMIT, is a constant to compare against: a
// package-level let or const of a number, a rune, a bool or a string,
// of the subject's type, of the package named or of this one (SPEC
// §2.9). A bare name is never one: it is a variant or a binding. It
// returns, when ok, a use of the constant for the backends to read, or
// nil after an error; a name that is not a constant is left to the
// variant patterns.
func (c *Checker) qualifiedConst(p *ast.VariantPat, t types.Type) (use ast.Expr, ok bool) {
	if len(p.Path) != 2 || p.End.IsValid() {
		return nil, false
	}
	head, name := p.Path[0], p.Path[1]
	var pv *types.Var
	var shown string
	if head == "Self" {
		// Self is a type only in an interface's declarations; where it
		// is an enum with this variant, the variant wins.
		if tn, _ := typeNamed(c.fn.scope, "Self"); tn != nil {
			if n, isNamed := tn.(*types.TypeName).Type.(*types.Named); isNamed {
				if en, isEnum := n.Underlying().(*types.Enum); isEnum && en.Lookup(name) != nil {
					return nil, false
				}
			}
		}
		for s := c.fn.scope; s != nil && pv == nil; s = s.Parent {
			if v, isVar := s.LookupLocal(name).(*types.Var); isVar && v.Pkg != nil {
				pv = v
			}
		}
		if pv == nil {
			c.errorf(p.At, "Self.%s: this package has no constant %s", name, name)
			return nil, true
		}
		id := &ast.Ident{At: p.At, Name: name}
		c.info.Uses[id] = pv
		c.info.Types[id] = pv.Type
		use, shown = id, "Self."+name
	} else {
		pn, isPkg := c.fn.scope.Lookup(head).(*types.PkgName)
		if !isPkg {
			return nil, false
		}
		obj := pn.Pkg.Scope.LookupLocal(name)
		if _, isVariant := obj.(*types.VariantName); isVariant {
			return nil, false
		}
		v, isVar := obj.(*types.Var)
		if !isVar || !isExported(obj) {
			c.errorf(p.At, "package %s has no exported constant %s", head, name)
			return nil, true
		}
		pv = v
		sel := &ast.SelectorExpr{At: p.At, X: &ast.Ident{At: p.At, Name: head}, Sel: name}
		if op := c.expr(sel, nil); op.mode == invalid {
			return nil, true
		}
		use, shown = sel, head+"."+name
	}
	switch {
	case !c.refutable:
		// Where a pattern must always match, the check of that says so.
		return nil, true
	case pv.Mutable:
		c.errorf(p.At, "%s is a let mut, not a constant, and a pattern compares only with a constant; compare in a guard: x if x == %s", shown, shown)
		return nil, true
	case c.secretPattern(p.At, t):
		return nil, true
	}
	if _, basic := types.Underlying(t).(*types.Basic); !basic {
		c.errorf(p.At, "%s compares with a constant, and a pattern compares a number, a rune, a bool or a string, not a %s; compare in a guard: x if x == %s", shown, t, shown)
		return nil, true
	}
	if !types.Identical(pv.Type, t) {
		c.errorf(p.At, "constant %s has type %s, and the subject %s", shown, pv.Type, t)
		return nil, true
	}
	return use, true
}

// pattern checks p against type t, declaring its bindings in the current
// scope, and returns how many names it binds. borrowed says the bindings
// are borrows; from are the places they borrow. A binding under a struct
// pattern borrows its own field; one under a variant or a tuple borrows
// all of what was matched.
func (c *Checker) pattern(p ast.Pattern, t types.Type, borrowed bool, from []borrowPlace) int {
	if c.ioPattern(p, t) {
		c.declarePatternInvalid(p)
		return 0
	}
	switch p := p.(type) {
	case *ast.WildcardPat:
		return 0
	case *ast.BindPat:
		// A bare name that is a variant of the enum being matched is that
		// variant, not a binding.
		if n, ok := t.(*types.Named); ok {
			if en, ok := n.Underlying().(*types.Enum); ok {
				if v := en.Lookup(p.Name); v != nil {
					if len(v.Fields) > 0 {
						c.errorf(p.At, "variant %s carries %d value(s); match it as %s(...)", p.Name, len(v.Fields), p.Name)
					}
					c.info.Patterns[p] = &VariantInfo{Enum: n, Variant: v}
					return 0
				}
			}
		}
		if vn, ok := c.fn.scope.Lookup(p.Name).(*types.VariantName); ok {
			if n, ok := t.(*types.Named); ok && n.Origin() == vn.Enum {
				if len(vn.Variant.Fields) > 0 {
					c.errorf(p.At, "variant %s carries a value; match it as %s(x)", p.Name, p.Name)
				}
				c.info.Patterns[p] = &VariantInfo{Enum: n, Variant: vn.Variant}
				return 0
			}
		}
		c.bindWhole(p, t, borrowed, from)
		return 1
	case *ast.AtPat:
		if !c.refutable {
			c.errorf(p.Pos(), "%s @ pattern belongs where a pattern may fail to match: in a match arm, an if let or a while let; here the pattern always matches, so bind %s alone", p.Bind.Name, p.Bind.Name)
		}
		whole := c.bindWhole(p.Bind, t, borrowed, from)
		inner := c.pattern(p.Pat, t, borrowed, from)
		if inner > 0 && c.patMut {
			c.errorf(p.Pat.Pos(), "%s names the whole value to change, so the pattern after @ cannot name a part of it as well: the two would change the same place; bind %s alone, or the parts alone", p.Bind.Name, p.Bind.Name)
		} else if inner > 0 && !whole.Borrowed && !types.IsTrivial(t) {
			c.errorf(p.Pat.Pos(), "%s takes the whole value, so the pattern after @ cannot take a part of it as well; bind %s alone and read the part from it, or match by borrow", p.Bind.Name, p.Bind.Name)
		}
		return inner + 1
	case *ast.LitPat:
		if c.secretPattern(p.At, t) {
			return 0
		}
		lit := c.basicLit(p.Lit)
		if lit.mode == value && !c.assignable(lit, t) {
			c.errorf(p.At, "pattern %s does not match a value of type %s", p.Lit.Lit, t)
		} else if lit.mode == value {
			// The literal has the subject's type; tools ask for it.
			c.info.Types[p.Lit] = t
		}
		return 0
	case *ast.RangePat:
		if c.secretPattern(p.At, t) {
			return 0
		}
		if !types.IsInteger(t) && !isRune(t) {
			c.errorf(p.At, "a range pattern needs an integer or rune subject, not %s", t)
		} else {
			for _, b := range []*ast.LitPat{p.Lo, p.Hi} {
				if b != nil && b.Lit != nil {
					c.info.Types[b.Lit] = t
				}
			}
		}
		return 0
	case *ast.TuplePat:
		tt, ok := types.Underlying(t).(*types.Tuple)
		if !ok || len(tt.Elems) != len(p.Elems) {
			c.errorf(p.At, "tuple pattern with %d elements does not match %s", len(p.Elems), t)
			return 0
		}
		n := 0
		for i, el := range p.Elems {
			n += c.pattern(el, tt.Elems[i], borrowed, c.partPlaces(from, strconv.Itoa(i)))
		}
		return n
	case *ast.StructPat:
		n, st := c.structOfPattern(p, t)
		if st == nil {
			for _, f := range p.Fields {
				c.pattern(f.Pat, types.Typ[types.Invalid], borrowed, from)
			}
			return 0
		}
		count := 0
		seen := map[string]bool{}
		for _, f := range p.Fields {
			var ft types.Type
			for _, sf := range st.Fields {
				if sf.Name == f.Name {
					ft = sf.Type
				}
			}
			switch {
			case ft == nil:
				c.errorf(f.At, "%s has no field %s", n, f.Name)
				ft = types.Typ[types.Invalid]
			case seen[f.Name]:
				c.errorf(f.At, "field %s is named twice", f.Name)
			}
			seen[f.Name] = true
			count += c.pattern(f.Pat, ft, borrowed, fieldPlaces(from, f.Name))
		}
		var left []string
		for _, sf := range st.Fields {
			if !seen[sf.Name] {
				left = append(left, sf.Name)
			}
		}
		for i, name := range left {
			// One fix for every field left out, on the first error: each
			// written as name: _, which matches whatever it holds, so the
			// pattern matches what it matched before a field was added.
			var fix *token.Fix
			if i == 0 {
				var parts []string
				for _, l := range left {
					parts = append(parts, l+": _")
				}
				fix = c.appendField(p.End, strings.Join(parts, ", "))
			}
			c.fixf(p.At, fix, "the pattern leaves out field %s of %s; name it, or write %s: _ to drop it", name, n, name)
		}
		return count
	case *ast.VariantPat:
		if use, ok := c.qualifiedConst(p, t); ok {
			if use != nil {
				c.info.PatConsts[p] = use
			}
			return 0
		}
		en, v := c.resolveVariantPat(p, t)
		if v == nil {
			return 0
		}
		c.info.Patterns[p] = &VariantInfo{Enum: en, Variant: v}
		if len(p.Args) != len(v.Fields) {
			c.errorf(p.At, "%s carries %d value(s), pattern gives %d", v.Name, len(v.Fields), len(p.Args))
			return 0
		}
		var fields []*types.Field
		if inst, ok := en.Underlying().(*types.Enum); ok {
			fields = inst.Variants[v.Index].Fields
		}
		n := 0
		for i, a := range p.Args {
			part := fields[i].Name
			if part == "" {
				part = strconv.Itoa(i)
			}
			n += c.pattern(a, fields[i].Type, borrowed, c.partPlaces(from, v.Name+"."+part))
		}
		return n
	case *ast.OrPat:
		n := 0
		for i, alt := range p.Alts {
			k := c.pattern(alt, t, borrowed, from)
			if k > 0 {
				c.errorf(alt.Pos(), "an alternative in an or-pattern cannot bind names; split the arms")
			}
			if i == 0 {
				n = k
			}
		}
		return n
	}
	c.errorf(p.Pos(), "unsupported pattern")
	return 0
}

// partPlaces is the place of one part of a matched value: a payload of
// a variant, an element of a tuple. A borrow holds the value as a
// whole, the path ended. The bindings of a match mut each change
// their own part, so each part is a place of its own under the value:
// two of them do not conflict, and both conflict with the value.
func (c *Checker) partPlaces(from []borrowPlace, part string) []borrowPlace {
	if c.patMut {
		if from == nil {
			return nil
		}
		// Under an element, which has no path of its own, the parts
		// are those of the element this match located (borrow.go).
		out := make([]borrowPlace, len(from))
		for i, p := range from {
			out[i] = p.partOf(c.patPart, part)
		}
		return out
	}
	return endPlaces(from)
}

// partID numbers the match mut, if let or while let whose subject is
// e, for the parts its pattern names.
func (c *Checker) partID(e ast.Expr) int {
	if c.partIDs == nil {
		c.partIDs = map[ast.Expr]int{}
	}
	if id, ok := c.partIDs[e]; ok {
		return id
	}
	id := len(c.partIDs) + 1
	c.partIDs[e] = id
	return id
}

// bindWhole declares the variable a pattern binds to a value of type t.
func (c *Checker) bindWhole(p *ast.BindPat, t types.Type, borrowed bool, from []borrowPlace) *types.Var {
	v := types.NewVar(p.Name, p.At, t)
	v.Borrowed = (borrowed && !types.IsTrivial(t)) || isView(t)
	if c.patMut {
		// Another name for the part of the subject it matched: used
		// like a mut parameter, and recorded as holding that part,
		// so that the subject cannot be replaced under it.
		v.Borrowed = false
		v.MutBind, v.IsParam, v.Mode = true, true, ast.Mut
	}
	v.Depth = c.fn.depth
	if c.fn.takeApart {
		if c.fn.takenApart == nil {
			c.fn.takenApart = map[*types.Var]bool{}
		}
		c.fn.takenApart[v] = true
	}
	c.declare(c.fn.scope, p.Name, v, p.At)
	c.fn.varLoop[v] = c.fn.loopDepth
	c.info.Defs[p] = v
	c.recordBorrowOf(v, nil, from, p.At)
	if v.Borrowed && len(c.patDerefs) > 0 {
		if c.fn.varDerefs == nil {
			c.fn.varDerefs = map[*types.Var][]xlDeref{}
		}
		c.fn.varDerefs[v] = c.patDerefs
	}
	return v
}

func isRune(t types.Type) bool {
	b, ok := types.Underlying(t).(*types.Basic)
	return ok && b.Kind == types.Rune
}

// structOfPattern checks that a struct pattern names the struct type
// of the value it is matched against, and that the type may be taken
// apart: one with a destructor may not, since its drop would then run
// on a value whose fields are gone.
func (c *Checker) structOfPattern(p *ast.StructPat, t types.Type) (*types.Named, *types.Struct) {
	if b, ok := t.(*types.Basic); ok && b.Kind == types.Invalid {
		return nil, nil
	}
	name := p.Path[len(p.Path)-1]
	n, ok := t.(*types.Named)
	var st *types.Struct
	if ok {
		st, _ = n.Underlying().(*types.Struct)
	}
	if st == nil || n.Obj == nil || n.Obj.Name() != name {
		c.errorf(p.At, "pattern %s{...} does not match a value of type %s", strings.Join(p.Path, "."), t)
		return nil, nil
	}
	if n.Origin().Bits != nil {
		c.errorf(p.At, "%s is a @bits struct, whose fields are bits of one integer and have no pattern: read them, v.%s, or match on v.bits()", n, firstBitsName(n.Origin().Bits))
		return nil, nil
	}
	if n.Method("drop") != nil && n.Obj.Pkg != c.currentPkg() {
		// The package that declares the type decides how a value of it
		// ends: there a pattern takes the fields and the destructor
		// does not run (SPEC §2.8). Anywhere else it would be a way
		// around the destructor.
		c.errorf(p.At, "%s has a destructor and is taken apart only in package %s, which declares it; call the method it offers for this (an into_inner or a close), or let it drop", n, n.Obj.Pkg.Name)
		return nil, nil
	}
	return n, st
}

// resolveVariantPat finds the enum variant a pattern names, relative to
// the subject type t.
func (c *Checker) resolveVariantPat(p *ast.VariantPat, t types.Type) (*types.Named, *types.Variant) {
	n, ok := t.(*types.Named)
	var en *types.Enum
	if ok {
		en, _ = n.Underlying().(*types.Enum)
	}
	name := p.Path[len(p.Path)-1]
	if len(p.Path) == 1 {
		if en != nil {
			if v := en.Lookup(name); v != nil {
				return n, v
			}
		}
		if vn, ok := c.fn.scope.Lookup(name).(*types.VariantName); ok {
			if n == nil || n.Origin() != vn.Enum {
				c.errorf(p.At, "pattern %s is a variant of %s but the subject has type %s", name, vn.Enum, t)
				return nil, nil
			}
			return n, vn.Variant
		}
		if en == nil {
			c.errorf(p.At, "cannot match %s against a value of type %s, which is not an enum", name, t)
		} else {
			c.errorf(p.At, "%s has no variant %s", n, name)
		}
		return nil, nil
	}
	// Enum.Variant or pkg.Enum.Variant: resolve the prefix as a type.
	prefix := &ast.NamedType{At: p.At, Path: p.Path[:len(p.Path)-1]}
	pt := c.typeOf(prefix, c.fn.scope)
	pn, ok := pt.(*types.Named)
	if !ok {
		return nil, nil
	}
	pen, ok := pn.Underlying().(*types.Enum)
	if !ok {
		c.errorf(p.At, "%s is not an enum", pt)
		return nil, nil
	}
	if n == nil || n.Origin() != pn.Origin() {
		c.errorf(p.At, "pattern names %s but the subject has type %s", pt, t)
		return nil, nil
	}
	v := pen.Lookup(name)
	if v == nil {
		c.errorf(p.At, "%s has no variant %s", pt, name)
		return nil, nil
	}
	return n, v
}

// irrefutable reports whether a pattern always matches.
func (c *Checker) irrefutable(p ast.Pattern, t types.Type) bool {
	switch p := p.(type) {
	case *ast.WildcardPat:
		return true
	case *ast.BindPat:
		if n, ok := t.(*types.Named); ok {
			if en, ok := n.Underlying().(*types.Enum); ok && en.Lookup(p.Name) != nil {
				return len(en.Variants) == 1
			}
		}
		if vn, ok := c.fn.scope.Lookup(p.Name).(*types.VariantName); ok {
			if n, ok := t.(*types.Named); ok && n.Origin() == vn.Enum {
				return false
			}
		}
		return true
	case *ast.TuplePat:
		tt, ok := types.Underlying(t).(*types.Tuple)
		if !ok || len(tt.Elems) != len(p.Elems) {
			return false
		}
		for i, el := range p.Elems {
			if !c.irrefutable(el, tt.Elems[i]) {
				return false
			}
		}
		return true
	case *ast.StructPat:
		st, ok := types.Underlying(t).(*types.Struct)
		if !ok {
			return false
		}
		for _, f := range p.Fields {
			for _, sf := range st.Fields {
				if sf.Name == f.Name && !c.irrefutable(f.Pat, sf.Type) {
					return false
				}
			}
		}
		return true
	case *ast.OrPat:
		for _, alt := range p.Alts {
			if c.irrefutable(alt, t) {
				return true
			}
		}
	case *ast.AtPat:
		return c.irrefutable(p.Pat, t)
	}
	return false
}

// emptyFix replaces the empty literal [] with text, when it is that.
func (c *Checker) emptyFix(e *ast.ArrayLit, text string) *token.Fix {
	if e.Type != nil || !e.End.IsValid() {
		return nil
	}
	return c.edit("Write "+text, e.At.Offset, e.End.Offset+1, text)
}

// floatBits checks T.to_bits(x), the encoding of the float x as the
// unsigned integer of its width, and T.from_bits(u), the float whose
// encoding u is. Neither changes a bit.
func (c *Checker) floatBits(callee *operand, e *ast.CallExpr) *operand {
	t := callee.typ.(*types.Basic)
	word := types.Typ[types.U64]
	switch {
	case t.IsHalf():
		word = types.Typ[types.U16]
	case t.Kind == types.F32:
		word = types.Typ[types.U32]
	}
	name := strings.TrimPrefix(callee.conv, "float_")
	from, to := types.Type(t), types.Type(word)
	if name == "from_bits" {
		from, to = word, t
	}
	if len(e.Args) != 1 || e.Args[0].Name != "" {
		c.errorf(e.At, "%s.%s takes one %s", t, name, from)
		return c.invalidOp(e.At)
	}
	x := c.expr(e.Args[0].Value, from)
	if x.mode == invalid {
		return x
	}
	c.assignTo(x, from, types.LongString(t)+"."+name, x.pos)
	c.info.Calls[e] = &CallInfo{Kind: CallConversion, ConvType: to, Args: []ast.Expr{e.Args[0].Value}, Conv: callee.conv}
	return &operand{mode: value, typ: to, pos: e.At}
}

// floatWidth is the width of a float type, 0 for anything else.
func floatWidth(t types.Type) int {
	b, ok := t.(*types.Basic)
	if !ok || !b.IsFloat() || b.IsUntyped() || len(b.Unit) > 0 {
		return 0
	}
	switch {
	case b.IsHalf():
		return 16
	case b.Kind == types.F32:
		return 32
	}
	return 64
}

// floatHint is the conversion that makes a float of one type a float
// of another, where one is wanted: math.sqrt(h) with h an f16.
func floatHint(op *operand, want types.Type) string {
	from, to := floatWidth(op.typ), floatWidth(want)
	if from == 0 || to == 0 || op.expr == nil {
		return ""
	}
	x := exprString(op.expr)
	if from == 64 && to == 64 {
		// float and f64: the same number, under two names.
		return fmt.Sprintf("; write %s as %s, which is exact", x, want)
	}
	if from < to {
		return fmt.Sprintf("; write %s as %s, which is exact, and convert the result back with as %s where one is wanted", x, want, op.typ)
	}
	return fmt.Sprintf("; write %s as %s, which rounds it to the nearest", x, want)
}

// floatPairHint is the conversion that gives two floats of different
// types, the operands of op, one type.
func floatPairHint(x, y *operand, op token.Kind) string {
	wx, wy := floatWidth(x.typ), floatWidth(y.typ)
	if wx == 0 || wy == 0 || x.expr == nil || y.expr == nil {
		return ""
	}
	narrow, wide := x, y
	if wx > wy || (wx == wy && x.typ.(*types.Basic).Kind == types.BF16) {
		narrow, wide = y, x
	}
	nx, wn := exprString(narrow.expr), exprString(wide.expr)
	if wx == 64 && wy == 64 {
		// float and f64: either conversion is exact.
		return fmt.Sprintf("write %s as %s %s %s, or %s %s %s as %s: both are exact", exprString(x.expr), y.typ, op, exprString(y.expr), exprString(x.expr), op, exprString(y.expr), x.typ)
	}
	if narrow == x {
		return fmt.Sprintf("write %s as %s %s %s to compute in %s, exactly, or %s %s %s as %s to round %s first", nx, wide.typ, op, wn, wide.typ, nx, op, wn, narrow.typ, wn)
	}
	return fmt.Sprintf("write %s %s %s as %s to compute in %s, exactly, or %s as %s %s %s to round %s first", wn, op, nx, wide.typ, wide.typ, wn, narrow.typ, op, nx, wn)
}

// fmodHint is the remainder of two floats of type t, which % is not.
func fmodHint(t types.Type) string {
	switch floatWidth(t) {
	case 64:
		if b := t.(*types.Basic); b.Kind == types.Float {
			return "; the remainder of two floats is math.fmod(a, b)"
		}
	case 0:
		return ""
	}
	return fmt.Sprintf("; the remainder of two floats is math.fmod(a as float, b as float) as %s, which is exact", t)
}

// appendField is the fix that writes text, one field or several, after
// the last field of a struct literal or pattern whose closing brace is
// at end: ", text" after it, or " text," after a trailing comma. nil
// when the source is not at hand.
func (c *Checker) appendField(end token.Pos, text string) *token.Fix {
	src := c.srcs[c.file]
	if src == nil || !end.IsValid() || end.Offset > len(src) {
		return nil
	}
	at := end.Offset
	for at > 0 && isSpace(src[at-1]) {
		at--
	}
	if at > 0 && src[at-1] == ',' {
		return c.edit("Write "+text, at, at, " "+text+",")
	}
	if at > 0 && src[at-1] == '{' {
		return c.edit("Write "+text, at, at, " "+text)
	}
	return c.edit("Write "+text, at, at, ", "+text)
}

// paramTypesWritten reports whether lit writes the type of each of its
// parameters, fn(x: int) -> int => x: the call's type parameters can be
// read from it before the other closures are typed (#2172).
func paramTypesWritten(lit *ast.FuncLit) bool {
	for _, p := range lit.Params {
		if p.Type == nil {
			return false
		}
	}
	return true
}
