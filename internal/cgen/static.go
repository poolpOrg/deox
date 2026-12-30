package cgen

import (
	"fmt"
	"math"
	"math/big"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Static data. A package-level array, tuple or struct whose initialiser
// is a compile-time constant is emitted as an initialised C object, read
// only for a `let`, instead of being built in the package initialiser
// and copied into a global at start-up: no code runs for it, the pages
// are shared and paged in on demand, and the C compiler does not have to
// optimise a function holding one aggregate temporary per element, which
// took gcc time quadratic in the size of a table.
//
// The constant is evaluated here rather than left to C, because the
// language's arithmetic traps and C's constant expressions do not:
// whatever cannot be shown to be in range is not a constant, and keeps
// the initialiser path, where it traps as it always did.

type constKind int

const (
	constInt constKind = iota
	constFloat
	constBool
	constString
	constTuple
	constArray
	constStruct
	constEnum
	// constList is a List frozen by the checker: its items an immortal
	// array in read-only data (docs/consteval.md, step 5).
	constList
	// constBox is a ref T frozen by the checker: an immortal box.
	constBox
	// constCell is a recursive value's boxed field frozen by the
	// checker: an immortal cell (boxed.go), copied on the first change.
	constCell
	// constFunc is a function named where a C function pointer is
	// wanted: the address of its trampoline, or of the C symbol, which
	// C takes in a static initialiser. A table C reads before any code
	// of the library runs, CLAP's clap_entry, is one (docs/audio.md,
	// step 4).
	constFunc
)

// constVal is a value known at compile time.
type constVal struct {
	kind    constKind
	i       *big.Int
	f       string // a float, spelled in C
	b       bool
	s       string      // a string's bytes
	elems   []*constVal // elements, fields in declaration order, or a variant's payload
	names   []string    // the C names of a struct's or a payload's fields
	variant *types.Variant
	// elem is the type of a list's items or of a box's value.
	elem types.Type
	// agg is set when the value holds an aggregate somewhere, which
	// decides how an array of it is laid out on the page.
	agg bool
	// wide is the kind of a 128-bit integer, i128 or u128.
	wide string
	// fn and ref are a constFunc's function and the name that named
	// it, whose trampoline is written only when the value is: a unit
	// that merely asks whether a value is constant writes none.
	fn  *types.Func
	ref ast.Expr
}

// staticGlobal returns the constant a package-level value is emitted as,
// or nil when it is initialised at start-up: only aggregates are static,
// so that a scalar constant is spelled as it always was.
func (g *Gen) staticGlobal(v *types.Var) *constVal {
	switch t := v.Type.(type) {
	case *types.Array:
	case *types.Tuple:
		if len(t.Elems) == 0 {
			return nil
		}
	case *types.Named:
		switch u := t.Underlying().(type) {
		case *types.Struct:
		case *types.Opaque:
			if u.Name != "List" {
				return nil
			}
		default:
			return nil
		}
	case *types.Basic:
		if t.Kind != types.String {
			return nil
		}
	case *types.Ref:
		if t.Mut {
			return nil
		}
	default:
		return nil
	}
	return g.constGlobal(v)
}

// scalarConst returns the value of a package-level `let` of a number, a
// bool or a rune whose initialiser is a constant, nil for anything
// else. Such a value is a constant of the program and not a variable
// read from memory: it is defined const with its value in every C unit
// that names it, where the C compiler folds each use, and is an
// immediate in the IR.
func (g *Gen) scalarConst(v *types.Var) *constVal {
	if _, ok := v.Type.(*types.Basic); !ok || v.Mutable {
		return nil
	}
	vd := g.valueDecl(v)
	if vd == nil || vd.Mutable {
		return nil
	}
	c := g.constGlobal(v)
	if c == nil || (c.kind != constInt && c.kind != constFloat && c.kind != constBool) {
		return nil
	}
	return c
}

// valueDecl returns the declaration of a package-level value.
func (g *Gen) valueDecl(v *types.Var) *ast.ValueDecl {
	if g.valueDecls == nil {
		g.valueDecls = map[*types.Var]*ast.ValueDecl{}
		for _, p := range g.info.Packages {
			for _, d := range g.info.Decls[p] {
				if vd, ok := d.Decl.(*ast.ValueDecl); ok && d.Var != nil {
					g.valueDecls[d.Var] = vd
				}
			}
		}
	}
	return g.valueDecls[v]
}

// constGlobal evaluates the initialiser of a package-level value, nil
// when it is not a constant.
func (g *Gen) constGlobal(v *types.Var) *constVal {
	if c, ok := g.constGlobals[v]; ok {
		return c
	}
	if g.constGlobals == nil {
		g.constGlobals = map[*types.Var]*constVal{}
	}
	// Not a constant while it is being evaluated: the checker refuses a
	// value that reads itself, and this must not loop if it ever did not.
	g.constGlobals[v] = nil
	vd := g.valueDecl(v)
	if vd == nil || vd.Value == nil || v.Type == nil {
		return nil
	}
	c := g.constExpr(vd.Value, v.Type)
	if lit := g.info.Literals[vd.Value]; c == nil && lit != nil && lit.Value != nil {
		// Converted by its type's from_literal (docs/literals.md).
		c = g.constValue(lit.Value, v.Type)
	}
	if c == nil {
		if val := g.info.Values[vd.Value]; val != nil {
			// Computed by the checker (docs/consteval.md).
			c = g.constValue(val, v.Type)
		}
	}
	g.constGlobals[v] = c
	return c
}

// constValue lays out a value the checker computed as a constant of
// type t, nil when this backend cannot hold it as static data.
func (g *Gen) constValue(val *checker.Value, t types.Type) *constVal {
	switch u := types.Underlying(t).(type) {
	case *types.Basic:
		if u.Kind == types.Bool {
			return &constVal{kind: constBool, b: val.Bits != 0}
		}
		if u.Kind == types.String {
			return &constVal{kind: constString, s: val.S}
		}
		if u.Kind == types.F32 || u.IsDouble() {
			return &constVal{kind: constFloat, f: cFloatValue(math.Float64frombits(val.Bits))}
		}
		bits, signed, ok := intLimits(u)
		if !ok {
			return nil
		}
		n := new(big.Int).SetUint64(val.Bits)
		if bits == 128 {
			n.Or(n, new(big.Int).Lsh(new(big.Int).SetUint64(val.Hi), 64))
			if signed && val.Hi>>63 != 0 {
				n.Sub(n, new(big.Int).Lsh(big.NewInt(1), 128))
			}
		} else if signed {
			n.SetInt64(int64(val.Bits))
		}
		return constInteger(n, u)
	case *types.Array:
		if int64(len(val.Elems)) != u.Len {
			return nil
		}
		if u.Len > 0 && zeroBytes(u.Elem) && allZero(val) {
			return &constVal{kind: constStruct, agg: true}
		}
		c := &constVal{kind: constArray, agg: true}
		for _, el := range val.Elems {
			if !c.add(g.constValue(el, u.Elem)) {
				return nil
			}
		}
		return c
	case *types.Tuple:
		if len(u.Elems) == 0 || len(val.Elems) != len(u.Elems) {
			return nil
		}
		c := &constVal{kind: constTuple, agg: true}
		for i, el := range val.Elems {
			if !c.add(g.constValue(el, u.Elems[i])) {
				return nil
			}
		}
		return c
	case *types.Struct:
		if len(val.Elems) != len(u.Fields) {
			return nil
		}
		c := &constVal{kind: constStruct, agg: true}
		for i, f := range u.Fields {
			if !c.add(g.cellConst(t, f.Type, g.constValue(val.Elems[i], f.Type))) {
				return nil
			}
			c.names = append(c.names, fieldC(f.Name))
		}
		return c
	case *types.Opaque:
		n, ok := t.(*types.Named)
		if !ok || u.Name != "List" || len(n.Args) != 1 {
			return nil
		}
		if _, al := sizeAlign(n.Args[0], 0); al > 16 {
			return nil // its items would not follow a 16-byte header
		}
		c := &constVal{kind: constList, elem: n.Args[0], agg: true}
		for _, el := range val.Elems {
			if !c.add(g.constValue(el, n.Args[0])) {
				return nil
			}
		}
		return c
	case *types.Ref:
		// A box that may be part of a cycle is one the collector
		// visits, and an immortal one must never be.
		if u.Mut || val.Ref == nil || g.canCycle(u.Elem) {
			return nil
		}
		c := &constVal{kind: constBox, elem: u.Elem}
		if !c.add(g.constValue(val.Ref, u.Elem)) {
			return nil
		}
		return c
	case *types.Enum:
		en, ok := t.(*types.Named)
		if !ok || val.Tag < 0 || val.Tag >= len(u.Variants) {
			return nil
		}
		if _, niche := g.optNiche(en); niche {
			return nil
		}
		vr := u.Variants[val.Tag]
		if len(val.Elems) != len(vr.Fields) {
			return nil
		}
		c := &constVal{kind: constEnum, variant: vr, agg: true}
		for i, f := range vr.Fields {
			if !c.add(g.cellConst(en, f.Type, g.constValue(val.Elems[i], f.Type))) {
				return nil
			}
			c.names = append(c.names, fieldName(f, i))
		}
		return c
	}
	return nil
}

// literalGlobal is the read-only object holding the value of lit, a
// literal its type's from_literal converted when the program was built
// (docs/literals.md): defined once in the unit, with external linkage
// for the LLVM backend, which reads it from there. Its strings are
// immortal and its lists' items read-only arrays, as a const's are.
func (g *Gen) literalGlobal(lit *checker.Literal, external bool) (string, bool) {
	if name, ok := g.litGlobals[lit]; ok {
		return name, name != ""
	}
	if g.litGlobals == nil {
		g.litGlobals = map[*checker.Literal]string{}
	}
	var c *constVal
	if lit.Value != nil {
		c = g.constValue(lit.Value, lit.Type)
	}
	if c == nil {
		g.litGlobals[lit] = ""
		g.errorf("%s: the literal %s of %s has a value the backends cannot lay out as static data (docs/literals.md); call a function of the type's package instead", lit.Pos(), lit.Text, lit.Type)
		return "", false
	}
	g.staticN++
	name := fmt.Sprintf("dxv_%d", g.staticN)
	link := "static "
	if external {
		link = ""
	}
	ct := g.cType(lit.Type)
	fmt.Fprintf(&g.data, "%sconst %s %s = %s;\n", link, ct, name, g.constInit(c))
	g.litGlobals[lit] = name
	return name, true
}

// genLiteral is the value of lit: its object, read where the type is
// trivial, and copied where it owns something, so that what the copy
// owns is its own: a list of the literal is items of its own, made
// from the read-only ones.
func (g *Gen) genLiteral(lit *checker.Literal, consume bool) string {
	name, ok := g.literalGlobal(lit, false)
	if !ok {
		return "0"
	}
	ct := g.cType(lit.Type)
	obj := fmt.Sprintf("(*((%s *)&%s))", ct, name)
	if isTrivial(lit.Type) {
		return obj
	}
	return g.ownedTemp(lit.Type, fmt.Sprintf("%s(&%s)", g.copyFn(lit.Type), obj), consume)
}

// cFloatValue spells a float the checker computed, which may be an
// infinity or a NaN (the one quiet NaN: docs/consteval.md, step 3).
func cFloatValue(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NAN"
	case math.IsInf(f, 1):
		return "INFINITY"
	case math.IsInf(f, -1):
		return "-(INFINITY)"
	}
	return cFloat(f)
}

