package checker

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// ---------------------------------------------------------------------------
// Bodies

// checkBodyOnce checks fd's body once, with its type parameters'
// bounds as they are; checkBody learns them (infer.go).
func (c *Checker) checkBodyOnce(p *pkg, fd *funcDecl) {
	d := fd.decl
	if fd.obj.Sig == nil {
		return
	}
	c.refuseWrittenOwn(fd)
	// probe, do not merge: refuses a name only a chapter's program uses.
	if d.Name == "tomorrow" {
		c.errorf(d.At, "probe, do not merge: a function named tomorrow is refused")
	}
	if d.Asm != nil {
		c.asmFunc(fd)
		return
	}
	if d.Body == nil {
		if d.Extern == "" && !fd.obj.Builtin && !hasAttr(d.Attrs, "builtin") {
			c.errorf(d.At, "%s has no body; give it one, or declare it extern \"c\"", d.Name)
		}
		if a := attrOf(d.Attrs, "bound"); a != nil {
			c.errorf(a.At, "@bound(n) bounds how deep a function calls itself, and %s has no body here; remove it", d.Name)
		}
		return
	}
	if d.Extern != "" {
		c.errorf(d.At, "extern function %s cannot have a body", d.Name)
		return
	}
	// A method of some instances only is checked with the receiver
	// type's parameters narrowed as its where says, for its body alone.
	for _, rb := range fd.obj.RecvWhere {
		saved := rb.Param.Bounds
		rb.Param.Bounds = append(append([]types.Type(nil), saved...), rb.Bounds...)
		defer func() { rb.Param.Bounds = saved }()
	}
	scope := types.NewScope(fd.scope)
	scope.Depth = 1
	fs := newFuncState(nil, fd.obj.Sig, scope, fd.obj)
	fs.depth = 1
	c.fn = fs
	sig := fd.obj.Sig
	if sig.Recv != nil && d.Receiver != nil && d.Receiver.Name != "" {
		v := types.NewVar(d.Receiver.Name, d.Receiver.At, sig.Recv.Type)
		v.IsParam = true
		v.Mode = sig.Recv.Mode
		v.Depth = 1
		c.declare(scope, d.Receiver.Name, v, d.Receiver.At)
		c.info.Defs[d.Receiver] = v
		c.modeRecv(fd, v)
	}
	for i, prm := range sig.Params {
		v := types.NewVar(prm.Name, d.Params[i].At, prm.Type)
		v.IsParam = true
		v.Mode = prm.Mode
		v.Depth = 1
		v.Borrowed = isView(prm.Type)
		c.declare(scope, prm.Name, v, d.Params[i].At)
		c.info.Defs[d.Params[i]] = v
		c.modeParam(fd, i, v)
		c.scopeParam(p, prm, d.Params[i].At)
	}
	if a := attrOf(d.Attrs, "bound"); a != nil {
		c.checkBoundAttr(a, "calls of itself under one another")
	}
	c.blockIn(d.Body, scope)
	c.checkBounds(d.Body)
	c.closureCopyTraps(d.Body)
	if sig.Result != nil && !c.terminates(d.Body) {
		c.errorf(d.Body.End, "%s must return a %s on every path; add a return at the end", d.Name, sig.Result)
	}
	if d.Name == "main" && p.IsMain && sig.Recv == nil {
		c.checkMain(d, sig)
	}
	c.lastUses(fs)
	c.recordLie(fd, fs)
	c.settleInPlace(fs)
	c.fn = nil
}

func (c *Checker) checkMain(d *ast.FuncDecl, sig *types.Signature) {
	if len(sig.Params) != 0 {
		c.errorf(d.At, "main takes no parameters; read arguments with os.args()")
	}
	if sig.Result != nil {
		rn, ok := sig.Result.(*types.Named)
		if !ok || rn.Origin() != c.resultType || !types.Identical(rn.Args[0], types.Unit) {
			c.errorf(d.At, "main returns nothing or Result[(), %s], not %s", c.boxedErrorName(), sig.Result)
		}
	}
}

// ---------------------------------------------------------------------------
// Scopes and move state

func (c *Checker) pushScope() {
	s := types.NewScope(c.fn.scope)
	s.Depth = c.fn.scope.Depth
	c.fn.scope = s
	c.enterBorrowScope()
}

func (c *Checker) popScope() {
	c.leaveBorrowScope()
	c.fn.scope = c.fn.scope.Parent
}

// Borrow locals live until their scope ends; the borrow list follows the
// scope stack.
func (c *Checker) enterBorrowScope() {
	c.fn.borrowMarks = append(c.fn.borrowMarks, len(c.fn.borrows))
}

func (c *Checker) leaveBorrowScope() {
	n := len(c.fn.borrowMarks)
	if n == 0 {
		return
	}
	c.fn.borrows = c.fn.borrows[:c.fn.borrowMarks[n-1]]
	c.fn.borrowMarks = c.fn.borrowMarks[:n-1]
}

type moveState struct {
	moved      map[*types.Var]token.Pos
	terminated bool
}

func (c *Checker) snapshot() moveState {
	m := map[*types.Var]token.Pos{}
	for k, v := range c.fn.moved {
		m[k] = v
	}
	return moveState{moved: m, terminated: c.fn.terminated}
}

func (c *Checker) restore(s moveState) {
	m := map[*types.Var]token.Pos{}
	for k, v := range s.moved {
		m[k] = v
	}
	c.fn.moved = m
	c.fn.terminated = s.terminated
}

// mergeMoves folds a sibling branch's moves into the current state: a
// variable moved on either path counts as moved after the join, unless
// that path cannot fall through.
func (c *Checker) mergeMoves(other map[*types.Var]token.Pos, otherTerminated bool) {
	if c.fn.terminated && !otherTerminated {
		c.fn.moved = other
		c.fn.terminated = false
		return
	}
	if otherTerminated {
		return
	}
	for v, p := range other {
		if _, ok := c.fn.moved[v]; !ok {
			c.fn.moved[v] = p
		}
	}
}

// ---------------------------------------------------------------------------
// Blocks

// block checks a block in a fresh child scope.
func (c *Checker) block(b *ast.Block, parent *types.Scope) {
	saved := c.fn.scope
	c.fn.scope = types.NewScope(parent)
	c.fn.scope.Depth = parent.Depth
	c.enterBorrowScope()
	c.stmts(b.Stmts)
	c.leaveBorrowScope()
	c.fn.scope = saved
}

// blockIn checks a block directly in scope (used for function bodies, so
// parameters and locals share a scope).
func (c *Checker) blockIn(b *ast.Block, scope *types.Scope) {
	saved := c.fn.scope
	c.fn.scope = scope
	c.stmts(b.Stmts)
	c.fn.scope = saved
}

func (c *Checker) stmts(ss []ast.Stmt) {
	for i, s := range ss {
		if c.fn.terminated && s == ast.Stmt(c.scriptReturn) {
			// A script that ends in a statement that never falls
			// through needs no return of its own.
			break
		}
		if c.fn.terminated {
			c.errorf(s.Pos(), "unreachable code; the statement above never falls through")
			c.fn.terminated = false
		}
		c.stmt(s)
		if i == len(ss)-1 {
			break
		}
	}
}

// blockValue checks a block in value position and returns the operand of
// its final expression.
func (c *Checker) blockValue(b *ast.Block, want types.Type) *operand {
	c.pushScope()
	defer c.popScope()
	if len(b.Stmts) == 0 {
		return &operand{mode: novalue, typ: types.Unit, pos: b.At, isUnit: true}
	}
	c.stmts(b.Stmts[:len(b.Stmts)-1])
	last := b.Stmts[len(b.Stmts)-1]
	if c.fn.terminated {
		c.errorf(last.Pos(), "unreachable code")
		c.fn.terminated = false
	}
	if es, ok := last.(*ast.ExprStmt); ok {
		op := c.expr(es.X, want)
		c.checkEscape(op, c.fn.scope)
		c.yieldOwned(op)
		if op.mode == value && !c.valueIsUsedAsStatement(es.X) {
			return op
		}
		if op.mode == novalue || op.mode == value {
			return op
		}
		return op
	}
	c.stmt(last)
	if c.fn.terminated {
		return &operand{mode: value, typ: types.Typ[types.Never], pos: last.Pos()}
	}
	return &operand{mode: novalue, typ: types.Unit, pos: last.Pos(), isUnit: true}
}

func (c *Checker) valueIsUsedAsStatement(e ast.Expr) bool { return false }

// ---------------------------------------------------------------------------
// Statements

