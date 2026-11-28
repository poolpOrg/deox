package checker

import (
	"reflect"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Building values from reflective code (docs/reflection.md, step 4):
//
//	T{ for f in fields[T] { let raw = ...; f: value } }
//
// The loop is checked once, as any fields loop, and its body gives the
// field of the round its value with f: value, written once, as a
// statement of the body itself, in a body that neither breaks nor
// continues the loop: so every field gets one value in every round
// that does not leave the function, which is checked here, once. Code
// generation keeps each value in a local of its own, which an early
// exit drops as it drops any, and makes the literal of them at the end.

// fillCtx is a loop filling a literal, while its body is checked.
type fillCtx struct {
	name   string
	handle *types.Var
	elem   types.Type // the field's type, as the body sees it
	top    map[*ast.FillStmt]bool
}

// builder is the function that builds a type parameter's values field
// by field, and the package whose code gives the fields their values.
type builder struct {
	fn  string
	pkg *types.Package
}

// fieldArg is a type argument given for a fields[...] bound.
type fieldArg struct {
	tp   *types.TypeParam
	fb   *types.FieldsBound
	arg  types.Type
	pos  token.Pos
	file string
}

// fillLit checks T{ for f in fields[T] { ... } }.
func (c *Checker) fillLit(e *ast.StructLit, t types.Type) *operand {
	s := e.Fill
	tp, ok := t.(*types.TypeParam)
	if ok && tp.FieldsBound() != nil && tp.FieldsBound().Enum {
		c.errorf(e.At, "%s is an enum, bounded by %s, and a literal of it is one of its variants: v{ for p in fields[v] { ... } }, in for v in variants[%s]", tp.Name, tp.FieldsBound(), tp.Name)
		return c.invalidOp(e.At)
	}
	if !ok || tp.FieldsBound() == nil {
		what := t.String() + " is not a type parameter"
		if ok {
			what = tp.Name + " has no fields[...] bound"
		}
		c.errorf(e.At, "a literal a loop fills is of a type parameter whose bound is fields[...], and %s; give the fields of a struct you know by name", what)
		return c.invalidOp(e.At)
	}
	ix, ok := c.fieldsLoop(s)
	if !ok || len(ix.Index) != 1 {
		c.errorf(s.Iter.Pos(), "the loop that fills a %s walks its fields: for f in fields[%s]", tp.Name, tp.Name)
		return c.invalidOp(e.At)
	}
	if at := c.typeArg(ix.Index[0]); at != types.Typ[types.Invalid] && !types.Identical(at, tp) {
		c.errorf(ix.Index[0].Pos(), "the literal is a %s, and the loop walks the fields of %s; walk fields[%s]", tp.Name, at, tp.Name)
		return c.invalidOp(e.At)
	}
	fill := c.fillCtxOf(s)
	c.fieldsLoop1(s, ix, fill)
	if _, seen := c.builds[tp]; !seen {
		c.builds[tp] = builder{fn: c.fnName(), pkg: tp.FieldsBound().Pkg}
	}
	return &operand{mode: value, typ: tp, pos: e.At}
}

// fillCtxOf checks what a loop filling a literal must be, whatever it
// fills: f: value once, in the body itself, and no break or continue.
func (c *Checker) fillCtxOf(s *ast.ForStmt) *fillCtx {
	fill := &fillCtx{top: map[*ast.FillStmt]bool{}}
	if bp, ok := s.Pattern.(*ast.BindPat); ok {
		fill.name = bp.Name
	}
	n := 0
	for _, st := range s.Body.Stmts {
		if fs, ok := st.(*ast.FillStmt); ok {
			fill.top[fs] = true
			n++
			if n == 2 {
				c.errorf(fs.At, "%s is given its value twice in a round; keep one %s: value", fill.name, fill.name)
			}
		}
	}
	if n == 0 && fill.name != "" {
		c.errorf(s.Body.End, "the body gives %s no value, and every field of the literal needs one; end the body with %s: value", fill.name, fill.name)
	}
	for _, j := range loopJumps(s.Body) {
		c.errorf(j.Pos(), "the loop that fills a literal gives every field a value, and %s would leave one without; compute the value with an if or a match instead", jumpWord(j))
	}
	return fill
}

// fillStmt checks f: value.
func (c *Checker) fillStmt(s *ast.FillStmt) {
	var fill *fillCtx
	if n := len(c.fills); n > 0 && c.fills[n-1].name == s.Name {
		fill = c.fills[n-1]
	}
	switch {
	case fill == nil || fill.handle == nil:
		c.errorf(s.At, "%s: value gives a field its value in a literal a loop fills, T{ for %s in fields[T] { ... } }, and this is not in one", s.Name, s.Name)
		c.expr(s.Value, nil)
		return
	case fill.handle.Depth < c.fn.depth:
		c.errorf(s.At, "%s: value is in a closure, which is made once and does not give a round's field its value; write it in the loop's body", s.Name)
		c.expr(s.Value, nil)
		return
	case !fill.top[s]:
		c.errorf(s.At, "%s: value is a statement of the loop's body itself, so that every round gives one; choose the value with an if or a match: %s: if ... { } else { }", s.Name, s.Name)
		c.expr(s.Value, nil)
		return
	}
	c.info.FillStmts[s] = fill.handle
	want := fill.elem
	if t, ok := c.fieldNarrow[fill.handle]; ok {
		want = t
	}
	what := "the field " + s.Name + " is about"
	op := c.valueExpr(s.Value, want, what)
	if op.mode == invalid {
		return
	}
	c.fixOpen(op, want)
	c.assignTo(op, want, what, op.pos)
	c.consume(op, "give a field its value")
	if op.mode == value {
		c.noViewIn(op.typ, "a struct", op.pos)
	}
}

// loopJumps returns the breaks and continues of a loop's body that
// leave or continue the loop itself: unlabelled, outside loops and
// closures nested in it.
func loopJumps(body *ast.Block) []ast.Stmt {
	var out []ast.Stmt
	walkPrune(reflect.ValueOf(body), func(m any) bool {
		switch x := m.(type) {
		case *ast.FuncLit, *ast.ForStmt, *ast.WhileStmt, *ast.LoopStmt:
			return false
		case *ast.BreakStmt:
			if x.Label == "" {
				out = append(out, x)
			}
		case *ast.ContinueStmt:
			if x.Label == "" {
				out = append(out, x)
			}
		}
		return true
	})
	return out
}

// walkPrune visits the nodes reachable from v, in source order, and
// those below a node only when visit returns true for it.
func walkPrune(v reflect.Value, visit func(any) bool) {
	switch v.Kind() {
	case reflect.Interface, reflect.Ptr:
		if v.IsNil() {
			return
		}
		if v.Kind() == reflect.Ptr && v.Elem().Kind() == reflect.Struct {
			if !visit(v.Interface()) {
				return
			}
		}
		walkPrune(v.Elem(), visit)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			walkPrune(v.Field(i), visit)
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			walkPrune(v.Index(i), visit)
		}
	}
}

