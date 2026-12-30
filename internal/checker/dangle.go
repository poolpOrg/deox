package checker

import (
	"reflect"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// cstring.ptr() and ffi.string_data(s) are the two safe ways std hands
// C a deox buffer, and neither result is tied to its owner: the pointer
// is valid while the cstring or the string lives (#2269). Three shapes
// keep it past that, with no unsafe written, and are refused here, in
// the body of a function and of each closure, by what is written:
//
//   - the owner is a temporary, dropped at the end of its statement
//     (SPEC §2.9, "Evaluation order and temporaries"), and the pointer
//     is kept past the statement: a let's value, an assignment's, a
//     return's or a closure's result;
//   - the owner is a local of the function or the closure, dropped as
//     it returns, and the pointer is returned, as it is or through
//     locals that hold it;
//   - the owner is a local of a block, a loop's body or an if's branch
//     among them, dropped at the block's end, and the pointer is
//     assigned to a variable declared outside the block, or to a field
//     of one: a mut parameter's, the caller's, and a variable a closure
//     changes, its maker's, are such variables.
//
// Each is seen through parentheses, an if's or a match's arms and a
// block's value, an or's value and fallback, a ?'s value, the fields
// of a struct literal, the elements of a tuple, array or collection
// literal, a variant's constructor (Some, Ok, Err, a user enum's), and
// an as, at any depth. A local comes to hold the pointer by any of
// the language's bindings and stores: a let, a let's pattern at any
// depth, a match arm's, an if let's, a while let's or a loop's
// binding, an assignment, and a field or index assignment, which the
// root holds; a part of such a local, t.0, r.d, a[0], holds it where
// its type can. An argument of a
// call is used inside the statement and stops the search: strlen(
// ffi.to_cstring(s).ptr()) is what the pointer is for. A string
// literal is never dropped; a borrowed parameter is the caller's; a
// package-level binding lives as long as the program.
//
// A call whose result can hold a raw pointer gives back what its
// callee's summary says it carries of its operands (#2333, #2345): each
// function's and closure's body is summarized, to a fixed point, by
// which of its parameters, the receiver and a closure's captures among
// them, its result carries, through (a pointer the operand holds) or
// into (the operand's own buffer) (danglingPackage). A pointer passed
// beside a mut argument or receiver is stored there. A call with no
// body to read, through a function value or an interface's method,
// carries every operand where its result can hold a pointer;
// ffi.as_ptr and ffi.as_void carry what they are given. Not followed,
// and named in SPEC §9 (TestDanglingNotSeen holds them): a C
// function's result, a pointer a closure returns into what it captured
// kept past the closure, and one a C function keeps.

// keptLeaves calls leaf on each expression e's value may be, through
// what passes a value on unchanged or as a part of a value.
func (c *Checker) keptLeaves(e ast.Expr, leaf func(ast.Expr)) {
	switch x := unparen(e).(type) {
	case nil:
	case *ast.IfExpr:
		c.ifLeaves(x.If, leaf)
	case *ast.MatchExpr:
		for _, arm := range x.Arms {
			c.keptLeaves(arm.Body, leaf)
		}
	case *ast.BlockExpr:
		c.blockLeaves(x.Block, leaf)
	case *ast.OrExpr:
		// x or y: x's payload, or y. A return or a panic as y gives
		// nothing here; a return is read as a return where it is.
		c.keptLeaves(x.X, leaf)
		if _, control := x.Fallback.(*ast.ControlExpr); !control {
			c.keptLeaves(x.Fallback, leaf)
		}
	case *ast.TryExpr:
		// x?: x's payload.
		c.keptLeaves(x.X, leaf)
	case *ast.StructLit:
		for _, f := range x.Fields {
			c.keptLeaves(f.Value, leaf)
		}
		if x.Fill != nil {
			// T{ for f in fields[T] { f: value } }: each field's value
			// (ast.FillStmt, by TestDanglingBindingKinds).
			walkAST(reflect.ValueOf(x.Fill), func(n any) {
				if fs, ok := n.(*ast.FillStmt); ok {
					c.keptLeaves(fs.Value, leaf)
				}
			})
		}
	case *ast.TupleLit:
		for _, el := range x.Elems {
			c.keptLeaves(el, leaf)
		}
	case *ast.ArrayLit:
		for _, el := range x.Elems {
			c.keptLeaves(el, leaf)
		}
	case *ast.CollectionLit:
		for _, el := range x.Elems {
			c.keptLeaves(el, leaf)
		}
		for _, el := range x.Values {
			c.keptLeaves(el, leaf)
		}
	case *ast.CallExpr:
		if x.As && !x.Downcast && len(x.Args) == 1 {
			c.keptLeaves(x.Args[0].Value, leaf)
			return
		}
		if c.constructs(x) {
			// A variant holds its payload as a literal holds its fields.
			for _, a := range x.Args {
				c.keptLeaves(a.Value, leaf)
			}
			return
		}
		leaf(x)
	default:
		leaf(x)
	}
}

// constructs says whether call makes a variant of an enum, Some(x) and
// Ok(x) among them.
func (c *Checker) constructs(call *ast.CallExpr) bool {
	if ci := c.info.Calls[call]; ci != nil && ci.Variant != nil {
		return true
	}
	return c.info.Variants[call] != nil || c.info.Variants[call.Fun] != nil
}

func (c *Checker) ifLeaves(s *ast.IfStmt, leaf func(ast.Expr)) {
	c.blockLeaves(s.Then, leaf)
	switch el := s.Else.(type) {
	case *ast.Block:
		c.blockLeaves(el, leaf)
	case *ast.IfStmt:
		c.ifLeaves(el, leaf)
	}
}

// blockLeaves: a block's value is its last statement's, when that is
// an expression.
func (c *Checker) blockLeaves(b *ast.Block, leaf func(ast.Expr)) {
	if b == nil || len(b.Stmts) == 0 {
		return
	}
	if es, ok := b.Stmts[len(b.Stmts)-1].(*ast.ExprStmt); ok {
		c.keptLeaves(es.X, leaf)
	}
}

// bufferPointer says whether e is a call of cstring.ptr() or of
// ffi.string_data, and gives the owner of the buffer it points into.
func (c *Checker) bufferPointer(e ast.Expr) (owner ast.Expr, ptr bool) {
	call, ok := unparen(e).(*ast.CallExpr)
	if !ok || call.As {
		return nil, false
	}
	ci := c.info.Calls[call]
	if ci == nil || ci.Fn == nil || !ci.Fn.Builtin || ci.Fn.Pkg == nil || ci.Fn.Pkg.Path != "ffi" {
		return nil, false
	}
	switch {
	case ci.Fn.Name() == "ptr" && ci.Fn.Recv != nil && ci.Recv != nil:
		return ci.Recv, true
	case ci.Fn.Name() == "string_data" && ci.Fn.Recv == nil && len(ci.Args) == 1:
		return ci.Args[0], false
	}
	return nil, false
}

// temporary says whether e makes a value that is dropped at the end of
// its statement: a call's result, an interpolated string, an operator's
// result, or one an if, a match or a block gives. A call that gives a
// view gives what another value holds.
func (c *Checker) temporary(e ast.Expr) bool {
	switch x := unparen(e).(type) {
	case *ast.CallExpr:
		return !isView(c.info.Types[x])
	case *ast.FString, *ast.BinaryExpr, *ast.IfExpr, *ast.MatchExpr, *ast.BlockExpr:
		return true
	}
	return false
}

// placeRoot is the variable an assignment's target is a part of: x in
// x, x.f, x[i] and their compositions.
func placeRoot(e ast.Expr) *ast.Ident {
	for {
		switch x := unparen(e).(type) {
		case *ast.Ident:
			return x
		case *ast.SelectorExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.UnaryExpr:
			// &x, a mut argument as written.
			if x.Op != token.AND {
				return nil
			}
			e = x.X
		default:
			return nil
		}
	}
}

// followsCall says whether a call's result is taken to point where its
// arguments and receiver do (#2333): all but a C function's, whose
// result is C's (SPEC §9), and ffi.c_strdup's, a copy C owns.
func followsCall(ci *CallInfo) bool {
	if ci == nil {
		return false
	}
	if ci.Fn != nil && ci.Fn.Extern != "" || ci.Sig != nil && ci.Sig.Extern != "" {
		return false
	}
	if ci.Fn != nil && ci.Fn.Pkg != nil && ci.Fn.Pkg.Path == "ffi" && ci.Fn.Name() == "c_strdup" {
		// c_strdup's copy is C's.
		return false
	}
	return true
}

// pointerResult says whether a call's result, at this call, can hold a
// raw pointer: the pointer itself, an Option or a Result of one, a
// struct with one, a type parameter an instance makes one. What it
// carries of the operands is then the callee's summary, which for a
// C object's handle (pkey's Key, tls's Conn) is nothing: its pointer
// comes from C.
func (c *Checker) pointerResult(call *ast.CallExpr, ci *CallInfo, generic bool) bool {
	return holdsPointer(c.info.Types[call], map[types.Type]bool{}, generic)
}

// callOperands are a call's arguments and its receiver.
func callOperands(ci *CallInfo) []ast.Expr {
	ops := append([]ast.Expr(nil), ci.Args...)
	if ci.Recv != nil {
		ops = append(ops, ci.Recv)
	}
	return ops
}

// literal says whether e is a literal that makes a value.
func literal(e ast.Expr) bool {
	switch unparen(e).(type) {
	case *ast.StructLit, *ast.TupleLit, *ast.ArrayLit, *ast.CollectionLit:
		return true
	}
	return false
}

// mayHoldPointer says whether a value of type t can hold a raw
// pointer: one, or an aggregate, a variant or an instance one of whose
// parts can. A part taken out of a value that holds a pointer into a
// local is followed only when it can, so that the int beside it is not.
func mayHoldPointer(t types.Type, seen map[types.Type]bool) bool {
	return holdsPointer(t, seen, false)
}

// holdsPointer is mayHoldPointer with a type parameter taken to be a
// pointer when generic: a summary reads a generic body for every
// instance, and an instance may make its T one (Box[T].get() -> T).
func holdsPointer(t types.Type, seen map[types.Type]bool, generic bool) bool {
	if t == nil || seen[t] {
		return false
	}
	seen[t] = true
	switch x := t.(type) {
	case *types.Ptr:
		// An arena's borrow T is a view of the arena (docs/arenas.md).
		return !x.Arena
	case *types.TypeParam:
		return generic
	case *types.Tuple:
		for _, el := range x.Elems {
			if holdsPointer(el, seen, generic) {
				return true
			}
		}
	case *types.Array:
		return holdsPointer(x.Elem, seen, generic)
	case *types.Slice:
		return holdsPointer(x.Elem, seen, generic)
	case *types.Struct:
		for _, f := range x.Fields {
			if holdsPointer(f.Type, seen, generic) {
				return true
			}
		}
	case *types.Enum:
		for _, v := range x.Variants {
			for _, f := range v.Fields {
				if holdsPointer(f.Type, seen, generic) {
					return true
				}
			}
		}
	case *types.Named:
		for _, a := range x.Args {
			if holdsPointer(a, seen, generic) {
				return true
			}
		}
		return holdsPointer(types.Underlying(x), seen, generic)
	}
	return false
}

// patternBinds are the variables a pattern binds.
func (c *Checker) patternBinds(p ast.Pattern) []*types.Var {
	var out []*types.Var
	walkAST(reflect.ValueOf(p), func(n any) {
		if bp, ok := n.(*ast.BindPat); ok {
			if v := c.info.Defs[bp]; v != nil {
				out = append(out, v)
			}
		}
	})
	return out
}

// blockSpan is where a block lies in its file, by offset.
type blockSpan struct{ from, to int }

// ptrSummary is what a function's or a closure's raw-pointer result can
// carry of its operands, by their position in its signature, -1 for
// the receiver: id[T](x: T) -> T carries 0, H.p() carries -1, a
// wrapper whose pointer comes from C carries nothing (#2333).
type ptrSummary map[int]carry

// carry is how a result carries an operand: through it, the pointer the
// operand holds (id(x) of a pointer, a struct that holds one), or into
// it, a pointer into the operand's own buffer (c.ptr() of a cstring
// parameter, h.c.ptr()). Only into makes the operand the owner, so that
// a temporary or a local passed there dangles; through follows what the
// operand holds (#2345: pkey's private_from_key(k) carries k's C
// pointer through, and is no pointer into the temporary Key).
type carry uint8

const (
	carryThrough carry = 1 << iota
	carryInto
)

// selfKey is where a summary says its result points into itself: the
// owner returned whole beside its pointer, Named{ c: c, p: c.ptr() } or
// (c, c.ptr()) (gpu's ok_ownerpair on #2345). A caller's local that
// holds such a result is the pointer's owner.
const selfKey = -2

// runsAtDrop says whether dropping a value of type t runs code that may
// read what it holds: a type with a drop of its own, a task's group or
// scope, whose drop waits for its tasks (gpu's g_task on #2345), or a
// struct or tuple holding one.
func runsAtDrop(t types.Type, seen map[types.Type]bool) bool {
	if t == nil || seen[t] {
		return false
	}
	seen[t] = true
	if n, ok := t.(*types.Named); ok {
		if hasDestructor(n) {
			return true
		}
		if n.Obj != nil && n.Obj.Pkg != nil && n.Obj.Pkg.Path == "task" && (n.Obj.Name() == "Group" || n.Obj.Name() == "Scope") {
			return true
		}
	}
	switch x := types.Underlying(t).(type) {
	case *types.Struct:
		for _, f := range x.Fields {
			if runsAtDrop(f.Type, seen) {
				return true
			}
		}
	case *types.Tuple:
		for _, el := range x.Elems {
			if runsAtDrop(el, seen) {
				return true
			}
		}
	}
	return false
}

// captureKey is where a closure's summary keys its captured variables:
// captureKey-i for the i-th of ClosureInfo.Captures (rename's
// n_capture on #2345).
const captureKey = -1000

// summaryRun gathers one body's summary: its parameters by variable,
// and what its returns were found to carry.
type summaryRun struct {
	params map[*types.Var]int
	out    ptrSummary
}

// summarized says whether fn's declared result can hold a raw pointer,
// so that its body is summarized.
func summarized(fn *types.Func) bool {
	if fn == nil || fn.Sig == nil {
		return false
	}
	return holdsPointer(fn.Sig.Result, map[types.Type]bool{}, true)
}

// danglingPackage summarizes the package's functions, then refuses the
// shapes in every body and initializer, once each is settled (Pass 5).
// The summaries grow from "carries nothing" to a fixed point, so
// recursion and mutual recursion settle as effects do; a generic
// function is summarized once, from its own body. They are kept on the
// declaration (Checker.ptrCarry) for the run, so a package that imports
// this one reads them; each check computes them again from the bodies,
// so a change to a body changes its callers' verdicts at the next check.
func (c *Checker) danglingPackage(p *pkg) {
	if c.ptrCarry == nil {
		c.ptrCarry = map[ast.Node]ptrSummary{}
	}
	for changed := true; changed; {
		changed = false
		c.litCarry = map[*ast.FuncLit]ptrSummary{}
		for _, fd := range p.funcs {
			d := fd.decl
			if d == nil || d.Body == nil || !summarized(fd.obj) {
				continue
			}
			c.file = fd.file
			got := c.declSummary(d)
			have := c.ptrCarry[d]
			for i, k := range got {
				if have[i]|k != have[i] {
					if have == nil {
						have = ptrSummary{}
						c.ptrCarry[d] = have
					}
					have[i] |= k
					changed = true
				}
			}
		}
	}
	c.litCarry = map[*ast.FuncLit]ptrSummary{}
	for _, fd := range p.funcs {
		if fd.decl != nil && fd.decl.Body != nil {
			c.file = fd.file
			c.danglingPointers(fd.decl)
		}
	}
	for _, vd := range p.values {
		if vd.decl != nil && vd.decl.Value != nil {
			c.file = vd.file
			c.danglingInit(vd.decl.Value)
		}
	}
}

// declSummary is what d's returns carry of its parameters and receiver.
func (c *Checker) declSummary(d *ast.FuncDecl) ptrSummary {
	run := &summaryRun{params: map[*types.Var]int{}, out: ptrSummary{}}
	if d.Receiver != nil {
		if v := c.info.Defs[d.Receiver]; v != nil {
			run.params[v] = -1
		}
	}
	for i, prm := range d.Params {
		if v := c.info.Defs[prm]; v != nil {
			run.params[v] = i
		}
	}
	c.danglingAt(d.Body, nil, "function", run)
	return run.out
}

// litSummary is a closure's, from its body where it is written: a call
// of a local closure follows it (the leader's condition 3 on #2333).
func (c *Checker) litSummary(lit *ast.FuncLit) ptrSummary {
	if s, ok := c.litCarry[lit]; ok {
		return s
	}
	c.litCarry[lit] = ptrSummary{} // a closure that reaches itself carries what it has found
	run := &summaryRun{params: map[*types.Var]int{}, out: ptrSummary{}}
	for i, prm := range lit.Params {
		if v := c.info.Defs[prm]; v != nil {
			run.params[v] = i
		}
	}
	if ci := c.info.Closures[lit]; ci != nil {
		for i, v := range ci.Captures {
			run.params[v] = captureKey - i
		}
	}
	c.danglingAt(lit.Body, lit.Expr, "closure", run)
	c.litCarry[lit] = run.out
	return run.out
}

// callSummary is the summary of what a call reaches: a declared
// function with a body, or a closure written here, from its body; ffi's
// as_ptr and as_void, which give back what they are given; and a call
// with no body to read, through a function value or an interface's
// method: it carries every argument and the receiver, both ways, when
// its result can hold a raw pointer, as a named call's is followed (the
// leader's ruling on #2345, ungated by rename's v_fnopt, v_fnstruct
// and v_ifacestruct, with no new site in the tree; a higher-order
// apply(g, p) then carries p by its own summary). A C function's result
// is C's. A builtin's is not followed: taken as carrying every operand,
// gpu.dx's pipes.insert(h, p.copy()) read p.copy() as pointing into p.
func (c *Checker) callSummary(call *ast.CallExpr, ci *CallInfo, closureOf map[*types.Var]*ast.FuncLit) (ptrSummary, bool) {
	every := func() (ptrSummary, bool) {
		// A function value's or a method's call alone: a builtin's
		// (gpu.dx's p.copy()), a conversion's or a variant's has none.
		if ci.Kind != CallValue && ci.Kind != CallMethod || ci.Sig != nil && ci.Sig.Extern != "" {
			return nil, false
		}
		s := ptrSummary{-1: carryThrough | carryInto}
		for i := range ci.Args {
			s[i] = carryThrough | carryInto
		}
		return s, true
	}
	if ci.Fn != nil {
		if ci.Fn.Builtin && ci.Fn.Pkg != nil && ci.Fn.Pkg.Path == "ffi" && (ci.Fn.Name() == "as_ptr" || ci.Fn.Name() == "as_void") {
			return ptrSummary{0: carryThrough}, true
		}
		if ci.Fn.Recv != nil {
			if _, iface := ci.Fn.Recv.Underlying().(*types.Interface); iface {
				return every()
			}
		}
		if builtinRecv(ci) {
			return ptrSummary{-1: carryThrough}, true
		}
		if ci.Fn.Decl == nil || ci.Fn.Decl.Body == nil {
			return nil, false
		}
		return c.ptrCarry[ci.Fn.Decl], true
	}
	if builtinRecv(ci) {
		return ptrSummary{-1: carryThrough}, true
	}
	switch f := unparen(call.Fun).(type) {
	case *ast.FuncLit:
		return c.litSummary(f), true
	case *ast.Ident:
		if v, ok := c.info.Uses[f].(*types.Var); ok && closureOf[v] != nil {
			return c.litSummary(closureOf[v]), true
		}
	}
	return every()
}

// builtinRecv says whether a call is a method with no body of its own
// that is no interface's: a builtin's, a list's or a map's, first, get
// or copy. Its result carries what its receiver holds, through only
// (rename's w_first, w_mapget and w_copy on #2345): it does not point
// into the receiver, so gpu.dx's pipes.insert(h, p.copy()) gives back
// what p holds, which is nothing tracked.
func builtinRecv(ci *CallInfo) bool {
	if ci.Recv == nil || ci.Kind == CallValue || ci.Dynamic || ci.Sig != nil && ci.Sig.Extern != "" {
		return false
	}
	if ci.Fn == nil {
		return ci.Builtin != ""
	}
	if ci.Fn.Recv != nil {
		if _, iface := ci.Fn.Recv.Underlying().(*types.Interface); iface {
			return false
		}
	}
	return ci.Fn.Decl == nil || ci.Fn.Decl.Body == nil
}

// calledLit is the closure a call reaches when it is written here: a
// literal called at once, or a local bound to one.
func (c *Checker) calledLit(call *ast.CallExpr, closureOf map[*types.Var]*ast.FuncLit) *ast.FuncLit {
	switch f := unparen(call.Fun).(type) {
	case *ast.FuncLit:
		return f
	case *ast.Ident:
		if v, ok := c.info.Uses[f].(*types.Var); ok {
			return closureOf[v]
		}
	}
	return nil
}

// carried is an operand a summary says the result carries, and how.
type carried struct {
	e ast.Expr
	k carry
}

// carriedOperands are the operands a summary says the result carries,
// in order: the receiver first, then the arguments.
func carriedOperands(ci *CallInfo, sum ptrSummary) []carried {
	var out []carried
	if sum[-1] != 0 && ci.Recv != nil {
		out = append(out, carried{ci.Recv, sum[-1]})
	}
	for i, a := range ci.Args {
		if sum[i] != 0 {
			out = append(out, carried{a, sum[i]})
		}
	}
	return out
}

// danglingPointers refuses the three shapes in the body of d, a
// function or a method, and in the body of each closure in it, each
// with its own locals.
func (c *Checker) danglingPointers(d *ast.FuncDecl) {
	if d.Body == nil {
		return
	}
	c.danglingAt(d.Body, nil, "function", nil)
}

// danglingInit refuses them in a package-level initializer, which is
// kept for the program's life: a temporary's pointer in it dangles once
// the initializer is done (ast.ValueDecl, by TestDanglingBindingKinds),
// and each closure in it is a body of its own.
func (c *Checker) danglingInit(value ast.Expr) {
	if value != nil {
		c.danglingAt(nil, value, "initializer", nil)
	}
}

// danglingAt checks a body, or an initializer's value, and the closures
// in it; whose is what its own locals are of, "function" or
// "initializer"; with sum, it summarizes the body alone and reports
// nothing.
func (c *Checker) danglingAt(body *ast.Block, value ast.Expr, whose string, sum *summaryRun) {
	var root any = body
	if body == nil {
		root = value
	}
	var lits []*ast.FuncLit
	var blocks []blockSpan
	walkAST(reflect.ValueOf(root), func(n any) {
		switch x := n.(type) {
		case *ast.FuncLit:
			lits = append(lits, x)
		case *ast.Block:
			blocks = append(blocks, blockSpan{x.At.Offset, x.End.Offset})
		}
	})
	// blockOf is the innermost block a declaration is in.
	blockOf := func(off int) blockSpan {
		best := blockSpan{-1, 1 << 62}
		for _, b := range blocks {
			if off >= b.from && off <= b.to && b.to-b.from < best.to-best.from {
				best = b
			}
		}
		return best
	}
	shown := map[ast.Expr]bool{}
	c.danglingIn(body, value, whose, lits, blockOf, shown, sum)
	if sum != nil {
		return
	}
	for _, lit := range lits {
		var inner []*ast.FuncLit
		for _, l := range lits {
			if l != lit && l.At.Offset >= lit.At.Offset && litEnd(l) <= litEnd(lit) {
				inner = append(inner, l)
			}
		}
		c.danglingIn(lit.Body, lit.Expr, "closure", inner, blockOf, shown, nil)
	}
}

// danglingIn checks one body, a block or a closure's => expression,
// leaving out what is in the closures inner holds, which are checked
// as bodies of their own.
func (c *Checker) danglingIn(body *ast.Block, result ast.Expr, whose string, inner []*ast.FuncLit, blockOf func(int) blockSpan, shown map[ast.Expr]bool, sum *summaryRun) {
	// report says a refusal; a summary's run reports nothing.
	report := func(pos token.Pos, format string, args ...any) {
		if sum == nil {
			c.chapterf(chapterLayout, pos, format, args...)
		}
	}
	inLit := func(off int) bool {
		for _, l := range inner {
			if off >= l.At.Offset && off <= litEnd(l) {
				return true
			}
		}
		return false
	}
	// The body's own locals, which it drops as it returns or as their
	// block ends, and the locals that hold a pointer into one of them:
	// its owner, and whether a cstring's ptr() gave it.
	type held struct {
		owner *types.Var
		ptr   bool
		call  bool // the pointer comes back from a call (#2333)
		self  bool // a summary's parameter, which holds pointers of its own
	}
	own := map[*types.Var]bool{}
	holds := map[*types.Var]held{}
	// partOf are the bindings that are a part of a local of the body:
	// a match arm's, an if let's, a for loop's or a pattern's over it
	// (gpu's g_enumbind, g_forret and their kin on #2345). ptr() of such
	// a binding points into the local.
	partOf := map[*types.Var]*types.Var{}
	// selfOwner stands for "the value this call gives back", a result
	// whose summary says it points into itself, until a let names it.
	selfOwner := types.NewVar("", token.Pos{}, nil)
	// A summary's parameters are owners, and each holds itself: what a
	// return carries of them is what the body gives back.
	if sum != nil {
		for v := range sum.params {
			own[v] = true
			// A string or a cstring parameter is an owner, which its
			// ptr() points into; it is no pointer of its own to carry.
			if holdsPointer(v.Type, map[types.Type]bool{}, true) {
				holds[v] = held{owner: v, self: true}
			}
		}
	}
	// closureOf are the closures this body binds with a let.
	closureOf := map[*types.Var]*ast.FuncLit{}
	// ownerOf is the local of the body a leaf points into, if any.
	var ownerOf func(e ast.Expr) (held, bool)
	// throughCall: a call whose result can hold a pointer gives back
	// what its arguments and receiver hold or own (the leader's rule on
	// #2333): a pointer they carry, or one into a local of theirs that
	// owns memory.
	throughCall := func(call *ast.CallExpr) (held, bool) {
		ci := c.info.Calls[call]
		if call.As || !followsCall(ci) || c.constructs(call) || !c.pointerResult(call, ci, sum != nil) {
			return held{}, false
		}
		carry, known := c.callSummary(call, ci, closureOf)
		if !known {
			return held{}, false
		}
		if carry[selfKey] != 0 {
			return held{owner: selfOwner, call: true}, true
		}
		// A closure's captures it gives back: what they hold here.
		if lit := c.calledLit(call, closureOf); lit != nil {
			if cl := c.info.Closures[lit]; cl != nil {
				for i, v := range cl.Captures {
					k := carry[captureKey-i]
					if h, ok := holds[v]; ok && k&carryThrough != 0 {
						h.call = true
						return h, true
					}
					if own[v] && !types.IsTrivial(v.Type) && k&carryInto != 0 {
						return held{owner: v, call: true}, true
					}
				}
			}
		}
		for _, op := range carriedOperands(ci, carry) {
			var found held
			ok := false
			c.keptLeaves(op.e, func(l ast.Expr) {
				if ok {
					return
				}
				// Through: what the operand holds.
				if op.k&carryThrough != 0 {
					if h, k := ownerOf(l); k {
						found, ok = h, true
						return
					}
				}
				// Into: the operand, a local that owns memory, is the
				// owner.
				if op.k&carryInto != 0 {
					if id := placeRoot(l); id != nil {
						if v, _ := c.info.Uses[id].(*types.Var); v != nil && own[v] && !types.IsTrivial(v.Type) {
							found, ok = held{owner: v}, true
						}
					}
				}
			})
			if ok {
				found.call = true
				return found, true
			}
		}
		return held{}, false
	}
	ownerOf = func(e ast.Expr) (held, bool) {
		if lit, ok := unparen(e).(*ast.FuncLit); ok {
			// A closure carries what its captures hold (g_task).
			if cl := c.info.Closures[lit]; cl != nil {
				for _, v := range cl.Captures {
					if h, ok := holds[v]; ok {
						return h, true
					}
				}
			}
			return held{}, false
		}
		switch x := unparen(e).(type) {
		case *ast.Ident, *ast.SelectorExpr, *ast.IndexExpr:
			// A local that holds such a pointer, or a part of one that
			// can hold it: t.0, r.d, a[0].
			id := placeRoot(x)
			if id == nil {
				// A part of a call's result, g(c.ptr()).p: what the
				// call gives back, where the part can hold a pointer.
				base := ast.Expr(x)
				for {
					switch b := unparen(base).(type) {
					case *ast.SelectorExpr:
						base = b.X
						continue
					case *ast.IndexExpr:
						base = b.X
						continue
					}
					break
				}
				call, ok := unparen(base).(*ast.CallExpr)
				if !ok || !holdsPointer(c.info.Types[x], map[types.Type]bool{}, sum != nil) {
					return held{}, false
				}
				return throughCall(call)
			}
			v, _ := c.info.Uses[id].(*types.Var)
			h, ok := holds[v]
			if !ok {
				return held{}, false
			}
			if _, whole := x.(*ast.Ident); !whole && !holdsPointer(c.info.Types[x], map[types.Type]bool{}, sum != nil) {
				return held{}, false
			}
			return h, true
		}
		owner, ptr := c.bufferPointer(e)
		if owner == nil {
			if call, ok := unparen(e).(*ast.CallExpr); ok {
				return throughCall(call)
			}
			return held{}, false
		}
		// c.ptr(), or h.c.ptr() of a cstring a local holds (m_field).
		id := placeRoot(owner)
		if id == nil {
			return held{}, false
		}
		v, ok := c.info.Uses[id].(*types.Var)
		if ok && partOf[v] != nil {
			v = partOf[v]
		}
		if !ok || !own[v] {
			return held{}, false
		}
		return held{owner: v, ptr: ptr}, true
	}
	var kept func(value ast.Expr)
	// tempCall refuses a temporary that a kept call's result may point
	// into: an argument's or the receiver's, a temporary's ptr() among
	// them (g_temp, m_temp).
	var tempCall func(call *ast.CallExpr)
	tempCall = func(call *ast.CallExpr) {
		ci := c.info.Calls[call]
		if call.As || !followsCall(ci) || c.constructs(call) || !c.pointerResult(call, ci, sum != nil) {
			return
		}
		carry, known := c.callSummary(call, ci, closureOf)
		if !known {
			return
		}
		for _, op := range carriedOperands(ci, carry) {
			c.keptLeaves(op.e, func(l ast.Expr) {
				if owner, _ := c.bufferPointer(l); owner != nil {
					kept(l)
					return
				}
				if inner, ok := unparen(l).(*ast.CallExpr); ok {
					tempCall(inner)
				}
				// Only a pointer into the operand makes a temporary
				// operand its owner (m_temp).
				if op.k&carryInto != 0 && (c.temporary(l) || literal(l)) && !types.IsTrivial(c.info.Types[unparen(l)]) && !shown[l] {
					shown[l] = true
					report(l.Pos(), "this value is a temporary, dropped at the end of the statement, and the pointer the call gives back may point into it: keep it in a let while the pointer is used (SPEC §2.9)")
				}
			})
		}
	}
	kept = func(value ast.Expr) {
		c.keptLeaves(value, func(leaf ast.Expr) {
			owner, ptr := c.bufferPointer(leaf)
			if owner == nil {
				if call, ok := unparen(leaf).(*ast.CallExpr); ok {
					tempCall(call)
				}
				return
			}
			if !c.temporary(owner) || shown[leaf] {
				return
			}
			shown[leaf] = true
			if ptr {
				report(leaf.Pos(), "this cstring is a temporary, dropped at the end of the statement, and its ptr() would outlive it: keep the cstring in a let and take ptr() where it is passed (SPEC §2.9)")
				return
			}
			report(leaf.Pos(), "this string is a temporary, dropped at the end of the statement, and the pointer ffi.string_data gives would outlive it: keep the string in a let and take string_data where it is passed (SPEC §2.9)")
		})
	}
	giver := func(h held) string {
		switch {
		case h.call:
			return "the call gives back"
		case h.ptr:
			return "its ptr() gives"
		}
		return "ffi.string_data gives"
	}
	returned := func(value ast.Expr) {
		// The locals the value takes whole: an owner returned beside
		// its pointer goes with it (ok_ownerpair).
		moved := map[*types.Var]bool{}
		c.keptLeaves(value, func(leaf ast.Expr) {
			if id, ok := unparen(leaf).(*ast.Ident); ok {
				if v, ok := c.info.Uses[id].(*types.Var); ok && own[v] && !types.IsTrivial(v.Type) {
					moved[v] = true
				}
			}
		})
		if sum != nil {
			// A return gives back what it carries of the parameters.
			c.keptLeaves(value, func(leaf ast.Expr) {
				if h, ok := ownerOf(leaf); ok {
					if _, param := sum.params[h.owner]; !param && moved[h.owner] {
						sum.out[selfKey] |= carryInto
						return
					}
					if i, in := sum.params[h.owner]; in {
						if h.self {
							sum.out[i] |= carryThrough
						} else {
							sum.out[i] |= carryInto
						}
					}
				}
			})
			return
		}
		kept(value)
		c.keptLeaves(value, func(leaf ast.Expr) {
			h, ok := ownerOf(leaf)
			if !ok || shown[leaf] || moved[h.owner] {
				return
			}
			if h.owner == selfOwner {
				// The result of a call that points into itself: whole, it
				// goes back with its owner; a part of it would outlive it.
				if _, whole := unparen(leaf).(*ast.CallExpr); !whole {
					shown[leaf] = true
					report(leaf.Pos(), "this value is a temporary, dropped at the end of the statement, and the pointer the call gives back may point into it: keep it in a let while the pointer is used (SPEC §2.9)")
				}
				return
			}
			shown[leaf] = true
			// An initializer does not return: its locals are dropped
			// when it is done (asm's review of #2304).
			dropped, keep := "dropped as it returns", "return the string itself"
			if whose == "initializer" {
				dropped, keep = "dropped when it is done", "make the string the block's value"
			}
			report(leaf.Pos(), "%s is a local of this %s, %s, so the pointer %s would dangle: %s, or hand C a copy it keeps with ffi.c_strdup (SPEC §2.9)", h.owner.Name(), whose, dropped, giver(h), keep)
		})
	}
	// assigned is target = value: a local of the body that comes to
	// hold a pointer into another, or a variable declared outside the
	// block the owner is dropped at the end of, which is refused.
	assigned := func(target, value ast.Expr) {
		id := placeRoot(target)
		if id == nil {
			return
		}
		v, ok := c.info.Uses[id].(*types.Var)
		if !ok {
			return
		}
		c.keptLeaves(value, func(leaf ast.Expr) {
			h, ok := ownerOf(leaf)
			if !ok {
				return
			}
			b := blockOf(h.owner.Pos().Offset)
			if at := v.Pos().Offset; own[v] && at >= b.from && at <= b.to {
				// Declared in the owner's block or in one inside it:
				// dropped no later than the owner, and returned only as
				// one that holds its pointer, whole or in the field
				// assigned (r.d = ..., then return r).
				holds[v] = h
				return
			}
			if shown[leaf] {
				return
			}
			shown[leaf] = true
			report(leaf.Pos(), "%s is dropped at the end of the block it is declared in, and %s, declared outside that block, would keep the pointer %s past it: declare %s where %s is, so that it lives as long, or hand C a copy it keeps with ffi.c_strdup (SPEC §2.9)", h.owner.Name(), id.Name, giver(h), h.owner.Name(), id.Name)
		})
	}
	// taint has each of binds that can hold a pointer hold the one a
	// value it is bound from holds: a pattern's bindings, a match arm's,
	// an if let's and a loop's (H1 and H5).
	taint := func(binds []*types.Var, from ast.Expr) {
		c.keptLeaves(from, func(leaf ast.Expr) {
			if id := placeRoot(leaf); id != nil {
				if r, _ := c.info.Uses[id].(*types.Var); r != nil {
					if partOf[r] != nil {
						r = partOf[r]
					}
					if own[r] {
						for _, w := range binds {
							if w != r {
								partOf[w] = r
							}
						}
					}
				}
			}
			h, ok := ownerOf(leaf)
			if !ok {
				return
			}
			if h.owner == selfOwner {
				// let (c, p) = pair(s): p points into c, the binding that
				// owns memory (g_tuple).
				h.owner = nil
				for _, w := range binds {
					if !types.IsTrivial(w.Type) && !holdsPointer(w.Type, map[types.Type]bool{}, true) {
						h.owner = w
						break
					}
				}
				if h.owner == nil {
					return
				}
			}
			for _, v := range binds {
				if mayHoldPointer(v.Type, map[types.Type]bool{}) {
					holds[v] = h
				}
			}
		})
	}
	var roots []any
	if body != nil {
		roots = append(roots, body)
	}
	if result != nil {
		roots = append(roots, result)
	}
	// The body's lets, all of them, first: a block's value may name a
	// local its own block declares after the let it is the value of
	// (gpu's g_blockexpr).
	for _, root := range roots {
		walkAST(reflect.ValueOf(root), func(n any) {
			if s, ok := n.(*ast.LetStmt); ok && !inLit(s.At.Offset) {
				for _, v := range c.patternBinds(s.Pattern) {
					if !v.Borrowed && v.Root == nil {
						own[v] = true
					}
				}
			}
		})
	}
	// First the lets and the assignments, in the order written, then
	// the returns, which a let inside a match arm's block may feed.
	for _, root := range roots {
		walkAST(reflect.ValueOf(root), func(n any) {
			switch s := n.(type) {
			case *ast.LetStmt:
				if inLit(s.At.Offset) {
					return
				}
				kept(s.Value)
				binds := c.patternBinds(s.Pattern)
				for _, v := range binds {
					if !v.Borrowed && v.Root == nil {
						own[v] = true
					}
				}
				if bp, ok := s.Pattern.(*ast.BindPat); ok {
					v := c.info.Defs[bp]
					if v == nil {
						return
					}
					if lit, ok := unparen(s.Value).(*ast.FuncLit); ok {
						closureOf[v] = lit
					}
					c.keptLeaves(s.Value, func(leaf ast.Expr) {
						h, ok := ownerOf(leaf)
						if !ok {
							return
						}
						if h.owner == selfOwner {
							// A result that points into itself: v owns
							// it whole (g_fieldread's n); a part of it
							// would outlive it.
							if _, whole := unparen(leaf).(*ast.CallExpr); !whole {
								if !shown[leaf] {
									shown[leaf] = true
									report(leaf.Pos(), "this value is a temporary, dropped at the end of the statement, and the pointer the call gives back may point into it: keep it in a let while the pointer is used (SPEC §2.9)")
								}
								return
							}
							h.owner = v
						} else if b := blockOf(h.owner.Pos().Offset); v.Pos().Offset < b.from || v.Pos().Offset > b.to {
							// A block's value, a pointer into a local of
							// a block that ends first (g_blockexpr).
							if !shown[leaf] {
								shown[leaf] = true
								report(leaf.Pos(), "%s is dropped at the end of the block it is declared in, and %s, declared outside that block, would keep the pointer %s past it: declare %s where %s is, so that it lives as long, or hand C a copy it keeps with ffi.c_strdup (SPEC §2.9)", h.owner.Name(), v.Name(), giver(h), h.owner.Name(), v.Name())
							}
							return
						}
						holds[v] = h
					})
					return
				}
				// let (p, _) = (c.ptr(), 0): each binding that can hold
				// the pointer may (asm's review of #2304, H1).
				taint(binds, s.Value)
			case *ast.MatchExpr:
				if inLit(s.At.Offset) {
					return
				}
				for _, arm := range s.Arms {
					taint(c.patternBinds(arm.Pattern), s.Subject)
				}
			case *ast.IfStmt:
				if s.Let != nil && !inLit(s.At.Offset) {
					taint(c.patternBinds(s.Let), s.Cond)
				}
			case *ast.WhileStmt:
				// while let pat = x, = own x or = mut x: as an if let's
				// (asm's review of #2304, H10).
				if s.Let != nil && !inLit(s.At.Offset) {
					taint(c.patternBinds(s.Let), s.Cond)
				}
			case *ast.ForStmt:
				if !inLit(s.At.Offset) {
					taint(c.patternBinds(s.Pattern), s.Iter)
				}
			case *ast.AssignStmt:
				if inLit(s.At.Offset) || s.Op != token.ASSIGN {
					return
				}
				kept(s.RHS)
				assigned(s.LHS, s.RHS)
			case *ast.CallExpr:
				// A pointer passed beside a mut receiver or argument is
				// stored there, out.push(c.ptr()) (o_push): as an
				// assignment to it.
				ci := c.info.Calls[s]
				if inLit(s.At.Offset) || !followsCall(ci) || ci.Sig == nil {
					return
				}
				// A pointer handed to a call on a receiver declared before
				// its owner, around the owner's block, whose drop runs code
				// that may read it: a task's group, g.start(fn() { ... p
				// ... }) (gpu's g_task).
				if ci.Recv != nil {
					if id := placeRoot(ci.Recv); id != nil {
						if g, _ := c.info.Uses[id].(*types.Var); g != nil && g.Depth > 0 && runsAtDrop(g.Type, map[types.Type]bool{}) {
							for _, a := range ci.Args {
								c.keptLeaves(a, func(l ast.Expr) {
									h, ok := ownerOf(l)
									if !ok || shown[l] || h.owner == selfOwner {
										return
									}
									gb, ob := blockOf(g.Pos().Offset), blockOf(h.owner.Pos().Offset)
									if g.Pos().Offset < h.owner.Pos().Offset && ob.from >= gb.from && ob.to <= gb.to {
										shown[l] = true
										report(l.Pos(), "%s, declared before %s, is dropped after it, and its drop runs code that may read the pointer %s: declare %s after %s (SPEC §2.9)", g.Name(), h.owner.Name(), giver(h), g.Name(), h.owner.Name())
									}
								})
							}
						}
					}
				}
				var targets []ast.Expr
				if ci.Recv != nil && ci.Sig.Recv != nil && ci.Sig.Recv.Mode == ast.Mut {
					targets = append(targets, ci.Recv)
				}
				for i, prm := range ci.Sig.Params {
					if prm.Mode == ast.Mut && i < len(ci.Args) {
						targets = append(targets, ci.Args[i])
					}
				}
				for _, target := range targets {
					for _, value := range callOperands(ci) {
						if value != target {
							assigned(target, value)
						}
					}
				}
			}
		})
	}
	for _, root := range roots {
		walkAST(reflect.ValueOf(root), func(n any) {
			switch s := n.(type) {
			case *ast.ReturnStmt:
				if !inLit(s.At.Offset) {
					returned(s.Value)
				}
			case *ast.ControlExpr:
				// A return written as an expression: a bare match arm's,
				// Some(p) => return p, or an or's fallback, x or return v.
				if s.Kind == token.RETURN && !inLit(s.At.Offset) {
					returned(s.Value)
				}
			}
		})
	}
	if result != nil {
		returned(result)
	}
}