func (c *Checker) stmt(s ast.Stmt) {
	switch s := s.(type) {
	case *ast.ExprStmt:
		c.exprStmt(s)
	case *ast.LetStmt:
		c.letStmt(s)
	case *ast.AssignStmt:
		c.assignStmt(s)
	case *ast.SendStmt:
		c.hosted(s.At, "a send")
		c.sendStmt(s)
	case *ast.ReturnStmt:
		c.guardExit(s.At, "return")
		c.checkReturn(s.Value, s.At)
		c.fn.terminated = true
	case *ast.FillStmt:
		c.fillStmt(s)
	case *ast.BreakStmt:
		c.checkLoopControl(token.BREAK, s.Label, s.At)
		c.fn.terminated = true
	case *ast.ContinueStmt:
		c.checkLoopControl(token.CONTINUE, s.Label, s.At)
		c.fn.terminated = true
	case *ast.IfStmt:
		c.ifStmt(s)
	case *ast.ForStmt:
		c.checkLoopAttrs(s.Attrs)
		c.forStmt(s)
	case *ast.WhileStmt:
		c.checkLoopAttrs(s.Attrs)
		c.whileStmt(s)
	case *ast.LoopStmt:
		c.checkLoopAttrs(s.Attrs)
		c.loopStmt(s)
	case *ast.Block:
		c.pushScope()
		c.stmts(s.Stmts)
		c.popScope()
	case *ast.ExitStmt:
		c.deferStmt(s)
		// A variable an onexit or onerror names lives in a slot of its
		// own, which the handler reaches: never bound in place.
		walkChildren(s.Stmt, func(n any) bool {
			if id, ok := n.(*ast.Ident); ok {
				if v, ok := c.info.Uses[id].(*types.Var); ok && v.Pkg == nil {
					c.exitNamed[v] = true
				}
			}
			return true
		})
	case *ast.DiscardStmt:
		op := c.expr(s.X, nil)
		if op.mode == novalue {
			c.errorf(s.At, "discard needs a value; this call returns nothing")
		} else if isOpen(op) {
			c.reportOpen(s.X.Pos(), op, bindOpenFix)
		}
	case *ast.WithStmt:
		c.withStmt(s)
	case *ast.UnsafeStmt:
		c.fn.unsafe++
		c.block(s.Body, c.fn.scope)
		c.fn.unsafe--
	case *ast.AsmStmt:
		c.asmStmt(s)
	case *ast.SelectStmt:
		c.hosted(s.At, "select")
		c.selectStmt(s)
	default:
		c.errorf(s.Pos(), "unsupported statement")
	}
}

func (c *Checker) exprStmt(s *ast.ExprStmt) {
	op := c.expr(s.X, nil)
	if op.mode == value {
		if isResultType(op.typ, c.resultType) {
			c.errorf(s.X.Pos(), "this Result is unused; propagate it with ?, match on it, use or, or write discard in front of it")
		} else if isNever(op.typ) {
			c.fn.terminated = true
		} else if op.isUnit || types.Identical(op.typ, types.Unit) {
			// A unit value, as from boxed()?, is nothing to use.
		} else if _, isCall := s.X.(*ast.CallExpr); !isCall {
			if _, isMatch := s.X.(*ast.MatchExpr); !isMatch {
				if _, isIf := s.X.(*ast.IfExpr); !isIf {
					c.errorf(s.X.Pos(), "this value of type %s is computed and never used", op.typ)
				}
			}
		} else if !types.IsTrivial(op.typ) && !op.borrowed {
			// Dropping an owned value is fine; it is destroyed here.
		}
	}
	if op.mode != invalid && op.mode != value && op.mode != novalue {
		c.describeNonValue(op, "statement")
	}
}

func (c *Checker) letStmt(s *ast.LetStmt) {
	var want types.Type
	if s.Type != nil {
		want = c.typeOf(s.Type, c.fn.scope)
	}
	if s.Value == nil {
		if want == nil {
			c.errorf(s.At, "let mut without a value needs a type: let mut name: T")
			want = types.Typ[types.Invalid]
		}
		bp, ok := s.Pattern.(*ast.BindPat)
		if !ok {
			c.errorf(s.At, "a destructuring let mut needs a value")
			return
		}
		v := types.NewVar(bp.Name, bp.At, want)
		v.Mutable = true
		v.Depth = c.fn.depth
		c.declare(c.fn.scope, bp.Name, v, bp.At)
		c.fn.varLoop[v] = c.fn.loopDepth
		c.info.Defs[bp] = v
		if isView(want) {
			c.declareView(v, nil, bp.At)
		}
		// Declared but unassigned: reading it is a use of nothing.
		c.fn.moved[v] = bp.At
		return
	}
	c.escaping = true
	c.openXl(s)
	op := c.valueExpr(s.Value, want, "let")
	c.closeXl()
	if op.mode == value && op.borrowed && op.mixed && types.IsValue(op.typ) && !isView(op.typ) {
		// One branch borrows a value and another makes one: the let
		// takes a copy, as a value is copied wherever it is taken.
		c.consume(op, "bind")
	}
	if op.mode == value && op.borrowed && op.mixed {
		c.errorf(op.pos, "one branch yields a borrow and another a new value, which would not outlive this statement; call .copy() on the borrowed branch so every branch owns what it yields")
		c.needsCopy(op.typ)
	}
	if op.mode == invalid {
		c.declarePatternInvalid(s.Pattern)
		return
	}
	c.fixOpen(op, want)
	if want == nil && isOpen(op) {
		kw, name := "let", "x"
		if s.Mutable {
			kw = "mut"
		}
		if bp, ok := s.Pattern.(*ast.BindPat); ok {
			name = bp.Name
		}
		op.typ = c.reportOpen(s.Value.Pos(), op, "annotate the variable, "+kw+" "+name+": %s = ...")
	}
	if op.mutRef && !op.rawPtr {
		c.errorf(op.pos, "& is only used to pass a mutable borrow to a mut parameter; in an unsafe block it makes a raw pointer")
		c.declarePatternInvalid(s.Pattern)
		return
	}
	if op.rawPtr && want == nil {
		op.typ = &types.Ptr{Mut: op.mutable, Elem: op.typ}
		op.borrowed = false
		op.v = nil
		c.recordType(op, op.typ)
	}
	t := c.assignTo(op, want, "let", op.pos)
	c.keepBoxed(op, want, "the value of this let")
	if op.borrowed && op.tempRef && !op.mixed && types.IsValue(op.typ) && !isView(t) {
		// A value reached inside a temporary, an element of a call's
		// result: the let takes a copy, and the temporary is dropped
		// with the statement.
		c.consume(op, "bind")
	}
	if op.borrowed && op.tempRef && !op.mixed && types.IsTrivial(op.typ) && !isView(t) && !arenaView(t) {
		// A trivial value, a generic function's lent result made
		// Point by its call (#608 step 11, part 5): the let reads it
		// out of the temporary, a copy like any read of it.
		op.borrowed, op.tempRef, op.v, op.field = false, false, nil, false
		op.path, op.srcs, op.roots = nil, nil, nil
	}
	if op.borrowed && op.tempRef && !op.mixed {
		c.errorf(s.At, "this borrows a temporary that is destroyed at the end of the statement; bind the owner to a name first, then borrow from it")
	}
	if op.borrowed && !op.mixed && !isView(t) && ((s.Mutable || len(op.derefs) > 0) && types.IsValue(op.typ) || s.Mutable && types.IsCopiedWhereTaken(op.typ)) {
		// A value bound to a variable that changes is copied: the
		// variable owns its copy (valuecopy.go). Bound to a let, it
		// stays a borrow until something would change what it reads
		// (copyBorrow). A value read through a handle is copied from
		// the start (SPEC §2.3): another handle may change the object
		// where the checker cannot see it, and the let would otherwise
		// count itself in the object and make that change trap. A
		// shared handle bound to a variable that changes is copied as
		// well, an increment, as it is where it is taken, and so is a
		// value made of them, as an assignment copies it (#608 step
		// 12, part 8): let mut cur = head, then cur = cur.next.
		c.consume(op, "bind")
	}
	bp, isBind := s.Pattern.(*ast.BindPat)
	if isBind && s.Value != nil && c.fn != nil && bp.Name != "_" {
		c.fn.lets = append(c.fn.lets, s)
	}
	if isBind {
		// Binding a borrow makes a borrow local; binding an owned value
		// moves it.
		if !op.borrowed {
			c.consume(op, "bind to "+bp.Name)
			c.scopeLet(s, bp.Name, t)
		}
		v := types.NewVar(bp.Name, bp.At, t)
		v.Mutable = s.Mutable
		if !s.Mutable {
			c.noteLet(v, s.At)
		}
		v.Borrowed = op.borrowed && !types.IsTrivial(t)
		// A trivial aggregate read from a local's place borrows too, as
		// a value with something to drop does, under the same rule: a
		// later change to the place makes it a copy (copyBorrow), and
		// the change is never refused for it (#1775).
		trivialLet := !s.Mutable && letsTrivialPlace(t, op)
		if trivialLet {
			v.Borrowed = true
		}
		v.Depth = c.fn.depth
		if isView(t) {
			// A slice variable is a borrow that may be pointed
			// elsewhere: var is allowed, and it borrows from its
			// declaration on (view.go).
			c.declare(c.fn.scope, bp.Name, v, bp.At)
			c.fn.varLoop[v] = c.fn.loopDepth
			c.info.Defs[bp] = v
			c.declareView(v, op, bp.At)
			c.keepXl(s, v, op)
			return
		}
		if v.Borrowed && s.Mutable {
			c.errorf(s.At, "%s holds a borrow and cannot be mut; a borrow is read-only", bp.Name)
			// let mut s = a[i] of a T read in place: a T being inferred
			// is asked to be a value, which the let copies (#608 step
			// 14, G8).
			c.needsCopy(t)
			if !op.field {
				// A parameter bound to a variable that changes is
				// kept: the variable owns it.
				c.keeps(op.v)
			}
		}
		c.hides.letValue = s.Value // a let does not narrow (hides.go)
		c.declare(c.fn.scope, bp.Name, v, bp.At)
		c.hides.letValue = nil
		c.fn.varLoop[v] = c.fn.loopDepth
		c.info.Defs[bp] = v
		c.scopeHandle(v, s.Value)
		n := len(c.fn.borrows)
		c.recordBorrow(v, op, bp.At)
		c.boundFrom(bp, op)
		if len(c.fn.borrows) > n && types.IsValue(t) && !isView(t) && !op.mixed {
			c.fn.borrows[n].init = s.Value // a value: may become a copy
		}
		if trivialLet && (len(c.fn.borrows) == n || c.fn.borrows[n].init == nil) {
			// No place to watch, or none that may become a copy: the
			// let copies, as before.
			if len(c.fn.borrows) > n {
				c.fn.borrows = c.fn.borrows[:n]
			}
			delete(c.fn.sources, v)
			v.Borrowed, v.Root = false, nil
		}
		if v.Borrowed {
			c.keepXl(s, v, op)
		}
		return
	}
	if !c.irrefutable(s.Pattern, t) {
		c.errorf(s.Pattern.Pos(), "let needs a pattern that always matches; use if let or match for a refutable one")
	}
	if !op.borrowed {
		c.consume(op, "destructure")
	}
	if op.borrowed && !types.IsTrivial(t) {
		c.holdXl(s, op, "", s.At)
		c.patDerefs = op.derefs
	}
	if id, ok := unparenExpr(s.Value).(*ast.Ident); ok && op.v != nil && op.v.IsParam && id.Name == op.v.Name() {
		// A parameter taken apart whole: what the pattern binds is
		// taken from it, and returned it moves out, never lent
		// (lendsPart, #608 step 11, part 5).
		c.fn.takeApart = true
		defer func() { c.fn.takeApart = false }()
	}
	c.hides.letValue = s.Value // a let does not narrow (hides.go)
	c.pattern(s.Pattern, t, op.borrowed, c.placesOf(op))
	c.hides.letValue = nil
	c.patDerefs = nil
	c.boundFrom(s.Pattern, op)
	if s.Mutable {
		c.errorf(s.At, "let mut cannot destructure; use let, or declare each name with let mut")
	}
}

