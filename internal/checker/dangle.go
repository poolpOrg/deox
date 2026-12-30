package checker

import (
	"reflect"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// cstring.ptr() and ffi.string_data(s) are the two safe ways std hands
// C a deox buffer, and neither result is tied to its owner: the pointer
// is valid while the cstring or the string lives (#2269). Two shapes
// keep it past that, with no unsafe written, and are refused here, in
// a function's body, by what is written:
//
//   - the owner is a temporary, dropped at the end of its statement
//     (SPEC §2.9, "Evaluation order and temporaries"), and the pointer
//     is kept past the statement: a let's value, an assignment's, a
//     return's, or a part of a literal that is one of these;
//   - the owner is a local of the function, dropped as it returns, and
//     the pointer is returned, as it is or through a let or an
//     assignment of a local that holds it.
//
// Either is seen through parentheses, an if's or a match's arms and a
// block's value, the fields of a struct literal and the elements of a
// tuple, array or collection literal, and an as. An argument of a call
// is used inside the statement and stops the search: strlen(
// ffi.to_cstring(s).ptr()) is what the pointer is for. A string
// literal is never dropped; a borrowed parameter is the caller's; a
// package-level binding lives as long as the program.
//
// Not covered, and said so in SPEC §9: a pointer stored in a field
// or a container that outlives its owner, one laundered through
// ffi.address and ffi.ptr_at, which unsafe holds, and one a C function
// keeps past the call, which is that function's contract (SPEC §9).

// keptLeaves calls leaf on each expression e's value may be, through
// what passes a value on unchanged or as a part of a literal.
func keptLeaves(e ast.Expr, leaf func(ast.Expr)) {
	switch x := unparen(e).(type) {
	case nil:
	case *ast.IfExpr:
		ifLeaves(x.If, leaf)
	case *ast.MatchExpr:
		for _, arm := range x.Arms {
			keptLeaves(arm.Body, leaf)
		}
	case *ast.BlockExpr:
		blockLeaves(x.Block, leaf)
	case *ast.StructLit:
		for _, f := range x.Fields {
			keptLeaves(f.Value, leaf)
		}
	case *ast.TupleLit:
		for _, el := range x.Elems {
			keptLeaves(el, leaf)
		}
	case *ast.ArrayLit:
		for _, el := range x.Elems {
			keptLeaves(el, leaf)
		}
	case *ast.CollectionLit:
		for _, el := range x.Elems {
			keptLeaves(el, leaf)
		}
		for _, el := range x.Values {
			keptLeaves(el, leaf)
		}
	case *ast.CallExpr:
		if x.As && !x.Downcast && len(x.Args) == 1 {
			keptLeaves(x.Args[0].Value, leaf)
			return
		}
		leaf(x)
	default:
		leaf(x)
	}
}

func ifLeaves(s *ast.IfStmt, leaf func(ast.Expr)) {
	blockLeaves(s.Then, leaf)
	switch el := s.Else.(type) {
	case *ast.Block:
		blockLeaves(el, leaf)
	case *ast.IfStmt:
		ifLeaves(el, leaf)
	}
}

// blockLeaves: a block's value is its last statement's, when that is
// an expression.
func blockLeaves(b *ast.Block, leaf func(ast.Expr)) {
	if b == nil || len(b.Stmts) == 0 {
		return
	}
	if es, ok := b.Stmts[len(b.Stmts)-1].(*ast.ExprStmt); ok {
		keptLeaves(es.X, leaf)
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

// danglingPointers refuses both shapes in the body of fd, a function
// or a method.
func (c *Checker) danglingPointers(d *ast.FuncDecl) {
	if d.Body == nil {
		return
	}
	// The ranges of the closures in the body: a return there is the
	// closure's, and its locals are not the function's to drop.
	var lits [][2]int
	walkAST(reflect.ValueOf(d.Body), func(n any) {
		if lit, ok := n.(*ast.FuncLit); ok {
			lits = append(lits, [2]int{lit.At.Offset, litEnd(lit)})
		}
	})
	inLit := func(off int) bool {
		for _, l := range lits {
			if off >= l[0] && off <= l[1] {
				return true
			}
		}
		return false
	}
	// The function's own locals, which it drops as it returns, and the
	// locals that hold a pointer into one of them: its owner, and
	// whether a cstring's ptr() gave it.
	type held struct {
		owner *types.Var
		ptr   bool
	}
	own := map[*types.Var]bool{}
	holds := map[*types.Var]held{}
	// ownerOf is the local of the function a leaf points into, if any.
	ownerOf := func(e ast.Expr) (held, bool) {
		if id, ok := unparen(e).(*ast.Ident); ok {
			v, _ := c.info.Uses[id].(*types.Var)
			h, ok := holds[v]
			return h, ok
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
	shown := map[ast.Expr]bool{}
	kept := func(value ast.Expr) {
		keptLeaves(value, func(leaf ast.Expr) {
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
	alias := func(v *types.Var, value ast.Expr) {
		keptLeaves(value, func(leaf ast.Expr) {
			if h, ok := ownerOf(leaf); ok {
				holds[v] = h
			}
		})
	}
	// First the lets and the assignments, in the order written, then
	// the returns, which a let inside a match arm's block may feed.
	walkAST(reflect.ValueOf(d.Body), func(n any) {
		switch s := n.(type) {
		case *ast.LetStmt:
			kept(s.Value)
			if inLit(s.At.Offset) {
				return
			}
			bp, ok := s.Pattern.(*ast.BindPat)
			if !ok {
				return
			}
			v := c.info.Defs[bp]
			if v == nil {
				return
			}
			alias(v, s.Value)
			if !v.Borrowed && v.Root == nil {
				own[v] = true
			}
		case *ast.AssignStmt:
			kept(s.RHS)
			if inLit(s.At.Offset) || s.Op != token.ASSIGN {
				return
			}
			if id, ok := unparen(s.LHS).(*ast.Ident); ok {
				if v, ok := c.info.Uses[id].(*types.Var); ok && v.Depth > 0 {
					alias(v, s.RHS)
				}
			}
		}
	})
	walkAST(reflect.ValueOf(d.Body), func(n any) {
		s, ok := n.(*ast.ReturnStmt)
		if !ok {
			return
		}
		kept(s.Value)
		if inLit(s.At.Offset) {
			return
		}
		keptLeaves(s.Value, func(leaf ast.Expr) {
			h, ok := ownerOf(leaf)
			if !ok || shown[leaf] {
				return
			}
			shown[leaf] = true
			giver := "ffi.string_data gives"
			if h.ptr {
				giver = "its ptr() gives"
			}
			c.chapterf(chapterLayout, leaf.Pos(), "%s is a local of this function, dropped as it returns, so the pointer %s would dangle: return the string itself, or hand C a copy it keeps with ffi.c_strdup (SPEC §2.9)", h.owner.Name(), giver)
		})
	})
}
