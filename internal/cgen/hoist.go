package cgen

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// A change made through a list or a map tests its buffer's count first
// (listMut), and a store in a loop tests it on every round: the C
// compiler cannot hoist the test, since an element stored may alias the
// header (#608 step 9b). A loop whose body cannot share the buffer of a
// list it changes tests it once, before the loop, and not in it.
//
// The buffer of a list stays its own across the loop when nothing in
// the loop can take a count of it: the list is reached from a local
// variable or a mut parameter, by fields only, and every use of that
// variable in the loop is the collection of an element access, xs[i],
// or the receiver of a builtin method of List or Map, which take no
// count of their receiver. A copy, a call that is passed the variable or
// a part of it, an assignment of it, a capture by a closure, a loop
// over it: any other use leaves the test where it was.

// hoisted is a list or a map a loop changes, tested once before it.
type hoisted struct {
	place ast.Expr   // the list, a variable or fields under one
	key   string     // its identity: the variable and the field path
	t     types.Type // its type
}

// loopHoists returns the lists and maps that loop changes and may test
// once before it.
func (g *Gen) loopHoists(loop ast.Stmt) []hoisted {
	nodes := []any{loop}
	start := loop.Pos().Offset
	allowed := map[*ast.Ident]bool{}
	captured := map[*types.Var]bool{}
	var cands []ast.Expr
	var idents []*ast.Ident
	for _, n := range nodes {
		walkExprs(reflect.ValueOf(n), func(e ast.Expr) {
			switch x := e.(type) {
			case *ast.Ident:
				idents = append(idents, x)
			case *ast.IndexExpr:
				if _, ok := x.Index[0].(*ast.RangeExpr); ok || g.info.OpCalls[x] != nil || g.info.IndexMuts[x] != nil {
					return
				}
				if root := g.pathRoot(x.X); root != nil {
					allowed[root] = true
					cands = append(cands, x.X)
				}
			case *ast.CallExpr:
				ci := g.info.Calls[x]
				if ci == nil || ci.Fn == nil || !ci.Fn.Builtin || ci.Fn.Pkg == nil || ci.Fn.Pkg.Name != "prelude" || ci.Fn.Recv == nil || ci.Recv == nil || ci.Derefs != 0 {
					return
				}
				if n := ci.Fn.Recv.Obj.Name(); n != "List" && n != "Map" {
					return
				}
				if ci.Fn.Sig == nil || ci.Fn.Sig.Recv == nil || ci.Fn.Sig.Recv.Mode == ast.Own {
					return // consumes its receiver
				}
				if root := g.pathRoot(stripAnd(ci.Recv)); root != nil {
					allowed[root] = true
					if ci.Fn.Sig.Recv.Mode == ast.Mut {
						cands = append(cands, stripAnd(ci.Recv))
					}
				}
			case *ast.FuncLit:
				// What a closure names, it captures: never hoisted.
				walkExprs(reflect.ValueOf(*x), func(e ast.Expr) {
					if id, ok := e.(*ast.Ident); ok {
						if v, ok := g.info.Uses[id].(*types.Var); ok {
							captured[v] = true
						}
					}
				})
			}
		})
	}
	bad := map[*types.Var]bool{}
	for _, id := range idents {
		if v, ok := g.info.Uses[id].(*types.Var); ok && !allowed[id] {
			bad[v] = true
		}
	}
	var out []hoisted
	seen := map[string]bool{}
	for _, p := range cands {
		root := g.pathRoot(p)
		v := g.info.Uses[root].(*types.Var)
		if bad[v] || captured[v] || !g.changeable(p) || v.Pos().Offset >= start {
			// The last: declared in the loop, it is not there before.
			continue
		}
		t := g.typeOf(p)
		if g.listMut(t, "x") == "" {
			continue // not a list or a map, or one never shared
		}
		key := hoistKey(v, p)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, hoisted{place: p, key: key, t: t})
	}
	return out
}

