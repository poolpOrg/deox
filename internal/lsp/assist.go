package lsp

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/format"
	"github.com/poolpOrg/deox/internal/lexer"
	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// handleMore answers the requests that take parameters of their own
// shape; ok is false for a method that is not one of them.
func (s *Server) handleMore(req *request) (result any, err error, ok bool) {
	type rangeParams struct {
		TextDocument textDocumentIdentifier `json:"textDocument"`
		Range        Range                  `json:"range"`
	}
	withDoc := func(uri string, f func(*document) (any, error)) (any, error, bool) {
		doc, err := s.doc(uri)
		if err != nil {
			return nil, err, true
		}
		res, err := f(doc)
		return res, err, true
	}
	switch req.Method {
	case "textDocument/rename":
		var p struct {
			positionParams
			NewName string `json:"newName"`
		}
		if err := decode(req, &p); err != nil {
			return nil, err, true
		}
		return withDoc(p.TextDocument.URI, func(doc *document) (any, error) { return s.rename(doc, p.Position, p.NewName) })
	case "workspace/symbol":
		var p struct {
			Query string `json:"query"`
		}
		if err := decode(req, &p); err != nil {
			return nil, err, true
		}
		return s.workspaceSymbols(p.Query), nil, true
	case "textDocument/foldingRange":
		var p docParams
		if err := decode(req, &p); err != nil {
			return nil, err, true
		}
		return withDoc(p.TextDocument.URI, func(doc *document) (any, error) { return foldingRanges(doc), nil })
	case "textDocument/semanticTokens/full":
		var p docParams
		if err := decode(req, &p); err != nil {
			return nil, err, true
		}
		return withDoc(p.TextDocument.URI, func(doc *document) (any, error) { return s.semanticTokens(doc, nil), nil })
	case "textDocument/semanticTokens/range":
		var p rangeParams
		if err := decode(req, &p); err != nil {
			return nil, err, true
		}
		return withDoc(p.TextDocument.URI, func(doc *document) (any, error) { return s.semanticTokens(doc, &p.Range), nil })
	case "textDocument/inlayHint":
		var p rangeParams
		if err := decode(req, &p); err != nil {
			return nil, err, true
		}
		return withDoc(p.TextDocument.URI, func(doc *document) (any, error) { return s.inlayHints(doc, p.Range), nil })
	case "textDocument/rangeFormatting":
		var p rangeParams
		if err := decode(req, &p); err != nil {
			return nil, err, true
		}
		return withDoc(p.TextDocument.URI, func(doc *document) (any, error) { return rangeFormatting(doc, p.Range), nil })
	case "textDocument/codeAction":
		var p struct {
			rangeParams
			Context struct {
				Only []string `json:"only"`
			} `json:"context"`
		}
		if err := decode(req, &p); err != nil {
			return nil, err, true
		}
		return withDoc(p.TextDocument.URI, func(doc *document) (any, error) { return s.codeActions(doc, p.Range, p.Context.Only), nil })
	}
	return nil, nil, false
}

// ---------------------------------------------------------------------------
// Hover text

// renderDoc turns a doc comment into the Markdown an editor shows. Doc
// text is a small subset of Markdown already (SYNTAX §2); the one form
// an editor would read differently is a block indented by two spaces,
// which is code and becomes a fenced block.
func renderDoc(doc string) string {
	var out []string
	lines := strings.Split(doc, "\n")
	inFence := false
	for i := 0; i < len(lines); {
		line := lines[i]
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
			out = append(out, line)
			i++
			continue
		}
		startsBlock := i == 0 || strings.TrimSpace(lines[i-1]) == ""
		if !inFence && startsBlock && strings.HasPrefix(line, "  ") && strings.TrimSpace(line) != "" {
			out = append(out, "```deox")
			for i < len(lines) && (strings.HasPrefix(lines[i], "  ") || strings.TrimSpace(lines[i]) == "") {
				// A blank line ends the block unless more of it follows.
				if strings.TrimSpace(lines[i]) == "" && (i+1 >= len(lines) || !strings.HasPrefix(lines[i+1], "  ")) {
					break
				}
				out = append(out, strings.TrimPrefix(lines[i], "  "))
				i++
			}
			out = append(out, "```")
			continue
		}
		out = append(out, line)
		i++
	}
	return strings.Join(out, "\n")
}

// ---------------------------------------------------------------------------
// Type definition

// typeDefinition answers textDocument/typeDefinition: where the type of
// the value under the cursor is declared, through handles and pointers.
func (s *Server) typeDefinition(doc *document, pos Position) any {
	sn, _, tg := s.lookup(doc, pos)
	if tg == nil || tg.typ == nil {
		return nil
	}
	t := tg.typ
	for {
		switch x := t.(type) {
		case *types.Ref:
			t = x.Elem
			continue
		case *types.Ptr:
			t = x.Elem
			continue
		case *types.Slice:
			t = x.Elem
			continue
		case *types.Array:
			t = x.Elem
			continue
		}
		break
	}
	named, ok := t.(*types.Named)
	if !ok {
		return nil
	}
	di := sn.typeDecl[named.Origin()]
	if di == nil {
		return nil
	}
	if loc, ok := s.location(sn, sn.declTarget(di, named.Obj.Name())); ok {
		return loc
	}
	return nil
}