// refuseWrittenOwn reports own written on a parameter or a receiver of
// a function with a body (SPEC §2.1, #608 step 10): the body says
// whether it keeps what it is given, and own is written only where
// there is no body to read, a method of an interface or a function
// type, and on the receivers of the methods the language calls by name
// (modeFixed). The fix removes the word.
func (c *Checker) refuseWrittenOwn(fd *funcDecl) {
	d := fd.decl
	sig := fd.obj.Sig
	if !infersIn(fd) || d.Asm != nil || hasAttr(d.Attrs, "kernel") {
		// A declaration with no body, a builtin, a C function or one
		// written in assembly, states what code the checker does not
		// see does with its arguments. A kernel's parameters are
		// borrowed, and its check says so.
		return
	}
	refuse := func(p *ast.Param, t types.Type) {
		if p == nil || p.Mode != ast.Own || p.Variadic || p.Default != nil || t == nil || t == types.Typ[types.Invalid] {
			// A variadic parameter and one with a default are told
			// what is wrong with their own where they are checked.
			return
		}
		fix := c.removeOwn(fd.file, p)
		if _, tp := t.(*types.TypeParam); !tp && types.IsValue(t) && !isView(t) {
			c.fixf(p.At, fix, "%s is a %s, a value, which is copied where it is taken: own says nothing here, write %s: %s", p.Name, t, p.Name, t)
			return
		}
		c.fixf(p.At, fix, "own is written only where there is no body to read: %s's body says whether it keeps %s (it stores, returns, passes on or drops it); remove own, and end with drop(%s) where the body must consume it", d.Name, p.Name, p.Name)
	}
	if d.Receiver != nil && sig.Recv != nil {
		refuse(d.Receiver, sig.Recv.Type)
	}
	for i, prm := range sig.Params {
		if i < len(d.Params) {
			refuse(d.Params[i], prm.Type)
		}
	}
}

// removeOwn is the fix that deletes the own written on p, and the
// space after it, or nil when the source is not at hand.
func (c *Checker) removeOwn(file string, p *ast.Param) *token.Fix {
	src := c.srcs[file]
	if src == nil || p.Type == nil {
		return nil
	}
	from, to := p.At.Offset, p.Type.Pos().Offset
	if from < 0 || to > len(src) || from >= to {
		return nil
	}
	i := strings.Index(string(src[from:to]), "own")
	if i < 0 {
		return nil
	}
	off := from + i
	end := off + len("own")
	for end < to && (src[end] == ' ' || src[end] == '\t') {
		end++
	}
	return &token.Fix{Title: "Remove own: the body says what it keeps", Edits: []token.Edit{{File: file, Off: off, End: end, New: ""}}}
}

// declarePatternInvalid declares the names a pattern binds as invalid,
// for a subject that was: what is done with them is not reported again.
func (c *Checker) declarePatternInvalid(p ast.Pattern) {
	switch p := p.(type) {
	case *ast.BindPat:
		v := types.NewVar(p.Name, p.At, types.Typ[types.Invalid])
		v.Depth = c.fn.depth
		c.fn.scope.Insert(p.Name, v)
	case *ast.TuplePat:
		for _, e := range p.Elems {
			c.declarePatternInvalid(e)
		}
	case *ast.VariantPat:
		for _, e := range p.Args {
			c.declarePatternInvalid(e)
		}
	case *ast.StructPat:
		for _, f := range p.Fields {
			c.declarePatternInvalid(f.Pat) // a BindPat for the shorthand { name }
		}
	case *ast.OrPat:
		if len(p.Alts) > 0 {
			// Every alternative binds the same names.
			c.declarePatternInvalid(p.Alts[0])
		}
	case *ast.AtPat:
		c.declarePatternInvalid(p.Bind)
		c.declarePatternInvalid(p.Pat)
	}
}

// opOfAssign is the operator of a compound assignment.
func opOfAssign(k token.Kind) token.Kind {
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
	case token.AND_ASSIGN:
		return token.AND
	case token.OR_ASSIGN:
		return token.OR
	case token.XOR_ASSIGN:
		return token.XOR
	case token.SHL_ASSIGN:
		return token.SHL
	case token.SHR_ASSIGN:
		return token.SHR
	}
	return k
}

// clonePlace copies a target that is a variable or a path of fields
// under one, and returns nil for anything else: what a compound
// assignment on a user type reads again as its left operand.
func clonePlace(e ast.Expr) ast.Expr {
	switch x := e.(type) {
	case *ast.Ident:
		return &ast.Ident{At: x.At, Name: x.Name}
	case *ast.ParenExpr:
		if in := clonePlace(x.X); in != nil {
			return &ast.ParenExpr{At: x.At, X: in}
		}
	case *ast.SelectorExpr:
		if in := clonePlace(x.X); in != nil {
			return &ast.SelectorExpr{At: x.At, X: in, Sel: x.Sel}
		}
	}
	return nil
}

