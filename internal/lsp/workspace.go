package lsp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/checker"
	"github.com/poolpOrg/aljunalang/internal/lexer"
	"github.com/poolpOrg/aljunalang/internal/parser"
	platform "github.com/poolpOrg/aljunalang/internal/target"
	"github.com/poolpOrg/aljunalang/internal/token"
)

// What a request that looks across the workspace may visit: a session
// opened on a home directory must not read it all.
const (
	maxWorkspaceDirs    = 4000
	maxWorkspaceSymbols = 1000
)

type workspaceFolder struct {
	URI  string `json:"uri"`
	Name string `json:"name"`
}

// WorkspaceEdit is the changes a rename or a code action asks the
// client to make, by document.
type WorkspaceEdit struct {
	Changes map[string][]TextEdit `json:"changes"`
}

// SymbolInformation is one answer to workspace/symbol.
type SymbolInformation struct {
	Name          string   `json:"name"`
	Kind          int      `json:"kind"`
	Location      Location `json:"location"`
	ContainerName string   `json:"containerName,omitempty"`
}

// initialize takes from the client's first message what the session
// needs: its folders, and its settings when it sends them there.
func (s *Server) initialize(req *request) {
	var p struct {
		RootURI               *string           `json:"rootUri"`
		RootPath              *string           `json:"rootPath"`
		WorkspaceFolders      []workspaceFolder `json:"workspaceFolders"`
		InitializationOptions json.RawMessage   `json:"initializationOptions"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		s.log.Printf("initialize: %v", err)
		return
	}
	folders := p.WorkspaceFolders
	if len(folders) == 0 && p.RootURI != nil && *p.RootURI != "" {
		folders = []workspaceFolder{{URI: *p.RootURI}}
	}
	s.changeRoots(folders, nil)
	if len(s.roots) == 0 && p.RootPath != nil && *p.RootPath != "" {
		s.roots = []string{filepath.Clean(*p.RootPath)}
	}
	if len(p.InitializationOptions) > 0 {
		s.configure(p.InitializationOptions)
	}
}

func (s *Server) changeRoots(added, removed []workspaceFolder) {
	gone := map[string]bool{}
	for _, f := range removed {
		if path, err := pathOf(f.URI); err == nil {
			gone[filepath.Clean(path)] = true
		}
	}
	var roots []string
	for _, r := range s.roots {
		if !gone[r] {
			roots = append(roots, r)
		}
	}
	for _, f := range added {
		path, err := pathOf(f.URI)
		if err != nil {
			s.log.Printf("workspace folder %q: %v", f.URI, err)
			continue
		}
		path = filepath.Clean(path)
		known := false
		for _, r := range roots {
			known = known || r == path
		}
		if !known {
			roots = append(roots, path)
		}
	}
	s.roots = roots
}

// configure reads the settings the server has: {"target": "OS/ARCH"},
// alone or under "aljuna", as editors send their sections either way.
// An empty target is the default again.
func (s *Server) configure(raw json.RawMessage) {
	var cfg struct {
		Target *string `json:"target"`
		Aljuna *struct {
			Target *string `json:"target"`
		} `json:"aljuna"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return // not an object: nothing of ours in it
	}
	name := cfg.Target
	if cfg.Aljuna != nil && cfg.Aljuna.Target != nil {
		name = cfg.Aljuna.Target
	}
	if name == nil {
		return
	}
	if strings.TrimSpace(*name) == "" {
		s.target = s.opts.Target
		return
	}
	t, err := platform.Parse(strings.TrimSpace(*name))
	if err != nil {
		msg := fmt.Sprintf("aljuna: the target setting %q is not a platform: %v", *name, err)
		s.log.Print(msg)
		s.notify("window/showMessage", map[string]any{"type": 2, "message": msg})
		return
	}
	s.target = t
}

