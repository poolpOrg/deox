// Package expand writes a function that walks the fields of a type
// (`for f in fields[T]`, docs/reflection.md) as it is for given type
// arguments: each loop unrolled, a block a field, f.name, f.index and
// f.get(v) replaced by what they are in that round, and the type
// parameters by the types. `deox expand` prints it, and checks it
// beside the source it came from.
package expand

import (
	"bytes"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/format"
	"github.com/poolpOrg/deox/internal/types"
)

// Func returns the source of fd, a function of pkg whose source is
// src, instantiated with args, and the name the instance is given.
func Func(info *checker.Info, pkg *types.Package, src []byte, fd *ast.FuncDecl, args []types.Type) (name, text string, err error) {
	fn := info.Funcs[fd]
	if fn == nil || fd.Body == nil {
		return "", "", fmt.Errorf("%s has no body to expand", fd.Name)
	}
	tps := fn.Sig.TypeParams
	if len(args) != len(tps) {
		return "", "", fmt.Errorf("%s takes %d type argument(s), %d given", fd.Name, len(tps), len(args))
	}
	x := &expander{info: info, pkg: pkg, src: src, binds: map[*types.TypeParam]types.Type{}, rounds: map[*types.Var]round{}, filling: map[*ast.ForStmt]bool{}, armParams: map[string]bool{}}
	var suffix []string
	for i, tp := range tps {
		x.binds[tp] = args[i]
		suffix = append(suffix, ident(Spell(args[i], pkg)))
	}
	name = fd.Name + "_" + strings.Join(suffix, "_")
	start, end := fd.At.Offset, fd.Body.End.Offset+1
	// The name and its type parameters, fn describe[T: ...], become the
	// instance's name.
	at := bytes.Index(src[start:end], []byte(fd.Name+"["))
	if at < 0 {
		return "", "", fmt.Errorf("%s is not generic", fd.Name)
	}
	open := start + at + len(fd.Name)
	close := matching(src, open)
	if close < 0 {
		return "", "", fmt.Errorf("the type parameters of %s do not close", fd.Name)
	}
	x.sites = append(x.sites, site{off: start + at, end: close + 1, text: name})
	for _, mi := range info.MatchTypes {
		for _, arm := range mi.Arms {
			for _, t := range arm.Types {
				if p, ok := t.(*types.Pattern); ok {
					for _, a := range p.Args {
						if tp, ok := a.(*types.TypeParam); ok {
							x.armParams[tp.Name] = true
						}
					}
				}
			}
		}
	}
	x.collect(fd)
	sort.SliceStable(x.sites, func(i, j int) bool { return x.sites[i].off < x.sites[j].off })
	out := x.render(start, end)
	if x.err != nil {
		return "", "", x.err
	}
	formatted, ferr := format.Source(name+".dx", []byte(out+"\n"))
	if ferr != nil {
		// Shown as it is: the second check says what is wrong with it.
		return name, out + "\n", nil
	}
	return name, string(formatted), nil
}

// Spell writes a type as source in pkg writes it.
func Spell(t types.Type, pkg *types.Package) string {
	n, ok := t.(*types.Named)
	if !ok {
		return types.LongString(t)
	}
	s := n.Obj.Name()
	if p := n.Obj.Pkg; p != nil && p != pkg && p.Name != "prelude" {
		s = p.Name + "." + s
	}
	if len(n.Args) > 0 {
		var parts []string
		for _, a := range n.Args {
			parts = append(parts, Spell(a, pkg))
		}
		s += "[" + strings.Join(parts, ", ") + "]"
	}
	return s
}

func ident(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '.' || r == '[' || r == ',':
			b.WriteByte('_')
		}
	}
	return b.String()
}