func (c *Checker) assignStmt(s *ast.AssignStmt) {
	before := c.snapshot()
	nerr := len(c.errors)
	// The target: a mutable variable, or a field or element path rooted at
	// one, or a path through ref mut.
	var lhs *operand
	if id, ok := s.LHS.(*ast.Ident); ok {
		obj := c.fn.scope.Lookup(id.Name)
		v, isVar := obj.(*types.Var)
		if !isVar {
			if obj == nil {
				c.errorf(id.At, "undefined: %s", id.Name)
			} else {
				c.errorf(id.At, "cannot assign to %s", id.Name)
			}
			c.expr(s.RHS, nil)
			return
		}
		c.info.Uses[id] = v
		if !v.Mutable && !(v.IsParam && v.Mode == ast.Mut) {
			if v.IsParam {
				c.errorf(id.At, "cannot assign to %s: it is a parameter, which the function does not assign; work on a copy, let mut %s = %s, or take it as %s: mut %s to change the caller's", id.Name, id.Name, id.Name, id.Name, v.Type)
			} else {
				c.fixf(id.At, c.mutFix(v), "cannot assign to %s: it was declared with let; declare it with let mut", id.Name)
			}
		}
		c.checkMutable(v, "assign to", id.At)
		if v.Depth < c.fn.depth && v.Pkg == nil {
			c.capture(v, id.At)
		}
		lhs = &operand{mode: value, typ: v.Type, pos: id.At, v: v, place: true, mutable: true}
		if s.Op == token.ASSIGN {
			// Plain assignment re-initialises a moved variable.
			copies0 := len(c.fn.copies)
			rhs := c.valueExpr(s.RHS, v.Type, "assignment")
			c.fixOpen(rhs, v.Type)
			c.assignTo(rhs, v.Type, "assignment to "+id.Name, rhs.pos)
			if rhs.borrowed && !v.Borrowed && types.IsCopiedWhereTaken(v.Type) {
				// A value, or a shared handle (#608 step 12, part 8).
				c.consume(rhs, "assign to "+id.Name) // copied
			}
			if rhs.borrowed && !types.IsTrivial(v.Type) && !v.Borrowed {
				c.errorf(rhs.pos, "cannot store a borrow in %s; %s", id.Name, copyOr(v.Type, "call .copy() for an owned value", cannotCopy(v.Type)+": store a value moved from its owner"))
				c.needsCopy(v.Type)
			}
			c.consume(rhs, "assign to "+id.Name)
			c.selfAssignMove(v, copies0)
			delete(c.fn.moved, v)
			if isView(v.Type) {
				c.reassignView(v, rhs, id.At)
			}
			return
		}
		c.checkNotMoved(v, id.At)
	} else {
		target := s.LHS
		for {
			p, ok := target.(*ast.ParenExpr)
			if !ok {
				break
			}
			target = p.X
		}
		if s.Op == token.ASSIGN {
			// m[k] = v on a Map inserts: mapIndex is told it is the target.
			c.storeIndex, _ = target.(*ast.IndexExpr)
		}
		lhs = c.valueExpr(s.LHS, nil, "assignment target")
		c.storeIndex = nil
		if lhs.mode == invalid {
			c.expr(s.RHS, nil)
			return
		}
		if !c.changeIndex(s.LHS, "assigned") {
			c.expr(s.RHS, nil)
			return
		}
		if c.bitsPartAssign(s) {
			c.expr(s.RHS, nil)
			return
		}
		if lhs.arenaMut != "" {
			if !lhs.arenaWhole {
				c.chapterf(chapterArenas, s.At, "cannot assign to a part of %s, a mut field of what an arena made: an assignment replaces the field whole. Copy it into a variable, change that, and assign it back", lhs.arenaMut)
				c.expr(s.RHS, nil)
				return
			}
			c.arenaAssign(s, lhs)
			return
		}
		if !lhs.place {
			c.errorf(s.At, "cannot assign to this expression; the target must be a variable, field, or element")
		} else if !lhs.mutable {
			if sel := c.arenaSelection(s.LHS); sel != nil {
				c.chapterf(chapterArenas, s.At, "cannot assign to %s: a value an arena made is changed only in its mut fields, and %s is not one. Declare it mut %s: %s in %s, if it is a borrow or a plain value", sel.Field.Name, sel.Field.Name, sel.Field.Name, sel.Field.Type, types.ArenaPtr(sel.Recv).Elem)
			} else if lhs.v != nil {
				c.fixf(s.At, c.mutFix(lhs.v), "cannot assign through %s: it is immutable; declare it with let mut", lhs.v.Name())
			} else {
				c.errorf(s.At, "cannot assign here: the target is immutable")
			}
		} else if lhs.borrowed && !lhs.viaRef && lhs.v != nil && !ownedRoot(lhs.v) {
			// A field of a mut parameter is a borrow too, but a mutable
			// one: assigning to it is what mut is for. A place rooted at
			// no variable is one inside the object behind a ref mut
			// handle, however deep: h.a.name, h.list[1]. It is assigned
			// as it is passed by &, under the same run-time count.
			c.errorf(s.At, "cannot assign through a shared borrow")
		}
		if c.arenaSelection(s.LHS) != nil {
			c.expr(s.RHS, nil)
			return
		}
		if lhs.v != nil || lhs.srcs != nil {
			c.checkMutableOp(lhs, "assign through", s.At)
		}
		c.changeThrough(lhs)
	}
	rhs := c.valueExpr(s.RHS, lhs.typ, "assignment")
	if rhs.mode == invalid {
		return
	}
	c.fixOpen(rhs, lhs.typ)
	if s.Op != token.ASSIGN && (types.IsSecret(lhs.typ) || types.IsSecret(rhs.typ)) {
		c.secretAssignOp(s, lhs, rhs)
		return
	}
	if s.Op != token.ASSIGN {
		if b, ok := lhs.typ.(*types.Basic); ok && b.Kind == types.String && s.Op == token.ADD_ASSIGN {
			// s += t on a string appends: the call s.push(t), checked
			// as that call from the start (#608 step 6).
			c.restore(before)
			call := &ast.CallExpr{At: s.At, Fun: &ast.SelectorExpr{At: s.At, X: s.LHS, Sel: "push"},
				Args: []*ast.Arg{{At: s.RHS.Pos(), Value: s.RHS}}, End: s.RHS.Pos()}
			c.info.StrAppends[s] = call
			said := len(c.errors)
			c.exprStmt(&ast.ExprStmt{X: call})
			if said > nerr {
				// The target's errors are said already, as an
				// assignment's: the call's would say them again.
				c.errors = c.errors[:said]
			}
			return
		}
		if simdCompound(lhs.typ, s.Op) || c.bitsSelection(s.LHS) != nil {
			// v += w on a vector: v = v + w, whose operator is checked
			// as a vector's (simd.go).
			left := clonePlace(s.LHS)
			if left == nil {
				c.errorf(s.At, "%s on a %s is the assignment x = x %s y, which reads its target twice; write it out here, where the target is an element or a call", s.Op, lhs.typ, opOfAssign(s.Op))
				return
			}
			c.restore(before)
			plain := &ast.AssignStmt{At: s.At, Op: token.ASSIGN, LHS: s.LHS,
				RHS: &ast.BinaryExpr{At: s.At, Op: opOfAssign(s.Op), X: left, Y: s.RHS}}
			c.info.OpAssigns[s] = plain
			c.assignStmt(plain)
			return
		}
		if name := OperatorMethod(s.Op); name != "" {
			fn, _ := c.operatorMethod(lhs.typ, name, 2)
			ring := !types.IsNumeric(lhs.typ) && ringOp(lhs.typ, opOfAssign(s.Op))
			if fn == nil && (s.Op == token.MUL_ASSIGN || s.Op == token.QUO_ASSIGN) && scaledType(lhs.typ) && numberOperand(rhs) {
				// v *= k and v /= k on a type with a scalar: v = v * k,
				// which scalarOperator reads as v.scale(k).
				fn, _, _ = c.scalarMethod(lhs.typ, "scale")
			}
			if fn != nil || ring {
				// a += b on a type with its own +: a = a + b, checked
				// as that assignment from the start.
				left := clonePlace(s.LHS)
				if left == nil {
					c.errorf(s.At, "%s on a %s is the assignment x = x %s y, which reads its target twice; write it out here, where the target is an element or a call", s.Op, lhs.typ, opOfAssign(s.Op))
					return
				}
				c.restore(before)
				plain := &ast.AssignStmt{At: s.At, Op: token.ASSIGN, LHS: s.LHS,
					RHS: &ast.BinaryExpr{At: s.At, Op: opOfAssign(s.Op), X: left, Y: s.RHS}}
				c.info.OpAssigns[s] = plain
				c.assignStmt(plain)
				return
			}
		}
		if !types.IsNumeric(lhs.typ) {
			c.errorf(s.At, "%s needs a numeric target, not %s%s", s.Op, lhs.typ, c.operatorHint(lhs.typ, OperatorMethod(s.Op), opOfAssign(s.Op).String()))
			if op := opOfAssign(s.Op); op == token.ADD || op == token.SUB || op == token.MUL || op == token.QUO {
				// x += y on a T asks what x + y does.
				c.needsBare(lhs.typ, arithMarker(op))
			}
		} else if s.Op >= token.REM_ASSIGN && !types.IsInteger(lhs.typ) {
			// %=, <<=, >>=, &=, |= and ^= are the integer operators,
			// as % and the others are in an expression.
			c.errorf(s.At, "%s needs an integer target, not %s", s.Op, lhs.typ)
		}
		if !c.assignable(rhs, lhs.typ) {
			c.errorf(rhs.pos, "cannot use %s with %s of type %s", c.describe(rhs), s.Op, lhs.typ)
		} else if rhs.isUntyped() {
			c.recordType(rhs, lhs.typ)
		}
		return
	}
	c.assignTo(rhs, lhs.typ, "assignment", rhs.pos)
	if sel := c.bitsSelection(s.LHS); sel != nil {
		c.checkBitsConst(s.RHS, sel.Bits, sel.Recv)
	}
	if rhs.borrowed && types.IsCopiedWhereTaken(lhs.typ) {
		c.consume(rhs, "assign") // copied
	}
	if rhs.borrowed && !types.IsTrivial(lhs.typ) {
		c.errorf(rhs.pos, "cannot store a borrow; %s", copyOr(lhs.typ, "call .copy() for an owned value", cannotCopy(lhs.typ)+": store a value moved from its owner"))
		c.needsCopy(lhs.typ)
	}
	c.consume(rhs, "assign")
}

func (c *Checker) sendStmt(s *ast.SendStmt) {
	ch := c.valueExpr(s.Chan, nil, "send")
	if ch.mode == invalid {
		c.expr(s.Value, nil)
		return
	}
	ct, ok := types.Underlying(ch.typ).(*types.Chan)
	if !ok {
		c.errorf(s.At, "cannot send on %s; <- needs a channel", ch.typ)
		c.expr(s.Value, nil)
		return
	}
	v := c.valueExpr(s.Value, ct.Elem, "send")
	if v.mode == invalid {
		return
	}
	c.fixOpen(v, ct.Elem)
	c.assignTo(v, ct.Elem, "send", v.pos)
	if v.borrowed && types.IsValue(ct.Elem) {
		c.consume(v, "send") // copied
	}
	if v.borrowed && !types.IsTrivial(ct.Elem) {
		c.errorf(v.pos, "cannot send a borrow; the receiver would outlive it. %s", copyOr(ct.Elem, "Send an owned value, copying with .copy() if needed", "Send a value moved from its owner: "+cannotCopy(ct.Elem)))
		c.needsCopy(ct.Elem)
		if !v.field {
			c.keeps(v.v)
		}
		return
	}
	c.consume(v, "send")
}

