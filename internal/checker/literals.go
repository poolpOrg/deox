package checker

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// A literal has no type of its own until context gives it one (SPEC
// §4.2). Where the context is the other branch of an if or a match, or
// the other operand of a comparison, the literal has already been
// checked alone and given its default type; these functions give it
// the type the other side turned out to have.

// intConst reads an integer literal as written: decimal, 0x, 0o or 0b,
// with _ separators.
// bigConst is the value of an integer literal of any width.
func bigConst(lit string) (*big.Int, bool) {
	return new(big.Int).SetString(strings.ReplaceAll(lit, "_", ""), 0)
}

func intConst(lit string) (int64, bool) {
	v, err := strconv.ParseInt(strings.ReplaceAll(lit, "_", ""), 0, 64)
	return v, err == nil
}

// notConstArg says why lit is no constant argument: it is no integer
// at all. An integer that its parameter's type does not hold is
// refused by checkTypeArg, which knows the type.
func notConstArg(lit string) string {
	return fmt.Sprintf("the constant %s is not a size", lit)
}

// numberLit returns the numeric literal under parentheses and minus
// signs, or nil.
func numberLit(e ast.Expr) *ast.BasicLit {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
			continue
		case *ast.UnaryExpr:
			if x.Op == token.SUB {
				e = x.X
				continue
			}
		case *ast.BasicLit:
			if x.Kind == token.INT || x.Kind == token.FLOAT {
				return x
			}
		}
		return nil
	}
}

// retypeLiteral reports whether e, an expression already checked, is a
// literal that can have the type to: a number, or an array or tuple
// literal whose elements can. With apply it records the new types, and
// reports a number that does not fit.
func (c *Checker) retypeLiteral(e ast.Expr, to types.Type, apply bool) bool {
	if e == nil || to == nil {
		return false
	}
	if lit := numberLit(e); lit != nil {
		b, ok := types.Underlying(to).(*types.Basic)
		if !ok || b.IsUntyped() || !b.IsNumeric() || (lit.Kind == token.FLOAT && !b.IsFloat()) {
			return false
		}
		if apply {
			c.checkConstant(e, to)
			for {
				c.info.Types[e] = to
				switch x := e.(type) {
				case *ast.ParenExpr:
					e = x.X
					continue
				case *ast.UnaryExpr:
					e = x.X
					continue
				}
				break
			}
		}
		return true
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		if !c.retypeLiteral(x.X, to, apply) {
			return false
		}
	case *ast.ArrayLit:
		at, ok := types.Underlying(to).(*types.Array)
		if x.Type != nil || !ok || len(x.Elems) == 0 || at.Len != int64(len(x.Elems)) {
			return false
		}
		for _, el := range x.Elems {
			if !c.retypeLiteral(el, at.Elem, apply) {
				return false
			}
		}
		if apply {
			// [1, 2] beside a [2]u32 is that array, not the List it
			// was with nothing else known: the backends compile the
			// literal itself again.
			delete(c.info.Erased, x)
		}
	case *ast.TupleLit:
		tt, ok := types.Underlying(to).(*types.Tuple)
		if !ok || len(x.Elems) == 0 || len(tt.Elems) != len(x.Elems) {
			return false
		}
		for i, el := range x.Elems {
			if !c.retypeLiteral(el, tt.Elems[i], apply) {
				return false
			}
		}
	default:
		// Anything else keeps the type it has.
		cur := c.info.Types[e]
		return cur != nil && types.Identical(cur, to)
	}
	if apply {
		c.info.Types[e] = to
	}
	return true
}

// literalTakes reports whether op, one operand of a binary expression
// or one branch of a join, is a literal that takes the other side's
// type t, and gives it that type.
func (c *Checker) literalTakes(op *operand, t types.Type) bool {
	if op.mode != value || op.typ == nil || t == nil || types.Identical(op.typ, t) {
		return false
	}
	if literalAdapts(op, t) {
		op.typ = t
		return true
	}
	lits := c.branchLits(op)
	if len(lits) == 0 {
		return false
	}
	for _, e := range lits {
		if !c.retypeLiteral(e, t, false) {
			return false
		}
	}
	for _, e := range lits {
		c.retypeLiteral(e, t, true)
	}
	op.typ = t
	return true
}

