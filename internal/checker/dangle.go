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
// What a call gives back is not followed, since a signature does not
// say where its pointer points. So these are not covered, and SPEC §9
// names them (TestDanglingNotSeen holds them): a pointer a function or
// a method returns into its argument or receiver, a pointer a closure
// returns into what it captured, its own copy, kept past the closure,
// one handed to a method or a C function that keeps it, and one made
// through ffi.address, inside unsafe.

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
		default:
			return nil
		}
	}
}

// mayHoldPointer says whether a value of type t can hold a raw
// pointer: one, or an aggregate, a variant or an instance one of whose
// parts can. A part taken out of a value that holds a pointer into a
// local is followed only when it can, so that the int beside it is not.
func mayHoldPointer(t types.Type, seen map[types.Type]bool) bool {
	if t == nil || seen[t] {
		return false
	}
	seen[t] = true
	switch x := t.(type) {
	case *types.Ptr:
		return true
	case *types.Tuple:
		for _, el := range x.Elems {
			if mayHoldPointer(el, seen) {
				return true
			}
		}
	case *types.Array:
		return mayHoldPointer(x.Elem, seen)
	case *types.Slice:
		return mayHoldPointer(x.Elem, seen)
	case *types.Struct:
		for _, f := range x.Fields {
			if mayHoldPointer(f.Type, seen) {
				return true
			}
		}
	case *types.Enum:
		for _, v := range x.Variants {
			for _, f := range v.Fields {
				if mayHoldPointer(f.Type, seen) {
					return true
				}
			}
		}
	case *types.Named:
		for _, a := range x.Args {
			if mayHoldPointer(a, seen) {
				return true
			}
		}
		return mayHoldPointer(types.Underlying(x), seen)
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

// danglingPointers refuses the three shapes in the body of d, a
// function or a method, and in the body of each closure in it, each
// with its own locals.
func (c *Checker) danglingPointers(d *ast.FuncDecl) {
	if d.Body == nil {
		return
	}
	c.danglingAt(d.Body, nil, "function")
}

// danglingInit refuses them in a package-level initializer, which is
// kept for the program's life: a temporary's pointer in it dangles once
// the initializer is done (ast.ValueDecl, by TestDanglingBindingKinds),
// and each closure in it is a body of its own.
func (c *Checker) danglingInit(value ast.Expr) {
	if value != nil {
		c.danglingAt(nil, value, "initializer")
	}
}

// danglingAt checks a body, or an initializer's value, and the closures
// in it; whose is what its own locals are of, "function" or
// "initializer".
func (c *Checker) danglingAt(body *ast.Block, value ast.Expr, whose string) {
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
	c.danglingIn(body, value, whose, lits, blockOf, shown)
	for _, lit := range lits {
		var inner []*ast.FuncLit
		for _, l := range lits {
			if l != lit && l.At.Offset >= lit.At.Offset && litEnd(l) <= litEnd(lit) {
				inner = append(inner, l)
			}
		}
		c.danglingIn(lit.Body, lit.Expr, "closure", inner, blockOf, shown)
	}
}

// danglingIn checks one body, a block or a closure's => expression,
// leaving out what is in the closures inner holds, which are checked
// as bodies of their own.
func (c *Checker) danglingIn(body *ast.Block, result ast.Expr, whose string, inner []*ast.FuncLit, blockOf func(int) blockSpan, shown map[ast.Expr]bool) {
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
	}
	own := map[*types.Var]bool{}
	holds := map[*types.Var]held{}
	// ownerOf is the local of the body a leaf points into, if any.
	ownerOf := func(e ast.Expr) (held, bool) {
		switch x := unparen(e).(type) {
		case *ast.Ident, *ast.SelectorExpr, *ast.IndexExpr:
			// A local that holds such a pointer, or a part of one that
			// can hold it: t.0, r.d, a[0].
			id := placeRoot(x)
			if id == nil {
				return held{}, false
			}
			v, _ := c.info.Uses[id].(*types.Var)
			h, ok := holds[v]
			if !ok {
				return held{}, false
			}
			if _, whole := x.(*ast.Ident); !whole && !mayHoldPointer(c.info.Types[x], map[types.Type]bool{}) {
				return held{}, false
			}
			return h, true
		}
		owner, ptr := c.bufferPointer(e)
		id, ok := unparen(owner).(*ast.Ident)
		if !ok {
			return held{}, false
		}
		v, ok := c.info.Uses[id].(*types.Var)
		if !ok || !own[v] {
			return held{}, false
		}
		return held{v, ptr}, true
	}
	kept := func(value ast.Expr) {
		c.keptLeaves(value, func(leaf ast.Expr) {
			owner, ptr := c.bufferPointer(leaf)
			if owner == nil || !c.temporary(owner) || shown[leaf] {
				return
			}
			shown[leaf] = true
			if ptr {
				c.chapterf(chapterLayout, leaf.Pos(), "this cstring is a temporary, dropped at the end of the statement, and its ptr() would outlive it: keep the cstring in a let and take ptr() where it is passed (SPEC §2.9)")
				return
			}
			c.chapterf(chapterLayout, leaf.Pos(), "this string is a temporary, dropped at the end of the statement, and the pointer ffi.string_data gives would outlive it: keep the string in a let and take string_data where it is passed (SPEC §2.9)")
		})
	}
	giver := func(h held) string {
		if h.ptr {
			return "its ptr() gives"
		}
		return "ffi.string_data gives"
	}
	returned := func(value ast.Expr) {
		kept(value)
		c.keptLeaves(value, func(leaf ast.Expr) {
			h, ok := ownerOf(leaf)
			if !ok || shown[leaf] {
				return
			}
			shown[leaf] = true
			// An initializer does not return: its locals are dropped
			// when it is done (asm's review of #2304).
			dropped, keep := "dropped as it returns", "return the string itself"
			if whose == "initializer" {
				dropped, keep = "dropped when it is done", "make the string the block's value"
			}
			c.chapterf(chapterLayout, leaf.Pos(), "%s is a local of this %s, %s, so the pointer %s would dangle: %s, or hand C a copy it keeps with ffi.c_strdup (SPEC §2.9)", h.owner.Name(), whose, dropped, giver(h), keep)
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
			c.chapterf(chapterLayout, leaf.Pos(), "%s is dropped at the end of the block it is declared in, and %s, declared outside that block, would keep the pointer %s past it: declare %s where %s is, so that it lives as long, or hand C a copy it keeps with ffi.c_strdup (SPEC §2.9)", h.owner.Name(), id.Name, giver(h), h.owner.Name(), id.Name)
		})
	}
	// taint has each of binds that can hold a pointer hold the one a
	// value it is bound from holds: a pattern's bindings, a match arm's,
	// an if let's and a loop's (H1 and H5).
	taint := func(binds []*types.Var, from ast.Expr) {
		c.keptLeaves(from, func(leaf ast.Expr) {
			h, ok := ownerOf(leaf)
			if !ok {
				return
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
					c.keptLeaves(s.Value, func(leaf ast.Expr) {
						if h, ok := ownerOf(leaf); ok {
							holds[v] = h
						}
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