// fnName is the name of the function being checked, for a message.
func (c *Checker) fnName() string {
	for fs := c.fn; fs != nil; fs = fs.outer {
		if fs.fn != nil {
			return fs.fn.Name()
		}
	}
	return "a function"
}

func jumpWord(s ast.Stmt) string {
	if _, ok := s.(*ast.BreakStmt); ok {
		return "break"
	}
	return "continue"
}

// checkBuilds checks, once every body is, the type arguments given for
// a parameter some literal builds field by field: every field of the
// struct is one the bound's package can name, or a field would be left
// without a value. A type parameter given for such a parameter is built
// too, so what is given for it is checked the same way.
func (c *Checker) checkBuilds() {
	if len(c.builds) == 0 {
		return
	}
	for changed := true; changed; {
		changed = false
		for _, fa := range c.fieldArgs {
			if atp, ok := fa.arg.(*types.TypeParam); ok {
				if b, ok := c.builds[fa.tp]; ok {
					if _, done := c.builds[atp]; !done {
						c.builds[atp] = b
						changed = true
					}
				}
			}
		}
	}
	seen := map[token.Pos]bool{}
	saved := c.file
	defer func() { c.file = saved }()
	for _, fa := range c.fieldArgs {
		b, ok := c.builds[fa.tp]
		if !ok || seen[fa.pos] {
			continue
		}
		n, ok := fa.arg.(*types.Named)
		if !ok {
			continue
		}
		st, ok := n.Underlying().(*types.Struct)
		if !ok {
			continue
		}
		visible, _ := types.VisibleFields(n, b.pkg)
		if len(visible) == len(st.Fields) {
			continue
		}
		for _, f := range st.Fields {
			if !f.Pub && !(n.Obj != nil && n.Obj.Pkg == b.pkg) {
				seen[fa.pos] = true
				c.file = fa.file
				c.errorf(fa.pos, "%s builds a %s field by field, and its field %s is not pub, so package %s cannot give it a value; make it pub, or build the %s by hand", b.fn, n, f.Name, b.pkg.Name, n)
				break
			}
		}
	}
}
