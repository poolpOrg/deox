package checker

import (
	"math/big"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// Constants where a constant is required (docs/consteval.md, step 6):
// an array length may name a const of an integer type, [block_size]u8.
// Its value is computed while declarations are typed. A length met
// while the package's types and signatures are being resolved waits,
// as a pending length on the array, until they are: then each pending
// const is evaluated, checking on demand its initialiser, the bodies
// it calls and the values it reads, and every array of that length is
// given it. A length met later, in a body or in another package, is
// computed where it is met. A const whose value needs the type it is
// the length of is a cycle, refused with the chain.

type lenState struct {
	done   map[*types.Var]int64
	failed map[*types.Var]bool
	// failedAt is the index of the error that made each const fail: a
	// body whose check is undone takes its errors with it, and the
	// const is then computed, and refused, again (unfail).
	failedAt map[*types.Var]int
	pending  map[*types.Var]*types.PendingLen
	order    []*types.Var // the pending consts, in the order they were met
	stack    []*types.Var // the consts being evaluated, outermost first
	// resolving is the package whose types and signatures are being
	// resolved, where a length waits.
	resolving *pkg
}

func (c *Checker) lenState() *lenState {
	if c.lens == nil {
		c.lens = &lenState{done: map[*types.Var]int64{}, failed: map[*types.Var]bool{}, failedAt: map[*types.Var]int{}, pending: map[*types.Var]*types.PendingLen{}}
	}
	return c.lens
}

// valueDeclOf finds the declaration of a package-level value.
func (c *Checker) valueDeclOf(v *types.Var) (*valueDecl, *pkg) {
	if v == nil || v.Pkg == nil {
		return nil, nil
	}
	p := c.pkgs[v.Pkg.Path]
	if p == nil {
		return nil, nil
	}
	for _, vd := range p.values {
		if vd.obj == v {
			return vd, p
		}
	}
	return nil, nil
}

// funcDeclOf finds the declaration of a function or a method.
func (c *Checker) funcDeclOf(fn *types.Func) (*funcDecl, *pkg) {
	if fn == nil || fn.Pkg == nil {
		return nil, nil
	}
	p := c.pkgs[fn.Pkg.Path]
	if p == nil {
		return nil, nil
	}
	for _, fd := range p.funcs {
		if fd.obj == fn {
			return fd, p
		}
	}
	return nil, nil
}

// lengthVar is the const an array length names, nil when it names
// none: a name in scope, or a member of an imported package.
func (c *Checker) lengthVar(e ast.Expr, scope *types.Scope) *types.Var {
	var v *types.Var
	switch x := e.(type) {
	case *ast.Ident:
		v, _ = scope.Lookup(x.Name).(*types.Var)
	case *ast.SelectorExpr:
		id, ok := x.X.(*ast.Ident)
		if !ok {
			return nil
		}
		pn, ok := scope.Lookup(id.Name).(*types.PkgName)
		if !ok || pn.Pkg == nil || pn.Pkg.Scope == nil {
			return nil
		}
		v, _ = pn.Pkg.Scope.LookupLocal(x.Sel).(*types.Var)
	}
	if v == nil {
		return nil
	}
	if vd, _ := c.valueDeclOf(v); vd == nil || !vd.decl.Const {
		return nil
	}
	return v
}

// constLenArray is the array type [v]elem, its length the value of the
// const v: computed now, or pending while v's package is resolved.
func (c *Checker) constLenArray(at ast.Expr, v *types.Var, elem types.Type) *types.Array {
	ls := c.lenState()
	c.info.Types[at] = types.Typ[types.Size]
	if n, ok := ls.done[v]; ok {
		return &types.Array{Len: n, Elem: elem}
	}
	if pl := ls.pending[v]; pl != nil && (ls.failed[v] || ls.onStack(v)) {
		// Inside the evaluation of v itself: a cycle, reported once,
		// and an array of the same pending length, so that nothing
		// else is reported of it.
		if !ls.failed[v] {
			c.lengthCycle(at, v, "")
		}
		a := &types.Array{Elem: elem, Pending: pl}
		pl.Arrays = append(pl.Arrays, a)
		return a
	}
	if ls.failed[v] {
		return &types.Array{Len: 0, Elem: elem}
	}
	if _, p := c.valueDeclOf(v); p != nil && p == ls.resolving {
		pl := ls.pending[v]
		if pl == nil {
			pl = &types.PendingLen{Name: v.Name()}
			ls.pending[v] = pl
			ls.order = append(ls.order, v)
		}
		a := &types.Array{Elem: elem, Pending: pl}
		pl.Arrays = append(pl.Arrays, a)
		return a
	}
	return &types.Array{Len: c.lengthOf(at, v), Elem: elem}
}

// resolvePendingLengths computes the consts the package's declarations
// named as lengths, once its types and signatures are resolved, and
// gives every array of each its length.
func (c *Checker) resolvePendingLengths(p *pkg) {
	ls := c.lenState()
	if ls.resolving == p {
		ls.resolving = nil
	}
	for _, v := range ls.order {
		if pl := ls.pending[v]; pl != nil {
			n := int64(0)
			if pos := v.Pos(); !ls.failed[v] {
				n = c.lengthOf(&ast.Ident{At: pos, Name: v.Name()}, v)
			}
			pl.Resolve(n)
			delete(ls.pending, v)
		}
	}
	ls.order = nil
}

// lengthFailed records that v cannot be a length, the last error
// reported being why.
func (c *Checker) lengthFailed(v *types.Var) {
	ls := c.lenState()
	ls.failed[v] = true
	ls.failedAt[v] = len(c.errors) - 1
}

// unfailLengths forgets the consts found unfit to be a length by an
// error at index from or later, which a rollback is removing: the
// error is said once for a const, and would not be said again.
func (c *Checker) unfailLengths(from int) {
	if c.lens == nil {
		return
	}
	for v, at := range c.lens.failedAt {
		if at >= from {
			delete(c.lens.failed, v)
			delete(c.lens.failedAt, v)
		}
	}
}

// lengthOf computes the const v for the length at at, checking first
// what its evaluation reaches.
func (c *Checker) lengthOf(at ast.Expr, v *types.Var) int64 {
	ls := c.lenState()
	if n, ok := ls.done[v]; ok {
		return n
	}
	if ls.failed[v] {
		return 0
	}
	if ls.onStack(v) {
		c.lengthCycle(at, v, "")
		return 0
	}
	vd, p := c.valueDeclOf(v)
	if vd == nil {
		return 0
	}
	ls.stack = append(ls.stack, v)
	defer func() { ls.stack = ls.stack[:len(ls.stack)-1] }()
	before := len(c.errors)
	c.ensureValue(p, vd)
	if len(c.errors) > before {
		c.lengthFailed(v)
		return 0
	}
	if k, ok := intKindOf(v.Type); !ok || v.Type == nil {
		c.errorf(at.Pos(), "%s is a %s, and an array length is an integer: declare it as a const of an integer type", v.Name(), v.Type)
		c.lengthFailed(v)
		return 0
	} else {
		var busy string
		val, err := c.lengthEvaluator(&busy).global(v)
		if busy != "" {
			c.lengthCycle(at, v, busy)
			return 0
		}
		if len(c.errors) > before {
			c.lengthFailed(v)
			return 0
		}
		if err != nil {
			c.errorf(at.Pos(), "%s cannot be the length: its value cannot be computed: %s%s", v.Name(), err.Msg, err.chain())
			c.lengthFailed(v)
			return 0
		}
		n := k.toBig(val)
		if n.Sign() < 0 || n.Cmp(big.NewInt(1<<40)) > 0 {
			c.errorf(at.Pos(), "%s is %s, which is not an array length: a length is between 0 and 2^40", v.Name(), n)
			c.lengthFailed(v)
			return 0
		}
		ls.done[v] = n.Int64()
		return n.Int64()
	}
}

// lengthEvaluator is an evaluator that checks on demand what it
// reaches: the bodies it calls and the values it reads, which the
// passes after the declarations would check later.
func (c *Checker) lengthEvaluator(busy *string) *evaluator {
	ev := newEvaluator(c.info)
	ev.ensureFunc = func(fn *types.Func) bool {
		fd, p := c.funcDeclOf(fn)
		if fd == nil {
			return true
		}
		if fd.checking {
			// The length is in a body this evaluation calls, which is
			// being checked: the value needs the type it sizes.
			*busy = fd.obj.Name()
			return false
		}
		c.ensureBody(p, fd)
		ev.files[fd.decl] = fd.file
		return true
	}
	ev.ensureVar = func(w *types.Var) *ast.ValueDecl {
		wd, p := c.valueDeclOf(w)
		if wd == nil {
			return nil
		}
		c.ensureValue(p, wd)
		return wd.decl
	}
	for _, p := range c.pkgs {
		for _, vd := range p.values {
			if vd.checked {
				ev.decls[vd.obj] = vd.decl
			}
		}
	}
	return ev
}

// ensureValue checks a package-level value now, when its pass has not.
func (c *Checker) ensureValue(p *pkg, vd *valueDecl) {
	if vd.checked {
		return
	}
	vd.checked = true
	c.inferInit()
	c.infer.valueLog = append(c.infer.valueLog, vd)
	savedFn, savedFile := c.fn, c.file
	c.fn, c.file = nil, vd.file
	c.checkValueDecl(p, vd)
	c.fn, c.file = savedFn, savedFile
}

// ensureBody checks a function's body now, when its pass has not.
func (c *Checker) ensureBody(p *pkg, fd *funcDecl) {
	if fd.checked {
		return
	}
	fd.checked, fd.checking = true, true
	savedFn, savedFile := c.fn, c.file
	c.fn, c.file = nil, fd.file
	c.checkBody(p, fd)
	c.fn, c.file = savedFn, savedFile
	fd.checking = false
}

func (ls *lenState) onStack(v *types.Var) bool {
	for _, w := range ls.stack {
		if w == v {
			return true
		}
	}
	return false
}

// lengthCycle reports the const v, met as an array length while its
// own value is computed: through the consts on the stack, and through
// fn when the length is in a body the evaluation calls.
func (c *Checker) lengthCycle(at ast.Expr, v *types.Var, fn string) {
	ls := c.lenState()
	var chain []string
	start := len(ls.stack)
	for i, w := range ls.stack {
		if w == v {
			start = i
			break
		}
	}
	for _, w := range ls.stack[start:] {
		chain = append(chain, w.Name())
	}
	if fn == "" && c.fn != nil && c.fn.fn != nil {
		// Met in the body being checked for the evaluation.
		fn = c.fn.fn.Name()
	}
	if fn != "" {
		chain = append(chain, fn)
	}
	chain = append(chain, "["+v.Name()+"]")
	c.errorf(at.Pos(), "%s cannot be this length: its value needs the array type it sizes (%s); compute it without that type, or give the array a length of its own", v.Name(), strings.Join(chain, " needs "))
	c.lengthFailed(v)
}
