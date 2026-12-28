package checker

import (
	"reflect"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Default arguments and the variadic part (SPEC §3.4).
//
// A default, `p: T = expr`, is an expression evaluated for each call
// that leaves the argument out, in the scope of the package that
// declares the function: it reads package-level names, not the other
// parameters and nothing of the caller's. The checker compiles it as a
// function of no parameters that returns a T, declared beside its
// owner under a name no source can write, and a call that leaves the
// argument out calls it. Both backends then see an ordinary function
// and an ordinary call, and so do coverage, the debugger and the
// profile.
//
// A variadic part, `xs: ..T`, is a borrowed slice parameter to the
// callee. A call that writes its elements one by one is checked with
// one borrowed parameter of type T for each, so every rule of an
// argument applies to each (what it holds, what may sit beside it, the
// run-time counts), and the backends are handed the elements as one
// array of borrows viewed whole (packArg).

// DefaultPrefix opens the name of the function that evaluates a
// default. It is declared in no scope.
const DefaultPrefix = "default__"

// IsDefaultFunc reports whether fn evaluates a parameter's default.
func IsDefaultFunc(fn *types.Func) bool {
	return fn != nil && fn.DefaultOf != ""
}

// paramForms checks the defaults and the variadic part of a
// declaration against sig, and declares the function behind each
// default. what names a declaration that may have neither; fd is nil
// for one.
func (c *Checker) paramForms(p *pkg, fd *funcDecl, d *ast.FuncDecl, sig *types.Signature, what string) {
	if d.Receiver != nil && (d.Receiver.Default != nil || d.Receiver.Variadic) {
		c.errorf(d.Receiver.At, "a receiver is the value the method is called on: it takes no default and is not variadic")
	}
	if d.Extern != "" {
		what = "an extern \"c\" function"
	}
	seenDefault := ""
	for i, prm := range d.Params {
		if i >= len(sig.Params) {
			break
		}
		sp := sig.Params[i]
		if prm.Variadic {
			switch {
			case d.Extern != "":
				c.errorf(prm.At, "an extern \"c\" function has C's variadic part, written '...' after its last parameter, not '%s: ..T'", prm.Name)
			case what != "":
				c.errorf(prm.At, "%s has no variadic part: it is called through a table that passes every argument; take the slice, %s: %s", what, prm.Name, sp.Type)
			case i != len(d.Params)-1:
				c.errorf(prm.At, "the variadic parameter %s must be the last one: a call packs its trailing arguments there", prm.Name)
			case prm.Mode != ast.Borrow:
				c.errorf(prm.At, "the variadic parameter %s is a borrow of the arguments the call packs; it cannot be %s", prm.Name, modeWord(prm.Mode))
			case prm.Default != nil:
				c.errorf(prm.Default.Pos(), "the variadic parameter %s takes no default: a call that passes nothing there passes an empty slice", prm.Name)
			case seenDefault != "":
				c.errorf(prm.At, "the variadic parameter %s cannot follow %s, which has a default: a call could not say which of the two its next argument is for", prm.Name, seenDefault)
			default:
				continue
			}
			if i != len(d.Params)-1 || what != "" {
				sp.Variadic = false
			}
			continue
		}
		if prm.Default == nil {
			if seenDefault != "" {
				c.errorf(prm.At, "parameter %s follows %s, which has a default, and so needs one too: arguments are left out from the end", prm.Name, seenDefault)
			}
			continue
		}
		seenDefault = prm.Name
		switch {
		case what != "" && d.Extern != "":
			c.errorf(prm.Default.Pos(), "%s takes no default: C is passed every argument", what)
		case what != "":
			c.errorf(prm.Default.Pos(), "%s takes no default: it is called through a table that passes every argument, and each implementation would have its own", what)
		case prm.Mode != ast.Borrow:
			c.errorf(prm.Default.Pos(), "parameter %s is %s and takes no default: the caller names the %s", prm.Name, modeWord(prm.Mode), map[ast.Mode]string{ast.Mut: "place it lets the function change", ast.Own: "value it gives up"}[prm.Mode])
		case containsParam(sp.Type):
			c.errorf(prm.Default.Pos(), "parameter %s has a type that depends on a type parameter and takes no default: a default is one expression of one type, evaluated in the package's scope", prm.Name)
		case isView(sp.Type):
			c.errorf(prm.Default.Pos(), "parameter %s is a slice and takes no default: a slice borrows what the caller passed, and a default would have nothing to borrow from", prm.Name)
		case c.defaultReadsParam(p, d, prm):
		default:
			sp.Default = c.declareDefault(p, fd, d, prm, sp.Type)
		}
	}
}

func modeWord(m ast.Mode) string {
	switch m {
	case ast.Mut:
		return "mut"
	case ast.Own:
		return "own"
	}
	return "a borrow"
}

// defaultReadsParam reports, with an error, a default that names a
// parameter or the receiver of its function: it is evaluated before
// the call is made and sees neither.
func (c *Checker) defaultReadsParam(p *pkg, d *ast.FuncDecl, prm *ast.Param) bool {
	names := map[string]bool{}
	if d.Receiver != nil && d.Receiver.Name != "" {
		names[d.Receiver.Name] = true
	}
	for _, q := range d.Params {
		names[q.Name] = true
	}
	found := false
	walkAST(reflect.ValueOf(prm.Default), func(n any) {
		id, ok := n.(*ast.Ident)
		if !ok || found || !names[id.Name] || p == nil || p.Scope.Lookup(id.Name) != nil {
			return
		}
		found = true
		c.errorf(id.At, "the default of %s cannot read %s: a default is evaluated for the call, in the package's scope, and sees no parameter; take an Option[...] and decide in the body, or write a second function", prm.Name, id.Name)
	})
	return found
}

// declareDefault declares the function that evaluates the default of
// prm, a parameter of type t of the declaration d: `fn() -> t { return
// expr }`, in the package's scope, checked with the other bodies.
func (c *Checker) declareDefault(p *pkg, fd *funcDecl, d *ast.FuncDecl, prm *ast.Param, t types.Type) *types.Func {
	name := DefaultPrefix
	display := d.Name
	switch {
	case d.Owner != nil && len(d.Owner.Path) > 0:
		name += d.Owner.Path[len(d.Owner.Path)-1] + "__"
		display = d.Owner.Path[len(d.Owner.Path)-1] + "." + d.Name
	case d.Receiver != nil:
		if rt, ok := d.Receiver.Type.(*ast.NamedType); ok && len(rt.Path) > 0 {
			name += rt.Path[len(rt.Path)-1] + "__"
			display = rt.Path[len(rt.Path)-1] + "." + d.Name
		}
	}
	name += d.Name + "__" + prm.Name
	pos := prm.Default.Pos()
	end := endOf(prm.Default, pos)
	hd := &ast.FuncDecl{
		At:        pos,
		Attrs:     []*ast.Attr{{At: pos, Name: "inline"}},
		Pub:       d.Pub,
		Name:      name,
		ParamsAt:  pos,
		ParamsEnd: pos,
		Result:    prm.Type,
		Body: &ast.Block{
			At:    pos,
			Stmts: []ast.Stmt{&ast.ReturnStmt{At: pos, Value: prm.Default}},
			End:   end,
		},
	}
	fo := types.NewFunc(name, pos, &types.Signature{Result: t})
	fo.Decl = hd
	fo.Pkg = p.Package
	fo.Pub = d.Pub
	fo.DefaultOf = display + "(" + prm.Name + ")"
	c.info.Funcs[hd] = fo
	hfd := &funcDecl{obj: fo, decl: hd, file: fd.file, scope: p.Scope}
	p.funcs = append(p.funcs, hfd)
	p.defaults = append(p.defaults, hfd)
	return fo
}

// endOf is a position at or after the last token of e that starts one:
// the block of a default's function ends there.
func endOf(e ast.Expr, start token.Pos) token.Pos {
	end := start
	walkAST(reflect.ValueOf(e), func(n any) {
		if x, ok := n.(interface{ Pos() token.Pos }); ok {
			if p := x.Pos(); p.Line > end.Line || (p.Line == end.Line && p.Col > end.Col) {
				end = p
			}
		}
	})
	return end
}

// defaultArg is the argument of a call at e that leaves out a
// parameter with the default fn: a call of fn, written nowhere, placed
// at the call's closing parenthesis so that it is evaluated after the
// arguments that are written, and recorded on the call for whatever
// walks the tree.
func (c *Checker) defaultArg(e *ast.CallExpr, fn *types.Func) (ast.Expr, *operand) {
	call := &ast.CallExpr{At: e.End, Fun: &ast.Ident{At: e.End, Name: fn.Name()}, End: e.End}
	t := fn.Sig.Result
	c.info.Calls[call] = &CallInfo{Kind: CallFunc, Fn: fn, Sig: fn.Sig, Binds: map[*types.TypeParam]types.Type{}}
	c.info.Types[call] = t
	e.Defaults = append(e.Defaults, call)
	return call, &operand{mode: value, typ: t, pos: e.End, expr: call}
}

// packArg is what the backends are handed for the variadic part of a
// call that writes its elements: an array of them, each a borrow of
// what was passed, viewed whole. The array is not theirs to drop.
func (c *Checker) packArg(e *ast.CallExpr, elems []ast.Expr, elem types.Type) ast.Expr {
	pos := e.End
	if len(elems) > 0 {
		pos = elems[0].Pos()
	}
	arr := &ast.ArrayLit{At: pos, Elems: elems}
	c.info.Types[arr] = &types.Array{Elem: elem, Len: int64(len(elems))}
	c.info.Borrowed[arr] = true
	c.info.Lent[arr] = LentYes
	whole := &ast.IndexExpr{At: pos, X: arr, Index: []ast.Expr{&ast.RangeExpr{At: pos}}}
	c.info.Types[whole] = &types.Slice{Elem: elem}
	c.info.Borrowed[whole] = true
	c.info.Lent[whole] = LentYes
	return whole
}

// packOperand is the variadic part as one operand, for a result that
// borrows from it: it may point into any element, so it borrows what
// every one of them does, and since the array is made for the call it
// lasts for the statement.
func (c *Checker) packOperand(ops []*operand, t types.Type, pos token.Pos) *operand {
	r := &operand{mode: value, typ: t, pos: pos, borrowed: true, tempRef: true}
	for _, op := range ops {
		if op == nil || op.mode != value {
			continue
		}
		r.srcs = append(r.srcs, c.placesOf(op)...)
		r.derefs = append(r.derefs, op.derefs...)
	}
	return r
}