// allZero reports whether every number in v is zero.
func allZero(v *checker.Value) bool {
	if v.Bits != 0 || v.Hi != 0 || v.Tag != 0 {
		return false
	}
	for _, el := range v.Elems {
		if !allZero(el) {
			return false
		}
	}
	return true
}

// constExpr evaluates e as a constant of type want, nil when it is not
// one this backend can lay out.
func (g *Gen) constExpr(e ast.Expr, want types.Type) *constVal {
	if g.info.Literals[e] != nil {
		return nil
	}
	if f := g.info.Consts[e]; f != nil {
		// Folded by the checker in the type it took (SPEC §4.2), a
		// named number type's, ffi.c_int's, in its underlying one's
		// representation (#2271).
		if b, ok := types.Underlying(want).(*types.Basic); ok {
			if f.IsFloat {
				if b.Kind == types.F32 || b.IsDouble() {
					return &constVal{kind: constFloat, f: cFloat(f.Float)}
				}
				return nil
			}
			return constInteger(f.Int, b)
		}
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return g.constExpr(x.X, want)
	case *ast.BasicLit:
		return g.constLit(x, want)
	case *ast.UnaryExpr:
		return g.constUnary(x, want)
	case *ast.BinaryExpr:
		return g.constBinary(x, want)
	case *ast.Ident:
		if vi := g.info.Variants[x]; vi != nil {
			return g.constVariant(vi, nil, want)
		}
		if v, ok := g.info.Uses[x].(*types.Var); ok {
			return g.constRef(v, want)
		}
		if f := g.info.FuncRefs[x]; f != nil {
			return g.constFuncRef(x, f)
		}
	case *ast.SelectorExpr:
		if vi := g.info.Variants[x]; vi != nil {
			return g.constVariant(vi, nil, want)
		}
		if f := g.info.FuncRefs[x]; f != nil {
			return g.constFuncRef(x, f)
		}
		if sel := g.info.Selections[x]; sel != nil && sel.Kind == checker.SelConst {
			return g.constExpr(sel.Const, want)
		}
		if sel := g.info.Selections[x]; sel != nil && sel.Kind == checker.SelPkgMember {
			if v, ok := sel.Obj.(*types.Var); ok {
				return g.constRef(v, want)
			}
		}
	case *ast.CallExpr:
		ci := g.info.Calls[x]
		if ci == nil {
			return nil
		}
		switch ci.Kind {
		case checker.CallVariant:
			return g.constVariant(ci.Variant, ci.Args, want)
		case checker.CallConversion:
			return g.constConversion(ci, want)
		}
	case *ast.TupleLit:
		t, ok := want.(*types.Tuple)
		if !ok || len(t.Elems) != len(x.Elems) || g.info.Borrowed[x] {
			return nil
		}
		c := &constVal{kind: constTuple, agg: true}
		for i, el := range x.Elems {
			if !c.add(g.constExpr(el, t.Elems[i])) {
				return nil
			}
		}
		return c
	case *ast.ArrayLit:
		t, ok := want.(*types.Array)
		if ok && x.Type != nil && len(x.Elems) == 0 && t.Len > 0 && zeroBytes(t.Elem) {
			// [N]T{}: N zeros, which C writes as { 0 } and puts in .bss.
			return &constVal{kind: constStruct, agg: true}
		}
		if !ok || len(x.Elems) == 0 || int64(len(x.Elems)) != int64(t.Len) {
			return nil
		}
		c := &constVal{kind: constArray, agg: true}
		for _, el := range x.Elems {
			if !c.add(g.constExpr(el, t.Elem)) {
				return nil
			}
		}
		return c
	case *ast.StructLit:
		n, ok := want.(*types.Named)
		if !ok || g.info.StructLits[x] == nil || !types.Identical(g.info.StructLits[x], n) {
			return nil
		}
		st, ok := n.Underlying().(*types.Struct)
		if !ok {
			return nil
		}
		c := &constVal{kind: constStruct, agg: true}
		for _, f := range st.Fields {
			for _, fi := range x.Fields {
				if fi.Name != f.Name {
					continue
				}
				if !c.add(g.cellConst(n, f.Type, g.constExpr(fi.Value, f.Type))) {
					return nil
				}
				c.names = append(c.names, fieldC(f.Name))
			}
		}
		return c
	}
	return nil
}

