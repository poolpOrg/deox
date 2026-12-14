package checker

import (
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Capabilities (docs/capabilities.md): the authority over the world
// outside the program that a function's code can exercise. A
// capability is acquired by naming a root of the standard library, a
// function that makes a handle from a name (stdRoots, caps_roots.go);
// a handle once held is not one. A function uses what it names,
// transitively, and the code that names a root is charged for it: a
// call through an interface, a function value or a bound names
// nothing, since the code that runs was named by whoever made the
// value. The grants of deox.mod are checked against the sets in
// grants.go.

// Cap is a set of capabilities.
type Cap uint16

const (
	// CapFS is naming a file or a directory, to open, change or list it.
	CapFS Cap = 1 << iota
	// CapNet is opening a connection or a listener by address.
	CapNet
	// CapProcess is starting a process, sending a signal or installing
	// a signal handler.
	CapProcess
	// CapFFI is declaring a C function, importing a header or linking
	// a library, outside the standard library.
	CapFFI
	// CapUnsafe is an unsafe block outside the standard library.
	CapUnsafe
	// CapEnv is reading the environment, where credentials live.
	CapEnv
	// CapClock is reading the wall clock or the local time zone's
	// offset. The monotonic clock is none: it is a timer, and says
	// nothing about the world.
	CapClock
	// CapRandom is reading the system's entropy.
	CapRandom
)

// capNames are the capabilities as deox.mod spells them, in the order
// a set is written.
var capNames = []struct {
	c    Cap
	name string
}{{CapFS, "fs"}, {CapNet, "net"}, {CapEnv, "env"}, {CapProcess, "process"}, {CapClock, "clock"}, {CapRandom, "random"}, {CapFFI, "ffi"}, {CapUnsafe, "unsafe"}}

// AllCaps lists every capability, in the order a set is written.
func AllCaps() []Cap {
	out := make([]Cap, len(capNames))
	for i, n := range capNames {
		out[i] = n.c
	}
	return out
}

// String writes the set as deox.mod would: "fs net", or "none".
func (s Cap) String() string {
	var parts []string
	for _, n := range capNames {
		if s&n.c != 0 {
			parts = append(parts, n.name)
		}
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, " ")
}

// Caps is what the code of a program can reach, per function and per
// package.
type Caps struct {
	// Funcs gives each function with a declaration what it uses: those
	// of every package checked, the standard library's included.
	Funcs map[*types.Func]*FuncCaps
	// Packages gives each package what its code uses: the union over
	// its functions, with what is the package's own and no function's
	// in Names and Own: the initialisers of package-level values, link
	// lines and header imports.
	Packages map[*types.Package]*FuncCaps
}

// FuncCaps is what one function, or one package, uses, and why.
type FuncCaps struct {
	// Set is the capabilities used.
	Set Cap
	// Root marks a function of the standard library whose set is the
	// roots table's: what it names is not followed.
	Root bool
	// Names are the functions its code names, each once, at the first
	// place it does.
	Names []CapName
	// Own are what its own code does that is a capability by itself: an
	// unsafe block, a C declaration, a link line, a header import.
	Own []CapSite
	// Trust is the allow line of the root manifest that grants the
	// function's package ffi or unsafe, when the function uses what the
	// line grants of them: its callers in other packages are charged
	// the line's other capabilities instead (Charged).
	Trust   *Allow
	charged Cap
}

// trustCaps are the capabilities whose grant is a trust boundary: C
// and a raw pointer can do anything, and the line says what they do.
const trustCaps = CapFFI | CapUnsafe

// Charged is what a caller in another package is charged for naming
// the function: its set, but for a function its package's grant trusts
// with ffi or unsafe, which is charged the other capabilities of that
// grant in place of those two.
func (fc *FuncCaps) Charged() Cap {
	if fc.Trust != nil {
		return fc.charged
	}
	return fc.Set
}

// CapName is a function named at a place of a file.
type CapName struct {
	File string
	Pos  token.Pos
	Fn   *types.Func
}

// CapSite is a capability exercised where it is written.
type CapSite struct {
	File string
	Pos  token.Pos
	Cap  Cap
	What string
	// End is where an unsafe block ends, for the lines it spans.
	End token.Pos
}

// capsPass computes the sets of one package's functions.
type capsPass struct {
	c     *Checker
	p     *pkg
	std   bool
	drops *effectsPass // for the drops a value's type runs
	seen  map[*FuncCaps]map[*types.Func]bool
}

// checkCaps computes what each function of the package uses, once its
// bodies are checked and its imports' sets are known, and records it in
// Info.Caps.
func (c *Checker) checkCaps(p *pkg) {
	cp := &capsPass{c: c, p: p, std: c.dirInStd(p.Dir), drops: &effectsPass{c: c, p: p, drops: map[types.Type][]*types.Func{}}, seen: map[*FuncCaps]map[*types.Func]bool{}}
	var order []*FuncCaps
	// p.funcs holds the functions declared for parameters' defaults.
	for _, fd := range p.funcs {
		if fd.obj == nil || fd.decl == nil || c.info.Caps.Funcs[fd.obj] != nil {
			continue
		}
		fc := &FuncCaps{}
		c.info.Caps.Funcs[fd.obj] = fc
		if cp.std {
			if set, ok := stdRootOf(p.Path, fd.decl); ok {
				fc.Set, fc.Root = set, true
				continue
			}
		}
		switch {
		case fd.decl.Body != nil:
			cp.collect(fc, fd.file, fd.decl)
		case fd.decl.Extern != "" && !cp.std:
			what := "extern \"" + fd.decl.Extern + "\" fn " + fd.decl.Name
			if imp, ok := c.info.JS[fd.obj]; ok {
				// A page's JavaScript: the file the page loads it from.
				what += ", from " + imp.Module
			}
			fc.Own = append(fc.Own, CapSite{File: fd.file, Pos: fd.decl.At, Cap: CapFFI, What: what})
		}
		for _, s := range fc.Own {
			fc.Set |= s.Cap
		}
		order = append(order, fc)
	}
	pc := &FuncCaps{}
	for _, f := range p.files {
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.LinkDecl:
				if !cp.std {
					pc.Own = append(pc.Own, CapSite{File: f.Name, Pos: d.At, Cap: CapFFI, What: "link \"" + d.Lib + "\""})
				}
			case *ast.ImportDecl:
				if isHeader(d.Path) && !cp.std {
					pc.Own = append(pc.Own, CapSite{File: f.Name, Pos: d.At, Cap: CapFFI, What: "import \"" + d.Path + "\""})
				}
			}
		}
	}
	for _, vd := range p.values {
		if vd.decl.Value != nil && !vd.decl.Embedded {
			cp.walk(pc, vd.file, vd.decl.Value)
		}
	}
	for _, s := range pc.Own {
		pc.Set |= s.Cap
	}
	order = append(order, pc)
	// The least fixed point: a function uses what its callees use, so
	// that functions that call each other share their sets.
	for changed := true; changed; {
		changed = false
		for _, fc := range order {
			for _, n := range fc.Names {
				callee := c.info.Caps.Funcs[n.Fn]
				if callee == nil {
					continue
				}
				set := callee.Set
				if n.Fn.Pkg != p.Package {
					set = callee.Charged()
				}
				if fc.Set|set != fc.Set {
					fc.Set |= set
					changed = true
				}
			}
		}
	}
	trust := c.trustOf(p)
	for _, fd := range p.funcs {
		if fc := c.info.Caps.Funcs[fd.obj]; fc != nil {
			pc.Set |= fc.Set
			if b := trust.trusted(); fc.Set&b != 0 && !fc.Root {
				fc.Trust, fc.charged = trust, fc.Set&^b|trust.Set&^trustCaps
			}
		}
	}
	c.info.Caps.Packages[p.Package] = pc
}