// matching returns the offset of the bracket that closes the one at
// open, or -1.
func matching(src []byte, open int) int {
	depth := 0
	for i := open; i < len(src); i++ {
		switch src[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

type round struct {
	field *types.Field
	index int
	// variant is the variant a variants loop's round is about, or, for
	// a loop over its payload, the variant the field is in; enum is
	// the enum it is a variant of.
	variant *types.Variant
	enum    types.Type
}

// A site is a part of the source the expansion replaces: by text, or
// by what a function makes of it in the round at hand.
type site struct {
	off, end int
	text     string
	make     func() string
}

type expander struct {
	info   *checker.Info
	pkg    *types.Package
	src    []byte
	binds  map[*types.TypeParam]types.Type
	rounds map[*types.Var]round
	sites  []site
	err    error
	// filling are the loops of literals they fill, which are written
	// out by fill, not by loop.
	filling map[*ast.ForStmt]bool
	// armParams are the names the patterns of match type arms give
	// elements, List[E: Codec], bound when an arm is chosen.
	armParams map[string]bool
}

// render writes src[from:to] with the sites inside it replaced.
func (x *expander) render(from, to int) string {
	var b strings.Builder
	at := from
	for _, s := range x.sites {
		if s.off < at || s.end > to {
			continue
		}
		b.Write(x.src[at:s.off])
		if s.make != nil {
			b.WriteString(s.make())
		} else {
			b.WriteString(s.text)
		}
		at = s.end
	}
	b.Write(x.src[at:to])
	return b.String()
}

// collect finds the sites of a declaration: the uses of its type
// parameters, the fields loops, and the handles' uses.
func (x *expander) collect(fd *ast.FuncDecl) {
	walk(fd, func(n ast.Node) bool {
		switch e := n.(type) {
		case *ast.NamedType:
			if len(e.Path) == 1 {
				if t := x.paramNamed(e.Path[0]); t != "" {
					x.sites = append(x.sites, site{off: e.At.Offset, end: e.At.Offset + len(e.Path[0]), text: t})
				} else if x.armParams[e.Path[0]] {
					name := e.Path[0]
					x.sites = append(x.sites, site{off: e.At.Offset, end: e.At.Offset + len(name), make: func() string {
						if t := x.paramNamed(name); t != "" {
							return t
						}
						return name
					}})
				}
			}
		case *ast.Ident:
			if tn, ok := x.info.Uses[e].(*types.TypeName); ok {
				if tp, ok := tn.Type.(*types.TypeParam); ok {
					if t, ok := x.binds[tp]; ok {
						x.sites = append(x.sites, site{off: e.At.Offset, end: e.At.Offset + len(e.Name), text: Spell(t, x.pkg)})
					} else if tp.Index == -1 {
						// An element an arm's pattern names, List[E: ...]:
						// known when the arm is chosen for a field.
						name := e.Name
						x.sites = append(x.sites, site{off: e.At.Offset, end: e.At.Offset + len(name), make: func() string {
							if t, ok := x.binds[tp]; ok {
								return Spell(t, x.pkg)
							}
							return name
						}})
					}
				}
			}
		case *ast.ForStmt:
			if ii := x.info.Iters[e]; ii != nil && ii.Kind == checker.IterFields && !x.filling[e] {
				x.loop(e, ii.Elem.(*types.FieldHandle))
			}
			if ii := x.info.Iters[e]; ii != nil && ii.Kind == checker.IterVariants {
				x.variantsLoop(e, ii.Elem.(*types.VariantHandle))
			}
		case *ast.StructLit:
			if e.Fill != nil {
				if ii := x.info.Iters[e.Fill]; ii != nil {
					x.filling[e.Fill] = true
					x.fill(e, ii.Elem.(*types.FieldHandle))
				}
			}
		case *ast.SelectorExpr:
			if op := x.info.FieldOps[e]; op != nil {
				x.op(e.X.Pos().Offset, e.At.Offset+x.selEnd(e), op)
			}
			if op := x.info.VariantOps[e]; op != nil {
				x.variantOp(e.X.Pos().Offset, e.At.Offset+x.selEnd(e), op)
			}
		case *ast.CallExpr:
			if op := x.info.FieldOps[e]; op != nil {
				x.op(e.Fun.(*ast.SelectorExpr).X.Pos().Offset, e.End.Offset+1, op)
				return false
			}
			if op := x.info.VariantOps[e]; op != nil {
				x.variantOp(e.Fun.(*ast.SelectorExpr).X.Pos().Offset, e.End.Offset+1, op)
				return false
			}
		case *ast.OrExpr:
			// f.tag(KEY) or FALLBACK is the tag, when the field has
			// one, and the fallback alone when it does not: a bare
			// None would not say what it is None of.
			if op := x.info.FieldOps[e.X]; op != nil && op.Op == "tag" {
				x.sites = append(x.sites, site{off: start(e.X), end: start(e.Fallback), make: func() string {
					if v, ok := x.rounds[op.Handle].field.Tag(op.Key); ok {
						return "Some(" + strconv.Quote(v) + ") or "
					}
					return ""
				}})
			} else if op := x.info.VariantOps[e.X]; op != nil && op.Op == "tag" {
				x.sites = append(x.sites, site{off: start(e.X), end: start(e.Fallback), make: func() string {
					if v, ok := x.rounds[op.Handle].variant.Tag(op.Key); ok {
						return "Some(" + strconv.Quote(v) + ") or "
					}
					return ""
				}})
			}
		case *ast.MatchExpr:
			if mi := x.info.MatchTypes[e]; mi != nil {
				x.matchType(e, mi)
			}
		case *ast.FString:
			// {f.name} in an f-string is the name itself, as text.
			for _, part := range e.Parts {
				sel, ok := part.X.(*ast.SelectorExpr)
				if !ok || part.Spec != "" {
					continue
				}
				var name func() string
				if op := x.info.FieldOps[part.X]; op != nil && op.Op == "name" {
					name = func() string { return x.rounds[op.Handle].field.Name }
				} else if op := x.info.VariantOps[part.X]; op != nil && op.Op == "name" {
					name = func() string { return x.rounds[op.Handle].variant.Name }
				} else {
					continue
				}
				off, end := sel.X.Pos().Offset, sel.At.Offset+x.selEnd(sel)
				if off > 0 && x.src[off-1] == '{' && end < len(x.src) && x.src[end] == '}' {
					x.sites = append(x.sites, site{off: off - 1, end: end + 1, make: func() string {
						return strings.NewReplacer("{", "{{", "}", "}}").Replace(name())
					}})
				}
			}
		}
		return true
	})
}

// selEnd returns the length of x.sel from its position.
func (x *expander) selEnd(e *ast.SelectorExpr) int {
	i := bytes.Index(x.src[e.At.Offset:], []byte(e.Sel))
	if i < 0 {
		return 0
	}
	return i + len(e.Sel)
}

// paramNamed returns the spelling of the type a type parameter named
// name is bound to, or "".
func (x *expander) paramNamed(name string) string {
	for tp, t := range x.binds {
		if tp.Name == name {
			return Spell(t, x.pkg)
		}
	}
	return ""
}

func (x *expander) op(off, end int, op *checker.FieldOp) {
	s := site{off: off, end: end}
	switch op.Op {
	case "name":
		s.make = func() string { return strconv.Quote(x.rounds[op.Handle].field.Name) }
	case "index":
		s.make = func() string { return strconv.Itoa(x.rounds[op.Handle].index) }
	case "type":
		s.make = func() string { return Spell(x.rounds[op.Handle].field.Type, x.pkg) }
	case "tag":
		s.make = func() string {
			if v, ok := x.rounds[op.Handle].field.Tag(op.Key); ok {
				return "Some(" + strconv.Quote(v) + ")"
			}
			return "Option[string].None"
		}
	case "get":
		arg := op.Arg
		// The argument is what lies between get( and the closing
		// parenthesis, which the call's own site ends at.
		s.make = func() string {
			text := strings.TrimSpace(x.render(arg.Pos().Offset, end-1))
			r := x.rounds[op.Handle]
			if r.variant != nil {
				// A payload's field: matched out of the value, which
				// is that variant or a panic.
				var pats []string
				for i := range r.variant.Fields {
					if i == r.index {
						pats = append(pats, "field")
					} else {
						pats = append(pats, "_")
					}
				}
				return fmt.Sprintf("(match %s { %s(%s) => field, _ => panic(%q) })", text, r.variant.Name, strings.Join(pats, ", "), "field "+r.field.Name+" of variant "+r.variant.Name+" read from another variant")
			}
			if _, simple := arg.(*ast.Ident); !simple {
				text = "(" + text + ")"
			}
			return text + "." + r.field.Name
		}
	}
	x.sites = append(x.sites, s)
}

// loop unrolls a fields loop: a block a field, or, when the body
// breaks out of the loop or continues it, a one-round loop a field,
// inside a one-round loop that a break leaves.
func (x *expander) loop(s *ast.ForStmt, h *types.FieldHandle) {
	handle := x.info.Defs[s.Pattern]
	off := s.At.Offset
	if s.Label != "" {
		off = s.LabelAt.Offset
	}
	label := s.Label
	if label == "" {
		label = "fields_" + handle.Name()
	}
	jumps := x.jumps(s)
	for _, j := range jumps {
		j := j
		x.sites = append(x.sites, site{off: j.off, end: j.end, make: func() string {
			if j.brk {
				return "break " + label
			}
			return "continue " + label + "_" + x.rounds[handle].field.Name
		}})
	}
	x.sites = append(x.sites, site{off: off, end: s.Body.End.Offset + 1, make: func() string {
		fields, outer, ok := x.fieldsOf(h)
		if !ok {
			return ""
		}
		var b strings.Builder
		if len(jumps) > 0 {
			fmt.Fprintf(&b, "%s:\nfor _ in 0..1 {\n", label)
		}
		for i, f := range fields {
			x.rounds[handle] = round{field: f, index: i, variant: outer.variant, enum: outer.enum}
			body := x.render(s.Body.At.Offset+1, s.Body.End.Offset)
			fmt.Fprintf(&b, "// field %s\n", f.Name)
			if len(jumps) > 0 {
				fmt.Fprintf(&b, "%s_%s:\nfor _ in 0..1 {%s}\n", label, f.Name, body)
			} else {
				fmt.Fprintf(&b, "{%s}\n", body)
			}
		}
		delete(x.rounds, handle)
		if len(jumps) > 0 {
			b.WriteString("}")
		}
		return strings.TrimSuffix(b.String(), "\n")
	}})
}

type jump struct {
	off, end int
	brk      bool
}

// jumps finds the breaks and continues of a fields loop's body that
// leave or continue that loop.
func (x *expander) jumps(s *ast.ForStmt) []jump {
	var out []jump
	var visit func(n ast.Node, inner bool)
	visit = func(n ast.Node, inner bool) {
		walk(n, func(m ast.Node) bool {
			if m == n {
				return true
			}
			switch e := m.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ForStmt, *ast.WhileStmt, *ast.LoopStmt:
				visit(m, true)
				return false
			case *ast.BreakStmt:
				if (!inner && e.Label == "") || (s.Label != "" && e.Label == s.Label) {
					out = append(out, jump{off: e.At.Offset, end: e.At.Offset + len("break") + labelLen(e.Label), brk: true})
				}
			case *ast.ContinueStmt:
				if (!inner && e.Label == "") || (s.Label != "" && e.Label == s.Label) {
					out = append(out, jump{off: e.At.Offset, end: e.At.Offset + len("continue") + labelLen(e.Label)})
				}
			}
			return true
		})
	}
	visit(s.Body, false)
	return out
}

func labelLen(l string) int {
	if l == "" {
		return 0
	}
	return 1 + len(l)
}

// walk calls f on n and, while f returns true, on every node below it.
func walk(n ast.Node, f func(ast.Node) bool) {
	walkValue(reflect.ValueOf(n), f)
}

var nodeType = reflect.TypeOf((*ast.Node)(nil)).Elem()

func walkValue(v reflect.Value, f func(ast.Node) bool) {
	switch v.Kind() {
	case reflect.Interface:
		if !v.IsNil() {
			walkValue(v.Elem(), f)
		}
	case reflect.Pointer:
		if v.IsNil() {
			return
		}
		if v.Type().Implements(nodeType) {
			if !f(v.Interface().(ast.Node)) {
				return
			}
		}
		walkValue(v.Elem(), f)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).Name == "Defaults" {
				// Filled in by the checker: not in the source.
				continue
			}
			walkValue(v.Field(i), f)
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			walkValue(v.Index(i), f)
		}
	}
}