// constFuncRef is f, named by x, as a constant: only where x is a C
// function pointer and f a plain function of deox with no type
// arguments, whose trampoline this unit writes. A fn value is a
// closure the initialiser builds; a C function's prototype is
// written after the unit's data, and none has needed one.
func (g *Gen) constFuncRef(x ast.Expr, f *types.Func) *constVal {
	sig, ok := types.Underlying(g.typeOf(x)).(*types.Signature)
	if !ok || g.info.FuncRefs[x] != f || sig.Extern != "c" || f.Extern != "" || f.Recv != nil || f.Sig == nil || len(f.Sig.TypeParams) > 0 {
		return nil
	}
	return &constVal{kind: constFunc, fn: f, ref: x}
}

// zeroBytes reports whether t's zero value is all zero bytes in C: a
// number, a bool, a raw pointer, or an array or a struct of those.
func zeroBytes(t types.Type) bool {
	switch x := types.Underlying(t).(type) {
	case *types.Basic:
		return x.IsNumeric() || x.Kind == types.Bool || x.Kind == types.Rune
	case *types.Ptr:
		return true
	case *types.Array:
		return zeroBytes(x.Elem)
	case *types.Struct:
		for _, f := range x.Fields {
			if !zeroBytes(f.Type) {
				return false
			}
		}
		return true
	}
	return false
}