// pathRoot returns the variable e is rooted at when e is a local
// variable or a mut parameter, possibly under fields: nil otherwise.
func (g *Gen) pathRoot(e ast.Expr) *ast.Ident {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.SelectorExpr:
			sel := g.info.Selections[x]
			if sel == nil || sel.Kind != checker.SelField || sel.Raw || sel.Derefs > 0 || sel.Bits != nil {
				return nil
			}
			e = x.X
		case *ast.Ident:
			v, ok := g.info.Uses[x].(*types.Var)
			if !ok || v.Depth < 1 {
				return nil // a package-level variable: any call may reach it
			}
			return x
		default:
			return nil
		}
	}
}

// hoistKey names the place e under the variable v: v and the fields
// selected on the way.
func hoistKey(v *types.Var, e ast.Expr) string {
	var path []string
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
			continue
		case *ast.SelectorExpr:
			path = append([]string{x.Sel}, path...)
			e = x.X
			continue
		}
		break
	}
	return fmt.Sprintf("%p.%s", v, strings.Join(path, "."))
}

// hoistedKey returns the key of e when e is a list a loop being
// generated tested before it (uniq), else "".
func (g *Gen) hoistedKey(uniq map[string]int, e ast.Expr) bool {
	if len(uniq) == 0 {
		return false
	}
	root := g.pathRoot(e)
	if root == nil {
		return false
	}
	return uniq[hoistKey(g.info.Uses[root].(*types.Var), e)] > 0
}

// hoistC generates the loop gen makes with the tests of the lists it
// may hoist made once before it (loopHoists).
func (g *Gen) hoistC(loop ast.Stmt, gen func()) {
	hs := g.loopHoists(loop)
	if g.fn.uniq == nil {
		g.fn.uniq = map[string]int{}
	}
	for _, h := range hs {
		if g.fn.uniq[h.key] == 0 {
			// Not already made its own before an enclosing loop.
			g.w("%s", g.listMut(h.t, g.genPlace(h.place)))
		}
		g.fn.uniq[h.key]++
	}
	gen()
	for _, h := range hs {
		g.fn.uniq[h.key]--
	}
}

// hoistLL is hoistC for the LLVM backend.
func (l *llGen) hoistLL(loop ast.Stmt, gen func()) {
	hs := l.g.loopHoists(loop)
	if l.fn.uniq == nil {
		l.fn.uniq = map[string]int{}
	}
	for _, h := range hs {
		if l.fn.uniq[h.key] == 0 {
			l.fn.placing++
			p := l.place(h.place)
			l.fn.placing--
			l.listMut(h.t, p)
		}
		l.fn.uniq[h.key]++
	}
	gen()
	for _, h := range hs {
		l.fn.uniq[h.key]--
	}
}

// uncheckedBuiltin reports whether inst, a builtin method of List or
// Map that changes its receiver, has a twin without the test of the
// receiver's count, named with _u: one the effects sanitizer does not
// watch, whose frame would be skipped.
func (g *Gen) uncheckedBuiltin(inst *fnInst) bool {
	fn := inst.fn
	if !fn.Builtin || fn.Pkg == nil || fn.Pkg.Name != "prelude" || fn.Recv == nil || inst.sig.Recv == nil || inst.sig.Recv.Mode != ast.Mut {
		return false
	}
	if n := fn.Recv.Obj.Name(); n != "List" && n != "Map" {
		return false
	}
	return g.fxMask(fn) == 0 && g.listMut(inst.sig.Recv.Type, "x") != ""
}

// valueCopy reports whether e, taken where ownership is, is a value
// copied there rather than moved (checker.Info.ValueCopies): its source
// stays, and this is not its last use.
func (g *Gen) valueCopy(e ast.Expr) bool {
	for {
		if g.info.ValueMoves[e] {
			return false
		}
		if g.info.ValueCopies[e] {
			return true
		}
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			return false
		}
		e = p.X
	}
}