// matchType replaces a `match type f.type` with the arm the round's
// field takes: its body, a block as a block and an expression as one.
func (x *expander) matchType(e *ast.MatchExpr, mi *checker.MatchTypeInfo) {
	x.sites = append(x.sites, site{off: e.At.Offset, end: e.End.Offset + 1, make: func() string {
		r, ok := x.rounds[mi.Handle]
		if !ok {
			x.err = fmt.Errorf("a match type outside the round of its loop")
			return ""
		}
		for i, arm := range mi.Arms {
			match := arm.Types == nil
			for _, t := range arm.Types {
				if types.Satisfies(r.field.Type, t) {
					match = true
				}
			}
			if !match {
				continue
			}
			// The elements the arm's pattern names, for its body.
			added := map[*types.TypeParam]types.Type{}
			types.Unify(arm.Elem, r.field.Type, added)
			for tp, t := range added {
				if _, ok := x.binds[tp]; !ok {
					x.binds[tp] = t
					defer delete(x.binds, tp)
				}
			}
			body := e.Arms[i].Body
			if be, ok := body.(*ast.BlockExpr); ok && !be.Bare {
				return x.render(be.Block.At.Offset, be.Block.End.Offset+1)
			}
			return x.render(start(body), x.armEnd(e, i))
		}
		x.err = fmt.Errorf("no arm of a match type matches field %s", r.field.Name)
		return ""
	}})
}