// cellConst is the constant a field of type ft in owner holds: in an
// immortal cell when the field is boxed.
func (g *Gen) cellConst(owner, ft types.Type, inner *constVal) *constVal {
	if inner == nil || !g.boxedField(owner, ft) {
		return inner
	}
	return &constVal{kind: constCell, elem: ft, elems: []*constVal{inner}}
}

func (c *constVal) add(el *constVal) bool {
	if el == nil {
		return false
	}
	c.elems = append(c.elems, el)
	return true
}

// constRef is the value of another package-level constant. A `mut` is
// not one: its value is whatever the program last stored in it. The
// checker refuses a use before the declaration is complete, so the
// constant named was initialised before this one in either scheme.
func (g *Gen) constRef(v *types.Var, want types.Type) *constVal {
	vd := g.valueDecl(v)
	if vd == nil || vd.Mutable || v.Mutable || v.Type == nil || !types.Identical(v.Type, want) {
		return nil
	}
	return g.constGlobal(v)
}

// constVariant builds an enum value in the tagged layout; an Option
// kept in a nullable handle has no constant payload to hold.
func (g *Gen) constVariant(vi *checker.VariantInfo, args []ast.Expr, want types.Type) *constVal {
	en, ok := want.(*types.Named)
	if !ok || vi.Enum == nil || !types.Identical(vi.Enum, en) {
		return nil
	}
	if _, niche := g.optNiche(en); niche {
		return nil
	}
	u, ok := en.Underlying().(*types.Enum)
	if !ok || vi.Variant.Index >= len(u.Variants) {
		return nil
	}
	fields := u.Variants[vi.Variant.Index].Fields
	if len(fields) != len(args) {
		return nil
	}
	c := &constVal{kind: constEnum, variant: vi.Variant, agg: true}
	for i, a := range args {
		if !c.add(g.cellConst(en, fields[i].Type, g.constExpr(a, fields[i].Type))) {
			return nil
		}
		c.names = append(c.names, fieldName(fields[i], i))
	}
	return c
}