// moduleRoot is the directory of the manifest above dir, "" when dir is
// in no module.
func moduleRoot(dir string) string {
	for {
		if st, err := os.Stat(filepath.Join(dir, checker.ManifestName)); err == nil && !st.IsDir() {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func under(path, root string) bool {
	return path == root || strings.HasPrefix(path, root+string(filepath.Separator))
}

// searchRoots is where a request about doc looks beyond its package:
// the workspace folders, and the module the document is in, or its
// directory when it is in none. A root inside another is dropped.
func (s *Server) searchRoots(doc *document) []string {
	dir := filepath.Dir(doc.path)
	own := moduleRoot(dir)
	if own == "" {
		own = dir
	}
	all := append([]string{own}, s.roots...)
	sort.Strings(all)
	var out []string
	for _, r := range all {
		covered := false
		for _, o := range out {
			covered = covered || under(r, o)
		}
		if !covered {
			out = append(out, r)
		}
	}
	return out
}

// packageDirs lists the directories under the roots that hold .aj
// files, in order, up to maxWorkspaceDirs directories visited. Hidden
// directories, vendored dependencies and node_modules are not the
// workspace's own code.
func packageDirs(roots []string) []string {
	var out []string
	visited := 0
	for _, root := range roots {
		var walk func(dir string)
		walk = func(dir string) {
			if visited >= maxWorkspaceDirs {
				return
			}
			visited++
			entries, err := os.ReadDir(dir)
			if err != nil {
				return
			}
			has := false
			for _, e := range entries {
				name := e.Name()
				if e.IsDir() {
					if strings.HasPrefix(name, ".") || name == "vendor" || name == "node_modules" {
						continue
					}
					walk(filepath.Join(dir, name))
				} else if strings.HasSuffix(name, ".aj") {
					has = true
				}
			}
			if has {
				out = append(out, dir)
			}
		}
		walk(root)
	}
	sort.Strings(out)
	return out
}

// sourceFiles lists the .aj files of a directory, the open buffers
// that have no file yet included.
func (s *Server) sourceFiles(dir string) []string {
	seen := map[string]bool{}
	var out []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".aj") {
			path := filepath.Join(dir, e.Name())
			seen[path] = true
			out = append(out, path)
		}
	}
	for path := range s.docs {
		if filepath.Dir(path) == dir && !seen[path] {
			out = append(out, path)
		}
	}
	sort.Strings(out)
	return out
}

// ref is a use of a name: the bytes of a file.
type ref struct {
	path   string
	lo, hi int
	decl   bool // the declaration itself
	// field is set for a field named alone in a struct pattern,
	// `Name{ field }`, found as a use of the field: the same bytes are
	// the local it binds.
	field bool
}

func sameTarget(a, b *target) bool {
	return a != nil && b != nil && a.file != "" && a.file == b.file && a.pos.Line == b.pos.Line && a.pos.Col == b.pos.Col
}

// local reports whether a target can only be named in its own file: a
// local variable or a type parameter. A parameter is named by the
// calls that pass it by name, wherever they are.
func (sn *snapshot) local(tg *target) bool {
	switch tg.kind {
	case "typeParameter":
		return true
	case "variable":
		for v, di := range sn.varDecl {
			if di.File == tg.file && v.Pos() == tg.pos {
				return false
			}
		}
		return true
	}
	return false
}

// refsIn collects the uses of want in the files of one check.
func (s *Server) refsIn(sn *snapshot, files []string, want *target, seen map[string]bool, out *[]ref) {
	for _, path := range files {
		fi := sn.index(path)
		if fi.text == nil {
			continue
		}
		for i := range fi.occs {
			occ := &fi.occs[i]
			key := fmt.Sprintf("%s:%d", path, occ.lo)
			if seen[key] || !sameTarget(occ.resolve(), want) {
				continue
			}
			seen[key] = true
			*out = append(*out, ref{path: path, lo: occ.lo, hi: occ.hi, decl: path == want.file && occ.lo == fi.text.offsetOf(want.pos)})
		}
		for _, sh := range fi.shorthands {
			key := fmt.Sprintf("%s:%d:field", path, sh.lo)
			if seen[key] || !sameTarget(sh.field(), want) {
				continue
			}
			seen[key] = true
			*out = append(*out, ref{path: path, lo: sh.lo, hi: sh.hi, field: true})
		}
	}
}

// refs finds every use of want, the declaration included: in the
// document's package, and for a name other packages can reach, in every
// package under the search roots whose source mentions it.
func (s *Server) refs(doc *document, sn *snapshot, want *target) []ref {
	var out []ref
	seen := map[string]bool{}
	if sn.local(want) {
		s.refsIn(sn, []string{want.file}, want, seen, &out)
		return out
	}
	s.refsIn(sn, sn.packageFiles(), want, seen, &out)
	checked := map[view]bool{sn.view: true}
	name := []byte(want.name)
	for _, dir := range packageDirs(s.searchRoots(doc)) {
		files := s.sourceFiles(dir)
		views := map[view]bool{}
		for _, path := range files {
			src, ok := s.read(path)
			if !ok {
				continue
			}
			v := s.viewOf(&document{path: path, text: src})
			// A shelf is a view for each file; a package is one view,
			// worth a check when any of its files has the name.
			if !checked[v] && bytes.Contains(src, name) {
				views[v] = true
			}
		}
		var order []view
		for v := range views {
			order = append(order, v)
		}
		sort.Slice(order, func(i, j int) bool { return order[i].file < order[j].file })
		for _, v := range order {
			checked[v] = true
			other := s.snapshot(v)
			s.refsIn(other, other.packageFiles(), want, seen, &out)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].path != out[j].path {
			return out[i].path < out[j].path
		}
		return out[i].lo < out[j].lo
	})
	return out
}