// ---------------------------------------------------------------------------
// Signature help

// SignatureHelp is the answer to textDocument/signatureHelp.
type SignatureHelp struct {
	Signatures      []SignatureInformation `json:"signatures"`
	ActiveSignature int                    `json:"activeSignature"`
	ActiveParameter int                    `json:"activeParameter"`
}

// SignatureInformation is one callable and its parameters, each given
// as the [start, end) of its text in Label, in UTF-16 units.
type SignatureInformation struct {
	Label         string                 `json:"label"`
	Documentation *MarkupContent         `json:"documentation,omitempty"`
	Parameters    []ParameterInformation `json:"parameters"`
}

// ParameterInformation is one parameter of a signature.
type ParameterInformation struct {
	Label [2]int `json:"label"`
}

// enclosingCall finds the call the offset is in the arguments of: the
// offset of its opening parenthesis, the index of the argument the
// cursor is in, and the name written before a colon in it, if any.
func enclosingCall(toks []token.Token, off int) (paren, arg int, name string, ok bool) {
	type open struct {
		kind  token.Kind
		off   int
		arg   int
		first int // index of the first token of the current argument
	}
	var stack []open
	for i, tk := range toks {
		if tk.Pos.Offset >= off {
			break
		}
		switch tk.Kind {
		case token.LPAREN, token.LBRACK, token.LBRACE:
			stack = append(stack, open{kind: tk.Kind, off: tk.Pos.Offset, first: i + 1})
		case token.RPAREN, token.RBRACK, token.RBRACE:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case token.COMMA:
			if len(stack) > 0 {
				stack[len(stack)-1].arg++
				stack[len(stack)-1].first = i + 1
			}
		}
	}
	for i := len(stack) - 1; i >= 0; i-- {
		o := stack[i]
		if o.kind != token.LPAREN {
			continue
		}
		if o.first+1 < len(toks) && toks[o.first].Kind == token.IDENT && toks[o.first+1].Kind == token.COLON && toks[o.first].Pos.Offset < off {
			name = toks[o.first].Lit
		}
		return o.off, o.arg, name, true
	}
	return 0, 0, "", false
}

// printSignature is the signature of println, print, eprintln and
// eprint, nil for anything else. The prelude declares each with one
// string, and the checker makes of a call's arguments one f-string
// (SPEC §5.5), so neither says what a call may hold: any number of
// things to print, and for the first two a destination named to. The
// label is written here. Every argument without a name is one more
// thing to print, so the first parameter stays the active one; an
// argument named to selects the destination.
func printSignature(tg *target, argName string) *SignatureHelp {
	if tg.fn == nil || !tg.fn.Builtin || tg.fn.Recv != nil {
		return nil
	}
	var to bool
	switch tg.name {
	case "println", "print":
		to = true
	case "eprintln", "eprint":
	default:
		return nil
	}
	label := "fn " + tg.name + "("
	info := SignatureInformation{}
	param := func(text string) {
		start := utf16Len([]byte(label))
		label += text
		info.Parameters = append(info.Parameters, ParameterInformation{Label: [2]int{start, utf16Len([]byte(label))}})
	}
	param("values...")
	active := 0
	if to {
		label += ", "
		param("to: writer")
		if argName == "to" {
			active = 1
		}
	}
	info.Label = label + ")"
	if tg.doc != "" {
		info.Documentation = &MarkupContent{Kind: "markdown", Value: renderDoc(tg.doc)}
	}
	return &SignatureHelp{Signatures: []SignatureInformation{info}, ActiveParameter: active}
}