// constLit evaluates a literal in the type its context gives it.
func (g *Gen) constLit(x *ast.BasicLit, want types.Type) *constVal {
	b, ok := types.Underlying(want).(*types.Basic)
	if !ok {
		return nil
	}
	switch x.Kind {
	case token.INT:
		n, ok := new(big.Int).SetString(strings.ReplaceAll(x.Lit, "_", ""), 0)
		if !ok {
			return nil
		}
		if b.Kind == types.F32 || b.IsDouble() {
			return &constVal{kind: constFloat, f: n.String() + ".0"}
		}
		if b.Kind == types.Rune {
			return nil
		}
		return constInteger(n, b)
	case token.FLOAT:
		if b.Kind != types.F32 && !b.IsDouble() {
			return nil
		}
		return &constVal{kind: constFloat, f: strings.ReplaceAll(x.Lit, "_", "")}
	case token.RUNE:
		// A rune, or a byte where the context wants one.
		if b.Kind != types.Rune && b.Kind != types.U8 {
			return nil
		}
		r := []rune(unescape(x.Lit))
		if len(r) == 0 {
			return nil
		}
		return constInteger(big.NewInt(int64(r[0])), b)
	case token.STRING:
		if b.Kind != types.String {
			return nil
		}
		return &constVal{kind: constString, s: unescape(x.Lit)}
	case token.RAWSTRING:
		if b.Kind != types.String {
			return nil
		}
		return &constVal{kind: constString, s: x.Lit}
	case token.TRUE, token.FALSE:
		if b.Kind != types.Bool {
			return nil
		}
		return &constVal{kind: constBool, b: x.Kind == token.TRUE}
	}
	return nil
}

