package checker

import (
	"fmt"
	"math/big"
	"reflect"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/lexer"
	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Collection literals (SPEC §4.2): `[T][a, b]` is a List, `[T]{a, b}`
// a Set and `[K, V]{k: v}` a Map, and `[]{a, b}` and `[]{k: v}` leave
// their types to the elements or to the type wanted. A literal is
// lowered to a block that makes the collection at its final size and
// pushes or inserts each element in order: Info.Erased maps the literal
// to the block, which is checked as any code is and which the backends
// compile.
//
//	{
//	    let mut coll·c = List[T].with_capacity(n)
//	    coll·c.push(a)
//	    coll·c.push(b)
//	    coll·c
//	}
//
// With the types left out and nothing wanted, each element is first
// bound in order, `let coll·x0 = a`, and the element type is the first
// of theirs; a constant number or a None, which takes its type from the
// others, is inserted as it is written once that type is known, and
// the numbers alone are an int, or a float when one of them is, as in
// an array literal.

// collectionLit checks a collection literal through its lowered block.
func (c *Checker) collectionLit(e *ast.CollectionLit, want types.Type) *operand {
	if orig := c.collOrigin(e.Kind); orig != nil && len(e.Types) > 0 && len(e.Types) != len(orig.TypeParams) {
		// [a, b][...] or [A, B, C]{...}: the parser has said how many
		// types the literal takes. What parsed of a file with syntax
		// errors is checked on (the editor's, a package's), and a List
		// of two arguments would be indexed past its parameters.
		return c.invalidOp(e.At)
	}
	if len(e.Elems) == 0 {
		return c.emptyCollection(e, want)
	}
	block, ok := c.info.Erased[e].(*ast.BlockExpr)
	if !ok {
		if block = c.lowerCollection(e, want); block == nil {
			return c.invalidOp(e.At)
		}
		c.info.Erased[e] = block
	}
	n := len(c.errors)
	op := c.expr(block, nil)
	if op.mode == invalid {
		return op
	}
	if len(c.errors) == n {
		c.duplicateKeys(e)
	}
	return &operand{mode: value, typ: op.typ, pos: e.At}
}

// emptyCollection checks [T][], [T]{} or [K, V]{}: the collection's
// default value, which allocates nothing until something is added,
// compiled as the call of the type that only the checker can write.
func (c *Checker) emptyCollection(e *ast.CollectionLit, want types.Type) *operand {
	call, ok := c.info.Erased[e].(*ast.CallExpr)
	if !ok {
		if c.collOrigin(e.Kind) == nil {
			c.errorf(e.At, "a %s literal needs the prelude", collKindName(e.Kind))
			return c.invalidOp(e.At)
		}
		typ := c.collType(e, want)
		if typ == nil {
			c.errorf(e.At, "an empty %s says what it holds: write %s", collKindName(e.Kind), [...]string{ast.ListColl: "[T][]", ast.SetColl: "[T]{}", ast.MapColl: "[K, V]{}"}[e.Kind])
			return c.invalidOp(e.At)
		}
		kt := &ast.KnownType{At: e.At}
		if c.knownTypes == nil {
			c.knownTypes = map[*ast.KnownType]func() types.Type{}
		}
		c.knownTypes[kt] = typ
		call = &ast.CallExpr{At: e.At, Fun: &ast.TypeExpr{T: kt}, End: e.End}
		c.info.Erased[e] = call
	}
	op := c.expr(call, nil)
	if op.mode == invalid {
		return op
	}
	return &operand{mode: value, typ: op.typ, pos: e.At}
}

// collOrigin is the prelude type a literal of kind k makes.
func (c *Checker) collOrigin(k ast.CollKind) *types.Named {
	switch k {
	case ast.ListColl:
		return c.listType
	case ast.SetColl:
		return c.setType
	}
	return c.mapType
}

// collKindName names a literal's kind for a message.
func collKindName(k ast.CollKind) string {
	return [...]string{ast.ListColl: "list", ast.SetColl: "set", ast.MapColl: "map"}[k]
}

// collType is the collection type of a literal, from its written types
// or from want, or nil when the elements are to say it.
func (c *Checker) collType(e *ast.CollectionLit, want types.Type) func() types.Type {
	orig := c.collOrigin(e.Kind)
	if len(e.Types) > 0 {
		return func() types.Type {
			args := make([]types.Type, len(e.Types))
			for i, t := range e.Types {
				args[i] = c.typeOf(t, c.fn.scope)
				if i < len(orig.TypeParams) {
					c.checkTypeArg(orig.TypeParams[i], args[i], t.Pos())
				}
			}
			return orig.Instantiate(args)
		}
	}
	if n, ok := want.(*types.Named); ok && n.Origin() == orig && len(n.Args) == len(orig.TypeParams) {
		return func() types.Type { return n }
	}
	return nil
}

// deferred reports whether an element of a literal whose types are
// left out takes its type from the others: a constant number, or a
// None.
func deferred(x ast.Expr) bool {
	switch x := x.(type) {
	case *ast.ParenExpr:
		return deferred(x.X)
	case *ast.UnaryExpr:
		return (x.Op == token.SUB || x.Op == token.ADD) && deferred(x.X)
	case *ast.BasicLit:
		return x.Kind == token.INT || x.Kind == token.FLOAT
	case *ast.BinaryExpr:
		// 1 + 1 and 0.5 * 3: a constant of numbers alone.
		switch x.Op {
		case token.ADD, token.SUB, token.MUL, token.QUO, token.REM:
			return deferredNumber(x.X) && deferredNumber(x.Y)
		}
	case *ast.Ident:
		return x.Name == "None"
	}
	return false
}

// deferredNumber reports whether x is a deferred element that is a
// number, not a None.
func deferredNumber(x ast.Expr) bool {
	return deferred(x) && !deferredNone(x)
}

// isFloatLit reports whether a deferred element is a float constant.
func isFloatLit(x ast.Expr) bool {
	switch x := x.(type) {
	case *ast.ParenExpr:
		return isFloatLit(x.X)
	case *ast.UnaryExpr:
		return isFloatLit(x.X)
	case *ast.BinaryExpr:
		return isFloatLit(x.X) || isFloatLit(x.Y)
	case *ast.BasicLit:
		return x.Kind == token.FLOAT
	}
	return false
}

// lowerCollection makes the block that builds a literal, or reports
// why it cannot and returns nil.
func (c *Checker) lowerCollection(e *ast.CollectionLit, want types.Type) *ast.BlockExpr {
	if c.collOrigin(e.Kind) == nil {
		c.errorf(e.At, "a %s literal needs the prelude", collKindName(e.Kind))
		return nil
	}
	var src strings.Builder
	var repl []ast.Expr
	hole := func(x ast.Expr) string {
		repl = append(repl, x)
		return fmt.Sprintf("coll__x%d", len(repl)-1)
	}
	if c.collArgs == nil {
		c.collArgs = map[ast.Expr]string{}
	}
	for _, x := range e.Elems {
		c.collArgs[x] = [...]string{ast.ListColl: "list element", ast.SetColl: "set member", ast.MapColl: "map key"}[e.Kind]
	}
	for _, x := range e.Values {
		c.collArgs[x] = "map value"
	}
	typ := c.collType(e, want)
	// cols are the elements and, for a map, the values: each column
	// has its own type.
	cols := [][]ast.Expr{e.Elems}
	if e.Kind == ast.MapColl {
		cols = append(cols, e.Values)
	}
	// args[col][i] is what the insert passes: the element itself, or
	// the name it was bound to.
	args := make([][]string, len(cols))
	// bound maps the name each bound element takes to the element.
	bound := map[string]ast.Expr{}
	fmt.Fprintf(&src, "fn f() {\nlet v = {\n")
	if typ == nil {
		// The types from the elements: each one that is not deferred
		// is bound in order, keys and values alike.
		firsts := make([]ast.Expr, len(cols)) // the first bound of each column
		floats := make([]bool, len(cols))
		for i := range e.Elems {
			for k, col := range cols {
				if i >= len(col) {
					continue
				}
				x := col[i]
				if deferred(x) {
					floats[k] = floats[k] || isFloatLit(x)
					args[k] = append(args[k], hole(x))
					continue
				}
				name := fmt.Sprintf("coll__v%d_%d", k, i)
				bound["coll·"+strings.TrimPrefix(name, "coll__")] = x
				if firsts[k] == nil {
					firsts[k] = x
					fmt.Fprintf(&src, "let %s = %s\n", name, hole(x))
				} else {
					// The others are wanted as the first's type, as an
					// array literal's elements are: a variant's bare
					// name and an expression of numbers adapt to it.
					fmt.Fprintf(&src, "let %s: coll__E%d = %s\n", name, k, hole(x))
				}
				args[k] = append(args[k], name)
			}
		}
		orig := c.collOrigin(e.Kind)
		typ = func() types.Type {
			var ts []types.Type
			for k, first := range firsts {
				var t types.Type
				switch {
				case first != nil:
					t = types.NoShares(c.info.Types[first])
					if b, ok := t.(*types.Basic); ok && b.IsUntyped() {
						t = types.Default(b)
					}
				case floats[k]:
					t = types.Typ[types.Float]
				case len(cols[k]) > 0 && !deferredNone(cols[k][0]):
					t = types.Typ[types.Int]
				}
				if t == nil {
					t = types.Typ[types.Invalid]
					what := "elements"
					if k == 1 {
						what = "values"
					}
					c.errorf(e.At, "this %s's %s do not say what it holds; write its types, as in %s", collKindName(e.Kind), what, [...]string{ast.ListColl: "[T][...]", ast.SetColl: "[T]{...}", ast.MapColl: "[K, V]{...}"}[e.Kind])
				}
				ts = append(ts, t)
			}
			for i, t := range ts {
				if i < len(orig.TypeParams) && t != types.Typ[types.Invalid] {
					c.checkTypeArg(orig.TypeParams[i], t, e.At)
				}
			}
			return orig.Instantiate(ts)
		}
	} else {
		for k, col := range cols {
			for _, x := range col {
				args[k] = append(args[k], hole(x))
			}
		}
	}
	fmt.Fprintf(&src, "let mut coll__c = coll__T.with_capacity(%d)\n", len(e.Elems))
	for i := range e.Elems {
		switch e.Kind {
		case ast.ListColl:
			fmt.Fprintf(&src, "coll__c.push(%s)\n", args[0][i])
		case ast.SetColl:
			fmt.Fprintf(&src, "coll__c.insert(%s)\n", args[0][i])
		case ast.MapColl:
			if i < len(args[1]) {
				fmt.Fprintf(&src, "coll__c.insert(%s, %s)\n", args[0][i], args[1][i])
			}
		}
	}
	fmt.Fprintf(&src, "coll__c\n}\n}\n")
	f, err := parser.ParseFile("collection", []byte(src.String()))
	if err != nil || len(f.Decls) != 1 {
		panic(fmt.Sprintf("collection literal: the lowered block does not parse: %v\n%s", err, src.String()))
	}
	block := f.Decls[0].(*ast.FuncDecl).Body.Stmts[0].(*ast.LetStmt).Value.(*ast.BlockExpr)
	fixLowered(reflect.ValueOf(block), e.At, "coll", "coll__x")
	kt := &ast.KnownType{At: e.At}
	if c.knownTypes == nil {
		c.knownTypes = map[*ast.KnownType]func() types.Type{}
	}
	c.knownTypes[kt] = typ
	holes := map[string]ast.Expr{"coll__T": &ast.TypeExpr{T: kt}}
	// coll__Ek is the type of the first element bound in column k.
	typeHoles := map[string]ast.Type{}
	for k := range cols {
		first := firstOf(cols[k])
		et := &ast.KnownType{At: e.At}
		c.knownTypes[et] = func() types.Type {
			t := c.info.Types[first]
			if b, ok := t.(*types.Basic); ok && b.IsUntyped() {
				t = types.Default(b)
			}
			if t == nil {
				t = types.Typ[types.Invalid]
			}
			// A closure that may cross tasks says nothing of the
			// others (#2222).
			return types.NoShares(t)
		}
		typeHoles[fmt.Sprintf("coll__E%d", k)] = et
	}
	substTypeHoles(reflect.ValueOf(block), typeHoles)
	for i, x := range repl {
		holes[fmt.Sprintf("coll__x%d", i)] = x
	}
	substHoles(reflect.ValueOf(block), holes)
	// A bound element passed to the insert is where it is written, for
	// a message that it is not of the type the others gave.
	eachIdent(reflect.ValueOf(block), func(id *ast.Ident) {
		if x, ok := bound[id.Name]; ok {
			id.At = x.Pos()
			c.collArgs[id] = c.collArgs[x]
		}
	})
	return block
}

// argContext names an argument for a message: what it is in the
// collection literal it was written in, or argument p of f.
func (c *Checker) argContext(x ast.Expr, param, fn string) string {
	if s, ok := c.collArgs[x]; ok {
		return s
	}
	return "argument " + param + " of " + fn
}

// ownContext says what passing x by own does, for a message: build the
// collection literal it was written in, or pass parameter p.
func (c *Checker) ownContext(x ast.Expr, param string) string {
	if s, ok := c.collArgs[x]; ok {
		return "build a " + strings.Fields(s)[0]
	}
	return "pass " + param + " by own"
}

// collKindOf names the prelude collection t is an instance of, or "".
func (c *Checker) collKindOf(t types.Type) string {
	n, ok := t.(*types.Named)
	if !ok {
		return ""
	}
	switch n.Origin() {
	case c.listType:
		return "list"
	case c.setType:
		return "set"
	case c.mapType:
		return "map"
	}
	return ""
}

// collectionCtor is the literal a constructor call of a List, a Set or
// a Map is written as, the types as the call spells them, [T][], [T]{}
// or [K, V]{}, or "" when t is none of the three or the call is an
// empty literal's own lowering: [] alone for a List called with no
// types, which the type wanted gave.
func (c *Checker) collectionCtor(e *ast.CallExpr, t types.Type) string {
	kind := c.collKindOf(t)
	if kind == "" {
		return ""
	}
	if te, ok := e.Fun.(*ast.TypeExpr); ok {
		if _, lowered := te.T.(*ast.KnownType); lowered {
			return ""
		}
	}
	named := func() string {
		var parts []string
		for _, a := range t.(*types.Named).Args {
			parts = append(parts, a.String())
		}
		return strings.Join(parts, ", ")
	}
	args := ""
	if ix, ok := e.Fun.(*ast.IndexExpr); ok && len(ix.Index) > 0 {
		// The types as written: between the [ after the name and the
		// ] before the ( of the call.
		if text := c.ctorText(e, t); strings.HasSuffix(text, "()") {
			i, j := strings.Index(text, "["), strings.LastIndex(text, "]")
			if i >= 0 && j > i {
				args = strings.TrimSpace(text[i+1 : j])
			}
		}
		if args == "" {
			args = named()
		}
	} else if kind == "list" {
		return "[]"
	} else {
		args = named()
	}
	if kind == "list" {
		return "[" + args + "][]"
	}
	return "[" + args + "]{}"
}

// ctorText is a collection's constructor call as written, for a
// message.
func (c *Checker) ctorText(e *ast.CallExpr, t types.Type) string {
	if src := c.srcs[c.file]; src != nil && e.End.Offset < len(src) && ctorStart(e).Offset < e.End.Offset {
		return string(src[ctorStart(e).Offset : e.End.Offset+1])
	}
	return t.String() + "()"
}

// ctorStart is where a constructor call begins: its type's name, before
// the brackets of its arguments.
func ctorStart(e *ast.CallExpr) token.Pos {
	if ix, ok := e.Fun.(*ast.IndexExpr); ok {
		return ix.X.Pos()
	}
	return e.Fun.Pos()
}

// wantsArray reports whether an untyped array literal is an array
// where want is wanted: an array, a slice it is viewed as, or the lanes
// of a vector; with anything else wanted, or nothing, it is a List.
func wantsArray(want types.Type) bool {
	if want == nil {
		return false
	}
	if _, ok := simdArrayWant(want); ok {
		return true
	}
	switch types.Underlying(want).(type) {
	case *types.Array, *types.Slice:
		return true
	}
	return false
}

// deferredNone reports whether x is a None, which says nothing of the
// type it is an Option of.
func deferredNone(x ast.Expr) bool {
	id, ok := x.(*ast.Ident)
	return ok && id.Name == "None"
}

// duplicateKeys reports a set member or a map key written twice as
// the same constant, naming both.
func (c *Checker) duplicateKeys(e *ast.CollectionLit) {
	if e.Kind == ast.ListColl {
		return
	}
	seen := map[string]ast.Expr{}
	for _, x := range e.Elems {
		k, ok := c.constKey(x)
		if !ok {
			continue
		}
		if first, ok := seen[k]; ok {
			what := "member of this set"
			if e.Kind == ast.MapColl {
				what = "key of this map"
			}
			at := first.Pos()
			c.errorf(x.Pos(), "%s is written twice as a %s, here and at %d:%d; a %s holds it once", c.keyText(x), what, at.Line, at.Col, collKindName(e.Kind))
			continue
		}
		seen[k] = x
	}
}

// constKey is the value of a constant key, as a string that two equal
// constants share, and false for a key that is not a constant.
func (c *Checker) constKey(x ast.Expr) (string, bool) {
	if f := c.info.Consts[x]; f != nil {
		if f.IsFloat {
			return "n" + new(big.Rat).SetFloat64(f.Float).RatString(), true
		}
		return "n" + f.Int.String(), true
	}
	switch x := x.(type) {
	case *ast.ParenExpr:
		return c.constKey(x.X)
	case *ast.BasicLit:
		switch x.Kind {
		case token.STRING:
			return "s" + lexer.Unescape(x.Lit), true
		case token.RAWSTRING:
			return "s" + x.Lit, true
		case token.RUNE:
			return "r" + x.Lit, true
		case token.INT, token.FLOAT:
			v, st := c.fold(x, x.Kind == token.FLOAT, nil)
			if st != folded {
				return "", false
			}
			if v.r != nil {
				return "n" + v.r.RatString(), true
			}
			return "n" + v.i.String(), true
		case token.TRUE, token.FALSE:
			return "b" + x.Lit, true
		}
	}
	return "", false
}

// keyText is a constant key as written, for a message.
func (c *Checker) keyText(x ast.Expr) string {
	if b, ok := x.(*ast.BasicLit); ok {
		switch b.Kind {
		case token.STRING:
			return strconv.Quote(lexer.Unescape(b.Lit))
		case token.RAWSTRING:
			return "`" + b.Lit + "`"
		case token.RUNE:
			return "'" + b.Lit + "'"
		}
		return b.Lit
	}
	if f := c.info.Consts[x]; f != nil {
		if f.IsFloat {
			return strconv.FormatFloat(f.Float, 'g', -1, 64)
		}
		return f.Int.String()
	}
	return "this constant"
}

// fixLowered puts every position of a lowered block at pos and renames
// prefix__name to prefix·name, which no program can spell, except the
// holes, whose names begin with keep.
func fixLowered(v reflect.Value, pos token.Pos, prefix, keep string) {
	switch v.Kind() {
	case reflect.Interface, reflect.Ptr:
		if !v.IsNil() {
			fixLowered(v.Elem(), pos, prefix, keep)
		}
	case reflect.Struct:
		if v.Type() == posType {
			v.Set(reflect.ValueOf(pos))
			return
		}
		for i := 0; i < v.NumField(); i++ {
			f := v.Field(i)
			if v.Type().Field(i).Name == "Name" && f.Kind() == reflect.String && strings.HasPrefix(f.String(), prefix+"__") && !strings.HasPrefix(f.String(), keep) && f.String() != "coll__T" && !strings.HasPrefix(f.String(), "coll__E") {
				f.SetString(prefix + "·" + strings.TrimPrefix(f.String(), prefix+"__"))
				continue
			}
			fixLowered(f, pos, prefix, keep)
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			fixLowered(v.Index(i), pos, prefix, keep)
		}
	}
}

// substHoles replaces each identifier of a lowered block named in
// holes with its expression.
func substHoles(v reflect.Value, holes map[string]ast.Expr) {
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return
		}
		if id, ok := v.Interface().(*ast.Ident); ok {
			if x, ok := holes[id.Name]; ok {
				v.Set(reflect.ValueOf(x))
				return
			}
		}
		substHoles(v.Elem(), holes)
	case reflect.Ptr:
		if !v.IsNil() {
			substHoles(v.Elem(), holes)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			substHoles(v.Field(i), holes)
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			substHoles(v.Index(i), holes)
		}
	}
}