// signatureHelp answers textDocument/signatureHelp for the call whose
// arguments the cursor is in.
func (s *Server) signatureHelp(doc *document, pos Position) any {
	t := newText(doc.text)
	off := t.offset(pos)
	toks, _ := lexer.All(doc.text)
	paren, arg, argName, ok := enclosingCall(toks, off)
	if !ok {
		return nil
	}
	// The callee's name ends just before the parenthesis, or before
	// the generic arguments in front of it.
	nameEnd := paren
	for nameEnd > 0 && (t.src[nameEnd-1] == ' ' || t.src[nameEnd-1] == '\t') {
		nameEnd--
	}
	if nameEnd > 0 && t.src[nameEnd-1] == ']' {
		depth := 0
		for i := nameEnd - 1; i >= 0; i-- {
			if t.src[i] == ']' {
				depth++
			} else if t.src[i] == '[' {
				depth--
				if depth == 0 {
					nameEnd = i
					break
				}
			}
		}
	}
	if nameEnd == 0 || !isIdentByte(t.src[nameEnd-1]) {
		return nil
	}
	v := s.viewOf(doc)
	resolve := func(sn *snapshot) *target {
		fi := sn.index(doc.path)
		if fi.text == nil {
			return nil
		}
		if occ := fi.at(nameEnd - 1); occ != nil {
			return occ.resolve()
		}
		return nil
	}
	tg := resolve(s.snapshot(v))
	if tg == nil {
		// A call being typed has no closing parenthesis yet, and the
		// parser drops its statement: close it for this one check.
		patched := append(append(append([]byte{}, t.src[:off]...), ')'), t.src[off:]...)
		tg = resolve(s.check(v, map[string][]byte{doc.path: patched}))
	}
	if tg == nil || tg.fn == nil || tg.fn.Sig == nil {
		return nil
	}
	if sh := printSignature(tg, argName); sh != nil {
		return sh
	}
	sig := tg.fn.Sig
	var label strings.Builder
	label.WriteString("fn " + tg.name + "(")
	info := SignatureInformation{Parameters: []ParameterInformation{}}
	active := arg
	for i, p := range sig.Params {
		if i > 0 {
			label.WriteString(", ")
		}
		start := utf16Len([]byte(label.String()))
		label.WriteString(p.Name + ": ")
		if p.Mode != ast.Borrow {
			label.WriteString(p.Mode.String() + " ")
		}
		if st, ok := p.Type.(*types.Slice); ok && p.Variadic {
			// As it is declared: xs: ..T.
			label.WriteString(".." + st.Elem.String())
		} else if p.Type != nil {
			label.WriteString(p.Type.String())
		}
		if p.Default != nil && p.Default.Decl != nil && p.Default.Decl.Body != nil && len(p.Default.Decl.Body.Stmts) == 1 {
			if r, ok := p.Default.Decl.Body.Stmts[0].(*ast.ReturnStmt); ok && r.Value != nil {
				label.WriteString(" = " + format.Expr(r.Value))
			}
		}
		info.Parameters = append(info.Parameters, ParameterInformation{Label: [2]int{start, utf16Len([]byte(label.String()))}})
		if argName != "" && p.Name == argName {
			active = i
		}
	}
	if sig.Variadic {
		if len(sig.Params) > 0 {
			label.WriteString(", ")
		}
		label.WriteString("...")
	}
	label.WriteString(")")
	if sig.Result != nil {
		label.WriteString(" -> ")
		if sig.ResultBorrow {
			label.WriteString("borrow ")
		}
		label.WriteString(sig.Result.String())
	}
	info.Label = label.String()
	if tg.doc != "" {
		info.Documentation = &MarkupContent{Kind: "markdown", Value: renderDoc(tg.doc)}
	}
	if active >= len(sig.Params) && len(sig.Params) > 0 && !sig.Variadic {
		// Past the last parameter: the variadic part goes on, and
		// anything else is one argument too many.
		active = len(sig.Params) - 1
	}
	return &SignatureHelp{Signatures: []SignatureInformation{info}, ActiveParameter: active}
}

// ---------------------------------------------------------------------------
// Inlay hints

// InlayHint is a label the editor shows inside the text.
type InlayHint struct {
	Position     Position `json:"position"`
	Label        string   `json:"label"`
	Kind         int      `json:"kind,omitempty"` // 1 a type, 2 a parameter, none for what deox explain lists
	Tooltip      string   `json:"tooltip,omitempty"`
	PaddingLeft  bool     `json:"paddingLeft,omitempty"`
	PaddingRight bool     `json:"paddingRight,omitempty"`
}