// branchLits returns the expressions whose types op's type came from:
// op's own, or those of the branches joined into it when every one of
// them was a literal.
func (c *Checker) branchLits(op *operand) []ast.Expr {
	if lits, ok := c.joinLits[op]; ok {
		return lits
	}
	if op.expr != nil && isCompositeLit(op.expr) {
		return []ast.Expr{op.expr}
	}
	return nil
}

// isCompositeLit reports whether e is an array or tuple literal, which
// is what a join may still retype; a bare number is still untyped when
// branches are joined and needs no help.
func isCompositeLit(e ast.Expr) bool {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	switch x := e.(type) {
	case *ast.ArrayLit:
		return x.Type == nil
	case *ast.TupleLit:
		return len(x.Elems) > 0
	}
	return false
}

// ---------------------------------------------------------------------------
// Literals of library types (docs/literals.md)

// A type takes literals through one function on the type, fn
// T.from_literal(lit: K) -> Result[T, E], whose parameter type K is one
// of four shapes and says which constants the type takes before
// anything runs: literal.Integer takes integer constants, literal.Decimal
// those with an ending decimal expansion, literal.Rational any numeric
// constant, and string a string literal. The conversion itself runs
// when the program is built, by the evaluator of docs/consteval.md
// (evallit.go); a literal of the wrong kind is refused for its kind,
// before anything runs.

// literalShape names the shape a from_literal's parameter has, or
// nothing for a type that is none of the four.
func (c *Checker) literalShape(t types.Type) string {
	if b, ok := t.(*types.Basic); ok && b.Kind == types.String {
		return "string"
	}
	n, ok := t.(*types.Named)
	if !ok || n.Obj == nil || n.Obj.Pkg == nil || n.Obj.Pkg.Path != "literal" {
		return ""
	}
	switch n.Obj.Name() {
	case "Integer", "Decimal", "Rational":
		return "literal." + n.Obj.Name()
	}
	return ""
}

// checkFromLiteral holds T.from_literal to its one shape: a single
// borrowed parameter of a literal shape, no type parameter of its own,
// and a Result of the type and an error with a message, which is what
// a refused literal reports when the program is built.
func (c *Checker) checkFromLiteral(named *types.Named, d *ast.FuncDecl, sig *types.Signature, self types.Type) bool {
	shape := ""
	if len(sig.Params) == 1 && sig.Params[0].Mode == ast.Borrow {
		shape = c.literalShape(sig.Params[0].Type)
	}
	var errT types.Type
	ok := shape != "" && len(d.TypeParams) == 0 && !sig.ResultBorrow
	if ok {
		rn, isNamed := sig.Result.(*types.Named)
		if !isNamed || rn.Origin() != c.resultType || len(rn.Args) != 2 || !types.Identical(rn.Args[0], self) {
			ok = false
		} else {
			errT = rn.Args[1]
		}
	}
	if !ok {
		c.errorf(d.At, "from_literal is reserved for the literals of a type: declare it as fn %s.from_literal(lit: K) -> Result[%s, E], with K one of literal.Integer, literal.Decimal, literal.Rational or string, the shape of the literals %s takes, and E an error with message() (docs/literals.md)", named, named, named)
		return false
	}
	if _, isErr := c.implements(errT, c.errorType); !isErr {
		c.errorf(d.At, "%s.from_literal returns Result[%s, %s], and %s has no message() -> string: a literal the type refuses is reported when the program is built, with that message; return an error type", named, named, errT, errT)
		return false
	}
	return true
}