func (s *Server) uri(path string) string {
	if d := s.docs[path]; d != nil {
		return d.uri // the client's own spelling of it
	}
	return uriOf(path)
}

// textOf is a file's bytes with their lines, as the editor has it.
func (s *Server) textOf(path string) *text {
	src, ok := s.read(path)
	if !ok {
		return nil
	}
	return newText(src)
}

// references answers textDocument/references.
func (s *Server) references(doc *document, pos Position, withDecl bool) any {
	out := []Location{}
	sn, _, want := s.lookup(doc, pos)
	if want == nil || want.file == "" || !want.pos.IsValid() {
		return out
	}
	texts := map[string]*text{}
	for _, r := range s.refs(doc, sn, want) {
		if r.decl && !withDecl {
			continue
		}
		t, ok := texts[r.path]
		if !ok {
			t = s.textOf(r.path)
			texts[r.path] = t
		}
		if t != nil {
			out = append(out, Location{URI: s.uri(r.path), Range: t.span(r.lo, r.hi)})
		}
	}
	return out
}

// documentHighlights answers textDocument/documentHighlight: the uses
// of the name under the cursor in this file, its declaration marked as
// a write.
func (s *Server) documentHighlights(doc *document, pos Position) any {
	type highlight struct {
		Range Range `json:"range"`
		Kind  int   `json:"kind"`
	}
	out := []highlight{}
	sn, _, want := s.lookup(doc, pos)
	if want == nil || want.file == "" || !want.pos.IsValid() {
		return out
	}
	var found []ref
	s.refsIn(sn, []string{doc.path}, want, map[string]bool{}, &found)
	t := sn.index(doc.path).text
	for _, r := range found {
		kind := 2 // read
		if r.decl {
			kind = 3 // write
		}
		out = append(out, highlight{Range: t.span(r.lo, r.hi), Kind: kind})
	}
	return out
}

