package checker

import (
	"fmt"
	"path/filepath"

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
// Inferred so far: the parameters of a resource type of a function, of
// a method and of a function on a type, and a method's receiver. A
// type parameter's and a function value's are steps of their own, and
// a mode that is written stays as written.
//
// A method that stands for an interface's has the modes the interface
// says. Where a type claims the interface (implements), the interface
// decides: a parameter it keeps is kept by the method, whose body
// drops it if it does nothing else with it, and one it lends stays
// lent, so that a body that would keep it is refused as before
// (claimModes). Where a type meets an interface with no claim, its
// method's modes are its body's and are compared with the
// interface's.

// keep is what an error carries when the body it is in would keep a
// parameter that is still a borrow.
type keep struct {
	fn    *types.Func
	index int // recvIndex for the receiver
}

// recvIndex is a method's receiver, where a parameter's index goes.
const recvIndex = -1

// modeState is the checker's state for inferred modes.
type modeState struct {
	// decls finds a function's declaration; inferable caches whether
	// it has a parameter to infer.
	decls     map[*types.Func]declOf
	inferable map[*funcDecl]bool
	// into is where a variable moved into a call, by the place of the
	// move: the function called and the parameter that took it.
	into map[moveAt]movedInto
	// lent are the parameters an interface their type claims says are
	// lent: their method's body does not make them kept.
	lent map[*types.Param]bool
}

type declOf struct {
	fd *funcDecl
	p  *pkg
}

// moveAt is a move of a variable, by where it is.
type moveAt struct {
	v   *types.Var
	pos token.Pos
}

// movedInto is the call a variable moved into: fn's parameter index
// (recvIndex for the receiver) took it. fn is nil for a call of a
// function value.
type movedInto struct {
	fn    *types.Func
	name  string
	index int
}

// noteInto records, after the argument or the receiver v of a call was
// consumed at pos, that the call is where v moved.
func (c *Checker) noteInto(v *types.Var, pos token.Pos, fn *types.Func, name string, index int) {
	if v == nil || c.fn == nil || c.fn.moved[v] != pos {
		return
	}
	if c.modes.into == nil {
		c.modes.into = map[moveAt]movedInto{}
	}
	c.modes.into[moveAt{v, pos}] = movedInto{fn: fn, name: name, index: index}
}

// movedText says where v, moved at pos, went, and how to use it twice:
// "moved at line 3" with secondUse's advice, or for a move into a call
// whose callee was found to keep the value by its body, "moved into
// serve at line 3 (line 12 keeps it)", the line being the callee's
// (SYNTAX §5). There the callee's body decides, and no word at the
// call lends the value instead.
func (c *Checker) movedText(v *types.Var, pos token.Pos) (moved, advice string) {
	advice = c.secondUse(v, fmt.Sprintf("at line %d", pos.Line))
	in, ok := c.modes.into[moveAt{v, pos}]
	if !ok || in.fn == nil || in.fn.Sig == nil {
		return fmt.Sprintf("moved at line %d", pos.Line), advice
	}
	k, ok := c.info.Kept[modeOf(in.fn.Sig, in.index)]
	if !ok {
		return fmt.Sprintf("moved at line %d", pos.Line), advice
	}
	where := fmt.Sprintf("line %d", k.Pos.Line)
	if k.File != c.file {
		where = fmt.Sprintf("%s:%d", filepath.Base(k.File), k.Pos.Line)
	}
	moved = fmt.Sprintf("moved into %s at line %d (%s keeps it)", in.name, pos.Line, where)
	if t := v.Type; t != nil && !types.IsCopyable(t) {
		advice = fmt.Sprintf("%s keeps what it is given and %s cannot be copied, so %s can be used once: use it before the call, or make the call its last use", in.name, t, v.Name())
	}
	return moved, advice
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

// modeFixed names the methods the language calls by name, with the
// modes it expects: theirs are as written.
var modeFixed = map[string]bool{
	"drop": true, "equals": true, "hash": true, "compare": true,
	"format": true, "message": true, "index": true, "index_mut": true, "update": true,
	"next": true,
}

// infersIn reports whether fd is a declaration whose body says its
// modes.
func infersIn(fd *funcDecl) bool {
	d := fd.decl
	if d.Body == nil || d.Extern != "" || fd.obj.Builtin || fd.obj.Sig == nil {
		return false
	}
	return d.Receiver == nil || !modeFixed[d.Name]
}

// inferableParam reports whether parameter i of fd is one whose mode
// its body infers.
func inferableParam(fd *funcDecl, i int) bool {
	d := fd.decl
	if !infersIn(fd) || i >= len(d.Params) || i >= len(fd.obj.Sig.Params) {
		return false
	}
	prm := d.Params[i]
	if prm.Mode != ast.Borrow || prm.Variadic || prm.Shared {
		return false
	}
	return inferableType(fd.obj.Sig.Params[i].Type)
}

// inferableRecv reports whether fd is a method whose receiver's mode
// its body infers.
func inferableRecv(fd *funcDecl) bool {
	d := fd.decl
	if !infersIn(fd) || d.Receiver == nil || fd.obj.Sig.Recv == nil {
		return false
	}
	if d.Receiver.Mode != ast.Borrow || d.Receiver.Shared {
		return false
	}
	return inferableType(fd.obj.Sig.Recv.Type)
}

// modeOf is the parameter of sig that a keep's index names.
func modeOf(sig *types.Signature, index int) *types.Param {
	switch {
	case index == recvIndex:
		return sig.Recv
	case index >= 0 && index < len(sig.Params):
		return sig.Params[index]
	}
	return nil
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
	v := inferableRecv(fd)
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
	c.info.modeVars[v] = keep{fn: fd.obj, index: i}
}

// modeRecv is modeParam for a method's receiver.
func (c *Checker) modeRecv(fd *funcDecl, v *types.Var) {
	if !inferableRecv(fd) {
		return
	}
	c.info.modeVars[v] = keep{fn: fd.obj, index: recvIndex}
}

// keeps marks the last error as one the body met for keeping v, a
// parameter that is still a borrow, in the function's own body and not
// in a closure of it.
func (c *Checker) keeps(v *types.Var) {
	if v == nil || len(c.errors) == 0 || c.fn == nil || v.Depth != c.fn.depth {
		return
	}
	if k, ok := c.info.modeVars[v]; ok && v.Mode == ast.Borrow {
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
		if k == nil || k.fn != fd.obj {
			continue
		}
		prm := modeOf(fd.obj.Sig, k.index)
		if prm == nil || prm.Mode != ast.Borrow || c.modes.lent[prm] {
			continue
		}
		prm.Mode = ast.Own
		c.info.Kept[prm] = Kept{File: e.File, Pos: e.Pos}
		learned = true
	}
	return learned
}

// ensureModes checks fn's body now, when it infers modes and has not
// been checked, so that what uses fn reads the modes it has. A body
// that is being checked is read as far as it has learned.
func (c *Checker) ensureModes(fn *types.Func) {
	if fn == nil || fn.Pkg == nil {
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
	if (fn.Recv != nil || d.fd.decl.Owner != nil) && !d.p.bodies {
		// Met while the package's declarations are resolved, by a claim
		// or a bound in a signature: no body can be checked yet, and
		// what is read is what is written (claimModes, for a claim).
		return
	}
	c.ensureBody(d.p, d.fd)
}

// claimModes gives the methods of n the modes iface says, where their
// own are inferred: n claims iface, and the interface decides. A
// parameter it keeps is kept; one it lends is lent, whatever the body
// would do with it. A receiver is left to the body, since a method
// that only borrows may stand for one that is offered more.
func (c *Checker) claimModes(n *types.Named, iface *types.Interface) {
	for _, m := range iface.Methods {
		f := n.Method(m.Name)
		if f == nil || f.Sig == nil || m.Sig == nil || len(f.Sig.Params) != len(m.Sig.Params) {
			continue
		}
		fd, _ := c.funcDeclOf(f)
		if fd == nil {
			continue
		}
		for i, want := range m.Sig.Params {
			if !inferableParam(fd, i) {
				continue
			}
			prm := f.Sig.Params[i]
			switch want.Mode {
			case ast.Own:
				prm.Mode = ast.Own
			case ast.Borrow:
				if c.modes.lent == nil {
					c.modes.lent = map[*types.Param]bool{}
				}
				c.modes.lent[prm] = true
			}
		}
	}
}