// trustOf returns the allow line that grants package p ffi or unsafe,
// or nil. The standard library is trusted already: its own C and
// unsafe are never charged.
func (c *Checker) trustOf(p *pkg) *Allow {
	if c.module == nil || c.dirInStd(p.Dir) {
		return nil
	}
	if a, _ := c.module.GrantOf(p.Path); a.trusted() != 0 {
		return a
	}
	return nil
}

// trusted is what of ffi and unsafe the line grants; none for no line.
func (a *Allow) trusted() Cap {
	if a == nil {
		return 0
	}
	return a.Set & trustCaps
}

// collect records what a function with a body names: its body, and the
// defaults of its parameters, evaluated at each call that leaves them
// out (SYNTAX.md §5b).
func (cp *capsPass) collect(fc *FuncCaps, file string, d *ast.FuncDecl) {
	if fn := cp.c.info.Funcs[d]; fn != nil && fn.Sig != nil {
		for _, prm := range fn.Sig.Params {
			if prm.Default != nil {
				cp.name(fc, file, d.At, prm.Default)
			}
		}
	}
	cp.walk(fc, file, d.Body)
}

// walk records what the code below n names, and its unsafe blocks. A
// closure written there is part of it, called or not.
func (cp *capsPass) walk(fc *FuncCaps, file string, n any) {
	info := cp.c.info
	walkChildren(n, func(n any) bool {
		switch x := n.(type) {
		case *ast.Ident:
			if fn, ok := info.Uses[x].(*types.Func); ok {
				cp.name(fc, file, x.At, fn)
			}
		case *ast.SelectorExpr:
			if sel := info.Selections[x]; sel != nil {
				switch {
				case sel.Kind == SelMethod && sel.Method != nil && !sel.Dynamic:
					cp.name(fc, file, x.Pos(), sel.Method)
				case sel.Kind == SelPkgMember:
					if fn, ok := sel.Obj.(*types.Func); ok {
						cp.name(fc, file, x.Pos(), fn)
					}
				}
				cp.bindsOf(fc, file, x.Pos(), sel.Recv)
			}
		case *ast.CallExpr:
			cp.call(fc, file, x)
		case *ast.BinaryExpr, *ast.UnaryExpr:
			if call := info.OpCalls[x.(ast.Expr)]; call != nil {
				cp.call(fc, file, call)
			}
		case *ast.ForStmt:
			if it := info.Iters[x]; it != nil && it.Kind == IterNext && it.NextFn != nil {
				cp.name(fc, file, x.Iter.Pos(), it.NextFn)
			}
		case *ast.StructLit:
			if t := info.StructLits[x]; t != nil {
				cp.bindsOf(fc, file, x.Pos(), t)
			}
		case *ast.UnsafeStmt:
			if !cp.std {
				fc.Own = append(fc.Own, CapSite{File: file, Pos: x.At, Cap: CapUnsafe, What: "unsafe", End: x.Body.End})
			}
		case *ast.AsmStmt:
			// Inside an unsafe block, which is charged already: the
			// block is a site of its own so that an audit lists it
			// with its architectures (docs/asm.md).
			if !cp.std {
				what := "asm"
				for _, b := range x.Blocks {
					what += " " + b.Arch
				}
				fc.Own = append(fc.Own, CapSite{File: file, Pos: x.At, Cap: CapUnsafe, What: what})
			}
		}
		if e, ok := n.(ast.Expr); ok {
			if iface := info.Boxes[e]; iface != nil {
				cp.boxed(fc, file, e.Pos(), info.Types[e], iface)
			}
			if t := info.Types[e]; t != nil {
				switch n.(type) {
				case *ast.CallExpr, *ast.StructLit, *ast.ArrayLit, *ast.CollectionLit, *ast.TupleLit:
					cp.dropsOf(fc, file, e.Pos(), t)
				}
			}
		}
		if node, ok := n.(ast.Node); ok {
			if v := info.Defs[node]; v != nil && (!v.IsParam || v.Mode == ast.Own) {
				cp.dropsOf(fc, file, v.Pos(), v.Type)
			}
		}
		return true
	})
}