func (c *Checker) checkReturn(e ast.Expr, pos token.Pos) {
	sig := c.fn.sig
	if e == nil {
		if sig.Result != nil {
			c.errorf(pos, "return needs a value of type %s", sig.Result)
		}
		return
	}
	if sig.Result == nil {
		op := c.expr(e, nil)
		if op.mode == value && !op.isUnit {
			if c.fn.inferResult {
				c.fixOpenFrom(op, c.fn.resultHint)
				c.checkReturnOwnership(op, pos)
				if isOpen(op) {
					if merged := mergeOpen(c.fn.openResult, op.typ.(*types.Named)); merged != nil {
						c.fn.openReturns = append(c.fn.openReturns, op)
						c.fn.openResult = merged
						if !isOpenType(merged) {
							c.settleResult(merged)
						}
						return
					}
				}
				if c.fn.openResult != nil {
					// A return that says what the open ones left out.
					if n, ok := op.typ.(*types.Named); ok {
						if merged := mergeOpen(c.fn.openResult, n); merged != nil {
							c.fixOpenFrom(op, merged)
						}
					}
				}
				c.settleResult(c.assignTo(op, nil, "return", op.pos))
				return
			}
			c.errorf(pos, "this function returns nothing; remove the value or declare a result type")
		}
		return
	}
	c.escaping = true
	op := c.valueExpr(e, sig.Result, "return")
	if op.mode == invalid {
		return
	}
	c.fixOpen(op, sig.Result)
	if sig.ResultMut {
		c.placeReturn(e, op)
		return
	}
	c.assignTo(op, sig.Result, "return", op.pos)
	if sig.ResultBorrow && op.mode == value && boxes(op.typ, sig.Result) {
		// The interface value would borrow a box in this function's
		// frame, which is gone when the caller reads it.
		c.errorf(op.pos, "cannot return a %s as a borrowed %s: an interface value made here of a plain value does not outlive the call; declare the result -> borrow %s and let the caller pass it where a %s is borrowed, or return an owned %s of a .copy()", op.typ, sig.Result, op.typ, sig.Result, sig.Result)
		return
	}
	if c.keepBoxed(op, sig.Result, "the result") {
		return
	}
	c.checkReturnOwnership(op, pos)
}

// checkReturnOwnership enforces SPEC §2.9 on a returned value: an owned
// result is moved out; a borrowed result must derive from the declared
// source parameter.
func (c *Checker) checkReturnOwnership(op *operand, pos token.Pos) {
	sig := c.fn.sig
	// A slice is trivial to copy and a borrow all the same: it must
	// derive from the source like any other borrow, and a variable that
	// holds one is a borrow local whose source is tracked (view.go).
	if op.mode != value || (types.IsTrivial(op.typ) && !isView(op.typ)) {
		return
	}
	c.noteLie(op)
	if !sig.ResultBorrow && isSlice(sig.Result) && c.fn.outer != nil {
		// A closure is a value, called where it is passed: what its
		// slice viewed would be decided there, not here (#608 step 11,
		// part 4).
		if !c.fn.sliceResultSaid {
			c.fn.sliceResultSaid = true
			c.errorf(pos, "a closure's result cannot be a slice: a function value's result is a value; return a List, or declare a function, fn f(xs: %s) -> %s", sig.Result, sig.Result)
		}
		return
	}
	if !sig.ResultBorrow {
		if op.borrowed && types.IsCopiedWhereTaken(op.typ) {
			c.consume(op, "return") // copied
			return
		}
		if op.borrowed {
			if op.v != nil && op.v.IsParam {
				c.errorf(pos, "cannot return a borrow of parameter %s as an owned value; declare the result '-> borrow %s', or %s", op.v.Name(), sig.Result,
					copyOr(op.typ, fmt.Sprintf("return %s.copy()", op.v.Name()), fmt.Sprintf("take %s by own and return it (%s)", op.v.Name(), cannotCopy(op.typ))))
				c.needsCopy(op.typ)
				if !op.field && !c.lendsPart(op) {
					c.keeps(op.v)
				}
			} else {
				c.errorf(pos, "cannot return a borrow as an owned value; %s, or declare the result '-> borrow %s'", copyOr(op.typ, "return a .copy()", "return a value moved from its owner ("+cannotCopy(op.typ)+")"), sig.Result)
				if !op.field && !c.lendsPart(op) {
					c.keeps(op.v) // a name a let gave a parameter
				}
				c.needsCopy(op.typ)
			}
			return
		}
		c.consume(op, "return")
		return
	}
	if c.wholeLent(op, pos) {
		return
	}
	if arenaView(sig.Result) && sig.From != "" {
		// What an arena made: every place it views must be among what
		// the function was given of arenas, which are one arena.
		places := c.placesOf(op)
		for _, p := range places {
			if p.root == nil || regionOf(p.root) != nil {
				from := "a value made here"
				if p.root != nil {
					from = p.root.Name()
				}
				fname := "the function"
				if c.fn.fn != nil {
					fname = c.fn.fn.Name()
				}
				c.chapterf(chapterArenas, pos, "a borrowed result must derive from what %s was given of arenas, and this derives from %s; an arena made in a function is released when the function ends", fname, from)
				return
			}
		}
		if len(places) > 0 {
			return
		}
	}
	if !op.borrowed {
		if op.v != nil && !op.v.IsParam {
			c.errorf(pos, "cannot return the local %s as a borrow; it is destroyed when the function ends. Return it owned instead", op.v.Name())
		}
		return
	}
	if op.v == nil && sig.From != "" && throughRefsOf(op.srcs, sig.From) {
		// Read through ref handles the source holds: the object behind
		// a ref is changed by no handle, and lives while the source
		// holds the handle, which the caller's borrow of the source
		// keeps in place.
		return
	}
	// A borrow local, such as a match binding, derives from what it
	// borrows; follow that chain to the parameter.
	root := borrowRoot(op.v)
	if sig.From == "" {
		// The declaration has no source to name, and said so.
		return
	}
	if arenaView(sig.Result) && root != nil && regionOf(root) == nil {
		// Any of the arena parameters, which are one arena.
		return
	}
	if isSlice(sig.Result) && root != nil && !root.IsParam && !root.Borrowed {
		c.errorf(pos, "a slice of %s, made in this function, does not outlive it; return a List, or a slice of %s", root.Name(), sig.From)
		return
	}
	if root == nil || !root.IsParam || root.Name() != sig.From {
		from := "a value made here"
		if root != nil {
			from = root.Name()
			if root.Borrowed && !root.IsParam {
				// A borrow local with no single source: joined, read
				// through a handle, or a slice variable given several.
				from = "what " + root.Name() + " borrows, which is not that parameter alone"
			}
		}
		c.errorf(pos, "a borrowed result must derive from parameter %s, and this derives from %s", sig.From, from)
	}
}

func (c *Checker) checkLoopControl(kind token.Kind, label string, pos token.Pos) {
	if c.fn.loopDepth == 0 {
		c.errorf(pos, "%s outside a loop", kind)
		return
	}
	if label != "" && !c.fn.labels[label] {
		c.errorf(pos, "no enclosing loop is labelled %s", label)
		return
	}
	// The jump carries what is moved here to the next iteration or past
	// the loop, whichever it reaches.
	for i := len(c.fn.loops) - 1; i >= 0; i-- {
		f := c.fn.loops[i]
		if label != "" && f.label != label {
			continue
		}
		into := f.after
		if kind == token.CONTINUE {
			into = f.next
		}
		for v, p := range c.fn.moved {
			into[v] = p
		}
		return
	}
}

// ---------------------------------------------------------------------------
// If

// ifHeader checks the condition or the if-let binding and pushes the
// scope the then-branch runs in.
func (c *Checker) ifHeader(s *ast.IfStmt) {
	c.pushScope()
	if s.Let != nil {
		c.openXl(s.Cond)
		subj := c.subjectExpr(s.Cond, s.Own, "if let")
		c.closeXl()
		if subj.mode == invalid {
			c.declarePatternInvalid(s.Let)
			return
		}
		st := subj.typ
		if subj.isUntyped() {
			st = types.Default(st.(*types.Basic))
		}
		borrow := subj.borrowed || subj.v != nil
		if s.Own {
			c.consume(subj, "use if let own")
			borrow = false
		}
		held := len(c.fn.borrows)
		mut := s.Mut && c.mutSubject(s.Cond, subj, st, "if let ... = mut")
		if mut {
			borrow = false
		} else if inner, ok := arenaEnum(st); ok {
			st, borrow = inner, true
			c.info.MatchArena[s.Cond] = true
		} else if inner, ok := c.enumBehindHandle(st); ok && c.copyBehindHandle(s.Cond, st, inner, "to be matched by the if let") {
			st, borrow = inner, false
			subj = c.behindHandle(subj)
			c.info.MatchDeref[s.Cond] = true
		} else if inner, ok := c.enumBehindHandle(st); ok {
			c.holdSubject(s.Cond, subj, isMutHandle(st), "this if let")
			st, borrow = inner, true
			subj = c.behindHandle(subj)
			c.info.MatchDeref[s.Cond] = true
		} else if borrow && !types.IsTrivial(st) && c.copyThroughHandle(s.Cond, subj, st, "to be matched by the if let") {
			borrow = false // read through a shared T: the bindings own their parts of a copy
		} else if borrow && !types.IsTrivial(st) {
			c.holdSubject(s.Cond, subj, false, "this if let")
		}
		if n := len(c.fn.borrowMarks); len(c.fn.borrows) > held && n > 0 && c.fn.borrowMarks[n-1] == held {
			// The subject is held to the end of the if, else branch
			// included: it outlives the scope of the bindings, and
			// ends with the scope ifStmt and ifExpr open around this.
			c.fn.borrowMarks[n-1] = len(c.fn.borrows)
		}
		c.patMut, c.patPart = mut, c.partID(s.Cond)
		c.subjectPattern(s.Let, st, borrow, subj)
		c.patMut = false
		if c.irrefutable(s.Let, st) {
			c.errorf(s.Let.Pos(), "this pattern always matches; use let instead of if let")
		}
		return
	}
	cond := c.valueExpr(s.Cond, types.Typ[types.Bool], "if condition")
	if cond.mode == value && !isBool(cond.typ) {
		if !c.secretBranch(cond, "if") {
			if types.IsMask(cond.typ) {
				c.errorf(cond.pos, "%s", maskCondition(cond.typ))
			} else {
				c.errorf(cond.pos, "if condition must be bool, not %s", cond.typ)
			}
		}
	}
}

