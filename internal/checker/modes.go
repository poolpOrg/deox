package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Inferred modes (SPEC §2.9, #608 step 10). Whether a function keeps a
// resource it is given is read from its body: a parameter written with
// no mode starts as a borrow, the body is checked as any other, and
// where a check fails because the body would keep the parameter (it
// stores it, returns it, sends it, passes it to a parameter that
// keeps, takes it apart), the error carries that. The parameter is
// then one the function keeps, as if `own` were written, and the body
// is checked again, until it asks for nothing new: what is left are
// its own errors. It is the shape of the inferred bounds (infer.go),
// and shares its loop, its rollback and its handling of bodies checked
// on the way.
//
// A caller reads the modes of the function it calls, so a function's
// body is checked before a call of it is (ensureModes), as the bodies
// that infer bounds are. A call met while its callee's body is being
// checked sees the modes learned so far; when the callee learns more,
// its body is checked again and so are the bodies checked on the way,
// with what they learned kept. Modes only go from borrowed to kept, so
// this ends.
//
// This step infers for a plain function's parameters of a resource
// type. A method's (its interfaces fix them), a type parameter's and a
// function value's are steps of their own, and a mode that is written
// stays as written.

// keep is what an error carries when the body it is in would keep a
// parameter that is still a borrow.
type keep struct {
	fn    *types.Func
	index int
}

// modeState is the checker's state for inferred modes.
type modeState struct {
	// vars are the variables of the parameters whose mode the body
	// being checked may learn.
	vars map[*types.Var]keep
	// decls finds a function's declaration; inferable caches whether
	// it has a parameter to infer.
	decls     map[*types.Func]declOf
	inferable map[*funcDecl]bool
	// keptAt is where a body was found to keep each parameter.
	keptAt map[*types.Param]keptAt
}

type declOf struct {
	fd *funcDecl
	p  *pkg
}

type keptAt struct {
	file string
	pos  token.Pos
}

// inferableType reports whether a parameter of type t has a mode to
// infer in this step: a resource, which moves when it is kept. A value
// is copied where it is kept and a trivial one too; a view is a borrow
// by what it is; a handle, an interface value, a function value and
// anything of a type parameter's type are other steps'.
func inferableType(t types.Type) bool {
	if t == nil || types.IsTrivial(t) || types.IsValue(t) || isView(t) {
		return false
	}
	switch types.Underlying(t).(type) {
	case *types.TypeParam, *types.Signature, *types.Ref, *types.Weak, *types.Interface, *types.Chan:
		return false
	}
	return !mentionsParam(t, func(*types.TypeParam) bool { return true })
}

// inferableParam reports whether parameter i of fd is one whose mode
// its body infers.
func inferableParam(fd *funcDecl, i int) bool {
	d := fd.decl
	if d.Body == nil || d.Receiver != nil || d.Owner != nil || d.Extern != "" || fd.obj.Builtin || fd.obj.Sig == nil {
		return false
	}
	if i >= len(d.Params) || i >= len(fd.obj.Sig.Params) {
		return false
	}
	prm := d.Params[i]
	if prm.Mode != ast.Borrow || prm.Variadic || prm.Shared {
		return false
	}
	return inferableType(fd.obj.Sig.Params[i].Type)
}

// infersModes reports whether fd has a parameter whose mode is
// inferred.
func (c *Checker) infersModes(fd *funcDecl) bool {
	if fd == nil || fd.obj == nil || fd.obj.Sig == nil {
		return false
	}
	if c.modes.inferable == nil {
		c.modes.inferable = map[*funcDecl]bool{}
	}
	if v, ok := c.modes.inferable[fd]; ok {
		return v
	}
	v := false
	for i := range fd.decl.Params {
		if inferableParam(fd, i) {
			v = true
			break
		}
	}
	c.modes.inferable[fd] = v
	return v
}

// modeParam records v as the variable of fd's parameter i, when its
// mode is inferred: a body that would keep v says so on its error.
func (c *Checker) modeParam(fd *funcDecl, i int, v *types.Var) {
	if !inferableParam(fd, i) {
		return
	}
	if c.modes.vars == nil {
		c.modes.vars = map[*types.Var]keep{}
	}
	c.modes.vars[v] = keep{fn: fd.obj, index: i}
}

// keeps marks the last error as one the body met for keeping v, a
// parameter that is still a borrow, in the function's own body and not
// in a closure of it.
func (c *Checker) keeps(v *types.Var) {
	if v == nil || len(c.errors) == 0 || c.fn == nil || v.Depth != c.fn.depth {
		return
	}
	if k, ok := c.modes.vars[v]; ok && v.Mode == ast.Borrow {
		c.errors[len(c.errors)-1].keeps = &k
	}
}

// learnModes makes kept the parameters of fd that the errors from
// index from on found its body to keep, and reports whether any is
// new.
func (c *Checker) learnModes(fd *funcDecl, from int) bool {
	learned := false
	for _, e := range c.errors[from:] {
		k := e.keeps
		if k == nil || k.fn != fd.obj || k.index >= len(fd.obj.Sig.Params) {
			continue
		}
		prm := fd.obj.Sig.Params[k.index]
		if prm.Mode != ast.Borrow {
			continue
		}
		prm.Mode = ast.Own
		if c.modes.keptAt == nil {
			c.modes.keptAt = map[*types.Param]keptAt{}
		}
		c.modes.keptAt[prm] = keptAt{file: e.File, pos: e.Pos}
		learned = true
	}
	return learned
}

// ensureModes checks fn's body now, when it infers modes and has not
// been checked, so that what uses fn reads the modes it has. A body
// that is being checked is read as far as it has learned.
func (c *Checker) ensureModes(fn *types.Func) {
	if fn == nil || fn.Pkg == nil || fn.Recv != nil {
		return
	}
	if c.modes.decls == nil {
		c.modes.decls = map[*types.Func]declOf{}
	}
	d, ok := c.modes.decls[fn]
	if !ok {
		d.fd, d.p = c.funcDeclOf(fn)
		c.modes.decls[fn] = d
	}
	if d.fd == nil || d.fd.checked || d.fd.checking || !c.infersModes(d.fd) {
		return
	}
	c.ensureBody(d.p, d.fd)
}
