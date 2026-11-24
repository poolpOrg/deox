package cgen

import (
	"reflect"

	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/checker"
	"github.com/poolpOrg/aljunalang/internal/token"
	"github.com/poolpOrg/aljunalang/internal/types"
)

// staticFuncs returns the plain functions of the main package p that
// are static under separate compilation (isExternal): the leaves, which
// call nothing that has a body of its own, spawn nothing, and neither
// send on, receive from nor select over a channel, and so can never be
// the frame a task is parked in. Static, the C compiler inlines one
// into its only caller as it would in a program built as one unit,
// which is what keeps n-body's five bodies in registers across
// advance. A function that calls others stays external, so that a
// release build's task dump and profile name it; so do the entry, a
// function a task is spawned on, and one taken as a value, which no
// inlining could reach.
func (g *Gen) staticFuncs(p *types.Package) map[*types.Func]bool {
	statics := map[*types.Func]bool{}
	named := map[*types.Func]bool{} // spawned, or taken as a value
	var leaf bool
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Interface, reflect.Ptr:
			if v.IsNil() {
				return
			}
			if v.Kind() == reflect.Ptr && v.Elem().Kind() == reflect.Struct {
				switch x := v.Interface().(type) {
				case *ast.SpawnStmt:
					leaf = false
					if call, ok := x.Call.(*ast.CallExpr); ok {
						if ci := g.info.Calls[call]; ci != nil && ci.Fn != nil && ci.Kind != checker.CallValue {
							named[ci.Fn] = true
						}
					}
				case *ast.FuncLit, *ast.SendStmt, *ast.SelectStmt:
					leaf = false
				case *ast.UnaryExpr:
					if x.Op == token.LARROW {
						leaf = false
					}
				case *ast.CallExpr:
					if ci := g.info.Calls[x]; ci != nil && g.callsBody(ci) {
						leaf = false
					}
				}
				if e, ok := v.Interface().(ast.Expr); ok {
					if f := g.info.FuncRefs[e]; f != nil {
						named[f] = true
					}
					if g.info.OpCalls[e] != nil {
						leaf = false
					}
				}
			}
			walk(v.Elem())
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				walk(v.Field(i))
			}
		case reflect.Slice:
			for i := 0; i < v.Len(); i++ {
				walk(v.Index(i))
			}
		}
	}
	for _, d := range g.info.Decls[p] {
		if d.Decl == nil {
			continue
		}
		leaf = true
		walk(reflect.ValueOf(d.Decl))
		if leaf && d.Func != nil && plainFunc(d.Func) && !fnAttr(d.Func, "inline") && !g.isProgramMain(d.Func) {
			statics[d.Func] = true
		}
	}
	for f := range named {
		delete(statics, f)
	}
	return statics
}

// callsBody reports whether the call ci runs a function with a body of
// its own, or a value, or a channel's operation: what a leaf does not.
func (g *Gen) callsBody(ci *checker.CallInfo) bool {
	switch ci.Kind {
	case checker.CallFunc, checker.CallMethod:
		return ci.Fn == nil || (!ci.Fn.Builtin && ci.Fn.Extern == "")
	case checker.CallValue:
		return true
	case checker.CallBuiltin:
		if ci.Recv != nil {
			if _, ok := types.Underlying(g.typeOf(ci.Recv)).(*types.Chan); ok {
				return true
			}
		}
	}
	return false
}
