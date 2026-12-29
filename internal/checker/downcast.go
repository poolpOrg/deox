package checker

import (
	"fmt"
	"path/filepath"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// downcast checks x as? T (SPEC §3.1, "Recovering the concrete type"):
// x an interface value, T a concrete type that implements x's
// interface, or a type parameter whose instances are checked where they
// are made. The result is an Option[T] that borrows from the box x
// holds, as List.get's does from the list: nothing is moved or copied
// (§2.9), and the borrow cannot outlive x.
func (c *Checker) downcast(callee *operand, e *ast.CallExpr) *operand {
	t := callee.typ
	x := c.valueExpr(e.Args[0].Value, nil, "downcast")
	if x.mode == invalid {
		return x
	}
	if t == types.Typ[types.Invalid] {
		return c.invalidOp(e.At)
	}
	iface, ok := dynamicIface(x.typ)
	if !ok {
		c.errorf(e.Args[0].Value.Pos(), "as? reads the concrete type an interface value holds, and this value's type, %s, is known already; write a match, or `as` for a conversion", x.typ)
		return c.invalidOp(e.At)
	}
	if n, isNamed := t.(*types.Named); isNamed {
		if n.Origin() == c.optionType || n.Origin() == c.resultType {
			c.errorf(e.At, "as? %s: a downcast is already an Option, of the concrete type the box may hold; write as? %s", t, n.Args[0])
			return c.invalidOp(e.At)
		}
	}
	switch tt := t.(type) {
	case *types.TypeParam:
		// Checked per instance (checkDowncastInstances).
		if fn := c.enclosingFunc(); fn != nil {
			if c.downcastParams == nil {
				c.downcastParams = map[*types.Func][]downcastParam{}
			}
			c.downcastParams[fn] = appendUnique(c.downcastParams[fn], downcastParam{tp: tt, iface: iface, at: e.At, file: c.file, pkg: c.currentPkg()})
		}
	default:
		if j, isIface := dynamicIface(t); isIface {
			if !c.ifaceDowncast(iface, j, e.At) {
				return c.invalidOp(e.At)
			}
			break
		}
		if missing, ok := c.implements(t, iface); !ok {
			c.errorf(e.At, "as? %s is never Some: %s does not implement %s (%s), so no %s value holds one", t, t, iface, missing, iface)
			return c.invalidOp(e.At)
		}
		if types.UnitKeyString(t) != types.KeyString(t) {
			c.errorf(e.At, "as? %s: %s carries units, and a box keeps none (its type id is the type's without them); downcast to the type without units, then convert", t, t)
			return c.invalidOp(e.At)
		}
		if why := secretDowncast(t, c.currentPkg()); why != "" {
			c.errorf(e.At, "as? %s: %s; a value with @secret fields is read out of a box only in its own package (SPEC §3.8)", t, why)
			return c.invalidOp(e.At)
		}
	}
	opt := c.optionType.Instantiate([]types.Type{t})
	c.info.Calls[e] = &CallInfo{Kind: CallConversion, ConvType: t, Args: []ast.Expr{e.Args[0].Value}, Conv: "downcast"}
	// The result borrows from x's box, as a builtin's borrowed result
	// does from its argument (call, ResultBorrow).
	res := &operand{mode: value, typ: opt, pos: e.At, borrowed: true}
	res.endPath(x)
	res.xlNode, res.xlKey = nil, ""
	if res.srcs == nil {
		res.srcs = c.placesOf(res)
	}
	res.srcs = deepPlaces(res.srcs)
	res.tempRef = x.tempRef || x.mixed || (x.v == nil && x.srcs == nil && !x.borrowed)
	return res
}

// ifaceDowncast checks x as? J for an interface J (SPEC §3.1): whether
// the concrete type in x's box implements J, which x's interface does
// not promise. J is not generic, since a finder's cases are made for
// the interfaces the whole program names; and J has a method x's
// interface lacks, or the value is a J already and is passed where
// one is wanted. The J is recorded, with the package asking, for the
// finders (Info.DowncastIfaces).
func (c *Checker) ifaceDowncast(iface, j *types.Named, at token.Pos) bool {
	if j.Origin() == iface.Origin() {
		c.errorf(at, "the value is a %s already: as? %s is always Some; use the value", iface, j)
		return false
	}
	if len(j.Args) > 0 || len(j.Origin().TypeParams) > 0 {
		c.errorf(at, "as? %s: a generic interface is not a downcast's target, since which of its instances a type implements is known only where each is made; downcast to the concrete type, or to an interface that is not generic", j)
		return false
	}
	if _, ok := c.implements(iface, j); ok {
		c.errorf(at, "as? %s is always Some: %s has %s's methods, so the value is passed where a %s is wanted as it is", j, iface, j, j)
		return false
	}
	pkgs := c.info.DowncastIfaces[j]
	if pkgs == nil {
		pkgs = map[*types.Package]bool{}
		c.info.DowncastIfaces[j] = pkgs
	}
	pkgs[c.currentPkg()] = true
	return true
}

// dynamicIface returns the interface t is, when a value of type t is a
// box with a method table: an interface that is not a marker.
func dynamicIface(t types.Type) (*types.Named, bool) {
	n, ok := t.(*types.Named)
	if !ok {
		return nil, false
	}
	it, ok := n.Underlying().(*types.Interface)
	if !ok || it.Marker != "" {
		return nil, false
	}
	return n, true
}

// SecretDowncast is secretDowncast for code generation, which checks
// each instance's T again where it is made concrete: an instance made
// by boxing a generic type, or through another generic function, has
// no call of its own for checkDowncastInstances to see.
func SecretDowncast(t types.Type, pkg *types.Package) string { return secretDowncast(t, pkg) }

// secretDowncast says why code in pkg may not read a T out of a box, or
// "": T, or a value T holds by value, has a field marked @secret, and
// pkg is not that type's package.
func secretDowncast(t types.Type, pkg *types.Package) string {
	var why string
	var walk func(t types.Type, seen map[*types.Named]bool) bool
	walk = func(t types.Type, seen map[*types.Named]bool) bool {
		switch x := t.(type) {
		case *types.Named:
			if seen[x] {
				return false
			}
			seen[x] = true
			if x.Obj == nil || x.Obj.Pkg != pkg {
				// The declaration's own fields too, not only the
				// instance's: an instance's are rebuilt (types.Subst),
				// and a flag a rebuild loses must not let a secret out.
				for _, u := range []types.Type{x.Underlying(), x.Origin().Underlying()} {
					st, ok := u.(*types.Struct)
					if !ok {
						continue
					}
					for _, f := range st.Fields {
						if f.Secret {
							why = fmt.Sprintf("%s's field %s is @secret", x, f.Name)
							return true
						}
					}
				}
			}
			return walk(x.Underlying(), seen)
		case *types.Struct:
			for _, f := range x.Fields {
				if walk(f.Type, seen) {
					return true
				}
			}
		case *types.Array:
			return walk(x.Elem, seen)
		case *types.Tuple:
			for _, e := range x.Elems {
				if walk(e, seen) {
					return true
				}
			}
		case *types.Enum:
			for _, v := range x.Variants {
				for _, f := range v.Fields {
					if walk(f.Type, seen) {
						return true
					}
				}
			}
		}
		return false
	}
	walk(t, map[*types.Named]bool{})
	return why
}

// downcastParam is x as? T written in a generic function for one of its
// type parameters: each instance's T is checked where the instance is
// made, by the rules a concrete T is checked by where it is written.
type downcastParam struct {
	tp    *types.TypeParam
	iface *types.Named
	at    token.Pos
	file  string // the file at is in
	pkg   *types.Package
}

// instCall is a call that makes an instance of a generic function, and
// the function it is written in.
type instCall struct {
	fn     *types.Func
	binds  map[*types.TypeParam]types.Type
	at     token.Pos
	file   string // the file at is in
	caller *types.Func
	// closures are the closure literals passed for a parameter of a bare
	// type parameter: what they capture of a private caller's own type
	// parameters is asked the effects that type parameter is bounded by,
	// as the caller's T passed on is (learnEffectBounds, #2228).
	closures []instClosure
}

// instClosure is a closure literal passed for a parameter of the bare
// type parameter tp.
type instClosure struct {
	tp  *types.TypeParam
	lit *ast.FuncLit
}

// instanceBinds is what a call binds the callee's type parameters to:
// its own, and, for a method of a generic type, the receiver's, which
// the method's body reads as its own T (W[keys.Key]{..}.pick(v) makes
// pick's instance for keys.Key).
func (c *Checker) instanceBinds(callee *operand, binds map[*types.TypeParam]types.Type) map[*types.TypeParam]types.Type {
	fn := callee.fn
	if fn == nil || fn.Sig == nil || fn.Sig.Recv == nil || callee.recv == nil {
		return binds
	}
	decl, ok := derefNamed(fn.Sig.Recv.Type)
	if !ok {
		return binds
	}
	actual, ok := derefNamed(callee.recv.typ)
	if !ok || actual.Origin() != decl.Origin() || len(actual.Args) != len(decl.Args) {
		return binds
	}
	var out map[*types.TypeParam]types.Type
	for i, a := range decl.Args {
		tp, isParam := a.(*types.TypeParam)
		if !isParam {
			continue
		}
		if out == nil {
			out = make(map[*types.TypeParam]types.Type, len(binds)+len(decl.Args))
			for k, v := range binds {
				out[k] = v
			}
		}
		out[tp] = actual.Args[i]
	}
	if out == nil {
		return binds
	}
	return out
}

// recordBoxInstances records the instances a value of a generic type
// makes when it is boxed into the interface it: the table names the
// type's methods for its type arguments, with no call of their own.
func (c *Checker) recordBoxInstances(t types.Type, it *types.Interface, at token.Pos) {
	actual, ok := derefNamed(t)
	if !ok || len(actual.Args) == 0 {
		return
	}
	for _, m := range it.Methods {
		f := actual.Method(m.Name)
		if f == nil || f.Sig == nil || f.Sig.Recv == nil {
			continue
		}
		c.recordInstance(f, c.instanceBinds(&operand{fn: f, recv: &operand{typ: t}}, nil), at)
	}
}

// enclosingFunc is the declared function the code being checked is in:
// a closure's T is the generic function's around it.
func (c *Checker) enclosingFunc() *types.Func {
	for fs := c.fn; fs != nil; fs = fs.outer {
		if fs.fn != nil {
			return fs.fn
		}
	}
	return nil
}

func (c *Checker) recordInstance(fn *types.Func, binds map[*types.TypeParam]types.Type, at token.Pos) *instCall {
	if len(binds) == 0 {
		return nil
	}
	caller := c.enclosingFunc()
	c.instCalls = append(c.instCalls, instCall{fn: fn, binds: binds, at: at, file: c.file, caller: caller})
	return &c.instCalls[len(c.instCalls)-1]
}

// noteClosures records on ic the closure literals passed for params of
// a bare type parameter that the callee keeps.
func noteClosures(ic *instCall, params []*types.Param, bound []ast.Expr) {
	if ic == nil {
		return
	}
	for i, p := range params {
		tp, ok := p.Type.(*types.TypeParam)
		if !ok || p.Mode != ast.Own || i >= len(bound) || bound[i] == nil {
			// A borrowed T is not dropped by the callee.
			continue
		}
		if lit, ok := unparenExpr(bound[i]).(*ast.FuncLit); ok {
			ic.closures = append(ic.closures, instClosure{tp, lit})
		}
	}
}

// checkDowncastInstances checks each instance's T of an x as? T written
// for a type parameter, where the instance is made: T implements the
// interface, and is no value with @secret fields read outside its
// package. A T bound to the caller's own type parameter carries the
// question to the caller's instances.
func (c *Checker) checkDowncastInstances() {
	if len(c.downcastParams) == 0 {
		return
	}
	for changed := true; changed; {
		changed = false
		for _, ic := range c.instCalls {
			for _, dp := range c.downcastParams[ic.fn] {
				b, ok := ic.binds[dp.tp]
				if !ok {
					continue
				}
				if tp, isParam := b.(*types.TypeParam); isParam {
					if ic.caller == nil {
						continue
					}
					next := downcastParam{tp: tp, iface: dp.iface, at: dp.at, file: dp.file, pkg: dp.pkg}
					before := len(c.downcastParams[ic.caller])
					c.downcastParams[ic.caller] = appendUnique(c.downcastParams[ic.caller], next)
					changed = changed || len(c.downcastParams[ic.caller]) != before
				}
			}
		}
	}
	seen := map[string]bool{}
	for _, ic := range c.instCalls {
		for _, dp := range c.downcastParams[ic.fn] {
			b, ok := ic.binds[dp.tp]
			if !ok {
				continue
			}
			if _, isParam := b.(*types.TypeParam); isParam {
				continue
			}
			why := ""
			if _, isIface := dynamicIface(b); isIface {
				why = "as? to an interface through a type parameter is not built; write as? with the interface named"
			} else if missing, ok := c.implements(b, dp.iface); !ok {
				why = fmt.Sprintf("%s does not implement %s (%s)", b, dp.iface, missing)
			} else if types.UnitKeyString(b) != types.KeyString(b) {
				why = fmt.Sprintf("%s carries units, and a box keeps none", b)
			} else if s := secretDowncast(b, dp.pkg); s != "" {
				why = s + "; a value with @secret fields is read out of a box only in its own package (SPEC §3.8)"
			}
			key := fmt.Sprint(ic.at, dp.at, b)
			if why == "" || seen[key] {
				continue
			}
			seen[key] = true
			// Reported where the instance is made, in its own file, and
			// naming the as? by its file too: the pass runs after every
			// file, when c.file is the last one checked.
			saved := c.file
			c.file = ic.file
			c.errorf(ic.at, "this instance of %s has %s for %s, whose as? %s at %s:%s is refused: %s", ic.fn.Name(), b, dp.tp, dp.tp, filepath.Base(dp.file), dp.at, why)
			c.file = saved
		}
	}
}

func appendUnique(ps []downcastParam, p downcastParam) []downcastParam {
	for _, q := range ps {
		if q.tp == p.tp && q.at == p.at && q.file == p.file {
			return ps
		}
	}
	return append(ps, p)
}
