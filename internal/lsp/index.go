package lsp

import (
	"bytes"
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// target is what a name refers to: where it is declared, when that is a
// place in a file, and what hover says about it. Two names refer to the
// same thing when their targets are the same place.
type target struct {
	name string
	file string    // "" when there is nowhere to go: a builtin, a package
	pos  token.Pos // of the name in its declaration
	code string    // the declaration or the type, as source
	doc  string    // its /// comment

	kind string      // what kind of thing it is, in the protocol's token types; "" when unknown
	typ  types.Type  // the type of a value, or the type a type name stands for
	fn   *types.Func // the function, for a call's signature
	std  bool        // declared by the language or its library
	mut  bool        // a variable that may be assigned
}

// occurrence is a name in a file, with the bytes it covers.
type occurrence struct {
	lo, hi  int
	resolve func() *target
}

// binding is a local variable and the bytes of the file where it is in
// scope: after lo, up to hi.
type binding struct {
	v      *types.Var
	at     int
	lo, hi int
}

// fileIndex is every name of one file of the entry package. The syntax
// tree records where nodes start but not where most names are, so the
// names are found again in the source: at the node for the ones that
// start it, in the tokens after it for the others.
type fileIndex struct {
	path     string
	text     *text
	occs     []occurrence
	bindings []binding
	// shorthands are the fields of struct patterns written alone,
	// `Name{ field }`: one name that is the field and the local it binds.
	shorthands []shorthand
}

// shorthand is a field named alone in a struct pattern. The occurrence
// at lo is the local; field resolves the field of the same name.
type shorthand struct {
	lo, hi int
	field  func() *target
}

// at returns the name under a byte offset; the end of a name counts, so
// a cursor just after one finds it.
func (fi *fileIndex) at(off int) *occurrence {
	var found *occurrence
	for i := range fi.occs {
		o := &fi.occs[i]
		if o.lo <= off && off < o.hi {
			return o
		}
		if o.hi == off {
			found = o
		}
	}
	return found
}

// index builds, once, the index of a file.
func (sn *snapshot) index(path string) *fileIndex {
	if fi := sn.files[path]; fi != nil {
		return fi
	}
	fi := &fileIndex{path: path, text: sn.text(path)}
	sn.files[path] = fi
	if fi.text == nil || sn.main == nil {
		return fi
	}
	b := &indexer{sn: sn, fi: fi, t: fi.text, toks: sn.tokens(path)}
	for _, d := range sn.decls(path) {
		b.tparams = b.typeParams(d)
		walk(d, b.visit)
	}
	sort.SliceStable(fi.occs, func(i, j int) bool { return fi.occs[i].lo < fi.occs[j].lo })
	return fi
}

// walk visits every node under n, parents first, with the chain of
// nodes above it. It goes by reflection over the tree's structs, so it
// knows every node the parser can produce. What the checker added to
// the tree is written nowhere and is left out: the calls that evaluate
// the defaults a call leaves to its function.
func walk(n any, visit func(n any, parents []any)) {
	walkValue(reflect.ValueOf(n), nil, visit)
}

func walkValue(v reflect.Value, parents []any, visit func(n any, parents []any)) {
	switch v.Kind() {
	case reflect.Interface:
		if !v.IsNil() {
			walkValue(v.Elem(), parents, visit)
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			walkValue(v.Index(i), parents, visit)
		}
	case reflect.Ptr:
		if v.IsNil() || v.Elem().Kind() != reflect.Struct {
			return
		}
		n := v.Interface()
		visit(n, parents)
		parents = append(parents[:len(parents):len(parents)], n)
		e := v.Elem()
		_, call := n.(*ast.CallExpr)
		for i := 0; i < e.NumField(); i++ {
			if call && e.Type().Field(i).Name == "Defaults" {
				continue
			}
			walkValue(e.Field(i), parents, visit)
		}
	}
}

var posType = reflect.TypeOf(token.Pos{})

// lastOffset is the largest byte offset recorded anywhere under n: where
// its last piece starts, which is as close to its end as the tree knows.
func lastOffset(n any) int {
	last := -1
	var rec func(v reflect.Value)
	rec = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Interface, reflect.Ptr:
			if !v.IsNil() {
				rec(v.Elem())
			}
		case reflect.Slice:
			for i := 0; i < v.Len(); i++ {
				rec(v.Index(i))
			}
		case reflect.Struct:
			if v.Type() == posType {
				if p := v.Interface().(token.Pos); p.IsValid() && p.Offset > last {
					last = p.Offset
				}
				return
			}
			for i := 0; i < v.NumField(); i++ {
				rec(v.Field(i))
			}
		}
	}
	rec(reflect.ValueOf(n))
	return last
}

// indexer fills a fileIndex.
type indexer struct {
	sn      *snapshot
	fi      *fileIndex
	t       *text
	toks    []token.Token
	tparams map[string]token.Pos // the type parameters of the declaration being walked
}