// renameable says why the name under the cursor cannot be renamed, or
// returns what it names.
func (s *Server) renameable(doc *document, pos Position) (*snapshot, *occurrence, *target, error) {
	sn, occ, tg := s.lookup(doc, pos)
	refuse := func(format string, args ...any) (*snapshot, *occurrence, *target, error) {
		return nil, nil, nil, &rpcError{Code: codeRequestFailed, Message: fmt.Sprintf(format, args...)}
	}
	switch {
	case occ == nil || tg == nil:
		return refuse("there is no name here that the checker resolves; fix the errors around it first")
	case tg.kind == "namespace":
		return refuse("%s names an import; change the alias on its import line instead", tg.name)
	case tg.file == "" || !tg.pos.IsValid():
		return refuse("%s is built into the language and cannot be renamed", tg.name)
	case sn.inStd(tg.file) && !s.inRoots(doc, tg.file):
		return refuse("%s is declared in the standard library (%s), outside this workspace", tg.name, tg.file)
	case !s.inRoots(doc, tg.file):
		return refuse("%s is declared in %s, outside this workspace and this module: renaming it here would leave its own package and its other users behind", tg.name, tg.file)
	}
	return sn, occ, tg, nil
}

func (s *Server) inRoots(doc *document, path string) bool {
	for _, r := range s.searchRoots(doc) {
		if under(path, r) {
			return true
		}
	}
	return false
}

// prepareRename answers textDocument/prepareRename with the name's
// range, or the reason it cannot be renamed.
func (s *Server) prepareRename(doc *document, pos Position) (any, error) {
	sn, occ, tg, err := s.renameable(doc, pos)
	if err != nil {
		return nil, err
	}
	return map[string]any{"range": sn.index(doc.path).text.span(occ.lo, occ.hi), "placeholder": tg.name}, nil
}

// edit is a change to a file, in bytes.
type edit struct {
	lo, hi int
	text   string
}

func applyEdits(src []byte, edits []edit) []byte {
	sort.SliceStable(edits, func(i, j int) bool { return edits[i].lo < edits[j].lo })
	var out []byte
	at := 0
	for _, e := range edits {
		if e.lo < at || e.hi > len(src) {
			continue
		}
		out = append(out, src[at:e.lo]...)
		out = append(out, e.text...)
		at = e.hi
	}
	return append(out, src[at:]...)
}

// rename answers textDocument/rename. It refuses rather than leave the
// program half renamed: when the name is declared outside the
// workspace, when a use of it is, when the new name is not a name, and
// when the document's package would no longer check as it did.
func (s *Server) rename(doc *document, pos Position, newName string) (any, error) {
	sn, _, want, err := s.renameable(doc, pos)
	if err != nil {
		return nil, err
	}
	toks, lexErrs := lexer.All([]byte(newName))
	if len(lexErrs) > 0 || len(toks) < 1 || toks[0].Kind != token.IDENT || toks[0].Lit != newName || newName == "_" {
		what := "a name"
		if len(toks) > 0 && toks[0].Kind.IsKeyword() {
			what = "a name: it is a keyword"
		}
		return nil, &rpcError{Code: codeInvalidParams, Message: fmt.Sprintf("%q is not %s", newName, what)}
	}
	if newName == want.name {
		return WorkspaceEdit{Changes: map[string][]TextEdit{}}, nil
	}
	found := s.refs(doc, sn, want)
	// A field named alone in a pattern is also the local it binds: the
	// two part ways when either is renamed.
	shorthandAt := map[string]bool{}
	if fi := sn.index(want.file); fi.text != nil {
		for _, sh := range fi.shorthands {
			shorthandAt[fmt.Sprintf("%s:%d", want.file, sh.lo)] = true
		}
	}
	byFile := map[string][]edit{}
	for _, r := range found {
		if !s.inRoots(doc, r.path) {
			return nil, &rpcError{Code: codeRequestFailed, Message: fmt.Sprintf("%s is used in %s, outside this workspace and this module; renaming it here would break that file", want.name, r.path)}
		}
		e := edit{lo: r.lo, hi: r.hi, text: newName}
		switch {
		case r.field:
			e = edit{lo: r.lo, hi: r.lo, text: newName + ": "}
		case r.decl && shorthandAt[fmt.Sprintf("%s:%d", r.path, r.lo)]:
			e = edit{lo: r.hi, hi: r.hi, text: ": " + newName}
		}
		byFile[r.path] = append(byFile[r.path], e)
	}
	if len(byFile) == 0 {
		return nil, &rpcError{Code: codeRequestFailed, Message: fmt.Sprintf("no use of %s was found to rename", want.name)}
	}
	// Check the document's package again with the edits made: a name
	// that is taken, or that now hides another, shows as a new error.
	patch := map[string][]byte{}
	out := WorkspaceEdit{Changes: map[string][]TextEdit{}}
	for path, edits := range byFile {
		t := s.textOf(path)
		if t == nil {
			return nil, &rpcError{Code: codeRequestFailed, Message: fmt.Sprintf("cannot read %s to rename in it", path)}
		}
		patch[path] = applyEdits(t.src, edits)
		var tes []TextEdit
		for _, e := range edits {
			tes = append(tes, TextEdit{Range: t.span(e.lo, e.hi), NewText: e.text})
		}
		out.Changes[s.uri(path)] = tes
	}
	before := map[string]bool{}
	for _, e := range sn.errs {
		before[e.Msg] = true
	}
	for _, e := range s.check(sn.view, patch).errs {
		if !before[e.Msg] {
			return nil, &rpcError{Code: codeRequestFailed, Message: fmt.Sprintf("renaming %s to %s would not check: %s", want.name, newName, e.Msg)}
		}
	}
	return out, nil
}

