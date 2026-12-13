package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Where a value result lies (#608 step 11, docs/borrowed-results.md,
// part 2). The result of a function lies in its parameter p when every
// return gives a part of p: p itself, a field of it, an element, a
// payload, or the result of a call that lies in an argument that is
// itself a part of p. A return of anything else, a value made here or
// a part of another parameter, makes the result a value of its own.
//
// This is what `-> borrow T from p` says today, found and not written.
// It is recorded here, beside the signature, and changes nothing yet:
// a written `-> borrow T` is still what the checker and the backends
// read, and the checks of a borrowed result's returns still hold it to
// what it says. A call of a function whose result lies only by this
// inference gives an owned result, so a function that returns such a
// call's result is a value of its own here (part 2b reads the fact at
// the call). Functions of a package are checked callee first where
// they can be, so the fact comes from below, and a cycle of calls
// lies in nothing: it costs a count, never a wrong result.

// LiesIn is the parameter a function's value result lies in, and the
// line of the first return that gave a part of it.
type LiesIn struct {
	Param string
	Recv  bool
	Line  int
}

// noteLie records what the returned value op is a part of, for a
// function whose result is a value; a closure's returns are its own.
func (c *Checker) noteLie(op *operand) {
	fs := c.fn
	if fs == nil || fs.outer != nil || fs.fn == nil || fs.sig == nil || fs.sig.Result == nil {
		return
	}
	if isView(fs.sig.Result) {
		fd, _ := c.funcDeclOf(fs.fn)
		if !severalSlice(fd) {
			return
		}
	}
	if types.IsValue(fs.sig.Result) && types.IsTrivial(fs.sig.Result) {
		return
	}
	if !op.borrowed {
		// A constant owns nothing a caller could count: None, a variant
		// with no payload, a literal. It lies wherever the rest does.
		if !ownsNothing(op) {
			fs.liesNot = true
		}
		return
	}
	// A borrow joined with a value one branch made, or an or whose
	// fallback makes one, is not a part of a parameter; a constant in a
	// branch is not such a value (joinValues, orExpr). Nor is what is
	// read through a handle the parameter holds: it is in the object
	// behind the handle, which other handles may change.
	if op.lieOwns || op.viaRef || len(op.derefs) > 0 {
		fs.liesNot = true
		return
	}
	if fd, _ := c.funcDeclOf(fs.fn); lendRule(fd) && !c.lendsPart(op) {
		// A parameter returned whole is moved (step 10), not lent.
		fs.liesNot = true
		return
	}
	places := append(c.placesOf(op), op.lieAlso...)
	if len(places) == 0 {
		fs.liesNot = true
		return
	}
	for _, p := range places {
		r := borrowRoot(p.root)
		if r != nil && r.IsParam && fs.lies != nil && r != fs.lies && fs.liesOther == nil {
			fs.liesOther = r
		}
		if r != nil && !r.IsParam && !r.Borrowed && fs.liesLocal == nil {
			fs.liesLocal = r
		}
		if r == nil || !r.IsParam || (fs.lies != nil && r != fs.lies) {
			fs.liesNot = true
			return
		}
		if fs.lies == nil {
			fs.lies, fs.liesLine = r, op.pos.Line
		}
	}
}

// recordLie stores what fd's returns said, once its body is checked:
// a body checked again replaces what an earlier check found.
func (c *Checker) recordLie(fd *funcDecl, fs *funcState) {
	if fd == nil || fd.obj == nil {
		return
	}
	fd.liesBoth, fd.liesLocal = [2]string{}, ""
	if fs.lies != nil && fs.liesOther != nil {
		fd.liesBoth = [2]string{fs.lies.Name(), fs.liesOther.Name()}
	}
	if fs.liesLocal != nil {
		fd.liesLocal = fs.liesLocal.Name()
	}
	if fs.lies == nil || fs.liesNot {
		delete(c.info.Lies, fd.obj)
		return
	}
	in := LiesIn{Param: fs.lies.Name(), Line: fs.liesLine}
	if sig := fd.obj.Sig; sig != nil && sig.Recv != nil && fd.decl.Receiver != nil && fd.decl.Receiver.Name == in.Param {
		in.Recv = true
	}
	c.info.Lies[fd.obj] = in
}

// ownsNothing says whether the returned op is a constant that holds no
// buffer of its own: a literal, or an enum variant without a payload
// (None among them), written bare or qualified. A variable is never
// one, whatever its name: a local named Empty is not the variant.
func ownsNothing(op *operand) bool {
	if op.v != nil {
		return false
	}
	e := op.expr
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	name := ""
	switch x := e.(type) {
	case *ast.BasicLit:
		return true
	case *ast.Ident:
		name = x.Name
	case *ast.SelectorExpr:
		name = x.Sel
	default:
		return false
	}
	n, ok := op.typ.(*types.Named)
	if !ok {
		return false
	}
	en, ok := n.Underlying().(*types.Enum)
	if !ok {
		return false
	}
	v := en.Lookup(name)
	return v != nil && len(v.Fields) == 0
}

// Parts 2b-i and 2b-ii: a function that is not generic, extern,
// exported, a builtin or a hook has the result its body says it has.
// Its signature takes the fact, as if `-> borrow T from p` were
// written, and Func.LiesInferred says it was not: its body is checked
// again so that its returns take no count, and every direct call of
// it, checked after it (ensureModes, ensureMethod), reads the result as
// a part of its argument. The backends read the signature as they read
// a written one.
//
// A result that lies is not part of a signature's identity:
// types.Identical compares what is written. Where the function is not
// called directly, an adapter makes the result owned, which is all the
// code there reads (2b-ii):
//   - as a value, it is the closure that calls it (funcValue, adaptFn);
//   - as an interface's method, its entry in the table copies the
//     result (implements accepts it; cgen's vtable, liesOwned);
//   - called through a bound in a generic instance, the instance
//     copies the result at the call (cgen's genCall and callResult).
// A hook (an operator's, a literal's, a loop's, a map's) keeps an
// owned result: its callers find it by name and read its signature.
//
// So a caller, in this package or another, compiles and prints the
// same whether the body returns a part of its parameter or a value of
// its own, and deox doc shows `-> T` either way (TestLiesAreInvisible-
// ToCallers, in cmd/deox).
//
// A call that reads the function before its body is settled, in a
// cycle of calls, read its result as owned: the function then keeps
// that result (staleLie), which costs a count and is never wrong.

type liesState struct {
	// stale are the functions a call read before their body settled.
	stale map[*funcDecl]bool
	// refs are the package's functions each function's body names, its
	// closures' included: a cycle among them is one where a call reads a
	// function before its body settles (writtenLies).
	refs map[*types.Func]map[*types.Func]bool
}

// hooks are the methods an operator, a literal, a loop or the runtime
// calls by name (SPEC §3.1, §4.2): their callers read the result the
// signature gives without knowing which function they call.
//
// Every name the checker, the backends and the REPL look a method up
// by: an operator's (add to rem, neg, the bit operators, pow, scale and
// unscale), equality, order, hashing and formatting, an index, a loop's
// next, a literal's from_literal, a map's update, a kernel's dispatch,
// the REPL's mime_bundle, and a destructor.
var hooks = map[string]bool{
	"add": true, "sub": true, "mul": true, "div": true, "rem": true, "neg": true,
	"bitand": true, "bitor": true, "xor": true, "not": true, "shl": true, "shr": true,
	"pow": true, "scale": true, "unscale": true,
	"equals": true, "compare": true, "hash": true, "format": true, "message": true,
	"index": true, "index_mut": true, "next": true, "into_iter": true, "drop": true, "update": true,
	"zero": true, "one": true, "from_literal": true, "from_int": true, "from_float": true, "from_string": true,
	"kernel_dispatch": true, "mime_bundle": true,
}

// liesQualify says whether fd may take the result its body says.
func (c *Checker) liesQualify(fd *funcDecl) bool {
	if !liesRule(fd) && !lendRule(fd) && !slicesFrom(fd) {
		return false
	}
	if fd.obj.Sig.ResultBorrow && !fd.liesTaken && !slicesFrom(fd) {
		return false // written: what is written stays (writtenLies); a slice borrows by its type
	}
	return !c.lies.stale[fd]
}

// liesRule says whether fd is a function the rule gives the result its
// body says, written or not: one with a body, not generic and not of a
// generic type, not a hook, an export or a builtin, whose result is a
// value that is not trivial, a slice or what an arena made.
func liesRule(fd *funcDecl) bool {
	if fd == nil || fd.obj == nil || fd.decl == nil || fd.decl.Body == nil || fd.decl.Extern != "" || len(fd.decl.TypeParams) != 0 {
		return false
	}
	sig := fd.obj.Sig
	if sig == nil || sig.Result == nil || sig.ResultMut || !types.IsValue(sig.Result) || types.IsTrivial(sig.Result) || isView(sig.Result) || types.IsArenaView(sig.Result) {
		return false
	}
	if fd.decl.Name == "main" || fd.decl.Owner != nil {
		return false
	}
	for _, a := range fd.decl.Attrs {
		switch a.Name {
		case "export", "c", "js", "builtin", "test", "bench", "fuzz", "kernel", "inline":
			return false
		}
	}
	if sig.Recv != nil {
		if n, ok := derefNamed(sig.Recv.Type); !ok || len(n.Origin().TypeParams) != 0 {
			return false
		}
		if hooks[fd.decl.Name] {
			return false
		}
	}
	return true
}

// Part 5: a result that is not a value is lent. A function the value
// rule does not take, because its result is a resource or a type
// parameter, or holds one (Option[T]), or because it is generic or a
// method of a generic type, and whose every return is a part of one
// parameter it borrows, takes the borrow as if `-> borrow T from p`
// were written: LiesLent, and no adapter, since nothing can copy the
// result. A caller, the backends and deox doc read it as they read the
// written word.
//
// Where the signature was read before the body settled, the result is
// not lent: a call in a cycle (staleLie), the check that a type has an
// interface's methods (implements), and the function taken as a value
// (funcValue). Each read it as owned; the body's return of a part of
// a parameter is then refused, as it was before part 5, and nothing is
// ever dropped twice.

// lendRule says whether fd is one the lending rule may give its
// result: the value rule's functions apart, one with a body, not a
// hook, an export, a builtin or a test, whose result is not trivial, a
// slice, what an arena made or index_mut's place.
func lendRule(fd *funcDecl) bool {
	if fd == nil || fd.obj == nil || fd.decl == nil || fd.decl.Body == nil || fd.decl.Extern != "" || liesRule(fd) {
		return false
	}
	sig := fd.obj.Sig
	if sig == nil || sig.Result == nil || sig.ResultMut || isView(sig.Result) || types.IsArenaView(sig.Result) {
		return false
	}
	if types.IsValue(sig.Result) && types.IsTrivial(sig.Result) {
		return false
	}
	if fd.decl.Name == "main" || fd.decl.Owner != nil {
		return false
	}
	for _, a := range fd.decl.Attrs {
		switch a.Name {
		case "export", "c", "js", "builtin", "test", "bench", "fuzz", "kernel", "inline":
			return false
		}
	}
	if sig.Recv != nil && hooks[fd.decl.Name] {
		return false
	}
	return true
}

// lendsPart says whether op, returned owned by a function the lending
// rule may take, is a part of a parameter and not the parameter
// itself: its return asks for the lend, not for the parameter to be
// kept (step 10's move of a parameter returned whole).
func (c *Checker) lendsPart(op *operand) bool {
	fs := c.fn
	if fs == nil || fs.outer != nil || fs.fn == nil {
		return false
	}
	fd, _ := c.funcDeclOf(fs.fn)
	if !lendRule(fd) {
		return false
	}
	// A part is read from its parameter, by a field, an index or a call
	// that lends; the parameter itself, or a let that names it whole,
	// is a name with no path below it.
	if _, ok := unparenExpr(op.expr).(*ast.Ident); !ok {
		return true
	}
	if op.v != nil && fs.takenApart[op.v] {
		return false
	}
	for _, p := range c.placesOf(op) {
		if len(p.path) > 0 || p.deep {
			return true
		}
	}
	return false
}

// lendRead notes that fn's signature is read where it could not be
// read as lent: if fn's body has not settled, it will not lend.
func (c *Checker) lendRead(fn *types.Func) {
	if fn == nil {
		return
	}
	fd, _ := c.funcDeclOf(fn)
	if fd == nil || fd.checked || !(lendRule(fd) || slicesFrom(fd)) {
		return
	}
	c.staleLie(fd)
}

// learnLie gives fd's signature the result its body says, once: true
// when it did, and the body is to be checked again.
func (c *Checker) learnLie(fd *funcDecl) bool {
	if fd.liesTaken {
		// A later round of the body's check may learn that the parameter
		// is kept, or find a return that is not a part of it: the
		// result is then the body's own again, and the body is checked
		// once more. Its callers have not read it yet: they are checked
		// after it.
		in, ok := c.info.Lies[fd.obj]
		if prm := liesParam(fd.obj.Sig, in); ok && prm != nil && prm.Mode == ast.Borrow && in.Param == fd.obj.Sig.From {
			return false
		}
		if isSlice(fd.obj.Sig.Result) {
			// A slice is a borrow by its type: only which parameter it
			// views goes back to the body (part 7).
			fd.obj.Sig.From = ""
		} else {
			fd.obj.Sig.ResultBorrow, fd.obj.Sig.From = false, ""
		}
		fd.obj.LiesInferred, fd.obj.LiesLent = false, false
		fd.liesTaken = false
		c.staleLie(fd) // and it does not take one again
		return true
	}
	if slicesFrom(fd) && fd.obj.Sig.From == "" {
		return c.learnSliceFrom(fd)
	}
	if !c.liesQualify(fd) {
		return false
	}
	in, ok := c.info.Lies[fd.obj]
	if !ok {
		return false
	}
	sig := fd.obj.Sig
	// A parameter the function keeps (it drops it, moves it on) is gone
	// when it returns: what it returns of it was copied out first.
	if prm := liesParam(sig, in); prm == nil || prm.Mode != ast.Borrow {
		return false
	}
	sig.ResultBorrow, sig.From = true, in.Param
	if lendRule(fd) {
		fd.obj.LiesLent = true
	} else {
		fd.obj.LiesInferred = true
	}
	fd.liesTaken = true
	return true
}

// wholeLent refuses `-> borrow T` on a function that returns the
// parameter it names whole, of a type that is not a value (part 7): a
// function that returns a parameter whole takes it (step 10's move), so
// the word no longer says what the body does. There is no fix: a
// function that lends a part returns the part, and one that takes the
// parameter and gives it back is written without the word, and its
// callers then give it.
func (c *Checker) wholeLent(op *operand, pos token.Pos) bool {
	fs := c.fn
	if fs == nil || fs.outer != nil || fs.fn == nil || fs.sig == nil || !fs.sig.ResultBorrow || fs.sig.ResultMut || fs.sig.From == "" {
		return false
	}
	sig := fs.sig
	if types.IsValue(sig.Result) || arenaView(sig.Result) || isView(sig.Result) {
		return false
	}
	fd, _ := c.funcDeclOf(fs.fn)
	if fd == nil || fd.decl == nil {
		return false
	}
	if _, written := fd.decl.Result.(*ast.BorrowType); !written || (sig.Recv != nil && hooks[fd.decl.Name]) {
		return false
	}
	id, ok := unparenExpr(op.expr).(*ast.Ident)
	if !ok || op.v == nil || !op.v.IsParam || id.Name != sig.From {
		return false
	}
	c.errorf(pos, "%s returns its parameter %s whole: a function that returns a parameter whole takes it, and -> borrow %s does not lend it back; to lend a part, return the part and write -> %s; to take %s and give it back, write -> %s, and a call gives %s", fd.decl.Name, id.Name, sig.Result, sig.Result, id.Name, sig.Result, id.Name)
	return true
}

// writtenTrivial refuses -> borrow T on a trivial result, whose value a
// caller reads as a copy wherever it lies (part 7): the word says
// nothing, and deox fix takes it out, with its `from p`. It reports
// whether it did. A hook, a function with no body, an export and what
// an arena made keep it.
func (c *Checker) writtenTrivial(fd *funcDecl, written *ast.BorrowType) bool {
	if fd == nil || fd.obj == nil || fd.obj.Sig == nil || fd.decl.Body == nil || fd.decl.ResultMut {
		return false
	}
	sig := fd.obj.Sig
	if sig.Result == nil || !types.IsValue(sig.Result) || !types.IsTrivial(sig.Result) || types.IsArenaView(sig.Result) || isView(sig.Result) {
		return false
	}
	if sig.Recv != nil && hooks[fd.decl.Name] {
		return false
	}
	for _, a := range fd.decl.Attrs {
		switch a.Name {
		case "export", "c", "js", "builtin", "kernel":
			return false
		}
	}
	d := fd.decl
	c.file = fd.file
	fix := &token.Fix{Title: "Take out borrow: a trivial result is a copy", Edits: []token.Edit{{File: fd.file, Off: written.At.Offset, End: written.Elem.Pos().Offset}}}
	words := "-> borrow " + sig.Result.String()
	if d.From != "" {
		fix.Edits = append(fix.Edits, token.Edit{File: fd.file, Off: d.FromAt.Offset, End: d.FromEnd.Offset})
		words += " from " + d.From
	}
	c.fixf(written.At, fix, "%s's result is a %s, which a caller reads as a copy wherever it lies: %s says nothing; write -> %s", d.Name, sig.Result, words, sig.Result)
	return true
}

// Part 7: a slice result of a function that borrows several parameters
// and no receiver views the one its body's returns are all parts of:
// `from p` is read from the body, as part 5 reads a lent result, and
// with the same care for what reads the signature before the body has
// said it (staleLie, lendRead). Two parameters, a value the function
// made, or a read before the body settles leave it nothing to view, and
// the function is refused with the reason.

// slicesFrom says whether fd is such a function, whose `from` is not
// written.
func slicesFrom(fd *funcDecl) bool {
	if !severalSlice(fd) || fd.decl.From != "" {
		return false
	}
	_, written := fd.decl.Result.(*ast.BorrowType)
	return !written
}

// severalSlice says whether fd returns a slice and borrows several
// parameters and no receiver, its `from` written or not.
func severalSlice(fd *funcDecl) bool {
	if fd == nil || fd.obj == nil || fd.decl == nil || fd.decl.Body == nil || fd.obj.Sig == nil {
		return false
	}
	sig := fd.obj.Sig
	if !isSlice(sig.Result) {
		return false
	}
	if fd.decl.Receiver != nil && fd.decl.Receiver.Mode == ast.Borrow {
		return false
	}
	n := 0
	for _, prm := range sig.Params {
		if prm.Mode == ast.Borrow && (!types.IsTrivial(prm.Type) || isView(prm.Type)) {
			n++
		}
	}
	return n > 1
}

// learnSliceFrom sets fd's `from` from its body: true when it did, and
// the body is to be checked again against it. When it cannot, the
// package's check says why, once every body is checked (sayUnlent).
func (c *Checker) learnSliceFrom(fd *funcDecl) bool {
	sig := fd.obj.Sig
	in, ok := c.info.Lies[fd.obj]
	if !ok || c.lies.stale[fd] {
		return false
	}
	if prm := liesParam(sig, in); prm == nil || prm.Mode != ast.Borrow {
		return false
	}
	sig.From = in.Param
	fd.liesTaken = true
	return true
}

// unsaidCallee is the name of a function fd's body names whose slice is
// lent from a parameter its body has not said, or "": of several, the
// one declared first, so that the message is the same on every run.
func (c *Checker) unsaidCallee(fd *funcDecl) string {
	var best *funcDecl
	for g := range c.lies.refs[fd.obj] {
		gd, _ := c.funcDeclOf(g)
		if gd == nil || gd == fd || !slicesFrom(gd) || g.Sig == nil || g.Sig.From != "" {
			continue
		}
		if best == nil || gd.file < best.file || gd.file == best.file && gd.decl.At.Offset < best.decl.At.Offset {
			best = gd
		}
	}
	if best == nil {
		return ""
	}
	return best.decl.Name
}

// sayUnlent refuses, once every body of p is checked, a slice whose
// body did not say the one parameter it views, and a resource the body
// returns from two parameters: one is lent from one parameter (part 7).
// A generic result is not refused here: without the lend it is copied,
// as before part 5, for a type that is a value.
func (c *Checker) sayUnlent(p *pkg) {
	for _, fd := range p.funcs {
		if fd.obj == nil || fd.obj.Sig == nil {
			continue
		}
		sig, d := fd.obj.Sig, fd.decl
		c.file = fd.file
		switch {
		case slicesFrom(fd) && sig.From == "":
			switch {
			case fd.liesBoth[0] != "":
				c.errorf(d.At, "%s returns a part of %s on one path and of %s on another; a slice is lent from one parameter: return a List, or take the two apart", d.Name, fd.liesBoth[0], fd.liesBoth[1])
			case fd.liesLocal != "":
				c.errorf(d.At, "%s returns a slice of %s, made in this function, which does not outlive it; return a List", d.Name, fd.liesLocal)
			case c.lies.stale[fd]:
				c.errorf(d.At, "%s is called before its body says which parameter its slice views (by itself, through a cycle of calls, as an interface's method or as a value); write -> borrow %s from the parameter it views", d.Name, sig.Result)
			default:
				// A return of a call of another function whose slice is
				// still unsaid, in a cycle, waits on that one's word.
				if g := c.unsaidCallee(fd); g != "" {
					c.errorf(d.At, "%s returns a slice that %s gives, which does not yet say which parameter it views: once %s writes from, %s reads it", d.Name, g, g, d.Name)
					break
				}
				c.errorf(d.At, "%s returns a slice that is a part of none of its parameters; return a List", d.Name)
			}
		case lendRule(fd) && !fd.liesTaken && fd.liesBoth[0] != "" && !types.IsValue(sig.Result) && !mentionsParam(sig.Result, func(*types.TypeParam) bool { return true }):
			c.errorf(d.At, "%s returns a part of %s on one path and of %s on another; a resource is lent from one parameter: return a value of its own, or take the two apart", d.Name, fd.liesBoth[0], fd.liesBoth[1])
		}
	}
}

// staleLie notes that a call read fd before its body settled.
func (c *Checker) staleLie(fd *funcDecl) {
	if fd == nil || fd.liesTaken {
		return
	}
	if c.lies.stale == nil {
		c.lies.stale = map[*funcDecl]bool{}
	}
	c.lies.stale[fd] = true
}

// liesParam is the parameter of sig that in names, or nil.
func liesParam(sig *types.Signature, in LiesIn) *types.Param {
	if in.Recv {
		return sig.Recv
	}
	for _, p := range sig.Params {
		if p.Name == in.Param {
			return p
		}
	}
	return nil
}

// noteRef records that the body being checked names fn: a call, or a
// value of it, in the function or in one of its closures.
func (c *Checker) noteRef(fn *types.Func) {
	fs := c.fn
	if fs == nil || fn == nil {
		return
	}
	for fs.outer != nil {
		fs = fs.outer
	}
	if fs.fn == nil {
		return
	}
	if c.lies.refs == nil {
		c.lies.refs = map[*types.Func]map[*types.Func]bool{}
	}
	if c.lies.refs[fs.fn] == nil {
		c.lies.refs[fs.fn] = map[*types.Func]bool{}
	}
	c.lies.refs[fs.fn][fn] = true
}

// onCycle says whether fn's body reaches fn again through the functions
// the bodies name.
func (c *Checker) onCycle(fn *types.Func) bool {
	seen := map[*types.Func]bool{}
	work := []*types.Func{fn}
	for len(work) > 0 {
		f := work[len(work)-1]
		work = work[:len(work)-1]
		for g := range c.lies.refs[f] {
			if g == fn {
				return true
			}
			if !seen[g] {
				seen[g] = true
				work = append(work, g)
			}
		}
	}
	return false
}

// Part 3b: a written `-> borrow T`, and its `from p`, that the body says
// is refused, with the fix that takes the words out. The function is
// one the rule takes (liesRule), its returns are each a part of the one
// parameter the words name, which it borrows, and no call reads it
// before its body settles: it is on no cycle of calls, where the word
// is the only way to say it (staleLie). Without the words the
// signature takes the same borrow from the same parameter, and every
// caller compiles and prints the same.
//
// The words stay allowed where the rule does not reach: a generic
// function or a method of a generic type, a slice, what an arena made
// (`borrow Node` is a type), `-> mut` (index_mut), a hook, a
// function with no body, a result read through a handle, an export,
// and a cycle of calls. A trivial result waits for part 7.
func (c *Checker) writtenLies(p *pkg) {
	for _, fd := range p.funcs {
		written, ok := fd.decl.Result.(*ast.BorrowType)
		if ok && written.At.IsValid() && c.writtenTrivial(fd, written) {
			continue
		}
		if !ok || !(liesRule(fd) || lendRule(fd) || severalSlice(fd)) || fd.liesTaken || fd.obj.LiesInferred || fd.obj.LiesLent || fd.decl.ResultMut || !written.At.IsValid() {
			continue
		}
		sig := fd.obj.Sig
		in, ok := c.info.Lies[fd.obj]
		if !ok || in.Param != sig.From {
			continue
		}
		if prm := liesParam(sig, in); prm == nil || prm.Mode != ast.Borrow {
			continue
		}
		if c.onCycle(fd.obj) {
			continue
		}
		d := fd.decl
		c.file = fd.file
		fix := &token.Fix{Title: "Take out the words the body says", Edits: []token.Edit{{File: fd.file, Off: written.At.Offset, End: written.Elem.Pos().Offset}}}
		words := "-> borrow " + sig.Result.String()
		if d.From != "" {
			fix.Edits = append(fix.Edits, token.Edit{File: fd.file, Off: d.FromAt.Offset, End: d.FromEnd.Offset})
			words += " from " + d.From
		}
		c.fixf(written.At, fix, "%s returns a part of %s, as its body says at line %d: %s says it again; write -> %s, and the signature takes the borrow from the body", d.Name, in.Param, in.Line, words, sig.Result)
	}
}