// constInteger is n as a value of the integer type b, nil when it does
// not fit: the initialiser path then decides, by trapping or not, what
// the program means. Values wider than 64 bits are left to that path
// too, C having no literal for them.
func constInteger(n *big.Int, b *types.Basic) *constVal {
	bits, signed, ok := intLimits(b)
	if !ok || b.IsUntyped() {
		return nil
	}
	lo, hi := big.NewInt(0), new(big.Int).Lsh(big.NewInt(1), uint(bits))
	if signed {
		hi.Rsh(hi, 1)
		lo.Neg(hi)
	}
	if n.Cmp(lo) < 0 || n.Cmp(hi) >= 0 {
		return nil
	}
	return &constVal{kind: constInt, i: n, wide: wideKind(b)}
}

func (g *Gen) constUnary(x *ast.UnaryExpr, want types.Type) *constVal {
	b, ok := types.Underlying(want).(*types.Basic)
	if !ok {
		return nil
	}
	if x.Op == token.NOT && b.Kind == types.Bool {
		v := g.constExpr(x.X, want)
		if v == nil || v.kind != constBool {
			return nil
		}
		return &constVal{kind: constBool, b: !v.b}
	}
	if x.Op != token.SUB && x.Op != token.TILDE {
		return nil
	}
	if b.Kind == types.F32 || b.IsDouble() {
		v := g.constExpr(x.X, want)
		if v == nil || v.kind != constFloat || x.Op != token.SUB {
			return nil
		}
		return &constVal{kind: constFloat, f: "-(" + v.f + ")"}
	}
	bits, signed, ok := intLimits(b)
	if !ok {
		return nil
	}
	if x.Op == token.SUB {
		// The operand of a minus may be one past the type's maximum.
		if lit, ok := unparenLit(x.X); ok && lit.Kind == token.INT && signed {
			n, ok := new(big.Int).SetString(strings.ReplaceAll(lit.Lit, "_", ""), 0)
			if !ok {
				return nil
			}
			return constInteger(n.Neg(n), b)
		}
		v := g.constExpr(x.X, want)
		if v == nil || v.kind != constInt {
			return nil
		}
		return constInteger(new(big.Int).Neg(v.i), b)
	}
	v := g.constExpr(x.X, want)
	if v == nil || v.kind != constInt || bits > 64 {
		return nil
	}
	n := new(big.Int).Not(v.i)
	if !signed {
		n.And(n, new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), uint(bits)), big.NewInt(1)))
	}
	return constInteger(n, b)
}

func unparenLit(e ast.Expr) (*ast.BasicLit, bool) {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.BasicLit:
			return x, true
		default:
			return nil, false
		}
	}
}

// constBinary folds integer arithmetic whose operands and result all fit
// the type; anything that would trap is not a constant.
func (g *Gen) constBinary(x *ast.BinaryExpr, want types.Type) *constVal {
	b, ok := types.Underlying(want).(*types.Basic)
	if !ok {
		return nil
	}
	bits, _, ok := intLimits(b)
	if !ok || bits > 64 {
		return nil
	}
	switch x.Op {
	case token.ADD, token.SUB, token.MUL, token.QUO, token.REM, token.AND, token.OR, token.XOR, token.SHL, token.SHR:
	default:
		return nil
	}
	l := g.constExpr(x.X, want)
	if l == nil || l.kind != constInt {
		return nil
	}
	n := new(big.Int)
	if x.Op == token.SHL || x.Op == token.SHR {
		c, ok := g.constInt(x.Y)
		if !ok || c < 0 || c >= int64(bits) {
			return nil
		}
		if x.Op == token.SHL {
			if l.i.Sign() < 0 {
				return nil
			}
			return constInteger(n.Lsh(l.i, uint(c)), b)
		}
		return constInteger(n.Rsh(l.i, uint(c)), b)
	}
	r := g.constExpr(x.Y, want)
	if r == nil || r.kind != constInt {
		return nil
	}
	switch x.Op {
	case token.ADD:
		n.Add(l.i, r.i)
	case token.SUB:
		n.Sub(l.i, r.i)
	case token.MUL:
		n.Mul(l.i, r.i)
	case token.QUO, token.REM:
		if r.i.Sign() == 0 {
			return nil
		}
		// Truncated, as the language and C divide.
		if x.Op == token.QUO {
			n.Quo(l.i, r.i)
		} else {
			n.Rem(l.i, r.i)
		}
	case token.AND:
		n.And(l.i, r.i)
	case token.OR:
		n.Or(l.i, r.i)
	case token.XOR:
		n.Xor(l.i, r.i)
	}
	return constInteger(n, b)
}