func (c *Checker) ifStmt(s *ast.IfStmt) {
	// The header runs on both paths, so what it moves is moved in the
	// else branch too.
	c.enterBorrowScope()
	defer c.leaveBorrowScope()
	c.ifHeader(s)
	saved := c.snapshot()
	proven := c.fn.cpuProven
	if s.Let == nil {
		c.fn.cpuProven |= c.cpuProves(s.Cond)
	}
	c.block(s.Then, c.fn.scope)
	c.fn.cpuProven = proven
	c.popScope()
	m1, t1 := c.fn.moved, c.fn.terminated
	c.restore(saved)
	if s.Else != nil {
		switch el := s.Else.(type) {
		case *ast.Block:
			c.block(el, c.fn.scope)
		case *ast.IfStmt:
			c.ifStmt(el)
		}
	}
	c.mergeMoves(m1, t1)
	if s.Else == nil {
		c.fn.terminated = false
	}
}

// ---------------------------------------------------------------------------
// Loops

// loopFrame is the move state of the paths that leave a loop's body.
type loopFrame struct {
	label  string
	before moveState
	next   map[*types.Var]token.Pos // moved where the next iteration starts
	after  map[*types.Var]token.Pos // moved where a break leaves the loop
	own    *types.Var               // what a `while let own` consumes each time round
}

func (c *Checker) enterLoop(label string) *loopFrame {
	c.fn.loopDepth++
	if label != "" {
		c.fn.labels[label] = true
	}
	f := &loopFrame{label: label, before: c.snapshot(),
		next: map[*types.Var]token.Pos{}, after: map[*types.Var]token.Pos{}}
	c.fn.loops = append(c.fn.loops, f)
	return f
}

// exitLoop checks that no path to the next iteration leaves a variable
// from outside the loop moved, then sets the state after the loop.
// mayskip says the loop can end at its head, without a break.
func (c *Checker) exitLoop(f *loopFrame, mayskip bool) {
	if !c.fn.terminated {
		for v, p := range c.fn.moved {
			f.next[v] = p
		}
	}
	after := f.after
	for v, p := range f.next {
		after[v] = p
		if _, was := f.before.moved[v]; was {
			continue
		}
		if c.fn.varLoop[v] >= c.fn.loopDepth {
			continue
		}
		if v == f.own {
			c.errorf(p, "while let own consumes %s each time round; assign it a new value on every path through the loop body", v.Name())
			continue
		}
		c.errorf(p, "%s is moved inside a loop; the next iteration would use a moved value. Move it outside the loop, or: %s", v.Name(), c.secondUse(v, "here"))
		// Moved each time round: a T being inferred is asked to be a
		// value, copied where it is taken (#608 step 14, G5).
		c.needsCopy(v.Type)
	}
	if mayskip {
		for v, p := range f.before.moved {
			after[v] = p
		}
	}
	c.fn.moved = after
	c.loopCopies(f)
	c.fn.loops = c.fn.loops[:len(c.fn.loops)-1]
	c.fn.loopDepth--
	if f.label != "" {
		delete(c.fn.labels, f.label)
	}
	c.fn.terminated = false
}

func (c *Checker) forStmt(s *ast.ForStmt) {
	if ix, ok := c.fieldsLoop(s); ok {
		c.fieldsFor(s, ix)
		return
	}
	c.openXl(s)
	iter := c.enumerateFor(s)
	if iter == nil {
		c.walkedLiteral(s.Iter)
		iter = c.valueExpr(s.Iter, nil, "for")
	}
	c.closeXl()
	if _, tuple := s.Pattern.(*ast.TuplePat); tuple && s.Comma.IsValid() {
		// for i, x in xs: said once, and the loop's body checked with
		// its names unknown (#1540). The tuple is the parser's: a
		// lowered loop, a command literal's {..xs}, has every position
		// set, Comma too, and one name.
		c.forComma(s, iter)
		iter = c.invalidOp(s.Iter.Pos())
	}
	if text, ok := c.cmdSpreads[s.Iter]; ok && iter.mode != invalid && !c.isCollection(iter.typ) {
		// {..xs} in a command literal, lowered to this loop.
		c.errorf(s.Iter.Pos(), "{..%s} spreads a list, an array or a slice into arguments, and %s is a %s; write {%s} for one argument", text, text, iter.typ, text)
		iter = c.invalidOp(s.Iter.Pos())
	}
	loop := c.enterLoop(s.Label)
	c.pushScope()
	if iter.mode != invalid {
		ii := c.iterElem(iter, s.Iter.Pos())
		if ii != nil {
			ii.Enumerated = s.Enumerate != nil
			c.info.Iters[s] = ii
			elem, borrowed := ii.Elem, ii.Borrowed
			if ii.Enumerated {
				// The pair the pattern takes: the index and the element.
				elem = &types.Tuple{Elems: []types.Type{types.Typ[types.Int], ii.Elem}}
			}
			if !c.irrefutable(s.Pattern, elem) {
				c.errorf(s.Pattern.Pos(), "a for pattern must always match")
			}
			from := endPlaces(c.placesOf(iter))
			if ii.Kind == IterNext && iter.v != nil {
				// Each round calls next on the iterator, by mut.
				c.checkMutableOp(iter, "iterate", s.Iter.Pos())
			}
			walksCopy := false
			if ii.Kind == IterNext {
				c.changeThrough(iter)
			} else if borrowed && (ii.Kind == IterList || ii.Kind == IterMap || ii.Kind == IterSet || ii.Kind == IterArray) && len(iter.derefs) > 0 && types.IsCopiedWhereTaken(iter.typ) {
				// A collection read through a shared T: the loop walks
				// a copy of it, as it was when the loop began, and the
				// body may change the object through any handle (#608
				// step 12, part 3). Its elements are borrowed from the
				// copy, which nothing else reaches.
				walksCopy = true
				c.info.ForCopies[s] = true
				c.info.CopyWhy[s] = "to be walked, read through a shared handle"
				from = nil
			} else if borrowed {
				c.holdXl(s, iter, "", s.Iter.Pos())
				c.patDerefs = iter.derefs
			}
			n0 := len(c.fn.borrows)
			if borrowed && !walksCopy && len(from) > 0 && ii.Kind != IterNext && ii.Kind != IterArray {
				// The loop reads the collection's storage on every
				// round, whether or not it binds an element that
				// borrows, and a push or an insert may move that
				// storage: the collection is read-only for the body.
				// An array's storage never moves.
				c.fn.borrows = append(c.fn.borrows, activeBorrow{places: from, pos: s.Iter.Pos()})
			}
			c.pattern(s.Pattern, elem, borrowed, from)
			c.patDerefs = nil
			if (ii.Kind == IterList || ii.Kind == IterMap || ii.Kind == IterSet) && types.IsValue(iter.typ) && len(iter.derefs) == 0 {
				// A value: the loop walks it as it was when the loop
				// began (SPEC §2.9), a copy once the body changes it.
				for i := n0; i < len(c.fn.borrows); i++ {
					c.fn.borrows[i].loop = s
				}
			}
		} else {
			c.declarePatternInvalid(s.Pattern)
		}
	} else {
		c.declarePatternInvalid(s.Pattern)
	}
	c.block(s.Body, c.fn.scope)
	c.popScope()
	c.exitLoop(loop, true)
}