// firstOf is the first element of a column that is bound rather than
// deferred, or nil.
func firstOf(col []ast.Expr) ast.Expr {
	for _, x := range col {
		if !deferred(x) {
			return x
		}
	}
	return nil
}

// substTypeHoles replaces each type of a lowered block named in holes.
func substTypeHoles(v reflect.Value, holes map[string]ast.Type) {
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return
		}
		if nt, ok := v.Interface().(*ast.NamedType); ok && len(nt.Path) == 1 && len(nt.Args) == 0 {
			if t, ok := holes[nt.Path[0]]; ok {
				v.Set(reflect.ValueOf(t))
				return
			}
		}
		substTypeHoles(v.Elem(), holes)
	case reflect.Ptr:
		if !v.IsNil() {
			substTypeHoles(v.Elem(), holes)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			substTypeHoles(v.Field(i), holes)
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			substTypeHoles(v.Index(i), holes)
		}
	}
}

// eachIdent calls f on each identifier of a lowered block.
func eachIdent(v reflect.Value, f func(*ast.Ident)) {
	switch v.Kind() {
	case reflect.Interface, reflect.Ptr:
		if v.IsNil() {
			return
		}
		if id, ok := v.Interface().(*ast.Ident); ok {
			f(id)
			return
		}
		eachIdent(v.Elem(), f)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			eachIdent(v.Field(i), f)
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			eachIdent(v.Index(i), f)
		}
	}
}