// constConversion folds T(x) between numeric types when the value fits,
// which is when the conversion does not trap (SPEC §4.4).
func (g *Gen) constConversion(ci *checker.CallInfo, want types.Type) *constVal {
	b, ok := types.Underlying(want).(*types.Basic)
	if !ok || ci.Conv != "" || len(ci.Args) != 1 || ci.ConvType == nil || !types.Identical(ci.ConvType, want) {
		return nil
	}
	at, ok := g.info.Types[ci.Args[0]].(*types.Basic)
	if !ok {
		return nil
	}
	if at.IsUntyped() {
		// A constant the checker found representable in the target.
		return g.constExpr(ci.Args[0], want)
	}
	v := g.constExpr(ci.Args[0], at)
	if v == nil {
		return nil
	}
	switch {
	case at.Kind == b.Kind:
		return v
	case v.kind != constInt || at.Kind == types.Rune || b.Kind == types.Rune:
		return nil
	case b.Kind == types.F32 || b.IsDouble():
		return &constVal{kind: constFloat, f: v.i.String() + ".0"}
	}
	return constInteger(v.i, b)
}

// constInit spells a constant as a C initialiser. Tuples and arrays are
// positional, in the order defineType lays them out; structs and enum
// payloads name their fields.
func (g *Gen) constInit(c *constVal) string {
	var sb strings.Builder
	g.writeConst(&sb, c, 1)
	return sb.String()
}