// call records what a call names beyond its callee's name: the
// defaults it evaluates and the methods its type arguments bring.
func (cp *capsPass) call(fc *FuncCaps, file string, x *ast.CallExpr) {
	ci := cp.c.info.Calls[x]
	if ci == nil {
		return
	}
	if ci.Fn != nil && !ci.Dynamic && ci.Static == nil {
		cp.name(fc, file, x.At, ci.Fn)
	}
	if ci.Sig != nil {
		for i, a := range ci.Args {
			if a == nil && i < len(ci.Sig.Params) && ci.Sig.Params[i].Default != nil {
				cp.name(fc, file, x.At, ci.Sig.Params[i].Default)
			}
		}
	}
	cp.binds(fc, file, x.At, ci.Binds, true)
	if ci.Recv != nil {
		cp.bindsOf(fc, file, x.At, cp.c.info.Types[ci.Recv])
	}
}

// bindsOf records the methods that the type arguments of a generic
// type bring to its bounds, as binds does for a generic function's.
func (cp *capsPass) bindsOf(fc *FuncCaps, file string, pos token.Pos, t types.Type) {
	for {
		r, ok := t.(*types.Ref)
		if !ok {
			break
		}
		t = r.Elem
	}
	n, ok := t.(*types.Named)
	if !ok || len(n.Args) == 0 {
		return
	}
	tps := n.Origin().TypeParams
	binds := map[*types.TypeParam]types.Type{}
	for i, a := range n.Args {
		if i < len(tps) {
			binds[tps[i]] = a
		}
	}
	cp.binds(fc, file, pos, binds, false)
}