// inlayHints answers textDocument/inlayHint: the type of a let or mut
// that names none, the names of the parameters a call's arguments go
// to, and what deox explain lists (SPEC §10, #608 step 15) with why as
// its tooltip: "copy" before each value the checker copies where its
// source stays in use, "own" before the type of a parameter a body
// keeps, ": copyable" after a type parameter a body asks it of,
// "adapter" before a function or value an adapter stands for, and
// "captures a copy of x" before a stored closure that changes its own
// copy of x (#1416). A hint that would repeat what the line says is left out: an
// argument that is the parameter's own name, the one argument of a
// call, a binding whose value spells its type.
func (s *Server) inlayHints(doc *document, r Range) any {
	out := []InlayHint{}
	sn := s.snapshot(s.viewOf(doc))
	t := sn.text(doc.path)
	if t == nil || sn.info == nil {
		return out
	}
	lo, hi := t.offset(r.Start), t.offset(r.End)
	within := func(p token.Pos) bool {
		off := t.offsetOf(p)
		return p.IsValid() && off >= lo && off <= hi
	}
	for _, d := range sn.decls(doc.path) {
		walk(d, func(n any, _ []any) {
			switch n := n.(type) {
			case *ast.LetStmt:
				bp, ok := n.Pattern.(*ast.BindPat)
				if !ok || n.Type != nil || bp.Name == "_" || !within(bp.At) || spellsType(n.Value) {
					return
				}
				if v := sn.info.Defs[bp]; v != nil && v.Type != nil {
					out = append(out, InlayHint{Position: t.position(t.offsetOf(bp.At) + len(bp.Name)), Label: ": " + v.Type.String(), Kind: 1})
				}
			case *ast.CallExpr:
				ci := sn.info.Calls[n]
				if ci == nil || ci.Fn == nil || ci.Sig == nil || len(ci.Sig.Params) < 2 || checker.IsDefaultFunc(ci.Fn) {
					return
				}
				for i, a := range n.Args {
					if a.Name != "" || i >= len(ci.Sig.Params) {
						// Named from here on: the names are written. Past
						// the last parameter: the variadic part, named at
						// its first element.
						break
					}
					name := ci.Sig.Params[i].Name
					if a.Spread {
						break // ..xs says where it goes
					}
					if name == "" || name == "_" || !within(a.At) {
						continue
					}
					if id, ok := a.Value.(*ast.Ident); ok && id.Name == name {
						continue
					}
					out = append(out, InlayHint{Position: t.position(t.offsetOf(a.At)), Label: name + ":", Kind: 2, PaddingRight: true})
				}
			}
		})
	}
	for _, d := range sn.decls(doc.path) {
		for _, nt := range sn.info.NotesIn(d) {
			if within(nt.Pos) {
				out = append(out, InlayHint{Position: t.position(t.offsetOf(nt.Pos)), Label: nt.Hint, Tooltip: nt.Text, PaddingRight: nt.PadRight})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Position, out[j].Position
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Character < b.Character
	})
	return out
}

// spellsType reports whether a value says its own type where it
// stands: a literal, a struct literal, a conversion.
func spellsType(x ast.Expr) bool {
	switch x := x.(type) {
	case *ast.BasicLit, *ast.FString, *ast.StructLit:
		return true
	case *ast.CmdLit:
		return x.Call == nil
	case *ast.ArrayLit:
		return x.Type != nil
	case *ast.CollectionLit:
		return len(x.Types) > 0
	case *ast.CallExpr:
		return x.As // x as T
	}
	return false
}

// ---------------------------------------------------------------------------
// Code actions

// CodeAction is one fix the editor may offer.
type CodeAction struct {
	Title       string        `json:"title"`
	Kind        string        `json:"kind"`
	IsPreferred bool          `json:"isPreferred,omitempty"`
	Edit        WorkspaceEdit `json:"edit"`
}

var (
	copyNamed    = regexp.MustCompile(`(?:call|return|on the other use|of) ([\pL_][\pL\pN_]*)\.copy\(\)`)
	copyUnnamed  = regexp.MustCompile(`\.copy\(\)`)
	passMut      = regexp.MustCompile(`is mut; pass it as &`)
	notCovered   = regexp.MustCompile(`^match is not exhaustive: (.*?)( and others)? not covered`)
	undefinedPkg = regexp.MustCompile(`^undefined: ([\pL_][\pL\pN_]*)$`)
)

// codeActions answers textDocument/codeAction with the fixes of the
// errors on the lines asked about (fileFixes), and the removal of every
// import nothing uses.
func (s *Server) codeActions(doc *document, r Range, only []string) any {
	out := []CodeAction{}
	wants := func(kind string) bool {
		if len(only) == 0 {
			return true
		}
		for _, o := range only {
			if kind == o || strings.HasPrefix(kind, o+".") {
				return true
			}
		}
		return false
	}
	sn := s.snapshot(s.viewOf(doc))
	t := newText(doc.text)
	uri := doc.uri
	action := func(title, kind string, edits ...edit) {
		var tes []TextEdit
		for _, e := range edits {
			tes = append(tes, TextEdit{Range: t.span(e.lo, e.hi), NewText: e.text})
		}
		out = append(out, CodeAction{Title: title, Kind: kind, IsPreferred: kind == "quickfix",
			Edit: WorkspaceEdit{Changes: map[string][]TextEdit{uri: tes}}})
	}
	var others map[string]bool
	if v := s.viewOf(doc); v.file == "" {
		others = PackageQualifiers(doc.path, s.read)
	}
	fixes, unused := fileFixes(doc.path, doc.text, sn.errs, func(name string) []string { return s.importCandidates(doc, name) }, others)
	if wants("quickfix") {
		for _, f := range fixes {
			if f.line >= r.Start.Line && f.line <= r.End.Line {
				action(f.title, "quickfix", f.edits...)
			}
		}
	}
	if wants("refactor.rewrite") && sn.info != nil {
		for _, f := range boundsActions(doc.path, doc.text, sn.info, r) {
			action(f.title, "refactor.rewrite", f.edits...)
		}
	}
	if wants("source.organizeImports") && len(unused) > 0 {
		var edits []edit
		for _, u := range unused {
			edits = append(edits, edit{lo: u.lo, hi: u.hi})
		}
		action("Remove the unused imports", "source.organizeImports", edits...)
	}
	return out
}

// fixAction is a fix of one error in a file.
type fixAction struct {
	title string
	line  int  // the 0-based line of what it fixes
	sure  bool // the one change the message calls for: deox fix makes it
	edits []edit
}

// fileFixes lists the fixes of the errors in the file at path: the ones
// the error carries (checker.Error.Fix), and the edits the compiler's
// messages spell out: `.copy()` on a borrow that must be owned, `&` on
// an argument to a mut parameter, the arms a match lacks, the
// import of a package named but not imported, and the removal of an
// import nothing uses, which it also returns alone. candidates lists
// the import paths a package name may stand for.
func fileFixes(path string, src []byte, errs []*checker.Error, candidates func(name string) []string, others map[string]bool) ([]fixAction, []unusedImport) {
	var out []fixAction
	t := newText(src)
	toks, _ := lexer.All(src)
	file, _ := parser.ParseFile(path, src)
	add := func(title string, line int, sure bool, edits ...edit) {
		out = append(out, fixAction{title: title, line: line, sure: sure, edits: edits})
	}
	for _, e := range errs {
		if e.File != path || !e.Pos.IsValid() {
			continue
		}
		line := e.Pos.Line - 1
		if e.Fix != nil {
			var edits []edit
			for _, ed := range e.Fix.Edits {
				if ed.File != path || ed.Off < 0 || ed.End < ed.Off || ed.End > len(src) {
					edits = nil
					break
				}
				edits = append(edits, edit{lo: ed.Off, hi: ed.End, text: ed.New})
			}
			if edits != nil {
				add(e.Fix.Title, line, true, edits...)
			}
			continue
		}
		at := t.offsetOf(e.Pos)
		switch {
		case passMut.MatchString(e.Msg):
			add("Pass it as a mutable borrow: add &", line, true, edit{lo: at, hi: at, text: "&"})
		case notCovered.MatchString(e.Msg):
			if ed, n, ok := missingArms(t, file, e.Pos, notCovered.FindStringSubmatch(e.Msg)[1]); ok {
				title := "Add the missing arm"
				if n > 1 {
					title = fmt.Sprintf("Add the %d missing arms", n)
				}
				add(title, line, false, ed)
			}
		case undefinedPkg.MatchString(e.Msg):
			name := undefinedPkg.FindStringSubmatch(e.Msg)[1]
			if end := at + len(name); end < len(t.src) && t.src[end] == '.' && candidates != nil {
				// A path the file imports already is not imported again:
				// the name is undefined for another reason, such as an
				// import the target has no package for (#1511).
				var paths []string
				for _, p := range candidates(name) {
					if !importsPath(file, p) {
						paths = append(paths, p)
					}
				}
				for _, p := range paths {
					add(fmt.Sprintf("Import %q", p), line, len(paths) == 1, importEdit(t, file, p))
				}
			}
		case copyUnnamed.MatchString(e.Msg) && !strings.Contains(e.Msg, "drop .copy()"):
			// Not for the refusal of .copy() on a value, whose
			// message says to drop it.
			name := ""
			if m := copyNamed.FindStringSubmatch(e.Msg); m != nil {
				name = m[1]
			}
			if end, ok := copyEnd(t, toks, at, name); ok {
				add("Copy it: add .copy()", line, true, edit{lo: end, hi: end, text: ".copy()"})
			}
		}
	}
	unused := unusedImports(t, toks, file, others)
	for _, u := range unused {
		add(fmt.Sprintf("Remove the unused import %q", u.path), t.position(u.lo).Line, true, edit{lo: u.lo, hi: u.hi})
	}
	return out, unused
}

// Made is a fix Fix made: its title, and where in the text it was given
// its first edit starts.
type Made struct {
	Title string
	At    int
}

// Fix makes in src, the file at path, the fixes of errs that are the
// one change their message calls for. It returns the result, the fixes
// made and every edit, in the order of the text. A fix whose edits
// overlap one made before it is left for the next round, when the file
// has been checked again. candidates lists the import paths a package
// name may stand for; others are the names the package's other files
// read as a package's (PackageQualifiers), which keep an import. Only
// the fixes whose title starts with only are made: "" makes them all.
func Fix(path string, src []byte, errs []*checker.Error, candidates func(name string) []string, others map[string]bool, only string) ([]byte, []Made, []token.Edit) {
	fixes, _ := fileFixes(path, src, errs, candidates, others)
	var edits []edit
	var made []Made
	overlaps := func(f fixAction) bool {
		for _, a := range f.edits {
			for _, b := range edits {
				if a.lo < b.hi && b.lo < a.hi || a.lo == b.lo {
					return true
				}
			}
		}
		return false
	}
	for _, f := range fixes {
		if !f.sure || len(f.edits) == 0 || overlaps(f) || !strings.HasPrefix(f.title, only) {
			continue
		}
		edits = append(edits, f.edits...)
		made = append(made, Made{Title: f.title, At: f.edits[0].lo})
	}
	if len(edits) == 0 {
		return src, nil, nil
	}
	out := applyEdits(src, edits)
	all := make([]token.Edit, len(edits))
	for i, e := range edits {
		all[i] = token.Edit{File: path, Off: e.lo, End: e.hi, New: e.text}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Off < all[j].Off })
	return out, made, all
}

