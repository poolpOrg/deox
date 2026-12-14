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
// Inferred: the parameters of a function, of a method and of a
// function on a type, and a method's receiver, where the type is a
// resource, a type parameter's or one that mentions one, a function
// value's, an interface value's or a handle's; and a closure's own
// parameters, where no type the closure
// is given to says the mode (litMode). A parameter is kept, besides
// the ways above, when a closure that outlives the call captures it,
// and when a let that gave it another name, bound it to a variable
// that changes or took it apart leads to one of them (boundFrom). A
// channel's stays lent, being copied where it is kept, and a mode that
// is written stays as written.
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
	// lit is set, and fn is nil, for a closure's parameter.
	lit *ast.FuncLit
}

// recvIndex is a method's receiver, where a parameter's index goes.
const recvIndex = -1

// modeState is the checker's state for inferred modes.
type modeState struct {
	// decls finds a function's declaration; inferable caches whether
	// it has a parameter to infer.
	decls     map[*types.Func]declOf
	inferable map[*funcDecl]bool
	// lits are the parameters of each closure that its body was found
	// to keep, by index: a closure has no declaration to hold them, and
	// its body is checked again with the function's it is written in.
	lits map[*ast.FuncLit]map[int]bool
	// from gives a local that a let bound to a parameter still lent,
	// whole or taken apart by a pattern, that parameter: what keeps
	// the local keeps the parameter.
	from map[*types.Var]*types.Var
	// drops are the moves that are a drop(x) (dropcall.go).
	drops map[moveAt]bool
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
	if c.modes.drops[moveAt{v, pos}] {
		// drop(x): said as what it is, with what can be done about it.
		return fmt.Sprintf("dropped at line %d", pos.Line), fmt.Sprintf("drop(%s) ends %s there: use it before, or take the drop out and %s lives to the end of its scope", v.Name(), v.Name(), v.Name())
	}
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
		advice = fmt.Sprintf("%s keeps what it is given and %s, so %s can be used once: use it before the call, or make the call its last use", in.name, cannotCopy(t), v.Name())
	}
	return moved, advice
}