// binds records, for each type parameter bound to a type the code
// chose, the methods of that type that the parameter's bounds ask for:
// the generic code calls them through the bound, which names nothing,
// so the code that chose the type is the one that names them. A type
// argument that is itself generic brings its own arguments' methods.
func (cp *capsPass) binds(fc *FuncCaps, file string, pos token.Pos, binds map[*types.TypeParam]types.Type, call bool) {
	tps := make([]*types.TypeParam, 0, len(binds))
	for tp := range binds {
		tps = append(tps, tp)
	}
	sort.Slice(tps, func(i, j int) bool { return tps[i].Index < tps[j].Index })
	for _, tp := range tps {
		arg := binds[tp]
		if _, ok := arg.(*types.TypeParam); ok {
			continue
		}
		for _, b := range tp.Bounds {
			cp.requires(fc, file, pos, b, arg, map[types.Type]bool{})
		}
		// A generic function may make a T from the type alone (a
		// decoder that reflects on its fields, a static of its bound)
		// and let it go: choosing the type at a call is making the
		// value, and its drop is charged there, as it is where a
		// value is written. A generic type's argument named by a
		// selector makes nothing.
		if call {
			cp.dropsOf(fc, file, pos, arg)
		}
		if n, ok := arg.(*types.Named); ok && len(n.Args) > 0 {
			cp.bindsOf(fc, file, pos, n)
		}
	}
}

// markerMethods are the methods of a type that generic code reaches
// through a marker bound, which lists none: ==, compare, a map's hash,
// an f-string and the arithmetic operators.
var markerMethods = []string{"equals", "compare", "hash", "format", "message", "add", "sub", "mul", "div", "rem", "neg"}