// PackageQualifiers are the names that the files of path's package
// other than path read as a package's, `name.x`: whatever target each
// is built for, tests included. An import of path that one of them
// names is not unused. read gives a file's text. A file of a directory
// of programs is checked alone, as the editor and deox fix check it,
// and gets nil.
func PackageQualifiers(path string, read func(string) ([]byte, bool)) map[string]bool {
	dir := filepath.Dir(path)
	if checker.ProgramFiles(dir) != nil {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	used := map[string]bool{}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if e.IsDir() || p == path || !strings.HasSuffix(p, ".dx") {
			continue
		}
		src, ok := read(p)
		if !ok {
			continue
		}
		toks, _ := lexer.All(src)
		qualifiers(toks, used, 0)
		docQualifiers(src, used)
	}
	return used
}

// docQualifier is a name read as a package's, `name.x`, in a line of a
// doc comment.
var docQualifier = regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)\.[A-Za-z_]`)

// docQualifiers adds the names a doc comment's code reads as a
// package's: a doc example is compiled with its package's imports in a
// test build, so an import it alone uses is used (#1511: sql_test.dx's
// sqlite, which Conn.transaction's example reads). A word of prose
// followed by a dot keeps an import too, which is the safe side.
func docQualifiers(src []byte, used map[string]bool) {
	for _, line := range strings.Split(string(src), "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "///") {
			continue
		}
		for _, m := range docQualifier.FindAllStringSubmatch(trimmed, -1) {
			used[m[1]] = true
		}
	}
}

// ImportPaths lists what a file in dir may import: every package of the
// standard library at std, and every package of dir's module.
func ImportPaths(dir, std string) []string {
	var out []string
	for _, d := range packageDirs([]string{std}) {
		rel, err := filepath.Rel(std, d)
		if err != nil || rel == "." || rel == "prelude" || strings.Contains(filepath.ToSlash(rel), "internal") || hasTestdata(rel) {
			continue
		}
		out = append(out, filepath.ToSlash(rel))
	}
	if m, err := checker.FindModule(dir); err == nil && m != nil && m.Prefix != "" && !under(dir, std) {
		for _, d := range packageDirs([]string{m.Root}) {
			rel, err := filepath.Rel(m.Root, d)
			if err != nil || rel == "." || d == dir || hasTestdata(rel) {
				continue
			}
			out = append(out, m.Prefix+"/"+filepath.ToSlash(rel))
		}
	}
	sort.Strings(out)
	return out
}

// copyEnd is where `.copy()` goes for the operand at an offset: after
// the name the message gives when the operand is that name, else after
// a path of names, `a.b.c`. Anything else is not a mechanical edit.
func copyEnd(t *text, toks []token.Token, at int, name string) (int, bool) {
	i := sort.Search(len(toks), func(i int) bool { return toks[i].Pos.Offset >= at })
	if i < len(toks) && toks[i].Pos.Offset == at && toks[i].Kind == token.RETURN {
		i++ // the message is about what is returned
	}
	if i >= len(toks) || toks[i].Kind != token.IDENT {
		return 0, false
	}
	at = toks[i].Pos.Offset
	end := at + len(toks[i].Lit)
	if name != "" && toks[i].Lit == name && !(i+1 < len(toks) && toks[i+1].Kind == token.PERIOD) {
		return end, true
	}
	for i+2 < len(toks) && toks[i+1].Kind == token.PERIOD && toks[i+2].Kind == token.IDENT {
		i += 2
		end = toks[i].Pos.Offset + len(toks[i].Lit)
	}
	if i+1 < len(toks) && (toks[i+1].Kind == token.LPAREN || toks[i+1].Kind == token.LBRACK || toks[i+1].Kind == token.PERIOD) && toks[i+1].Pos.Offset == end {
		return 0, false
	}
	return end, true
}

// missingArms writes an arm for each case a match does not cover,
// before its closing brace. The body is a panic, which has every type:
// the edit checks wherever the match stands, and says what is left to
// write.
func missingArms(t *text, file *ast.File, pos token.Pos, list string) (edit, int, bool) {
	if file == nil {
		return edit{}, 0, false
	}
	var m *ast.MatchExpr
	walk(file, func(n any, _ []any) {
		if me, ok := n.(*ast.MatchExpr); ok && me.At == pos {
			m = me
		}
	})
	if m == nil || !m.End.IsValid() {
		return edit{}, 0, false
	}
	cases := splitTop(list)
	if len(cases) == 0 {
		return edit{}, 0, false
	}
	closing := t.offsetOf(m.End)
	lineStart := t.starts[m.End.Line-1]
	indent := string(t.src[lineStart:closing])
	if strings.TrimSpace(indent) != "" {
		return edit{}, 0, false // a match on one line: left to its author
	}
	var b strings.Builder
	for _, c := range cases {
		fmt.Fprintf(&b, "%s    %s => panic(\"TODO: %s\")\n", indent, c, strings.ReplaceAll(c, `"`, `'`))
	}
	return edit{lo: lineStart, hi: lineStart, text: b.String()}, len(cases), true
}