// workspaceSymbols answers workspace/symbol: the declarations under the
// workspace folders, and the modules of the open documents, whose name
// contains the query, whatever the case. It reads syntax only.
func (s *Server) workspaceSymbols(query string) any {
	out := []SymbolInformation{}
	query = strings.ToLower(query)
	roots := append([]string{}, s.roots...)
	var open []string
	for path := range s.docs {
		open = append(open, path)
	}
	sort.Strings(open)
	for _, path := range open {
		roots = append(roots, s.searchRoots(s.docs[path])...)
	}
	sort.Strings(roots)
	var top []string
	for _, r := range roots {
		covered := false
		for _, o := range top {
			covered = covered || under(r, o)
		}
		if !covered {
			top = append(top, r)
		}
	}
	for _, dir := range packageDirs(top) {
		for _, path := range s.sourceFiles(dir) {
			src, ok := s.read(path)
			if !ok || (query != "" && !bytes.Contains(bytes.ToLower(src), []byte(query))) {
				continue
			}
			f, _ := parser.ParseFile(path, src)
			if f == nil {
				continue
			}
			t := newText(src)
			toks, _ := lexer.All(src)
			add := func(name string, kind int, pos token.Pos, container string) {
				if len(out) >= maxWorkspaceSymbols || !strings.Contains(strings.ToLower(name), query) {
					return
				}
				lo := t.offsetOf(pos)
				out = append(out, SymbolInformation{Name: name, Kind: kind, ContainerName: container,
					Location: Location{URI: s.uri(path), Range: t.span(lo, lo+len(name))}})
			}
			pkg := filepath.Base(dir)
			for _, d := range f.Decls {
				pos, ok := declNamePos(toks, d)
				if !ok {
					continue
				}
				switch d := d.(type) {
				case *ast.FuncDecl:
					kind, container := symFunction, pkg
					if d.Receiver != nil && d.Receiver.Type != nil {
						kind, container = symMethod, typeName(d.Receiver.Type)
					}
					if d.Owner != nil {
						container = d.Owner.Path[0]
					}
					add(d.Name, kind, pos, container)
				case *ast.ValueDecl:
					kind := symConstant
					if d.Mutable {
						kind = symVariable
					}
					add(d.Name, kind, pos, pkg)
				case *ast.TypeDecl:
					add(d.Name, symClass, pos, pkg)
				case *ast.StructDecl:
					add(d.Name, symStruct, pos, pkg)
				case *ast.EnumDecl:
					add(d.Name, symEnum, pos, pkg)
					for _, v := range d.Variants {
						add(v.Name, symEnumMember, v.At, d.Name)
					}
				case *ast.InterfaceDecl:
					add(d.Name, symInterface, pos, pkg)
				}
			}
		}
	}
	return out
}