// armEnd returns where the body of arm i of a match ends: before the
// next arm, or the match's closing brace, without the space between.
func (x *expander) armEnd(e *ast.MatchExpr, i int) int {
	end := e.End.Offset
	if i+1 < len(e.Arms) {
		end = e.Arms[i+1].At.Offset
	}
	for end > 0 && strings.ContainsRune(" \t\n,", rune(x.src[end-1])) {
		end--
	}
	return end
}

// start returns where the text of an expression begins: the least
// position of anything in it, since a call is placed at its parenthesis
// and a selection at its dot.
func start(n ast.Node) int {
	least := n.Pos().Offset
	walk(n, func(m ast.Node) bool {
		if p := m.Pos(); p.IsValid() && p.Offset < least {
			least = p.Offset
		}
		return true
	})
	return least
}

// fill writes out T{ for f in fields[T] { ... } } as the literal it
// makes: each field given a block, the round's body, whose value is
// what f: value gives, so the expansion is ordinary source.
func (x *expander) fill(e *ast.StructLit, h *types.FieldHandle) {
	s := e.Fill
	handle := x.info.Defs[s.Pattern]
	body := s.Body
	// f: value becomes the value, as the block's last expression, or a
	// let of it that the block ends with when statements follow it.
	for i, st := range body.Stmts {
		fs, ok := st.(*ast.FillStmt)
		if !ok {
			continue
		}
		last := i == len(body.Stmts)-1
		end := body.End.Offset
		if !last {
			end = start(body.Stmts[i+1])
		}
		for end > 0 && strings.ContainsRune(" \t\n;", rune(x.src[end-1])) {
			end--
		}
		value := fs.Value
		x.sites = append(x.sites, site{off: fs.At.Offset, end: end, make: func() string {
			v := x.render(start(value), end)
			name := x.rounds[handle].field.Name + "_value"
			if !last {
				return "let " + name + " = " + v
			}
			if strings.HasPrefix(strings.TrimSpace(v), "{") {
				// A block where a statement may begin is a statement:
				// bound to a name, it is a value.
				return "let " + name + " = " + v + "\n" + name
			}
			return v
		}})
	}
	x.sites = append(x.sites, site{off: start(e), end: e.End.Offset + 1, make: func() string {
		fields, outer, ok := x.fieldsOf(h)
		if !ok {
			return ""
		}
		lastFill := false
		if k := len(body.Stmts); k > 0 {
			_, lastFill = body.Stmts[k-1].(*ast.FillStmt)
		}
		var b strings.Builder
		if outer.variant != nil {
			// v{ ... }: the variant's constructor, its payload given by
			// name or by position as declared.
			b.WriteString(Spell(outer.enum, x.pkg) + "." + outer.variant.Name)
			if len(fields) == 0 {
				return b.String()
			}
			b.WriteString("(\n")
		} else {
			b.WriteString(Spell(x.binds[h.Of], x.pkg) + "{\n")
		}
		for i, f := range fields {
			x.rounds[handle] = round{field: f, index: i, variant: outer.variant, enum: outer.enum}
			text := x.render(body.At.Offset+1, body.End.Offset)
			if !lastFill {
				text = strings.TrimRight(text, " \t\n;") + "\n" + f.Name + "_value\n"
			}
			name := f.Name + ": "
			if outer.variant != nil && outer.variant.Fields[i].Name == "" {
				name = ""
			}
			fmt.Fprintf(&b, "// field %s\n%s{%s},\n", f.Name, name, text)
		}
		delete(x.rounds, handle)
		if outer.variant != nil {
			b.WriteString(")")
		} else {
			b.WriteString("}")
		}
		return b.String()
	}})
}