// splitTop splits a list of patterns at the commas outside brackets.
func splitTop(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	if last := strings.TrimSpace(s[start:]); last != "" {
		out = append(out, last)
	}
	return out
}

type unusedImport struct {
	path   string
	lo, hi int // the whole line
}

// unusedImports lists the imports whose name is followed by a dot
// nowhere in the file: a package is only ever used as `name.member`.
func unusedImports(t *text, toks []token.Token, file *ast.File, others map[string]bool) []unusedImport {
	if file == nil {
		return nil
	}
	used := map[string]bool{}
	qualifiers(toks, used, 0)
	docQualifiers(t.src, used)
	// An import serves the package: a name another of its files reads,
	// for any target, keeps it (#1511).
	for n := range others {
		used[n] = true
	}
	var out []unusedImport
	for _, d := range file.Decls {
		id, ok := d.(*ast.ImportDecl)
		if !ok {
			continue
		}
		if strings.HasSuffix(id.Path, ".h") {
			// A C header's names are read bare, not as a qualifier's:
			// the scan cannot say it is unused (#1511).
			continue
		}
		name := id.Alias
		if name == "" {
			name = id.Path[strings.LastIndexByte(id.Path, '/')+1:]
		}
		if used[name] || name == "_" {
			continue
		}
		line := id.At.Line - 1
		lo, hi := t.starts[line], len(t.src)
		if line+1 < len(t.starts) {
			hi = t.starts[line+1]
		}
		// Only a line that holds the import and nothing else is removed.
		if strings.TrimSpace(string(t.src[lo:t.offsetOf(id.At)])) != "" {
			continue
		}
		// Between two blank lines, or a blank line and the start of the
		// file, one of them goes with it.
		blank := func(line int) bool {
			return line < 0 || line < len(t.starts) && strings.TrimSpace(string(t.src[t.starts[line]:t.lineEnd(line)])) == ""
		}
		if line+1 < len(t.starts) && blank(line-1) && blank(line+1) {
			if line+2 < len(t.starts) {
				hi = t.starts[line+2]
			} else {
				hi = len(t.src)
			}
		}
		out = append(out, unusedImport{path: id.Path, lo: lo, hi: hi})
	}
	return out
}

