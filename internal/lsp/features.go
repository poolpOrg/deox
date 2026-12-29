package lsp

import (
	"bytes"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/format"
	"github.com/poolpOrg/deox/internal/lexer"
	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// lookup finds the name under a position of a document and what it
// refers to; nil when there is no name there or it resolves to nothing.
func (s *Server) lookup(doc *document, pos Position) (*snapshot, *occurrence, *target) {
	sn := s.snapshot(s.viewOf(doc))
	fi := sn.index(doc.path)
	if fi.text == nil {
		return sn, nil, nil
	}
	occ := fi.at(fi.text.offset(pos))
	if occ == nil {
		return sn, nil, nil
	}
	return sn, occ, occ.resolve()
}

// hover answers textDocument/hover: the declaration or the type of the
// name under the cursor, its doc comment, and for a function what it
// uses of the world outside the program (docs/capabilities.md).
func (s *Server) hover(doc *document, pos Position) any {
	sn, occ, tg := s.lookup(doc, pos)
	if tg == nil || tg.code == "" {
		return nil
	}
	value := "```deox\n" + tg.code + "\n```"
	if tg.doc != "" {
		value += "\n\n" + renderDoc(tg.doc)
	}
	if tg.fn != nil && sn.info != nil && sn.info.Caps != nil {
		if fc := sn.info.Caps.Funcs[tg.fn]; fc != nil && fc.Set != 0 {
			value += "\n\nUses `" + fc.Set.String() + "`."
		}
	}
	if tg.fn != nil && sn.info != nil {
		value += asksNote(sn.info.Asked[tg.fn])
		value += keepsNote(sn.info.Keeps(tg.fn))
	}
	if n, ok := tg.typ.(*types.Named); ok && sn.info != nil && (tg.kind == "type" || tg.kind == "struct" || tg.kind == "enum") {
		value += typeAsksNote(sn.info.TypeAsked[n.Origin().Obj])
	}
	r := sn.index(doc.path).text.span(occ.lo, occ.hi)
	return &Hover{Contents: MarkupContent{Kind: "markdown", Value: value}, Range: &r}
}

// keepsNote is the paragraph of a function's hover that says which
// parameters it keeps with no mode written (SPEC §2.9): the caller's
// value moves into the call, and the declaration does not show it.
// asksNote says which marker bounds a function's body asks of its type
// parameters, with the line that asks for each: the declaration above
// it is shown as written, which for a function that is not pub has
// none (SPEC §3.1, #608 step 14).
func asksNote(asked []checker.AskedBound) string {
	if len(asked) == 0 {
		return ""
	}
	var parts []string
	for _, a := range asked {
		parts = append(parts, fmt.Sprintf("`%s: %s` (line %d)", a.Param, a.Marker, a.Line))
	}
	return "\n\n" + strings.ToUpper(checker.AsksWord[:1]) + checker.AsksWord[1:] + " " + strings.Join(parts, ", ") + ": read from " + checker.AsksFrom(asked) + ", and a call's type must meet it."
}

// typeAsksNote says which marker bounds the fields of a generic type
// that is not pub ask of its parameters, with the line of the field
// that asks each: the declaration is shown as written, and an inferred
// bound is not written in it (SPEC §3.1, #608 step 14).
func typeAsksNote(asked []checker.AskedBound) string {
	if len(asked) == 0 {
		return ""
	}
	var parts []string
	for _, a := range asked {
		parts = append(parts, fmt.Sprintf("`%s: %s` (line %d)", a.Param, a.Marker, a.Line))
	}
	return "\n\n" + strings.ToUpper(checker.AsksWord[:1]) + checker.AsksWord[1:] + " " + strings.Join(parts, ", ") + ": read from " + checker.TypeAsksFrom + ", and an instance's type must meet it."
}

func keepsNote(keeps []checker.KeptParam) string {
	if len(keeps) == 0 {
		return ""
	}
	var names []string
	for _, k := range keeps {
		n := "`" + k.Name + "`"
		if k.Line > 0 {
			n += fmt.Sprintf(" (line %d)", k.Line)
		}
		names = append(names, n)
	}
	moves := "value moves"
	if len(names) > 1 {
		moves = "values move"
	}
	return "\n\nKeeps " + strings.Join(names, ", ") + ": the caller's " + moves + " into the call."
}

// location is where a target is declared, as the protocol wants it.
func (s *Server) location(sn *snapshot, tg *target) (Location, bool) {
	if tg == nil || tg.file == "" || !tg.pos.IsValid() {
		return Location{}, false
	}
	t := sn.text(tg.file)
	if t == nil {
		return Location{}, false
	}
	uri := uriOf(tg.file)
	if d := s.docs[tg.file]; d != nil {
		uri = d.uri // the client's own spelling of it
	}
	lo := t.offsetOf(tg.pos)
	return Location{URI: uri, Range: t.span(lo, lo+len(tg.name))}, true
}

// definition answers textDocument/definition.
func (s *Server) definition(doc *document, pos Position) any {
	sn, _, tg := s.lookup(doc, pos)
	if loc, ok := s.location(sn, tg); ok {
		return loc
	}
	return nil
}

// formatting answers textDocument/formatting with one edit over the
// lines that change, or none: when the file is already canonical, and
// when it does not parse, since the formatter prints a syntax tree.
func formatting(doc *document) []TextEdit {
	out, err := format.Source(doc.path, doc.text)
	if err != nil || bytes.Equal(out, doc.text) {
		return []TextEdit{}
	}
	old := doc.text
	// Trim what the two share at both ends, back to whole lines, so the
	// edit never cuts a character in two.
	p := 0
	for p < len(old) && p < len(out) && old[p] == out[p] {
		p++
	}
	for p > 0 && old[p-1] != '\n' {
		p--
	}
	q := 0
	for q < len(old)-p && q < len(out)-p && old[len(old)-1-q] == out[len(out)-1-q] {
		q++
	}
	for q > 0 && old[len(old)-q-1] != '\n' {
		q--
	}
	return []TextEdit{{Range: newText(old).span(p, len(old)-q), NewText: string(out[p : len(out)-q])}}
}

// documentSymbols answers textDocument/documentSymbol with the outline
// of the buffer, from its syntax alone: it works on a file that does
// not check.
func documentSymbols(doc *document) []DocumentSymbol {
	out := []DocumentSymbol{}
	f, _ := parser.ParseFile(doc.path, doc.text)
	if f == nil {
		return out
	}
	t := newText(doc.text)
	toks, _ := lexer.All(doc.text)
	// symbol spans from the declaration's first token to end, and
	// selects the name.
	symbol := func(name string, kind int, at, namePos token.Pos, found bool, end int) DocumentSymbol {
		lo := t.offsetOf(at)
		if !found {
			namePos = at
		}
		nlo := t.offsetOf(namePos)
		nhi := nlo
		if found {
			nhi = nlo + len(name)
		}
		if end < nhi {
			end = nhi
		}
		return DocumentSymbol{Name: name, Kind: kind, Range: t.span(lo, end), SelectionRange: t.span(nlo, nhi)}
	}
	lineEnd := func(p token.Pos) int { return t.lineEnd(t.position(t.offsetOf(p)).Line) }
	funcSymbol := func(d *ast.FuncDecl, kind int) DocumentSymbol {
		name := d.Name
		if d.Receiver != nil && d.Receiver.Type != nil {
			if rn := typeName(d.Receiver.Type); rn != "" {
				name = rn + "." + d.Name
				kind = symMethod
			}
		}
		if d.Owner != nil {
			name = d.Owner.Path[0] + "." + d.Name
		}
		end := lineEnd(d.At)
		if d.Body != nil {
			end = t.offsetOf(d.Body.End) + 1
		}
		pos, ok := funcNamePos(toks, d)
		sym := symbol(d.Name, kind, d.At, pos, ok, end)
		sym.Name = name
		return sym
	}
	for _, d := range f.Decls {
		pos, ok := declNamePos(toks, d)
		switch d := d.(type) {
		case *ast.FuncDecl:
			out = append(out, funcSymbol(d, symFunction))
		case *ast.ValueDecl:
			kind := symConstant
			if d.Mutable {
				kind = symVariable
			}
			end := lineEnd(d.At)
			if d.Value != nil {
				if last := lastOffset(d.Value); last > end {
					end = t.lineEnd(t.position(last).Line)
				}
			}
			out = append(out, symbol(d.Name, kind, d.At, pos, ok, end))
		case *ast.TypeDecl:
			out = append(out, symbol(d.Name, symClass, d.At, pos, ok, lineEnd(d.At)))
		case *ast.StructDecl:
			sym := symbol(d.Name, symStruct, d.At, pos, ok, t.offsetOf(d.End)+1)
			for _, fd := range d.Fields {
				fpos, fok := fieldNamePos(toks, fd)
				sym.Children = append(sym.Children, symbol(fd.Name, symField, fd.At, fpos, fok, lineEnd(fd.At)))
			}
			out = append(out, sym)
		case *ast.EnumDecl:
			sym := symbol(d.Name, symEnum, d.At, pos, ok, t.offsetOf(d.End)+1)
			for _, v := range d.Variants {
				sym.Children = append(sym.Children, symbol(v.Name, symEnumMember, v.At, v.At, true, lineEnd(v.At)))
			}
			out = append(out, sym)
		case *ast.InterfaceDecl:
			sym := symbol(d.Name, symInterface, d.At, pos, ok, t.offsetOf(d.End)+1)
			for _, m := range d.Methods {
				sym.Children = append(sym.Children, funcSymbol(m, symMethod))
			}
			out = append(out, sym)
		}
	}
	return out
}

// typeName is the name of a receiver's type, through a handle.
func typeName(t ast.Type) string {
	switch t := t.(type) {
	case *ast.NamedType:
		return t.Path[len(t.Path)-1]
	case *ast.RefType:
		return typeName(t.Elem)
	case *ast.PtrType:
		return typeName(t.Elem)
	}
	return ""
}

// completionPlaceholder stands for the name not yet typed after a dot,
// so the line parses and the checker types what is before the dot.
const completionPlaceholder = "zz_completion"

// completion answers textDocument/completion. After `pkg.` it lists the
// package's exported names, after `Enum.` the variants, after a value
// and a dot the fields and methods of its type, and anywhere else the
// names in scope. The client filters by what has been typed.
func (s *Server) completion(doc *document, pos Position) any {
	list := &CompletionList{Items: []CompletionItem{}}
	t := newText(doc.text)
	off := t.offset(pos)
	start := off
	for start > 0 && isIdentByte(t.src[start-1]) {
		start--
	}
	if special, ok := s.specialCompletion(doc, t, off, start); ok {
		return special
	}
	v := s.viewOf(doc)
	items := map[string]CompletionItem{}
	if start > 0 && t.src[start-1] == '.' && !(start > 1 && t.src[start-2] == '.') {
		dot := start - 1
		var sn *snapshot
		if start == off && (off == len(t.src) || !isIdentByte(t.src[off])) {
			patched := append(append(append([]byte{}, t.src[:off]...), completionPlaceholder...), t.src[off:]...)
			sn = s.check(v, map[string][]byte{doc.path: patched})
		} else {
			sn = s.snapshot(v)
		}
		for _, d := range sn.decls(doc.path) {
			walk(d, func(n any, _ []any) {
				if sel, ok := n.(*ast.SelectorExpr); ok && sel.At.Offset == dot {
					sn.members(sel, items)
				}
			})
		}
	} else {
		s.snapshot(v).inScope(doc.path, start, items)
		keywordItems(items)
	}
	delete(items, "_")
	delete(items, completionPlaceholder)
	for _, it := range items {
		list.Items = append(list.Items, it)
	}
	sort.Slice(list.Items, func(i, j int) bool { return list.Items[i].Label < list.Items[j].Label })
	return list
}

// members lists what may follow the dot of sel.
func (sn *snapshot) members(sel *ast.SelectorExpr, items map[string]CompletionItem) {
	info := sn.info
	switch x := sel.X.(type) {
	case *ast.Ident:
		switch o := info.Uses[x].(type) {
		case *types.PkgName:
			if o.Pkg != nil && o.Pkg.Scope != nil {
				for name, obj := range o.Pkg.Scope.Names() {
					if exported(obj) {
						items[name] = objItem(name, obj)
					}
				}
			}
			return
		case *types.TypeName:
			variantItems(o.Type, items)
			sn.assocItems(o.Type, items)
			return
		}
	case *ast.SelectorExpr:
		if s := info.Selections[x]; s != nil && s.Kind == checker.SelType {
			if tn, ok := s.Obj.(*types.TypeName); ok {
				variantItems(tn.Type, items)
				sn.assocItems(tn.Type, items)
			}
			return
		}
	}
	if t := info.Types[sel.X]; t != nil {
		sn.valueItems(t, items)
	}
}

// exported reports whether another package may name obj.
func exported(obj types.Object) bool {
	switch o := obj.(type) {
	case *types.TypeName:
		return o.Pub
	case *types.Func:
		return o.Pub
	case *types.Var:
		return o.Pub
	case *types.VariantName:
		return true
	}
	return false
}

func variantItems(t types.Type, items map[string]CompletionItem) {
	named, ok := t.(*types.Named)
	if !ok {
		return
	}
	if en, ok := named.Underlying().(*types.Enum); ok {
		for _, v := range en.Variants {
			items[v.Name] = CompletionItem{Label: v.Name, Kind: itemEnumMember, Detail: named.Obj.Name()}
		}
	}
}

// assocItems lists the functions declared on the type t: T.name(...).
func (sn *snapshot) assocItems(t types.Type, items map[string]CompletionItem) {
	named, ok := t.(*types.Named)
	if !ok {
		return
	}
	for name, f := range named.AssocFuncs() {
		if (f.Pub || f.Pkg == sn.main) && f.Sig != nil {
			items[name] = CompletionItem{Label: name, Kind: itemFunction, Detail: f.Sig.String()}
		}
	}
}

// valueItems lists the fields and methods of a value of type t, the
// unexported ones only for a type of the package being edited.
func (sn *snapshot) valueItems(t types.Type, items map[string]CompletionItem) {
	whole := t
	switch x := t.(type) {
	case *types.Ref:
		t = x.Elem
	case *types.Ptr:
		t = x.Elem
	}
	method := func(name string, sig *types.Signature) {
		it := CompletionItem{Label: name, Kind: itemMethod}
		if sig != nil {
			it.Detail = sig.String()
		}
		items[name] = it
	}
	interfaceMethods := func(n *types.Named) {
		if it, ok := n.Underlying().(*types.Interface); ok {
			for _, m := range it.Methods {
				method(m.Name, m.Sig)
			}
		}
	}
	// A tuple's elements, by position: t.0, t.1.
	if tt, ok := types.Underlying(t).(*types.Tuple); ok {
		for i, et := range tt.Elems {
			name := strconv.Itoa(i)
			items[name] = CompletionItem{Label: name, Kind: itemField, Detail: et.String()}
		}
	}
	switch x := t.(type) {
	case *types.Named:
		own := x.Obj.Pkg == sn.main
		if st, ok := x.Underlying().(*types.Struct); ok {
			for _, f := range st.Fields {
				if f.Pub || own {
					it := CompletionItem{Label: f.Name, Kind: itemField}
					if f.Type != nil {
						it.Detail = f.Type.String()
					}
					items[f.Name] = it
				}
			}
		}
		for name, f := range x.Methods() {
			if f.Pub || own {
				method(name, x.MethodSig(f))
			}
		}
		interfaceMethods(x)
	case *types.TypeParam:
		for _, bound := range x.InterfaceBounds() {
			interfaceMethods(bound)
		}
	case *types.Basic:
		// The prelude declares the methods of the basic types.
		for f, di := range sn.funcDecl {
			d := f.Decl
			if d == nil || d.Receiver == nil || f.Recv != nil || !(f.Pub || f.Pkg == sn.main) {
				continue
			}
			if nt, ok := d.Receiver.Type.(*ast.NamedType); ok && len(nt.Path) == 1 && nt.Path[0] == x.Name && di != nil {
				method(f.Name(), f.Sig)
			}
		}
	}
	// The universal methods (the checker's builtinMethod).
	if types.IsCopyable(whole) {
		items["copy"] = CompletionItem{Label: "copy", Kind: itemMethod, Detail: "builtin"}
	}
	switch u := types.Underlying(whole).(type) {
	case *types.Basic:
		if u.Kind == types.String || u.Kind == types.Bytes {
			items["len"] = CompletionItem{Label: "len", Kind: itemMethod, Detail: "builtin"}
		}
	case *types.Array, *types.Slice:
		items["len"] = CompletionItem{Label: "len", Kind: itemMethod, Detail: "builtin"}
	}
}

// inScope lists the names visible at a byte offset of a file: the
// locals in scope there, the package's names, and the prelude's.
func (sn *snapshot) inScope(path string, off int, items map[string]CompletionItem) {
	if sn.main == nil {
		return
	}
	for scope := sn.main.Scope; scope != nil; scope = scope.Parent {
		for name, obj := range scope.Names() {
			if _, ok := items[name]; !ok {
				items[name] = objItem(name, obj)
			}
		}
	}
	// Locals shadow the package's names, and a later one an earlier.
	fi := sn.index(path)
	latest := map[string]int{}
	for _, b := range fi.bindings {
		if off <= b.lo || off > b.hi {
			continue
		}
		name := b.v.Name()
		if at, ok := latest[name]; ok && at > b.at {
			continue
		}
		latest[name] = b.at
		items[name] = objItem(name, b.v)
	}
}

// objItem describes an object as a completion proposal.
func objItem(name string, obj types.Object) CompletionItem {
	it := CompletionItem{Label: name}
	switch o := obj.(type) {
	case *types.Var:
		it.Kind = itemVariable
		if o.Pkg != nil && !o.Mutable {
			it.Kind = itemConstant
		}
		if o.Type != nil {
			it.Detail = o.Type.String()
		}
	case *types.Func:
		it.Kind = itemFunction
		if o.Sig != nil {
			it.Detail = o.Sig.String()
		}
	case *types.TypeName:
		it.Kind = itemClass
		switch u := o.Type.(type) {
		case *types.TypeParam:
			it.Kind = itemTypeParam
		case *types.Named:
			switch u.Underlying().(type) {
			case *types.Struct:
				it.Kind = itemStruct
			case *types.Enum:
				it.Kind = itemEnum
			case *types.Interface:
				it.Kind = itemInterface
			}
		}
	case *types.PkgName:
		it.Kind = itemModule
		if o.Pkg != nil {
			it.Detail = o.Pkg.Path
		}
	case *types.VariantName:
		it.Kind = itemEnumMember
		if o.Enum != nil {
			it.Detail = o.Enum.Obj.Name()
		}
	}
	return it
}