// fieldsOf returns the fields a fields loop walks for the type
// arguments: a struct's, or the payload of the variant the enclosing
// variants loop is at, which outer names.
func (x *expander) fieldsOf(h *types.FieldHandle) ([]*types.Field, round, bool) {
	if h.Variant != nil {
		r, ok := x.rounds[h.Variant]
		if !ok || r.variant == nil {
			x.err = fmt.Errorf("fields[%s] outside the round of its variants loop", h.Variant.Name())
			return nil, round{}, false
		}
		return types.PayloadFields(r.variant), r, true
	}
	t, ok := x.binds[h.Of]
	if !ok {
		x.err = fmt.Errorf("fields[%s]: %s has no type argument here", h.Of.Name, h.Of.Name)
		return nil, round{}, false
	}
	fields, ok := types.VisibleFields(t, h.Of.FieldsBound().Pkg)
	if !ok {
		x.err = fmt.Errorf("fields[%s]: %s is not a struct", h.Of.Name, Spell(t, x.pkg))
		return nil, round{}, false
	}
	return fields, round{}, true
}

// variantOp writes v.name, v.index and v.is(x) as what they are in the
// round at hand.
func (x *expander) variantOp(off, end int, op *checker.VariantOp) {
	s := site{off: off, end: end}
	switch op.Op {
	case "name":
		s.make = func() string { return strconv.Quote(x.rounds[op.Handle].variant.Name) }
	case "index":
		s.make = func() string { return strconv.Itoa(x.rounds[op.Handle].variant.Index) }
	case "tag":
		s.make = func() string {
			if v, ok := x.rounds[op.Handle].variant.Tag(op.Key); ok {
				return "Some(" + strconv.Quote(v) + ")"
			}
			return "Option[string].None"
		}
	case "is":
		arg := op.Arg
		s.make = func() string {
			v := x.rounds[op.Handle].variant
			pat := v.Name
			if len(v.Fields) > 0 {
				pat += "(" + strings.TrimSuffix(strings.Repeat("_, ", len(v.Fields)), ", ") + ")"
			}
			return fmt.Sprintf("(match %s { %s => true, _ => false })", strings.TrimSpace(x.render(arg.Pos().Offset, end-1)), pat)
		}
	}
	x.sites = append(x.sites, s)
}