// requires names what a bound lets generic code run of the type arg
// chosen for it: the methods and statics of an interface; the methods
// of a marker; and for fields[...] or variants[...], what each
// alternative lets it run of each field's type and of the types that
// type is made of, Option[E: Decode]. That last part names what every
// alternative a field's type meets would run, not only the one it is
// read through.
func (cp *capsPass) requires(fc *FuncCaps, file string, pos token.Pos, bound, arg types.Type, seen map[types.Type]bool) {
	switch b := bound.(type) {
	case *types.Named:
		it, ok := b.Underlying().(*types.Interface)
		if !ok {
			return
		}
		if it.Marker != "" {
			for _, m := range markerMethods {
				if ref := cp.c.lookupMethod(arg, m); ref != nil && ref.fn != nil && !ref.dynamic {
					cp.name(fc, file, pos, ref.fn)
				}
			}
			return
		}
		for _, m := range it.Methods {
			if ref := cp.c.lookupMethod(arg, m.Name); ref != nil && ref.fn != nil && !ref.dynamic {
				cp.name(fc, file, pos, ref.fn)
			}
		}
		if n, ok := arg.(*types.Named); ok {
			for _, m := range it.Statics {
				if fn := n.AssocFunc(m.Name); fn != nil {
					cp.name(fc, file, pos, fn)
				}
			}
		}
	case *types.FieldsBound:
		var reqs []types.Type
		var collect func(t types.Type)
		collect = func(t types.Type) {
			switch x := t.(type) {
			case *types.Pattern:
				for _, a := range x.Args {
					if tp, ok := a.(*types.TypeParam); ok {
						for _, ab := range tp.Bounds {
							collect(ab)
						}
					}
				}
			case *types.Named, *types.FieldsBound:
				reqs = append(reqs, x)
			}
		}
		for _, alt := range b.Alts {
			for _, r := range alt {
				collect(r)
			}
		}
		var field func(t types.Type)
		field = func(t types.Type) {
			if t == nil || seen[t] {
				return
			}
			seen[t] = true
			for _, r := range reqs {
				cp.requires(fc, file, pos, r, t, seen)
			}
			if n, ok := t.(*types.Named); ok {
				for _, a := range n.Args {
					field(a)
				}
			}
		}
		n, ok := arg.(*types.Named)
		if !ok {
			return
		}
		switch u := n.Underlying().(type) {
		case *types.Struct:
			for _, f := range u.Fields {
				field(f.Type)
			}
		case *types.Enum:
			for _, v := range u.Variants {
				for _, f := range v.Fields {
					field(f.Type)
				}
			}
		}
	}
}

// boxed records the methods a conversion of a value of type t to the
// interface iface names: those of t that the interface has, which a
// call through the interface value runs.
func (cp *capsPass) boxed(fc *FuncCaps, file string, pos token.Pos, t types.Type, iface *types.Named) {
	it, ok := iface.Underlying().(*types.Interface)
	if !ok || t == nil {
		return
	}
	for _, m := range it.Methods {
		if ref := cp.c.lookupMethod(t, m.Name); ref != nil && ref.fn != nil && !ref.dynamic {
			cp.name(fc, file, pos, ref.fn)
		}
	}
	cp.bindsOf(fc, file, pos, t)
}

// dropsOf records the drops that dropping a value of type t runs.
func (cp *capsPass) dropsOf(fc *FuncCaps, file string, pos token.Pos, t types.Type) {
	if t == nil {
		return
	}
	for _, d := range cp.drops.dropsOf(t) {
		cp.name(fc, file, pos, d)
	}
}

// name records that the code names fn, once per function.
func (cp *capsPass) name(fc *FuncCaps, file string, pos token.Pos, fn *types.Func) {
	if fn == nil {
		return
	}
	seen := cp.seen[fc]
	if seen == nil {
		seen = map[*types.Func]bool{}
		cp.seen[fc] = seen
	}
	if seen[fn] {
		return
	}
	seen[fn] = true
	fc.Names = append(fc.Names, CapName{file, pos, fn})
}

// capKey is how the roots table names a function of a package: its
// name, after its receiver's or owner's type and a dot for a method or
// an associated function.
func capKey(d *ast.FuncDecl) string {
	switch {
	case d.Receiver != nil:
		return receiverName(d.Receiver.Type) + "." + d.Name
	case d.Owner != nil:
		return namedLast(d.Owner) + "." + d.Name
	}
	return d.Name
}

// stdRootOf returns the set the roots table gives the function d of
// the standard package path, and whether the table lists it.
func stdRootOf(path string, d *ast.FuncDecl) (Cap, bool) {
	set, ok := stdRootIndex()[path+":"+capKey(d)]
	return set, ok
}