// typeParams collects the type parameters a declaration introduces:
// the ones it lists, and for a method the names its receiver's type is
// applied to, as in `fn (l: List[T]) get(...)`.
func (b *indexer) typeParams(d ast.Decl) map[string]token.Pos {
	out := map[string]token.Pos{}
	var list []*ast.TypeParam
	switch d := d.(type) {
	case *ast.FuncDecl:
		list = d.TypeParams
		if d.Owner != nil {
			for _, a := range d.Owner.Args {
				if an, ok := a.(*ast.NamedType); ok && len(an.Path) == 1 {
					out[an.Path[0]] = an.At
				}
			}
		}
		if d.Receiver != nil {
			if nt, ok := d.Receiver.Type.(*ast.NamedType); ok {
				for _, a := range nt.Args {
					an, ok := a.(*ast.NamedType)
					if ok && len(an.Path) == 1 && len(an.Args) == 0 && b.sn.main.Scope.Lookup(an.Path[0]) == nil {
						out[an.Path[0]] = an.At
					}
				}
			}
		}
	case *ast.StructDecl:
		list = d.TypeParams
	case *ast.EnumDecl:
		list = d.TypeParams
	case *ast.InterfaceDecl:
		list = d.TypeParams
	case *ast.TypeDecl:
		list = d.TypeParams
	}
	for _, tp := range list {
		out[tp.Name] = tp.At
	}
	return out
}

// add records the name at a byte offset, when the source has it there.
func (b *indexer) add(lo int, name string, resolve func() *target) {
	if name == "" || lo < 0 || lo > len(b.t.src) || !bytes.HasPrefix(b.t.src[lo:], []byte(name)) {
		return
	}
	b.fi.occs = append(b.fi.occs, occurrence{lo: lo, hi: lo + len(name), resolve: resolve})
}

// pathOffsets finds the elements of a dotted path that starts at pos.
func (b *indexer) pathOffsets(pos token.Pos, path []string) []int {
	off := b.t.offsetOf(pos)
	var out []int
	for i, name := range path {
		if i > 0 {
			off = b.skipSpace(off)
			if off >= len(b.t.src) || b.t.src[off] != '.' {
				return nil
			}
			off = b.skipSpace(off + 1)
		}
		if !bytes.HasPrefix(b.t.src[off:], []byte(name)) {
			return nil
		}
		out = append(out, off)
		off += len(name)
	}
	return out
}

func (b *indexer) skipSpace(off int) int {
	for off < len(b.t.src) && (b.t.src[off] == ' ' || b.t.src[off] == '\t' || b.t.src[off] == '\n' || b.t.src[off] == '\r') {
		off++
	}
	return off
}

