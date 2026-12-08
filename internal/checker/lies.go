package checker

import (
	"regexp"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/lexer"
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
	if fs == nil || fs.outer != nil || fs.fn == nil || fs.sig == nil || fs.sig.Result == nil || !types.IsValue(fs.sig.Result) || types.IsTrivial(fs.sig.Result) {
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
	// branch is not such a value (joinValues, orExpr).
	if op.lieOwns {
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

// Part 2b-i: a function whose every use is a direct call by name has
// the result its body says it has. Its signature takes the fact, as if
// `-> borrow T from p` were written: its body is checked again so that
// its returns take no count, and every call of it, checked after it
// (ensureModes, ensureMethod), reads the result as a part of its
// argument, as for a written one. The backends read the signature as
// they read a written one.
//
// Only such a function: one that is taken as a value, put in an
// interface's method table, called through an operator or a literal's
// hook, exported or extern, would be called by code that reads its
// result as owned and drops it. A result that lies is not part of a
// signature's identity (types.Identical compares only what is
// written); nothing compares these signatures with another, since none
// of these uses can reach them. The rest wait for an adapter (2b-ii).
//
// A call that reads the function before its body is settled, in a
// cycle of calls, read its result as owned: the function then keeps
// that result (staleLie), which costs a count and is never wrong.

type liesState struct {
	// named are, per package, the names its sources write anywhere but
	// right before a call's ( or a generic call's [: a function so
	// named may be taken as a value, and is left out.
	named map[*pkg]map[string]bool
	// iface are the names any interface in the sources read declares a
	// method under, with the hooks of operators and literals: a method
	// so named may stand for one, and is left out.
	iface   map[string]bool
	ifaceOf int
	// stale are the functions a call read before their body settled.
	stale map[*funcDecl]bool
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
	if fd == nil || fd.obj == nil || fd.decl == nil || fd.decl.Body == nil || fd.decl.Pub || fd.decl.Extern != "" || len(fd.decl.TypeParams) != 0 {
		return false
	}
	sig := fd.obj.Sig
	if sig == nil || sig.Result == nil || sig.ResultMut || !types.IsValue(sig.Result) || types.IsTrivial(sig.Result) || isView(sig.Result) || types.IsArenaView(sig.Result) {
		return false
	}
	if sig.ResultBorrow && !fd.liesTaken {
		return false // written: what is written stays
	}
	if c.lies.stale[fd] || fd.decl.Name == "main" || fd.decl.Owner != nil {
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
		if hooks[fd.decl.Name] || c.ifaceNames()[fd.decl.Name] {
			return false
		}
	}
	p := c.pkgOf(fd)
	if p == nil || c.namedOutsideCalls(p)[fd.decl.Name] {
		return false
	}
	return true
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
		fd.obj.Sig.ResultBorrow, fd.obj.Sig.From = false, ""
		fd.liesTaken = false
		c.staleLie(fd) // and it does not take one again
		return true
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
	fd.liesTaken = true
	return true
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

// pkgOf is the package fd is declared in.
func (c *Checker) pkgOf(fd *funcDecl) *pkg {
	_, p := c.funcDeclOf(fd.obj)
	return p
}

// namedOutsideCalls reads p's sources once: each identifier that is not
// followed by ( nor by [ (type arguments before a call's parenthesis).
func (c *Checker) namedOutsideCalls(p *pkg) map[string]bool {
	if out, ok := c.lies.named[p]; ok {
		return out
	}
	out := map[string]bool{}
	for _, f := range p.files {
		src, ok := c.srcs[f.Name]
		if !ok {
			out["*"] = true // nothing to read: nothing qualifies
			continue
		}
		toks, _ := lexer.All(src)
		for i, t := range toks {
			if t.Kind == token.FSTRING {
				// An interpolation is code the lexer keeps inside the
				// string: every name in it not before a call counts.
				for _, m := range fstringNames.FindAllStringSubmatch(t.Lit, -1) {
					out[m[1]] = true
				}
				continue
			}
			if t.Kind != token.IDENT {
				continue
			}
			if i+1 < len(toks) && (toks[i+1].Kind == token.LPAREN || toks[i+1].Kind == token.LBRACK) {
				continue
			}
			out[t.Lit] = true
		}
	}
	if out["*"] {
		for _, fd := range p.funcs {
			if fd.decl != nil {
				out[fd.decl.Name] = true
			}
		}
	}
	if c.lies.named == nil {
		c.lies.named = map[*pkg]map[string]bool{}
	}
	c.lies.named[p] = out
	return out
}

// ifaceNames reads every source read so far for the methods interfaces
// declare: the identifier after fn inside an interface's braces.
func (c *Checker) ifaceNames() map[string]bool {
	if c.lies.iface != nil && c.lies.ifaceOf == len(c.srcs) {
		return c.lies.iface
	}
	out := map[string]bool{}
	for _, src := range c.srcs {
		toks, _ := lexer.All(src)
		depth, in := 0, false
		for i, t := range toks {
			switch {
			case t.Kind == token.IDENT && t.Lit == "interface":
				in, depth = true, 0
			case in && t.Kind == token.LBRACE:
				depth++
			case in && t.Kind == token.RBRACE:
				depth--
				if depth == 0 {
					in = false
				}
			case in && depth == 1 && t.Kind == token.FN && i+1 < len(toks) && toks[i+1].Kind == token.IDENT:
				out[toks[i+1].Lit] = true
			}
		}
	}
	c.lies.iface, c.lies.ifaceOf = out, len(c.srcs)
	return out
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

// fstringNames finds, in an f-string's text, each name not followed by
// ( or [: the names its interpolations read. Words of the text count
// too, which leaves out a function so named: a count, never a mistake.
var fstringNames = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_]*)(?:\s*(?:[^A-Za-z0-9_(\[\s]|$)|\s+[A-Za-z_])`)