// iterElem determines the element type of a for loop and whether elements
// are borrowed from the iterated value.
func (c *Checker) iterElem(iter *operand, pos token.Pos) *IterInfo {
	switch u := types.Underlying(iter.typ).(type) {
	case *types.Range:
		return &IterInfo{Kind: IterRange, Elem: u.Elem}
	case *types.Slice:
		return &IterInfo{Kind: IterSlice, Elem: u.Elem, Borrowed: true}
	case *types.Array:
		return &IterInfo{Kind: IterArray, Elem: u.Elem, Borrowed: true}
	case *types.Chan:
		return &IterInfo{Kind: IterChan, Elem: u.Elem}
	}
	if c.isList(iter.typ) {
		return &IterInfo{Kind: IterList, Elem: iter.typ.(*types.Named).Args[0], Borrowed: true}
	}
	// A map yields its (key, value) pairs, a set its members, both
	// borrowed, in no particular order.
	if n, ok := iter.typ.(*types.Named); ok && c.mapType != nil && n.Origin() == c.mapType && len(n.Args) == 2 {
		return &IterInfo{Kind: IterMap, Elem: &types.Tuple{Elems: []types.Type{n.Args[0], n.Args[1]}}, Borrowed: true}
	}
	if n, ok := iter.typ.(*types.Named); ok && n.Obj.Name() == "Set" && n.Obj.Pkg != nil && n.Obj.Pkg.Name == "prelude" && len(n.Args) == 1 {
		return &IterInfo{Kind: IterSet, Elem: n.Args[0], Borrowed: true}
	}
	// The Iterator protocol: a next(mut) -> Option[Item] method.
	if m := c.lookupMethod(iter.typ, "next"); m != nil {
		sig := m.sig
		if sig.Recv != nil && sig.Recv.Mode != ast.Mut {
			c.errorf(pos, "%s has a next() method but it does not take its receiver by mut", iter.typ)
			return nil
		}
		if rn, ok := sig.Result.(*types.Named); ok && rn.Origin() == c.optionType && len(sig.Params) == 0 {
			// Through a handle, next() changes the object behind it: the
			// handle must be ref mut, as for c.next() itself (lookupMethod
			// reaches through one handle only).
			if m.derefs > 0 {
				r, isRef := iter.typ.(*types.Ref)
				if !isRef || !r.Mut {
					elem := iter.typ
					if isRef {
						elem = r.Elem
					}
					c.errorf(pos, "cannot iterate %s: next() takes the object by mut, and ref %s makes it immutable; use shared", iter.typ, elem)
					return nil
				}
			}
			// Through a ref mut handle the object changes, not the
			// variable, as for c.next() itself.
			if iter.v != nil && !iter.mutable && m.derefs == 0 {
				c.fixf(pos, c.mutFix(iter.v), "cannot iterate %s: next() takes its receiver by mut and %s is immutable; declare it with let mut", iter.v.Name(), iter.v.Name())
			}
			return &IterInfo{Kind: IterNext, Elem: rn.Args[0], Borrowed: sig.ResultBorrow, NextSig: sig, NextFn: m.fn, Derefs: m.derefs}
		}
	}
	subject := "this"
	if iter.v != nil {
		subject = iter.v.Name()
	}
	if msg := c.handleDeep(iter.typ, "next", subject, "iterate c"); msg != "" {
		c.errorf(pos, "cannot iterate: %s", msg)
		return nil
	}
	c.errorf(pos, "cannot iterate a value of type %s; it needs a next(mut) -> Option[T] method", iter.typ)
	return nil
}

func (c *Checker) whileStmt(s *ast.WhileStmt) {
	loop := c.enterLoop(s.Label)
	c.pushScope()
	var consumed *types.Var
	if s.Let != nil {
		c.openXl(s.Cond)
		subj := c.subjectExpr(s.Cond, s.Own, "while let")
		c.closeXl()
		if subj.mode != invalid {
			st := subj.typ
			borrow := subj.borrowed || subj.v != nil
			if s.Own {
				c.consume(subj, "use while let own")
				borrow = false
				if _, moved := c.fn.moved[subj.v]; subj.v != nil && moved {
					consumed = subj.v
				}
			}
			mut := s.Mut && c.mutSubject(s.Cond, subj, st, "while let ... = mut")
			if mut {
				borrow = false
			} else if inner, ok := arenaEnum(st); ok {
				st, borrow = inner, true
				c.info.MatchArena[s.Cond] = true
			} else if inner, ok := c.enumBehindHandle(st); ok && c.copyBehindHandle(s.Cond, st, inner, "to be matched by the while let") {
				st, borrow = inner, false
				subj = c.behindHandle(subj)
				c.info.MatchDeref[s.Cond] = true
			} else if inner, ok := c.enumBehindHandle(st); ok {
				c.holdSubject(s.Cond, subj, isMutHandle(st), "this while let")
				st, borrow = inner, true
				subj = c.behindHandle(subj)
				c.info.MatchDeref[s.Cond] = true
			} else if borrow && !types.IsTrivial(st) && c.copyThroughHandle(s.Cond, subj, st, "to be matched by the while let") {
				borrow = false // read through a shared T: each round binds from a copy
			} else if borrow && !types.IsTrivial(st) {
				c.holdSubject(s.Cond, subj, false, "this while let")
			}
			c.patMut, c.patPart = mut, c.partID(s.Cond)
			c.subjectPattern(s.Let, st, borrow, subj)
			c.patMut = false
			if c.irrefutable(s.Let, st) {
				c.errorf(s.Let.Pos(), "this pattern always matches; the loop would never end")
			}
		} else {
			c.declarePatternInvalid(s.Let)
		}
	} else {
		cond := c.valueExpr(s.Cond, types.Typ[types.Bool], "while condition")
		if cond.mode == value && !isBool(cond.typ) {
			if !c.secretBranch(cond, "while") {
				if types.IsMask(cond.typ) {
					c.errorf(cond.pos, "%s", maskCondition(cond.typ))
				} else {
					c.errorf(cond.pos, "while condition must be bool, not %s", cond.typ)
				}
			}
		}
	}
	c.block(s.Body, c.fn.scope)
	c.popScope()
	loop.own = consumed
	c.exitLoop(loop, true)
	if consumed != nil {
		// The loop ends on the subject that did not match, already consumed.
		c.fn.moved[consumed] = s.Cond.Pos()
		if consumed.IsParam {
			c.info.MovedParams[consumed] = true
		}
	}
}

func (c *Checker) loopStmt(s *ast.LoopStmt) {
	loop := c.enterLoop(s.Label)
	c.block(s.Body, c.fn.scope)
	c.exitLoop(loop, false)
	// A loop with no break never falls through.
	if !hasBreak(s.Body, s.Label) {
		c.fn.terminated = true
	}
}

// hasBreak reports whether a loop body breaks out of the loop labelled
// label (or the innermost loop when label is empty).
func hasBreak(b *ast.Block, label string) bool {
	found := false
	var walk func(s ast.Stmt, depth int)
	walk = func(s ast.Stmt, depth int) {
		switch s := s.(type) {
		case *ast.BreakStmt:
			if (s.Label == "" && depth == 0) || (s.Label != "" && s.Label == label) {
				found = true
			}
		case *ast.Block:
			for _, x := range s.Stmts {
				walk(x, depth)
			}
		case *ast.IfStmt:
			walk(s.Then, depth)
			if s.Else != nil {
				walk(s.Else, depth)
			}
		case *ast.ForStmt:
			walk(s.Body, depth+1)
		case *ast.WhileStmt:
			walk(s.Body, depth+1)
		case *ast.LoopStmt:
			walk(s.Body, depth+1)
		case *ast.WithStmt:
			walk(s.Body, depth)
		case *ast.UnsafeStmt:
			walk(s.Body, depth)
		case *ast.SelectStmt:
			for _, cs := range s.Cases {
				for _, x := range cs.Body {
					walk(x, depth)
				}
			}
		case *ast.ExprStmt:
			if hasBreakExpr(s.X, depth, label) {
				found = true
			}
		case *ast.LetStmt:
			if s.Value != nil && hasBreakExpr(s.Value, depth, label) {
				found = true
			}
		}
	}
	for _, s := range b.Stmts {
		walk(s, 0)
	}
	return found
}

func hasBreakExpr(e ast.Expr, depth int, label string) bool {
	switch e := e.(type) {
	case *ast.OrExpr:
		if ce, ok := e.Fallback.(*ast.ControlExpr); ok && ce.Kind == token.BREAK {
			return (ce.Label == "" && depth == 0) || (ce.Label != "" && ce.Label == label)
		}
		return hasBreakExpr(e.X, depth, label)
	case *ast.MatchExpr:
		for _, arm := range e.Arms {
			switch b := arm.Body.(type) {
			case *ast.BlockExpr:
				if hasBreak(b.Block, label) {
					return true
				}
			case *ast.ControlExpr:
				// An arm that is a bare break: `None => break`.
				if b.Kind == token.BREAK && ((b.Label == "" && depth == 0) || (b.Label != "" && b.Label == label)) {
					return true
				}
			default:
				if hasBreakExpr(b, depth, label) {
					return true
				}
			}
		}
	case *ast.IfExpr:
		return hasBreak(e.If.Then, label) || (e.If.Else != nil && hasBreak(&ast.Block{Stmts: []ast.Stmt{e.If.Else}}, label))
	}
	return false
}

// ---------------------------------------------------------------------------
// defer, spawn, with, select

func (c *Checker) deferStmt(s *ast.ExitStmt) {
	// A deferred statement runs at block exit, so its moves happen then.
	saved := c.snapshot()
	c.fn.inDefer++
	c.stmt(s.Stmt)
	c.fn.inDefer--
	for v, p := range c.fn.moved {
		if _, was := saved.moved[v]; !was {
			c.fn.deferMoved[v] = p
		}
	}
	c.restore(saved)
}