func (b *indexer) visit(n any, parents []any) {
	sn, info, path := b.sn, b.sn.info, b.fi.path
	switch n := n.(type) {
	case *ast.Ident:
		tparams := b.tparams // of this declaration: the resolution runs later
		if n.Name == "printed" {
			// print(x, to: w) and println(x, to: w): the checker made
			// the call one of the prelude's printed, a name no program
			// writes, placed where the call is, at its parenthesis
			// (internal/checker/printto.go). The name before it is
			// still print's in the file, and it is the prelude's: a
			// print of the program's own is not rewritten.
			end := b.t.offsetOf(n.At)
			for end > 0 && end <= len(b.t.src) && (b.t.src[end-1] == ' ' || b.t.src[end-1] == '\t') {
				end--
			}
			for _, name := range []string{"println", "print"} {
				lo := end - len(name)
				if lo >= 0 && end <= len(b.t.src) && string(b.t.src[lo:end]) == name && (lo == 0 || !isIdentByte(b.t.src[lo-1])) {
					b.add(lo, name, func() *target { return b.scopeTarget(name) })
					return
				}
			}
		}
		b.add(b.t.offsetOf(n.At), n.Name, func() *target { return b.identTarget(n, tparams) })
	case *ast.BasicLit:
		if n.Kind != token.INT && n.Kind != token.TRUE && n.Kind != token.FALSE {
			return
		}
		lo := b.t.offsetOf(n.At)
		hi := b.t.wordEnd(lo)
		b.fi.occs = append(b.fi.occs, occurrence{lo: lo, hi: hi, resolve: func() *target {
			if t := info.Types[n]; t != nil {
				return &target{code: string(b.t.src[lo:hi]) + ": " + t.String()}
			}
			return nil
		}})
	case *ast.SelectorExpr:
		// The node starts at the dot; the name follows it.
		off := b.skipSpace(b.t.offsetOf(n.At) + 1)
		b.add(off, n.Sel, func() *target { return b.selectorTarget(n) })
	case *ast.Param:
		if v := info.Defs[n]; v != nil {
			b.local(n.At, n.Name, v, n, parents)
		}
	case *ast.WithBinding:
		if v := info.Defs[n]; v != nil {
			b.local(n.At, n.Name, v, n, parents)
		}
	case *ast.BindPat:
		if v := info.Defs[n]; v != nil {
			b.local(n.At, n.Name, v, n, parents)
		} else if vi := info.Patterns[n]; vi != nil {
			b.add(b.t.offsetOf(n.At), n.Name, func() *target { return sn.variantTarget(vi.Enum, vi.Variant.Name) })
		}
	case *ast.VariantPat:
		offs := b.pathOffsets(n.At, n.Path)
		if offs == nil {
			return
		}
		last := len(n.Path) - 1
		b.add(offs[last], n.Path[last], func() *target {
			switch use := info.PatConsts[n].(type) {
			case *ast.Ident:
				return b.identTarget(use, nil)
			case *ast.SelectorExpr:
				return b.selectorTarget(use)
			}
			if vi := info.Patterns[n]; vi != nil {
				return sn.variantTarget(vi.Enum, vi.Variant.Name)
			}
			return nil
		})
		if last > 0 {
			b.add(offs[0], n.Path[0], func() *target { return b.scopeTarget(n.Path[0]) })
		}
	case *ast.StructPat:
		b.typePath(n.At, n.Path)
		for _, f := range n.Fields {
			name := f.Name
			if bp, ok := f.Pat.(*ast.BindPat); ok && bp.At == f.At {
				// `Name{ field }`: the field's name is the binding.
				lo := b.t.offsetOf(f.At)
				b.fi.shorthands = append(b.fi.shorthands, shorthand{lo: lo, hi: lo + len(name), field: func() *target {
					if tn, ok := b.lookupPath(n.Path).(*types.TypeName); ok {
						return sn.fieldTarget(tn.Type, name)
					}
					return nil
				}})
				continue
			}
			b.add(b.t.offsetOf(f.At), name, func() *target {
				if tn, ok := b.lookupPath(n.Path).(*types.TypeName); ok {
					return sn.fieldTarget(tn.Type, name)
				}
				return nil
			})
		}
	case *ast.NamedType:
		b.typePathUse(n.At, n.Path, b.typeUse(n))
	case *ast.StructLit:
		for _, f := range n.Fields {
			name := f.Name
			b.add(b.t.offsetOf(f.At), name, func() *target {
				if named := info.StructLits[n]; named != nil {
					return sn.fieldTarget(named, name)
				}
				return nil
			})
		}
	case *ast.CallExpr:
		// f(name: value): the name is the parameter's, in f's declaration;
		// Variant(name: value), a variant built with its fields named, as
		// the compiler takes it: the field's, in the enum's declaration.
		for _, a := range n.Args {
			if a.Name == "" {
				continue
			}
			name := a.Name
			b.add(b.t.offsetOf(a.At), name, func() *target {
				ci := info.Calls[n]
				if ci != nil && ci.Kind == checker.CallVariant && ci.Variant != nil {
					return sn.variantFieldTarget(ci.Variant, name)
				}
				if ci == nil || ci.Fn == nil || ci.Fn.Decl == nil {
					return nil
				}
				di := sn.funcDecl[ci.Fn]
				if di == nil {
					return nil
				}
				for _, prm := range ci.Fn.Decl.Params {
					if prm.Name == name {
						tg := &target{name: name, file: di.File, pos: prm.At, code: name + " // parameter of " + ci.Fn.Name(), kind: "parameter"}
						tg.std = sn.inStd(di.File)
						return tg
					}
				}
				return nil
			})
		}
	case *ast.TypeParam:
		b.add(b.t.offsetOf(n.At), n.Name, func() *target { return b.typeParamTarget(n.Name, n.At) })
	case *ast.FuncDecl:
		pos, ok := funcNamePos(b.toks, n)
		if !ok {
			return
		}
		b.add(b.t.offsetOf(pos), n.Name, func() *target {
			if fo := info.Funcs[n]; fo != nil {
				return sn.objTarget(fo, n.Name, path)
			}
			// A method of an interface: the declaration is the thing.
			code, doc := sn.declCode(path, n)
			return &target{name: n.Name, file: path, pos: pos, code: code, doc: doc, kind: "method"}
		})
	case *ast.ValueDecl:
		b.declName(n, n.Name)
	case *ast.TypeDecl:
		b.declName(n, n.Name)
	case *ast.InterfaceDecl:
		b.declName(n, n.Name)
	case *ast.StructDecl:
		b.declName(n, n.Name)
		for _, f := range n.Fields {
			name := f.Name
			if pos, ok := fieldNamePos(b.toks, f); ok {
				b.add(b.t.offsetOf(pos), name, func() *target {
					if tn, ok := sn.main.Scope.LookupLocal(n.Name).(*types.TypeName); ok {
						return sn.fieldTarget(tn.Type, name)
					}
					return nil
				})
			}
		}
	case *ast.EnumDecl:
		b.declName(n, n.Name)
		for _, v := range n.Variants {
			name := v.Name
			b.add(b.t.offsetOf(v.At), name, func() *target {
				if tn, ok := sn.main.Scope.LookupLocal(n.Name).(*types.TypeName); ok {
					if named, ok := tn.Type.(*types.Named); ok {
						return sn.variantTarget(named, name)
					}
				}
				return nil
			})
		}
	}
}