// qualifiers adds to used every name that toks follow with a dot, as
// a package is used: inside the parts of an f-string too, which the
// lexer leaves in one token.
func qualifiers(toks []token.Token, used map[string]bool, depth int) {
	for i, t := range toks {
		switch {
		case t.Kind == token.IDENT && i+1 < len(toks) && toks[i+1].Kind == token.PERIOD && !(i > 0 && toks[i-1].Kind == token.PERIOD):
			used[t.Lit] = true
		case t.Kind == token.CMDSTRING && depth < 8:
			// A command literal's interpolations are code; the name
			// before its .command is counted as any qualifier is.
			for _, part := range fstringParts(t.Lit) {
				inner, _ := lexer.All([]byte(part))
				qualifiers(inner, used, depth+1)
			}
		case t.Kind == token.FSTRING && depth < 8:
			for _, part := range fstringParts(t.Lit) {
				inner, _ := lexer.All([]byte(part))
				qualifiers(inner, used, depth+1)
			}
		}
	}
}

// fstringParts returns the text inside each {...} of an f-string's
// literal, but for the {{ that writes a brace.
func fstringParts(lit string) []string {
	var out []string
	for i := 0; i < len(lit); i++ {
		if lit[i] != '{' {
			continue
		}
		if i+1 < len(lit) && lit[i+1] == '{' {
			i++
			continue
		}
		depth, j := 1, i+1
		for ; j < len(lit) && depth > 0; j++ {
			switch lit[j] {
			case '{':
				depth++
			case '}':
				depth--
			}
		}
		out = append(out, lit[i+1:max(j-1, i+1)])
		i = j - 1
	}
	return out
}

// importEdit adds an import: after the last one, or above the first
// declaration.
// importsPath says whether file imports path.
func importsPath(file *ast.File, path string) bool {
	if file == nil {
		return false
	}
	for _, d := range file.Decls {
		if id, ok := d.(*ast.ImportDecl); ok && id.Path == path {
			return true
		}
	}
	return false
}

func importEdit(t *text, file *ast.File, path string) edit {
	line := fmt.Sprintf("import %q\n", path)
	last := -1
	first := token.Pos{}
	if file != nil {
		for _, d := range file.Decls {
			if id, ok := d.(*ast.ImportDecl); ok {
				last = id.At.Line - 1
			} else if !first.IsValid() {
				first = d.Pos()
			}
		}
	}
	switch {
	case last >= 0 && last+1 < len(t.starts):
		return edit{lo: t.starts[last+1], hi: t.starts[last+1], text: line}
	case last >= 0:
		return edit{lo: len(t.src), hi: len(t.src), text: "\n" + line}
	case first.IsValid():
		// Above the first declaration's doc comment and attributes.
		at := first.Line - 1
		for at > 0 {
			prev := strings.TrimSpace(string(t.src[t.starts[at-1]:t.lineEnd(at-1)]))
			if !strings.HasPrefix(prev, "///") && !strings.HasPrefix(prev, "@") {
				break
			}
			at--
		}
		return edit{lo: t.starts[at], hi: t.starts[at], text: line + "\n"}
	}
	return edit{lo: 0, hi: 0, text: line}
}