// variantsLoop unrolls `for v in variants[T]` as loop unrolls a fields
// loop: a block a variant, or a one-round loop a variant when the body
// breaks or continues.
func (x *expander) variantsLoop(s *ast.ForStmt, h *types.VariantHandle) {
	handle := x.info.Defs[s.Pattern]
	off := s.At.Offset
	if s.Label != "" {
		off = s.LabelAt.Offset
	}
	label := s.Label
	if label == "" {
		label = "variants_" + handle.Name()
	}
	jumps := x.jumps(s)
	for _, j := range jumps {
		j := j
		x.sites = append(x.sites, site{off: j.off, end: j.end, make: func() string {
			if j.brk {
				return "break " + label
			}
			return "continue " + label + "_" + x.rounds[handle].variant.Name
		}})
	}
	x.sites = append(x.sites, site{off: off, end: s.Body.End.Offset + 1, make: func() string {
		t, ok := x.binds[h.Of]
		if !ok {
			x.err = fmt.Errorf("variants[%s]: %s has no type argument here", h.Of.Name, h.Of.Name)
			return ""
		}
		vs, ok := types.EnumVariants(t)
		if !ok {
			x.err = fmt.Errorf("variants[%s]: %s is not an enum", h.Of.Name, Spell(t, x.pkg))
			return ""
		}
		var b strings.Builder
		if len(jumps) > 0 {
			fmt.Fprintf(&b, "%s:\nfor _ in 0..1 {\n", label)
		}
		for _, v := range vs {
			x.rounds[handle] = round{variant: v, enum: t}
			body := x.render(s.Body.At.Offset+1, s.Body.End.Offset)
			fmt.Fprintf(&b, "// variant %s\n", v.Name)
			if len(jumps) > 0 {
				fmt.Fprintf(&b, "%s_%s:\nfor _ in 0..1 {%s}\n", label, v.Name, body)
			} else {
				fmt.Fprintf(&b, "{%s}\n", body)
			}
		}
		delete(x.rounds, handle)
		if len(jumps) > 0 {
			b.WriteString("}")
		}
		return strings.TrimSuffix(b.String(), "\n")
	}})
}