// literalHint says what to report when a constant op stands where a
// type want of the program's own is wanted and cannot take it. With
// handled want takes literals through from_literal, and the message is
// the whole error: op is of the wrong kind, or its from_literal is not
// pub; an empty one means op is of the right kind, and is converted.
// Without handled the message is a hint to add to the usual error, or
// nothing.
func (c *Checker) literalHint(op *operand, want types.Type) (msg string, handled bool) {
	n, ok := want.(*types.Named)
	if !ok || n.Obj == nil || types.IsNumeric(n) {
		return "", false
	}
	if _, isIface := n.Underlying().(*types.Interface); isIface {
		return "", false
	}
	b, isBasic := op.typ.(*types.Basic)
	untyped := isBasic && b.IsUntyped() && b.Kind != types.UntypedNil
	strLit := false
	if op.expr != nil {
		if lit, ok := unparenExpr(op.expr).(*ast.BasicLit); ok && lit.Kind == token.STRING {
			strLit = true
		}
	}
	if !untyped && !strLit {
		return "", false
	}
	fn := n.Origin().AssocFunc("from_literal")
	var shape string
	if fn != nil && fn.Sig != nil && len(fn.Sig.Params) == 1 {
		shape = c.literalShape(fn.Sig.Params[0].Type)
	}
	if shape == "" {
		if strLit {
			return "", false
		}
		return fmt.Sprintf("; give %s a from_literal function (docs/literals.md), or convert with a function of its package", n), false
	}
	text := constString(op.expr)
	kind := map[string]string{"literal.Integer": "integer", "literal.Decimal": "decimal", "literal.Rational": "numeric", "string": "string"}[shape]
	switch {
	case shape == "string" && !strLit:
		return fmt.Sprintf("%s is a number, and %s takes string literals (its from_literal takes a string); write a string, or convert at run time", text, n), true
	case strLit && shape != "string":
		return fmt.Sprintf("%s is a string, and %s takes %s literals (its from_literal takes a %s); write a number, or parse the text at run time", text, n, kind, shape), true
	case shape != "string" && b.Kind == types.UntypedRune:
		return fmt.Sprintf("%s is a rune, and %s takes %s literals (its from_literal takes a %s); write a number", text, n, kind, shape), true
	case shape == "literal.Integer" && b.Kind != types.UntypedInt:
		return fmt.Sprintf("%s is not an integer, and %s takes integer literals (its from_literal takes a literal.Integer); write an integer, or divide at run time", text, n), true
	}
	if !fn.Pub && c.fn != nil && c.fn.scope != nil && c.currentPkg() != n.Obj.Pkg {
		return fmt.Sprintf("%s.from_literal is not pub, so a literal becomes a %s in its own package only; declare it pub there", n, n), true
	}
	// Of the right kind: converted when the program is built, where
	// a decimal with no ending expansion is refused (literalArg).
	return "", true
}

// literalBeside gives the constant op the type of other, a value of a
// type that takes literals, as the operand of a binary operator: the
// constant is converted, and the operator is then that type's. It
// reports false when it refused op, of the wrong kind.
func (c *Checker) literalBeside(op, other *operand) bool {
	if other.isUntyped() || c.info.Literals[op.expr] != nil {
		return true
	}
	hint, handled := c.literalHint(op, other.typ)
	if !handled {
		return true
	}
	if hint != "" {
		c.errorf(op.pos, "%s", hint)
		return false
	}
	n := other.typ.(*types.Named)
	fn := n.Origin().AssocFunc("from_literal")
	return c.literalOf(op, n, fn, c.literalShape(fn.Sig.Params[0].Type))
}

// finiteDecimal reports whether r has an ending decimal expansion: its
// denominator, in lowest terms, has no prime factor but 2 and 5.
func finiteDecimal(r *big.Rat) bool {
	d := new(big.Int).Set(r.Denom())
	two, five := big.NewInt(2), big.NewInt(5)
	m := new(big.Int)
	for _, p := range []*big.Int{two, five} {
		for {
			q, rem := new(big.Int).QuoRem(d, p, m)
			if rem.Sign() != 0 {
				break
			}
			d = q
		}
	}
	return d.Cmp(big.NewInt(1)) == 0
}

// constString spells a constant expression as written, for a message.
func constString(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.BasicLit:
		switch x.Kind {
		case token.STRING, token.RAWSTRING:
			return `"` + x.Lit + `"`
		case token.RUNE:
			return "'" + x.Lit + "'"
		}
		return x.Lit
	case *ast.ParenExpr:
		return "(" + constString(x.X) + ")"
	case *ast.UnaryExpr:
		return x.Op.String() + constString(x.X)
	case *ast.BinaryExpr:
		return constString(x.X) + " " + x.Op.String() + " " + constString(x.Y)
	}
	return "the constant"
}

// joinedLits records on the result of a join the literals its type came
// from, so that a later branch with a type of its own can still give
// them that type: `[0, 0]` twice and then a `[2]u8`.
func (c *Checker) joinedLits(r, a, b *operand) {
	la, lb := c.branchLits(a), c.branchLits(b)
	delete(c.joinLits, a)
	delete(c.joinLits, b)
	// A branch that never yields, such as a return, decides nothing.
	if (len(la) == 0 && !isNever(a.typ)) || (len(lb) == 0 && !isNever(b.typ)) || len(la)+len(lb) == 0 {
		return
	}
	if c.joinLits == nil {
		c.joinLits = map[*operand][]ast.Expr{}
	}
	c.joinLits[r] = append(append([]ast.Expr{}, la...), lb...)
}