// declName records the name of a package-level declaration.
func (b *indexer) declName(d ast.Decl, name string) {
	pos, ok := declNamePos(b.toks, d)
	if !ok {
		return
	}
	b.add(b.t.offsetOf(pos), name, func() *target {
		return b.sn.objTarget(b.sn.main.Scope.LookupLocal(name), name, b.fi.path)
	})
}

// local records the declaration of a local variable: its name, and
// where it is in scope.
func (b *indexer) local(pos token.Pos, name string, v *types.Var, n any, parents []any) {
	if name == "" || name == "_" {
		return
	}
	at := b.t.offsetOf(pos)
	b.add(at, name, func() *target { return b.sn.localTarget(v, b.fi.path) })
	if lo, hi, ok := scopeOf(n, parents); ok {
		b.fi.bindings = append(b.fi.bindings, binding{v: v, at: at, lo: lo, hi: hi})
	}
}

// scopeOf is where the variable declared at n is in scope (SPEC §2.2):
// the bytes after lo, up to hi.
func scopeOf(n any, parents []any) (lo, hi int, ok bool) {
	block := func(b *ast.Block) (int, int, bool) {
		if b == nil {
			return 0, 0, false
		}
		return b.At.Offset, b.End.Offset, true
	}
	// A pattern binds for whatever introduced the outermost pattern.
	isPattern := func(n any) bool {
		switch n.(type) {
		case *ast.TuplePat, *ast.VariantPat, *ast.StructPat, *ast.FieldPat, *ast.OrPat:
			return true
		}
		return false
	}
	i := len(parents) - 1
	for i >= 0 && isPattern(parents[i]) {
		i--
	}
	if i < 0 {
		return 0, 0, false
	}
	switch p := parents[i].(type) {
	case *ast.FuncDecl:
		return block(p.Body)
	case *ast.FuncLit:
		if p.Body != nil {
			return block(p.Body)
		}
		return p.At.Offset, lastOffset(p.Expr), p.Expr != nil
	case *ast.WithStmt:
		return block(p.Body)
	case *ast.ForStmt:
		return block(p.Body)
	case *ast.WhileStmt:
		return block(p.Body)
	case *ast.IfStmt:
		return block(p.Then)
	case *ast.MatchArm:
		return p.At.Offset, lastOffset(p.Body), p.Body != nil
	case *ast.SelectCase:
		return p.At.Offset, lastOffset(p), true
	case *ast.LetStmt:
		// From the end of the statement to the end of its block.
		for j := i - 1; j >= 0; j-- {
			switch outer := parents[j].(type) {
			case *ast.Block:
				return lastOffset(p), outer.End.Offset, true
			case *ast.SelectStmt:
				return lastOffset(p), outer.End.Offset, true
			}
		}
	}
	return 0, 0, false
}

// typePath records the names of a type written as `Name` or `pkg.Name`.
func (b *indexer) typePath(pos token.Pos, path []string) {
	b.typePathUse(pos, path, nil)
}

// typePathUse is typePath with what the checker resolved a lone name
// to, which goes where the declaration's type parameters and the
// package's scope do not: a name a match type's arm binds.
func (b *indexer) typePathUse(pos token.Pos, path []string, use types.Object) {
	offs := b.pathOffsets(pos, path)
	if offs == nil {
		return
	}
	if len(path) == 1 {
		name, tparams, sn, file := path[0], b.tparams, b.sn, b.fi.path
		b.add(offs[0], name, func() *target {
			if at, ok := tparams[name]; ok {
				return b.typeParamTarget(name, at)
			}
			if tg := b.scopeTarget(name); tg != nil || use == nil {
				return tg
			}
			// Only where the declaration spells the name: an associated
			// type or Self is placed at what declares it, not at a name.
			tg := sn.objTarget(use, name, file)
			if tg == nil || tg.file == "" {
				return nil
			}
			if dt := sn.text(tg.file); dt == nil || !strings.HasPrefix(string(dt.src[dt.offsetOf(tg.pos):]), name) {
				return nil
			}
			return tg
		})
		return
	}
	tparams := b.tparams
	b.add(offs[0], path[0], func() *target {
		if at, ok := tparams[path[0]]; ok {
			return b.typeParamTarget(path[0], at) // I.Item: an associated type of I
		}
		return b.scopeTarget(path[0])
	})
	b.add(offs[1], path[1], func() *target {
		return b.sn.objTarget(b.lookupPath(path), path[1], b.fi.path)
	})
}

// lookupPath resolves `Name` or `pkg.Name` from the package's scope.
func (b *indexer) lookupPath(path []string) types.Object {
	obj := b.sn.main.Scope.Lookup(path[0])
	if len(path) == 1 {
		return obj
	}
	if pn, ok := obj.(*types.PkgName); ok && pn.Pkg != nil && pn.Pkg.Scope != nil {
		return pn.Pkg.Scope.LookupLocal(path[1])
	}
	return nil
}

func (b *indexer) scopeTarget(name string) *target {
	return b.sn.objTarget(b.sn.main.Scope.Lookup(name), name, b.fi.path)
}