func (g *Gen) writeConst(sb *strings.Builder, c *constVal, depth int) {
	switch c.kind {
	case constInt:
		switch {
		case c.wide != "":
			sb.WriteString(wideLit(c.wide, c.i))
		case c.i.IsInt64() && c.i.Int64() == math.MinInt64:
			sb.WriteString("(-9223372036854775807LL - 1)")
		case c.i.IsInt64():
			sb.WriteString(c.i.String())
		default:
			sb.WriteString(c.i.String() + "ULL")
		}
	case constFloat:
		sb.WriteString(c.f)
	case constBool:
		fmt.Fprint(sb, c.b)
	case constString:
		// What dx_str_lit returns, which C cannot call here.
		fmt.Fprintf(sb, "{ (dx_strbuf *)&dxl_%d, 0, %d }", g.litObject(c.s), len(c.s))
	case constTuple:
		if len(c.elems) == 0 {
			sb.WriteString("{ 0 }")
			return
		}
		g.writeConstList(sb, c, depth, false)
	case constArray:
		sb.WriteString("{ ")
		g.writeConstList(sb, c, depth, true)
		sb.WriteString(" }")
	case constStruct:
		if len(c.elems) == 0 {
			sb.WriteString("{ 0 }")
			return
		}
		g.writeConstList(sb, c, depth, false)
	case constList:
		if len(c.elems) == 0 {
			sb.WriteString("{ 0, 0, 0 }")
			return
		}
		// The items, in a buffer of their own that nothing frees: a
		// package-level value is never dropped. Its header is immortal,
		// DX_LIST_HDR bytes before the items as in any list's buffer,
		// so a copy shares it and a change copies it (dx_list_unique).
		var items strings.Builder
		g.writeConstList(&items, c, 1, true)
		g.staticN++
		name := fmt.Sprintf("dxi_%d", g.staticN)
		et := g.cType(c.elem)
		fmt.Fprintf(&g.lits, "static const struct { union { dx_hdr h; char pad[DX_LIST_HDR]; } h; %s a[%d]; } %s = { { { 1, DX_IMMORTAL, 0 } }, %s };\n", et, len(c.elems), name, items.String())
		fmt.Fprintf(&g.lits, "_Static_assert(offsetof(__typeof__(%s), a) == DX_LIST_HDR, \"a constant list's items follow its header\");\n", name)
		fmt.Fprintf(sb, "{ (%s *)%s.a, %d, %d }", g.cTypeRef(c.elem), name, len(c.elems), len(c.elems))
	case constCell:
		// A boxed field's cell: immortal, so never counted or freed, and
		// never changed in place (dx_cell_unique), so a change copies it.
		var val strings.Builder
		g.writeConst(&val, c.elems[0], depth+1)
		g.staticN++
		name := fmt.Sprintf("dxk_%d", g.staticN)
		desc := ""
		if g.cellCounted(c.elem) {
			// Laid out as a candidate box (#2036); immortal, so never
			// traced or released.
			d := g.boxDesc(c.elem)
			// Static data comes before the prototypes: the descriptor
			// declared ahead of it, which C allows.
			fmt.Fprintf(&g.lits, "static const dx_box_desc %s;\n", d)
			desc = fmt.Sprintf(".desc = &%s, ", d)
		}
		fmt.Fprintf(&g.lits, "static %s %s = { .hdr = { 1, DX_IMMORTAL, 0 }, %s.val = %s };\n", g.cellName(c.elem), name, desc, val.String())
		fmt.Fprintf(sb, "&%s", name)
	case constBox:
		// Immortal, so never counted or freed; writable, since a
		// borrow through a handle on it counts itself in the header.
		var val strings.Builder
		g.writeConst(&val, c.elems[0], depth+1)
		g.staticN++
		name := fmt.Sprintf("dxb_%d", g.staticN)
		box := g.boxName(c.elem)
		fmt.Fprintf(&g.lits, "static %s %s = { { 1, DX_IMMORTAL, 0 }, %s };\n", box, name, val.String())
		fmt.Fprintf(sb, "&%s", name)
	case constFunc:
		name := g.funcRef(c.ref, c.fn)
		if !g.cbEarly[name] {
			// Static data comes before the prototypes of the unit:
			// declared again ahead of it, which C allows.
			if g.cbEarly == nil {
				g.cbEarly = map[string]bool{}
			}
			g.cbEarly[name] = true
			g.lits.WriteString(g.cbProtos[name])
		}
		sb.WriteString(name)
	case constEnum:
		fmt.Fprintf(sb, "{ .tag = %d", c.variant.Index)
		if len(c.elems) > 0 {
			fmt.Fprintf(sb, ", .u.%s = ", variantC(c.variant.Name))
			g.writeConstList(sb, c, depth, false)
		}
		sb.WriteString(" }")
	}
}

// writeConstList writes the braced elements of c. An array of
// aggregates puts one on each line, so that a table reads as one and no
// line of the unit is as long as the table.
func (g *Gen) writeConstList(sb *strings.Builder, c *constVal, depth int, array bool) {
	rows := array && len(c.elems) > 1 && c.elems[0].agg
	sep := ", "
	if rows {
		sep = ",\n" + strings.Repeat("\t", depth)
		sb.WriteString("{\n" + strings.Repeat("\t", depth))
	} else {
		sb.WriteString("{ ")
	}
	for i, el := range c.elems {
		if i > 0 {
			if !rows && array && i%16 == 0 && len(c.elems) > 32 {
				sb.WriteString(",\n" + strings.Repeat("\t", depth))
			} else {
				sb.WriteString(sep)
			}
		}
		if i < len(c.names) {
			fmt.Fprintf(sb, ".%s = ", c.names[i])
		}
		g.writeConst(sb, el, depth+1)
	}
	if rows {
		sb.WriteString("\n" + strings.Repeat("\t", depth-1) + "}")
	} else {
		sb.WriteString(" }")
	}
}