// inferableType reports whether a parameter of type t has a mode to
// infer: a resource, which moves when it is kept, a function value,
// which owns what it captured, a type parameter's type or one that
// mentions one, which is a resource in some instance, an interface
// value, which owns what it boxes, and a handle, of which a second is
// made only by asking (h.copy()). A value is copied where it is kept
// and a trivial one too; a view is a borrow by what it is; a channel
// is copied where it is kept.
func inferableType(t types.Type) bool {
	if t == nil || types.IsTrivial(t) || types.IsCopiedWhereTaken(t) || isView(t) {
		return false
	}
	if _, ok := types.Underlying(t).(*types.Chan); ok {
		return false
	}
	return true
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

// litMode is the mode of parameter i of the closure e, whose variable
// is v, where no mode is written and no type the closure is given to
// says one: kept when its body was found to keep it, and otherwise a
// borrow that the body may yet be found to keep (SPEC §2.9).
func (c *Checker) litMode(e *ast.FuncLit, i int, v *types.Var) ast.Mode {
	if !inferableType(v.Type) {
		return ast.Borrow
	}
	if c.modes.lits[e][i] {
		return ast.Own
	}
	c.info.modeVars[v] = keep{lit: e, index: i}
	return ast.Borrow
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
	if p, ok := c.modes.from[v]; ok {
		v = p
	}
	if v == nil || len(c.errors) == 0 || c.fn == nil || v.Depth != c.fn.depth {
		return
	}
	if k, ok := c.info.modeVars[v]; ok && v.Mode == ast.Borrow {
		c.errors[len(c.errors)-1].keeps = &k
	}
}

// unkeepValues lends again the parameters of fd that its body was
// found to keep and whose type has since become a value: a type
// parameter the body was found to need copyable (#608 step 14), by
// using the parameter a second time. A value is copied where it is
// kept, so the body needs no more than a borrow, and the caller keeps
// its own; the next check of the body sees a value and infers no mode.
func (c *Checker) unkeepValues(fd *funcDecl) bool {
	sig := fd.obj.Sig
	if sig == nil {
		return false
	}
	changed := false
	lend := func(prm *types.Param) {
		if prm == nil || prm.Mode != ast.Own || inferableType(prm.Type) {
			return
		}
		if _, inferred := c.info.Kept[prm]; !inferred {
			return
		}
		prm.Mode = ast.Borrow
		delete(c.info.Kept, prm)
		changed = true
	}
	lend(sig.Recv)
	for _, prm := range sig.Params {
		lend(prm)
	}
	return changed
}

// boundFrom records that the let of pattern pat binds the parameter
// of op, lent so far, or its parts: a body that keeps one of the names
// keeps the parameter, which the let then moves or takes apart.
func (c *Checker) boundFrom(pat ast.Pattern, op *operand) {
	if op == nil || !op.borrowed || op.field || op.v == nil || !op.v.IsParam {
		return
	}
	if _, ok := c.info.modeVars[op.v]; !ok {
		return
	}
	bind := func(n any) bool {
		if bp, ok := n.(*ast.BindPat); ok {
			if v := c.info.Defs[bp]; v != nil && v.Borrowed {
				if c.modes.from == nil {
					c.modes.from = map[*types.Var]*types.Var{}
				}
				c.modes.from[v] = op.v
			}
		}
		return true
	}
	bind(pat)
	walkChildren(pat, bind)
}

// learnModes makes kept the parameters of fd that the errors from
// index from on found its body to keep, and reports whether any is
// new. An error it learns from teaches no bound: it is the same error
// that asks `copyable` of a type parameter whose value is kept, and a
// parameter that is kept needs none.
func (c *Checker) learnModes(fd *funcDecl, from int) bool {
	learned := false
	for _, e := range c.errors[from:] {
		k := e.keeps
		if k != nil && k.lit != nil {
			if !c.modes.lits[k.lit][k.index] {
				if c.modes.lits == nil {
					c.modes.lits = map[*ast.FuncLit]map[int]bool{}
				}
				if c.modes.lits[k.lit] == nil {
					c.modes.lits[k.lit] = map[int]bool{}
				}
				c.modes.lits[k.lit][k.index] = true
				learned = true
			}
			e.needs = nil
			continue
		}
		if k == nil || k.fn != fd.obj {
			continue
		}
		prm := modeOf(fd.obj.Sig, k.index)
		if prm != nil && prm.Mode == ast.Own {
			// Kept already, by an error before this one in the same
			// check: a second path that keeps it teaches no bound
			// either.
			if _, inferred := c.info.Kept[prm]; inferred {
				e.needs = nil
			}
			continue
		}
		if prm == nil || prm.Mode != ast.Borrow || c.modes.lent[prm] {
			continue
		}
		prm.Mode = ast.Own
		c.staleRead(fd.obj, fd.file)
		c.info.Kept[prm] = Kept{File: e.File, Pos: e.Pos}
		learned = true
		// The body keeps the parameter, so the value moves in, and the
		// error no longer says that its type must be one that is
		// copied (#608 step 14): a use of it after the move does.
		e.needs = nil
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
	c.noteRef(fn)
	if d.fd != nil && d.fd.checking {
		c.staleLie(d.fd)
	}
	if d.fd == nil || d.fd.checked || d.fd.checking || !(c.infersModes(d.fd) || c.liesQualify(d.fd)) {
		return
	}
	if (fn.Recv != nil || d.fd.decl.Owner != nil) && !d.p.bodies {
		// Met while the package's declarations are resolved, by a claim
		// or a bound in a signature: no body can be checked yet, and
		// what is read is what is written (claimModes, for a claim). A
		// body that reads it then is a probe, undone (inferBody); one
		// that is not is noted, for the tripwire (staleRead).
		c.declined(fn, d.p)
		return
	}
	c.inferBody(d.p, d.fd)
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

// hasFuncLit reports whether d's body writes a closure: its
// parameters' modes are learned with the body's.
func hasFuncLit(d *ast.FuncDecl) bool {
	if d == nil || d.Body == nil {
		return false
	}
	found := false
	walkChildren(d.Body, func(n any) bool {
		if _, ok := n.(*ast.FuncLit); ok {
			found = true
		}
		return !found
	})
	return found
}