// importCandidates lists the import paths whose last element is name:
// the standard packages, then the packages of the document's module.
func (s *Server) importCandidates(doc *document, name string) []string {
	var out []string
	for _, p := range s.importPaths(doc) {
		if p == name || strings.HasSuffix(p, "/"+name) {
			out = append(out, p)
		}
	}
	return out
}

// importPaths lists what a document may import.
func (s *Server) importPaths(doc *document) []string {
	dir := filepath.Dir(doc.path)
	return ImportPaths(dir, s.stdRootFor(dir))
}

func hasTestdata(rel string) bool {
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == "testdata" {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Completion beyond names

// attributes is the closed set of SYNTAX §16, with what each is for.
var attributes = [][2]string{
	{"bench", "a benchmark, run by deox test -bench"},
	{"build", "a file-level build condition: @build(os == \"linux\")"},
	{"builtin", "implemented by the runtime"},
	{"align", "@align(n): a @c struct or a package-level value at a multiple of n bytes"},
	{"c", "a struct with C's layout"},
	{"clones", "@clones(\"x86-64-v3\"): also compiled for that x86-64 level, the copy a call runs chosen before main (docs/simd.md)"},
	{"cold", "rarely called: kept out of line"},
	{"copyable", "a marker the type claims"},
	{"cpu", "@cpu(\"aes\"): compiled for those CPU features; a caller without them tests the CPU (docs/hwcrypto.md)"},
	{"ct", "an instruction of std/internal/cpu whose time does not depend on its operands: it takes secret lanes (docs/secrets.md)"},
	{"deprecated", "@deprecated(\"use other\")"},
	{"export", "@export(\"name\"): a function or a package-level value under a C symbol"},
	{"inline", "inline every call"},
	{"kernel", "a GPU kernel: run once an invocation by gpu.Device.run, its index first (docs/gpu.md)"},
	{"noalloc", "nothing it reaches allocates or frees: checked through every call (docs/effects.md)"},
	{"noblock", "nothing it reaches parks the task: checked through every call (docs/effects.md)"},
	{"noinline", "never inline"},
	{"nonexhaustive", "an enum that may gain variants: callers need a wildcard arm"},
	{"nopanic", "nothing it reaches can panic, nor allocates: checked through every call (docs/effects.md)"},
	{"packed", "a @c struct with every field at the next byte"},
	{"realtime", "@noalloc, @nopanic and @noblock, and no count, lock or system call: checked through every call (docs/effects.md)"},
	{"section", "@section(\".text.boot\"): a function or a package-level value in that section"},
	{"secret", "a struct's field holding a key or a secret: never formatted, never reached by reflection (SPEC §3.8)"},
	{"shareable", "a marker the type claims"},
	{"test", "a test, run by deox test"},
	{"trap", "before an operator's method that returns a Result: the operator panics on Err (SPEC §3.1)"},
}

// contextual are the words that are keywords only in place.
var contextual = []string{"from", "link", "borrow", "type", "struct", "enum", "interface", "import", "unit", "const"}

// keywordItems proposes the language's words.
func keywordItems(items map[string]CompletionItem) {
	add := func(w string) {
		if _, taken := items[w]; !taken {
			items[w] = CompletionItem{Label: w, Kind: itemKeyword}
		}
	}
	for k := token.Kind(0); k < 256; k++ {
		if k.IsKeyword() {
			add(k.String())
		}
	}
	for _, w := range contextual {
		add(w)
	}
}

// specialCompletion answers the two places where what is completed is
// not a name in scope: after `@`, an attribute; inside the string of an
// import, a package path.
func (s *Server) specialCompletion(doc *document, t *text, off, start int) (*CompletionList, bool) {
	list := &CompletionList{Items: []CompletionItem{}}
	if start > 0 && t.src[start-1] == '@' {
		// `name @ pattern` has a space before the sign; an attribute
		// starts its line or follows another.
		before := strings.TrimSpace(string(t.src[t.starts[t.position(start).Line] : start-1]))
		if before == "" || strings.HasPrefix(before, "@") {
			for _, a := range attributes {
				list.Items = append(list.Items, CompletionItem{Label: a[0], Kind: itemKeyword, Detail: a[1]})
			}
			return list, true
		}
		return nil, false
	}
	line := t.position(off).Line
	ls := t.starts[line]
	head := t.src[ls:off]
	trimmed := bytes.TrimLeft(head, " \t")
	if !bytes.HasPrefix(trimmed, []byte("import")) {
		return nil, false
	}
	q := bytes.IndexByte(head, '"')
	if q < 0 || bytes.IndexByte(head[q+1:], '"') >= 0 {
		return nil, false
	}
	end := off
	for end < len(t.src) && t.src[end] != '"' && t.src[end] != '\n' {
		end++
	}
	r := t.span(ls+q+1, end)
	for _, p := range s.importPaths(doc) {
		list.Items = append(list.Items, CompletionItem{Label: p, Kind: itemModule, TextEdit: &TextEdit{Range: r, NewText: p}})
	}
	return list, true
}
