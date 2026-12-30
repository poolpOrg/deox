package checker

import (
	"reflect"
	"sort"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// A closure that outlives the call it is made in keeps its own copy of
// each copyable variable it captures (SPEC §2.9, "Closures"): what it
// changes in that copy is not seen outside it. That is the rule, and
// a closure may keep state so on purpose, a counter or a slot it takes
// a value out of once. The trap is the shape that reads as if the
// outer variable changed (#1416): the closure changes its copy, and
// the code around it reads the variable after the closure is made,
// where the change never shows. Five browser-test pages collected
// their failures so, and could never fail. That shape is refused; the
// other closures that change a copy get a note, "captures a copy of
// x", in deox explain and the editor.

// changedCopies are the captures an escaping closure changes in its
// own copy, by name: copyable values it neither borrows from the
// frame (a scope's task) nor moves. A shared handle is such a value:
// its copy is the handle, and assigning it, `h = shared T{...}`, or a
// tuple or struct holding it, changes the copy (#2155).
func changedCopies(ci *ClosureInfo) []*types.Var {
	if ci == nil || !ci.Escapes {
		return nil
	}
	var out []*types.Var
	for v := range ci.mutated {
		if ci.ByRef[v] || !ci.copyChanged[v] {
			// A change only through a shared handle, h.n = 9 or
			// t.1.n = 9, reaches the one object, which every copy of
			// the handle sees.
			continue
		}
		if ci.Copies[v] || (types.IsTrivial(v.Type) && !isView(v.Type)) {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Pos().Offset < out[j].Pos().Offset })
	return out
}

// litEnd is the offset of the last thing in a closure literal.
func litEnd(lit *ast.FuncLit) int {
	if lit.Body != nil {
		return lit.Body.End.Offset
	}
	end := lit.At.Offset
	walkAST(reflect.ValueOf(lit.Expr), func(n any) {
		if p, ok := n.(interface{ Pos() token.Pos }); ok && p.Pos().Offset > end {
			end = p.Pos().Offset
		}
	})
	return end
}

// closureCopyTraps refuses, in a function's body, each escaping
// closure that changes its copy of a variable the code outside reads
// after the closure. After is later in the source; anywhere in a loop
// the closure is made in that the variable is declared outside of,
// whose next round reads it after this one made the closure; or in an
// onexit or onerror written above the closure in a block the closure
// is made in, which runs when that block ends (#2231). A read inside
// another escaping closure, which has a copy of its own, does not
// count, nor does an assignment of the whole; a read inside a closure
// passed to a borrowed parameter does, as it reads the variable where
// it lies.
func (c *Checker) closureCopyTraps(body *ast.Block) {
	type span struct {
		lit      *ast.FuncLit
		from, to int
	}
	var lits []span
	var loops [][2]int
	// exits are the onexit and onerror statements, each with the end
	// of the block it runs at.
	type exit struct {
		kw            string
		from, to, end int
	}
	var exits []exit
	var ids []*ast.Ident
	assigned := map[*ast.Ident]bool{}
	walkAST(reflect.ValueOf(body), func(n any) {
		switch x := n.(type) {
		case *ast.ForStmt:
			loops = append(loops, [2]int{x.At.Offset, x.Body.End.Offset})
		case *ast.WhileStmt:
			loops = append(loops, [2]int{x.At.Offset, x.Body.End.Offset})
		case *ast.LoopStmt:
			loops = append(loops, [2]int{x.At.Offset, x.Body.End.Offset})
		case *ast.Block:
			for _, st := range x.Stmts {
				if es, ok := st.(*ast.ExitStmt); ok {
					kw := "onexit"
					if es.OnErr {
						kw = "onerror"
					}
					exits = append(exits, exit{kw, es.At.Offset, nodeEnd(es), x.End.Offset})
				}
			}
		case *ast.FuncLit:
			lits = append(lits, span{x, x.At.Offset, litEnd(x)})
		case *ast.Ident:
			ids = append(ids, x)
		case *ast.AssignStmt:
			if id, ok := x.LHS.(*ast.Ident); ok && x.Op == token.ASSIGN {
				assigned[id] = true
			}
		}
	})
	if len(lits) == 0 {
		return
	}
	// inOther reports whether at lies in an escaping closure that v
	// is not declared in, whose reads are of its own copy.
	inOther := func(at int, v *types.Var) bool {
		for _, l := range lits {
			ci := c.info.Closures[l.lit]
			if ci != nil && ci.Escapes && at >= l.from && at <= l.to && !(v.Pos().Offset >= l.from && v.Pos().Offset <= l.to) {
				return true
			}
		}
		return false
	}
	// again reports whether the closure l and the read at lie in one
	// loop that v is declared outside of: the next round reads v after
	// this one made the closure.
	again := func(l span, at int, v *types.Var) bool {
		decl := v.Pos().Offset
		for _, lp := range loops {
			if l.from >= lp[0] && l.to <= lp[1] && at >= lp[0] && at <= lp[1] && !(decl >= lp[0] && decl <= lp[1]) {
				return true
			}
		}
		return false
	}
	// deferred is the onexit or onerror above the closure l whose
	// statement holds at and which runs when a block l is made in ends.
	deferred := func(l span, at int) (exit, bool) {
		for _, e := range exits {
			if at >= e.from && at <= e.to && e.to < l.from && l.to <= e.end {
				return e, true
			}
		}
		return exit{}, false
	}
	for _, l := range lits {
		for _, v := range changedCopies(c.info.Closures[l.lit]) {
			// The read named: the first after the closure, else the
			// first in a deferred statement, else the first in the loop
			// before it.
			read, rank := token.Pos{}, 3
			var by exit
			for _, id := range ids {
				if c.info.Uses[id] != types.Object(v) || assigned[id] || inOther(id.At.Offset, v) {
					continue
				}
				if c.cfg.Synthetic != nil && c.cfg.Synthetic(id.At) {
					continue // the REPL's carry or show of it (#2253)
				}
				if id.At.Offset >= l.from && id.At.Offset <= l.to {
					continue // the closure's own copy
				}
				r := 0
				e, isExit := exit{}, false
				if id.At.Offset < l.from {
					if e, isExit = deferred(l, id.At.Offset); isExit {
						r = 1
					} else if again(l, id.At.Offset, v) {
						r = 2
					} else {
						continue
					}
				}
				if r < rank || (r == rank && id.At.Offset < read.Offset) {
					read, rank, by = id.At, r, e
				}
			}
			if !read.IsValid() {
				continue
			}
			when := "after it"
			switch rank {
			case 1:
				when = "by the " + by.kw + " there, which runs when its block ends, after the closure is made"
			case 2:
				when = "in the loop's next round"
			}
			c.errorf(l.lit.At, "%s is changed inside this closure, which keeps its own copy of it (the closure is stored, not passed to a borrowed parameter), and read at line %d %s, where the change is not seen; pass the closure where it is called (a borrowed fn parameter), keep the state in a shared value both read, or have the closure return what it computes", v.Name(), read.Line, when)
		}
	}
}

// nodeEnd is the offset of the last thing in n.
func nodeEnd(n any) int {
	end := 0
	walkAST(reflect.ValueOf(n), func(x any) {
		if p, ok := x.(interface{ Pos() token.Pos }); ok && p.Pos().Offset > end {
			end = p.Pos().Offset
		}
	})
	return end
}