// isRegionType reports whether with may bind a value of type t: a task
// scope, whose tasks end at the brace, or an arena, whose values do.
func isRegionType(t types.Type) bool {
	if _, ok := isTaskType(t, "Scope"); ok {
		return true
	}
	n, ok := t.(*types.Named)
	return ok && n.Obj != nil && n.Obj.Pkg != nil && n.Obj.Pkg.Path == "arena" && n.Obj.Name() == "Arena"
}

func (c *Checker) withStmt(s *ast.WithStmt) {
	c.pushScope()
	var bound []*types.Var
	for _, b := range s.Bindings {
		c.escaping = true
		op := c.valueExpr(b.Value, nil, "with")
		if op.mode == invalid {
			v := types.NewVar(b.Name, b.At, types.Typ[types.Invalid])
			c.fn.scope.Insert(b.Name, v)
			continue
		}
		t := c.assignTo(op, nil, "with", op.pos)
		if !isRegionType(t) && t != types.Typ[types.Invalid] {
			c.errorf(b.At, "with binds a task scope or an arena, a region nothing may leave; %s is a %s: bind it with let %s = ..., and it is dropped when the block ends (SPEC §2.8)", b.Name, t, b.Name)
		}
		if op.borrowed {
			c.errorf(b.At, "with needs an owned value to release at block exit; %s is a borrow", b.Name)
		}
		c.consume(op, "bind to "+b.Name)
		v := types.NewVar(b.Name, b.At, t)
		v.Mutable = true
		v.Depth = c.fn.depth
		c.declare(c.fn.scope, b.Name, v, b.At)
		c.fn.varLoop[v] = c.fn.loopDepth
		c.info.Defs[b] = v
		c.scopeBind(v, b.At)
		bound = append(bound, v)
	}
	c.block(s.Body, c.fn.scope)
	for _, v := range bound {
		c.scopeEnd(v, s.Body.End)
	}
	c.popScope()
}

func (c *Checker) selectStmt(s *ast.SelectStmt) {
	saved := c.snapshot()
	var branches []map[*types.Var]token.Pos
	var terms []bool
	for _, cs := range s.Cases {
		c.restore(saved)
		c.pushScope()
		switch {
		case cs.Default:
		case cs.Send != nil:
			c.sendStmt(cs.Send)
		default:
			ch := c.valueExpr(cs.Recv, nil, "select receive")
			if ch.mode != invalid {
				ct, ok := types.Underlying(ch.typ).(*types.Chan)
				if !ok {
					c.errorf(cs.At, "cannot receive from %s", ch.typ)
				} else if cs.Bind != nil {
					// As with <-ch, the binding is absent when the channel
					// is closed.
					c.pattern(cs.Bind, c.optionType.Instantiate([]types.Type{ct.Elem}), false, nil)
				}
			}
		}
		c.stmts(cs.Body)
		c.popScope()
		branches = append(branches, c.fn.moved)
		terms = append(terms, c.fn.terminated)
	}
	c.restore(saved)
	all := len(s.Cases) > 0
	for i, m := range branches {
		if !terms[i] {
			all = false
			for v, p := range m {
				c.fn.moved[v] = p
			}
		}
	}
	c.fn.terminated = all
}

// ---------------------------------------------------------------------------
// Termination

// armTerminates reports whether a match arm's body never falls through:
// a terminating block, a control expression, or a panic.
func (c *Checker) armTerminates(body ast.Expr) bool {
	switch b := body.(type) {
	case *ast.BlockExpr:
		return c.terminates(b.Block)
	case *ast.ControlExpr:
		return true
	}
	return c.neverExpr(body)
}

// neverExpr reports whether an expression that was checked has the type
// never: a panic, or a call of any function declared to return never,
// such as os.exit. The type is what says it, not the callee's name.
func (c *Checker) neverExpr(e ast.Expr) bool {
	if call, ok := e.(*ast.CallExpr); ok {
		if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "panic" {
			return true
		}
	}
	t, ok := c.info.Types[e]
	return ok && isNever(t)
}

// terminates reports whether control cannot fall out of the block.
func (c *Checker) terminates(b *ast.Block) bool {
	if len(b.Stmts) == 0 {
		return false
	}
	return c.stmtTerminates(b.Stmts[len(b.Stmts)-1])
}

func (c *Checker) stmtTerminates(s ast.Stmt) bool {
	switch s := s.(type) {
	case *ast.ReturnStmt, *ast.BreakStmt, *ast.ContinueStmt:
		return true
	case *ast.Block:
		return c.terminates(s)
	case *ast.IfStmt:
		if s.Else == nil {
			return false
		}
		return c.terminates(s.Then) && c.stmtTerminates(s.Else)
	case *ast.LoopStmt:
		return !hasBreak(s.Body, s.Label)
	case *ast.UnsafeStmt:
		return c.terminates(s.Body)
	case *ast.AsmStmt:
		return asmNoReturn(s)
	case *ast.SelectStmt:
		// A select runs exactly one of its cases.
		for _, cs := range s.Cases {
			if len(cs.Body) == 0 || !c.stmtTerminates(cs.Body[len(cs.Body)-1]) {
				return false
			}
		}
		return len(s.Cases) > 0
	case *ast.WithStmt:
		return c.terminates(s.Body)
	case *ast.ExprStmt:
		if x, ok := s.X.(*ast.MatchExpr); ok {
			for _, arm := range x.Arms {
				if !c.armTerminates(arm.Body) {
					return false
				}
			}
			return len(x.Arms) > 0
		}
		return c.neverExpr(s.X)
	}
	return false
}

// reportOpen reports a variant constructor that left a type parameter of
// its enum open where nothing in the statement settles it, since no
// later statement will (SPEC: no inference across statements): let x =
// Err("e") says the E of Result but not its T. fix says how to give the
// value a type, %s standing for it. It returns the value's type with
// what is open made invalid, so that what is bound from the value, the
// v of a while let Some(v), is not reported again where it is used.
func (c *Checker) reportOpen(pos token.Pos, op *operand, fix string) types.Type {
	n := op.typ.(*types.Named)
	ctor := op.variant.Name
	if len(op.variant.Fields) > 0 {
		ctor += "(...)"
	}
	c.errorf(pos, "cannot infer the %s of %s here; %s", openParams(n), ctor, fmt.Sprintf(fix, n))
	args := make([]types.Type, len(n.Args))
	for i, a := range n.Args {
		args[i] = a
		if isOpenArg(n, i) {
			args[i] = types.Typ[types.Invalid]
		}
	}
	return n.Origin().Instantiate(args)
}

// bindOpenFix is reportOpen's fix for a value that is not bound to a
// variable: a match, if let or while let subject, or a discard.
const bindOpenFix = "bind it to a variable with a type first, let x: %s = ..."

// throughRefsOf reports whether every place of srcs is under parameter
// from, reached through ref handles only, none of them a ref mut.
func throughRefsOf(srcs []borrowPlace, from string) bool {
	if len(srcs) == 0 {
		return false
	}
	for _, p := range srcs {
		r := borrowRoot(p.root)
		if r == nil || !r.IsParam || r.Name() != from || p.mutHop || p.deep {
			return false
		}
	}
	return true
}

// handleDeep says what is true of name on t, a handle to a handle, when
// the value at the end of the handles has a field or method name, and
// what to write instead (#1388): a field or method is reached through
// one handle. subject is the expression's text, use what to write with
// the inner handle c. It is "" when t is not a handle to a handle or
// that value has no such name.
func (c *Checker) handleDeep(t types.Type, name, subject, use string) string {
	outer, ok := t.(*types.Ref)
	if !ok {
		return ""
	}
	last, ok := outer.Elem.(*types.Ref)
	if !ok {
		return ""
	}
	// The handle to the value itself, the last of the chain.
	for {
		r, isRef := last.Elem.(*types.Ref)
		if !isRef {
			break
		}
		last = r
	}
	end := last.Elem
	has := c.lookupMethod(end, name) != nil
	if st, isStruct := types.Underlying(end).(*types.Struct); isStruct && !has {
		for _, f := range st.Fields {
			if f.Name == name {
				has = true
				break
			}
		}
	}
	if !has {
		return ""
	}
	return fmt.Sprintf("%s is a handle to a handle (%s): %s is on the %s at the end, and a field or method is reached through one handle; keep the handle to the %s in a variable where it is made, `let c = %s{ ... }`, and %s",
		subject, t, name, end, end, last, use)
}

// letsTrivialPlace reports whether a let of op, of type t, may read op
// where it lies rather than copy it (#1775): t is an array, a struct or
// a tuple with nothing to drop and no secret scalar, and op is a place
// under a local or a parameter, reached through no handle and no raw
// pointer. A global is left out: a function this one calls may change
// it where the checker does not see. Whether the let then borrows is
// decided here alone, under copyBorrow's rule, so that both backends
// agree; whether a borrow is a pointer or a copy in the code they
// generate is a matter of size, since the two read the same.
func letsTrivialPlace(t types.Type, op *operand) bool {
	if op == nil || op.borrowed || !op.place || op.v == nil || op.v.Pkg != nil || op.tempRef || op.viaRef || op.rawPtr || op.mixed || op.srcs != nil || len(op.derefs) > 0 {
		return false
	}
	if !types.IsTrivial(t) || types.IsSecret(t) || !types.IsValue(t) {
		return false
	}
	switch types.Underlying(t).(type) {
	case *types.Array, *types.Struct, *types.Tuple:
		return true
	}
	return false
}