func (b *indexer) typeParamTarget(name string, at token.Pos) *target {
	return &target{name: name, file: b.fi.path, pos: at, code: "type parameter " + name, kind: "typeParameter"}
}

// identTarget resolves a name used as an expression.
func (b *indexer) identTarget(n *ast.Ident, tparams map[string]token.Pos) *target {
	if obj := b.sn.info.Uses[n]; obj != nil {
		return b.sn.objTarget(obj, n.Name, b.fi.path)
	}
	if at, ok := tparams[n.Name]; ok {
		return b.typeParamTarget(n.Name, at)
	}
	// The checker records names it evaluates; a type argument or a name
	// in code it gave up on is looked up in the package instead, where
	// only a type, a function or a package is safe to take: a variable
	// could be shadowed by a local the checker did not get to.
	switch obj := b.sn.main.Scope.Lookup(n.Name).(type) {
	case *types.TypeName, *types.Func, *types.PkgName:
		return b.sn.objTarget(obj, n.Name, b.fi.path)
	}
	return nil
}

// selectorTarget resolves the name after a dot.
func (b *indexer) selectorTarget(n *ast.SelectorExpr) *target {
	sn, info := b.sn, b.sn.info
	sel := info.Selections[n]
	if sel == nil {
		if vi := info.Variants[n]; vi != nil {
			return sn.variantTarget(vi.Enum, vi.Variant.Name)
		}
		if id, ok := n.X.(*ast.Ident); ok {
			if pn, ok := info.Uses[id].(*types.PkgName); ok && pn.Pkg != nil && pn.Pkg.Scope != nil {
				return sn.objTarget(pn.Pkg.Scope.LookupLocal(n.Sel), n.Sel, b.fi.path)
			}
		}
		if te, ok := n.X.(*ast.Ident); ok {
			// u8.truncate, u32.wrapping_add: the operations every
			// integer type has (SPEC §4.3, §4.4).
			if tn, ok := info.Uses[te].(*types.TypeName); ok && types.IsInteger(tn.Type) {
				return &target{name: n.Sel, code: fmt.Sprintf("%s.%s // builtin operation of %s", te.Name, n.Sel, te.Name), kind: "function", std: true}
			}
		}
		return nil
	}
	switch sel.Kind {
	case checker.SelField:
		if n.Sel != "" && n.Sel[0] >= '0' && n.Sel[0] <= '9' && sel.Field != nil && sel.Field.Type != nil {
			// A tuple's element, selected by position: it has no
			// declaration to go to.
			recv := sel.Recv
			if r, ok := recv.(*types.Ref); ok {
				recv = r.Elem
			}
			return &target{name: n.Sel, code: fmt.Sprintf("%s.%s: %s", recv, n.Sel, sel.Field.Type), typ: sel.Field.Type}
		}
		return sn.fieldTarget(sel.Recv, n.Sel)
	case checker.SelMethod:
		if sel.Method != nil {
			return sn.objTarget(sel.Method, n.Sel, b.fi.path)
		}
		if tg := sn.interfaceMethodTarget(sel.Recv, n.Sel); tg != nil {
			return tg
		}
		if sel.Sig != nil {
			return &target{name: n.Sel, code: n.Sel + ": " + sel.Sig.String(), kind: "method"}
		}
	case checker.SelBuiltin:
		return &target{name: n.Sel, code: fmt.Sprintf("%s // builtin method of %s", sel.Builtin, sel.Recv), kind: "method", std: true}
	case checker.SelVariant:
		if sel.Variant != nil {
			return sn.variantTarget(sel.Variant.Enum, sel.Variant.Variant.Name)
		}
	case checker.SelPkgMember, checker.SelType:
		return sn.objTarget(sel.Obj, n.Sel, b.fi.path)
	case checker.SelConst:
		return &target{name: n.Sel, code: fmt.Sprintf("%s.%s: %s // a constant of the type", sel.Recv, n.Sel, sel.Recv), kind: "property", typ: sel.Recv, std: true}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Targets

// objTarget describes an object the checker resolved a name to. cur is
// the file the name is in, where a local can only have been declared.
func (sn *snapshot) objTarget(obj types.Object, name, cur string) *target {
	tg := sn.objTargetPlain(obj, name, cur)
	if tg == nil {
		return nil
	}
	tg.std = tg.file == "" || sn.inStd(tg.file)
	switch o := obj.(type) {
	case *types.Var:
		tg.kind, tg.typ, tg.mut = "variable", o.Type, o.Mutable
		if o.IsParam {
			tg.kind = "parameter"
		}
	case *types.Func:
		tg.kind, tg.fn = "function", o
		if o.Recv != nil || (o.Decl != nil && o.Decl.Receiver != nil) {
			tg.kind = "method"
		}
	case *types.TypeName:
		tg.kind, tg.typ = "type", o.Type
		switch u := o.Type.(type) {
		case *types.TypeParam:
			tg.kind = "typeParameter"
		case *types.Named:
			switch u.Underlying().(type) {
			case *types.Struct:
				tg.kind = "struct"
			case *types.Enum:
				tg.kind = "enum"
			case *types.Interface:
				tg.kind = "interface"
			}
		}
	case *types.PkgName:
		tg.kind = "namespace"
	}
	return tg
}

// inStd reports whether a file belongs to the standard library the
// snapshot was checked against.
func (sn *snapshot) inStd(file string) bool {
	return sn.stdRoot != "" && strings.HasPrefix(file, sn.stdRoot+string(filepath.Separator))
}

func (sn *snapshot) objTargetPlain(obj types.Object, name, cur string) *target {
	switch o := obj.(type) {
	case *types.Var:
		if di := sn.varDecl[o]; di != nil {
			return sn.declTarget(di, name)
		}
		return sn.localTarget(o, cur)
	case *types.Func:
		if di := sn.funcDecl[o]; di != nil {
			return sn.declTarget(di, name)
		}
		if o.Sig != nil {
			return &target{name: name, code: name + ": " + o.Sig.String()}
		}
	case *types.TypeName:
		if named, ok := o.Type.(*types.Named); ok {
			if di := sn.typeDecl[named.Origin()]; di != nil {
				return sn.declTarget(di, name)
			}
		}
		if _, ok := o.Type.(*types.TypeParam); ok && o.Pos().IsValid() {
			return &target{name: name, file: cur, pos: o.Pos(), code: "type parameter " + name}
		}
		return &target{name: name, code: "type " + name + " // builtin"}
	case *types.PkgName:
		if o.Pkg != nil {
			return &target{name: name, code: fmt.Sprintf("import %q", o.Pkg.Path)}
		}
	case *types.VariantName:
		return sn.variantTarget(o.Enum, o.Variant.Name)
	case *types.UnitSym:
		if di := sn.info.Units[o]; di != nil {
			return sn.declTarget(di, name)
		}
		return &target{name: name, code: "unit " + name}
	}
	return nil
}

// keptLine is the line that keeps v, a parameter kept with no mode
// written; 0 when an interface says so, and -1 for any other variable.
func (sn *snapshot) keptLine(v *types.Var) int {
	if sn.info == nil {
		return -1
	}
	if line, ok := sn.info.KeptVar(v); ok {
		return line
	}
	return -1
}

// localTarget describes a local variable or a parameter.
func (sn *snapshot) localTarget(v *types.Var, cur string) *target {
	typ := "?"
	if v.Type != nil {
		typ = v.Type.String()
	}
	code := "let " + v.Name() + ": " + typ
	switch {
	case v.MutBind:
		code = v.Name() + ": mut " + typ + " // names a part of the subject of match mut"
	case v.IsParam && sn.keptLine(v) >= 0:
		// Kept with no mode written: the declaration is shown as it is
		// written, and the mode read from the body is said beside it.
		code = v.Name() + ": " + typ + " // parameter, kept"
		if line := sn.keptLine(v); line > 0 {
			code += fmt.Sprintf(" (line %d keeps it)", line)
		}
	case v.IsParam && v.Mode != ast.Borrow:
		code = v.Name() + ": " + v.Mode.String() + " " + typ + " // parameter"
	case v.IsParam:
		code = v.Name() + ": " + typ + " // parameter"
	case v.Mutable:
		code = "mut " + v.Name() + ": " + typ
	}
	tg := &target{name: v.Name(), file: cur, pos: v.Pos(), code: code, kind: "variable", typ: v.Type, mut: v.Mutable}
	if v.IsParam {
		tg.kind = "parameter"
	}
	return tg
}

// declTarget describes a package-level declaration, in any package.
func (sn *snapshot) declTarget(di *checker.DeclInfo, name string) *target {
	tg := &target{name: name}
	tg.code, tg.doc = sn.declCode(di.File, di.Decl)
	if pos, ok := declNamePos(sn.tokens(di.File), di.Decl); ok {
		tg.file, tg.pos = di.File, pos
	}
	if di.Var != nil && di.Var.Type != nil && di.Decl.(*ast.ValueDecl).Type == nil {
		tg.code += " // " + di.Var.Type.String()
	}
	return tg
}

// variantTarget describes a variant of an enum.
func (sn *snapshot) variantTarget(enum *types.Named, name string) *target {
	tg := &target{name: name, code: enum.Obj.Name() + "." + name, kind: "enumMember", typ: enum, std: true}
	di := sn.typeDecl[enum.Origin()]
	if di == nil {
		return tg
	}
	ed, ok := di.Decl.(*ast.EnumDecl)
	t := sn.text(di.File)
	if !ok || t == nil {
		return tg
	}
	for _, v := range ed.Variants {
		if v.Name != name {
			continue
		}
		tg.file, tg.pos = di.File, v.At
		tg.std = sn.inStd(di.File)
		lo := t.offsetOf(v.At)
		tg.code = enum.Obj.Name() + "." + strings.TrimSpace(string(t.src[lo:t.lineEnd(v.At.Line-1)]))
		tg.doc = docAbove(t, v.At.Line)
	}
	return tg
}

// fieldTarget describes a field of a struct, reached through a handle
// or not.
func (sn *snapshot) fieldTarget(recv types.Type, name string) *target {
	switch x := recv.(type) {
	case *types.Ref:
		recv = x.Elem
	case *types.Ptr:
		recv = x.Elem
	}
	named, ok := recv.(*types.Named)
	if !ok {
		return nil
	}
	tg := &target{name: name, code: named.String() + "." + name, kind: "property", mut: true}
	if st, ok := named.Underlying().(*types.Struct); ok {
		for _, f := range st.Fields {
			if f.Name == name && f.Type != nil {
				tg.code += ": " + f.Type.String()
				tg.typ = f.Type
			}
		}
	}
	di := sn.typeDecl[named.Origin()]
	if di == nil {
		return tg
	}
	sd, ok := di.Decl.(*ast.StructDecl)
	if !ok {
		return tg
	}
	for _, f := range sd.Fields {
		if f.Name != name {
			continue
		}
		if pos, ok := fieldNamePos(sn.tokens(di.File), f); ok {
			tg.file, tg.pos = di.File, pos
			tg.std = sn.inStd(di.File)
			if t := sn.text(di.File); t != nil {
				tg.doc = docAbove(t, pos.Line)
			}
		}
	}
	return tg
}

// variantFieldTarget describes a named field of an enum's variant, at
// its name in the variant's declaration: what the name of an argument
// is in Variant(field: value).
func (sn *snapshot) variantFieldTarget(vi *checker.VariantInfo, name string) *target {
	tg := &target{name: name, code: vi.Enum.Obj.Name() + "." + vi.Variant.Name + "." + name, kind: "field"}
	for _, f := range vi.Variant.Fields {
		if f.Name == name && f.Type != nil {
			tg.code += ": " + f.Type.String()
			tg.typ = f.Type
		}
	}
	di := sn.typeDecl[vi.Enum.Origin()]
	if di == nil {
		return tg
	}
	ed, ok := di.Decl.(*ast.EnumDecl)
	if !ok {
		return tg
	}
	for _, v := range ed.Variants {
		if v.Name != vi.Variant.Name {
			continue
		}
		for _, f := range v.Fields {
			if f.Name != name {
				continue
			}
			if pos, ok := fieldNamePos(sn.tokens(di.File), f); ok {
				tg.file, tg.pos = di.File, pos
				tg.std = sn.inStd(di.File)
				if t := sn.text(di.File); t != nil {
					tg.doc = docAbove(t, pos.Line)
				}
			}
		}
	}
	return tg
}

// interfaceMethodTarget describes a method called through an interface
// value or a bounded type parameter: the declaration in the interface.
func (sn *snapshot) interfaceMethodTarget(recv types.Type, name string) *target {
	if r, ok := recv.(*types.Ref); ok {
		recv = r.Elem
	}
	var ifaces []*types.Named
	switch x := recv.(type) {
	case *types.Named:
		ifaces = []*types.Named{x}
	case *types.TypeParam:
		ifaces = x.InterfaceBounds()
	}
	for _, in := range ifaces {
		di := sn.typeDecl[in.Origin()]
		if di == nil {
			continue
		}
		id, ok := di.Decl.(*ast.InterfaceDecl)
		if !ok {
			continue
		}
		for _, m := range id.Methods {
			if m.Name != name {
				continue
			}
			tg := &target{name: name, kind: "method"}
			tg.code, tg.doc = sn.declCode(di.File, m)
			if pos, ok := funcNamePos(sn.tokens(di.File), m); ok {
				tg.file, tg.pos = di.File, pos
			}
			tg.std = sn.inStd(di.File)
			return tg
		}
	}
	return nil
}

// maxHoverLines bounds a type declaration quoted in a hover.
const maxHoverLines = 24

// declCode quotes a declaration from its file: a function's signature,
// a type's declaration, a value's line; and its doc comment.
func (sn *snapshot) declCode(file string, d ast.Decl) (code, doc string) {
	t := sn.text(file)
	if t == nil || !d.Pos().IsValid() {
		return "", ""
	}
	lo := t.offsetOf(d.Pos())
	hi := t.lineEnd(d.Pos().Line - 1)
	switch d := d.(type) {
	case *ast.FuncDecl:
		if d.Body != nil {
			hi = t.offsetOf(d.Body.At)
		}
	case *ast.StructDecl:
		hi = t.offsetOf(d.End) + 1
	case *ast.EnumDecl:
		hi = t.offsetOf(d.End) + 1
	case *ast.InterfaceDecl:
		hi = t.offsetOf(d.End) + 1
	}
	if hi > len(t.src) {
		hi = len(t.src)
	}
	if hi < lo {
		hi = lo
	}
	code = strings.TrimSpace(string(t.src[lo:hi]))
	if lines := strings.Split(code, "\n"); len(lines) > maxHoverLines {
		code = strings.Join(lines[:maxHoverLines], "\n") + "\n    ..."
	}
	return code, docAbove(t, d.Pos().Line)
}

// docAbove collects the /// comment that ends on the line before the
// given one-based line, looking past attribute lines.
func docAbove(t *text, line int) string {
	var lines []string
	for l := line - 2; l >= 0 && l < len(t.starts); l-- {
		s := strings.TrimSpace(string(t.src[t.starts[l]:t.lineEnd(l)]))
		if strings.HasPrefix(s, "@") {
			continue
		}
		if !strings.HasPrefix(s, "///") {
			break
		}
		lines = append([]string{strings.TrimPrefix(strings.TrimPrefix(s, "///"), " ")}, lines...)
	}
	return strings.Join(lines, "\n")
}

// ---------------------------------------------------------------------------
// Names in the tokens

// tokenAt is the index of the first token at or after a position.
func tokenAt(toks []token.Token, pos token.Pos) int {
	return sort.Search(len(toks), func(i int) bool { return toks[i].Pos.Offset >= pos.Offset })
}

// nameAfter finds the identifier name that follows the first of the
// keywords at or after pos, within the few tokens a declaration's head
// can have before it.
func nameAfter(toks []token.Token, pos token.Pos, name string, keywords ...token.Kind) (token.Pos, bool) {
	i := tokenAt(toks, pos)
	first := i
	for end := i + 8; i < len(toks) && i < end; i++ {
		for _, k := range keywords {
			// The words that open a type's declaration are identifiers
			// to the lexer (SYNTAX §2): one is the keyword where the
			// declaration begins, alone or after `pub`.
			word := toks[i].Kind == token.IDENT && toks[i].Lit == k.String() && (i == first || toks[i-1].Kind == token.PUB)
			if toks[i].Kind != k && !word {
				continue
			}
			i++
			if k == token.FN && i < len(toks) && toks[i].Kind == token.LPAREN {
				// A method: step over the receiver.
				for depth := 0; i < len(toks); i++ {
					if toks[i].Kind == token.LPAREN {
						depth++
					} else if toks[i].Kind == token.RPAREN {
						depth--
						if depth == 0 {
							i++
							break
						}
					}
				}
			}
			if i < len(toks) && toks[i].Kind == token.IDENT && toks[i].Lit == name {
				return toks[i].Pos, true
			}
			return token.Pos{}, false
		}
	}
	return token.Pos{}, false
}

// funcNamePos finds the name of a function or method declaration.
func funcNamePos(toks []token.Token, d *ast.FuncDecl) (token.Pos, bool) {
	if d.Owner != nil {
		// fn Type[T].name: the name follows the dot after the type.
		i := tokenAt(toks, d.Owner.At) + 1
		if i < len(toks) && toks[i].Kind == token.LBRACK {
			for depth := 0; i < len(toks); i++ {
				if toks[i].Kind == token.LBRACK {
					depth++
				} else if toks[i].Kind == token.RBRACK {
					depth--
					if depth == 0 {
						i++
						break
					}
				}
			}
		}
		if i+1 < len(toks) && toks[i].Kind == token.PERIOD && toks[i+1].Kind == token.IDENT && toks[i+1].Lit == d.Name {
			return toks[i+1].Pos, true
		}
		return token.Pos{}, false
	}
	return nameAfter(toks, d.At, d.Name, token.FN)
}

// declNamePos finds the name of a package-level declaration.
func declNamePos(toks []token.Token, d ast.Decl) (token.Pos, bool) {
	switch d := d.(type) {
	case *ast.FuncDecl:
		return funcNamePos(toks, d)
	case *ast.ValueDecl:
		return nameAfter(toks, d.At, d.Name, token.LET, token.VAR)
	case *ast.StructDecl:
		return nameAfter(toks, d.At, d.Name, token.STRUCT)
	case *ast.EnumDecl:
		return nameAfter(toks, d.At, d.Name, token.ENUM)
	case *ast.InterfaceDecl:
		return nameAfter(toks, d.At, d.Name, token.INTERFACE)
	case *ast.TypeDecl:
		return nameAfter(toks, d.At, d.Name, token.TYPE)
	case *ast.UnitDecl:
		return nameAfter(toks, d.At, d.Name, token.UNIT)
	}
	return token.Pos{}, false
}

// fieldNamePos finds the name of a struct field, after its `pub`.
func fieldNamePos(toks []token.Token, f *ast.Field) (token.Pos, bool) {
	i := tokenAt(toks, f.At)
	if i < len(toks) && toks[i].Kind == token.PUB {
		i++
	}
	if f.Mut && i < len(toks) && toks[i].Kind == token.MUT {
		i++
	}
	if i < len(toks) && toks[i].Kind == token.IDENT && toks[i].Lit == f.Name {
		return toks[i].Pos, true
	}
	return token.Pos{}, false
}

// typeUse is what the checker resolved a type's name to, or nil.
func (b *indexer) typeUse(n *ast.NamedType) types.Object {
	if b.sn.info == nil {
		return nil
	}
	return b.sn.info.TypeUses[n]
}
