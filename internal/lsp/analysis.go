package lsp

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/lexer"
	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// maxFileSize bounds a source file read from disk on the server's own
// account, for ranges and hover text.
const maxFileSize = MaxMessageSize

// view is what gets checked for a document: the package in its
// directory, or the file alone when the directory holds independent
// programs (file is then set).
type view struct {
	dir  string
	file string
}

// viewOf decides how a document is checked. A directory is a package
// (SPEC §8), tests included, unless two of its files declare main: then
// it is a shelf of one-file programs, such as examples/, and each
// document is checked alone, as `deox check FILE` would.
func (s *Server) viewOf(d *document) view {
	dir := filepath.Dir(d.path)
	shelf, known := s.shelves[dir]
	if !known {
		mains := 0
		if declaresMain(d.path, d.text) {
			mains++
		}
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			path := filepath.Join(dir, e.Name())
			if mains > 1 || e.IsDir() || path == d.path || !strings.HasSuffix(path, ".dx") {
				continue
			}
			if src, ok := s.read(path); ok && declaresMain(path, src) {
				mains++
			}
		}
		shelf = mains > 1
		s.shelves[dir] = shelf
	}
	if shelf {
		return view{dir: dir, file: d.path}
	}
	return view{dir: dir}
}

// declaresMain reports whether a file declares the function main.
func declaresMain(path string, src []byte) bool {
	if !bytes.Contains(src, []byte("main")) {
		return false
	}
	f, _ := parser.ParseFile(path, src)
	if f == nil {
		return false
	}
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Name == "main" && fd.Receiver == nil {
			return true
		}
	}
	return false
}

// read returns a file as the editor has it, else as the disk has it.
func (s *Server) read(path string) ([]byte, bool) {
	if d := s.docs[path]; d != nil {
		return d.text, true
	}
	return readFile(path)
}

// readFile reads a source file from disk, up to maxFileSize.
func readFile(path string) ([]byte, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	src, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil || len(src) > maxFileSize {
		return nil, false
	}
	return src, true
}

// snapshot is one check of a view and what the features derive from it.
type snapshot struct {
	view    view
	info    *checker.Info
	errs    []*checker.Error
	main    *types.Package // the entry package; nil when the check stopped early
	overlay map[string][]byte
	stdRoot string // the standard library it was checked against

	texts map[string]*text
	toks  map[string][]token.Token
	files map[string]*fileIndex

	funcDecl map[*types.Func]*checker.DeclInfo
	varDecl  map[*types.Var]*checker.DeclInfo
	typeDecl map[*types.Named]*checker.DeclInfo
}

// snapshot returns the check of a view for the current buffers. One
// kept is taken while the C headers it imported are as they were: a
// header, or one it includes, edited on disk by a checkout or a
// generator, and never opened here, makes no didChange or didSave, and
// is seen by the next request (checker.Info.HeadersCurrent, #2426).
func (s *Server) snapshot(v view) *snapshot {
	if sn := s.snaps[v]; sn != nil && (sn.info == nil || sn.info.HeadersCurrent()) {
		return sn
	}
	sn := s.check(v, nil)
	s.snaps[v] = sn
	return sn
}

// check runs the checker over a view. patch replaces buffers for this
// check only; completion uses it to make a half-typed line parse.
func (s *Server) check(v view, patch map[string][]byte) *snapshot {
	sn := &snapshot{
		view:     v,
		overlay:  map[string][]byte{},
		texts:    map[string]*text{},
		toks:     map[string][]token.Token{},
		files:    map[string]*fileIndex{},
		funcDecl: map[*types.Func]*checker.DeclInfo{},
		varDecl:  map[*types.Var]*checker.DeclInfo{},
		typeDecl: map[*types.Named]*checker.DeclInfo{},
	}
	for path, d := range s.docs {
		sn.overlay[path] = d.text
	}
	for path, src := range patch {
		sn.overlay[path] = src
	}
	sn.stdRoot = s.stdRootFor(v.dir)
	cfg := checker.Config{StdRoot: sn.stdRoot, Overlay: sn.overlay, Partial: true, Test: v.file == "", Target: s.target}
	func() {
		// The checker is asked to go on past syntax errors, over trees
		// it was not written for; if it gives up, the session goes on.
		defer func() {
			if r := recover(); r != nil {
				s.log.Printf("the checker panicked on %s: %v\n%s", v.dir, r, debug.Stack())
				sn.info = nil
				sn.errs = []*checker.Error{{File: v.dir, Msg: fmt.Sprintf("deox lsp: the checker failed on this package (%v); diagnostics are incomplete", r)}}
			}
		}()
		if v.file != "" {
			src, _ := sn.read(v.file)
			sn.info, sn.errs = checker.Check(cfg, v.file, src)
		} else {
			sn.info, sn.errs = checker.CheckDir(cfg, v.dir)
		}
	}()
	if sn.info == nil {
		return sn
	}
	for _, p := range sn.info.Packages {
		if p.IsMain {
			sn.main = p
		}
		for _, di := range sn.info.Decls[p] {
			switch {
			case di.Func != nil:
				sn.funcDecl[di.Func] = di
			case di.Var != nil:
				sn.varDecl[di.Var] = di
			case di.Type != nil:
				sn.typeDecl[di.Type] = di
			}
		}
	}
	return sn
}

// read returns a file as this snapshot saw it.
func (sn *snapshot) read(path string) ([]byte, bool) {
	if src, ok := sn.overlay[path]; ok {
		return src, true
	}
	return readFile(path)
}

// text returns a file's bytes with their line table, nil when the file
// cannot be read.
func (sn *snapshot) text(path string) *text {
	if t, ok := sn.texts[path]; ok {
		return t
	}
	var t *text
	if src, ok := sn.read(path); ok {
		t = newText(src)
	}
	sn.texts[path] = t
	return t
}

// tokens returns a file's tokens.
func (sn *snapshot) tokens(path string) []token.Token {
	if toks, ok := sn.toks[path]; ok {
		return toks
	}
	var toks []token.Token
	if t := sn.text(path); t != nil {
		toks, _ = lexer.All(t.src)
	}
	sn.toks[path] = toks
	return toks
}

// decls returns the declarations of a file of the entry package.
func (sn *snapshot) decls(path string) []ast.Decl {
	if sn.main == nil {
		return nil
	}
	var out []ast.Decl
	for _, di := range sn.info.Decls[sn.main] {
		// The function behind a default is in no file: its expression
		// is reached through the parameter that has it.
		if di.File == path && !checker.IsDefaultFunc(di.Func) {
			out = append(out, di.Decl)
		}
	}
	return out
}

// packageFiles lists the files of the entry package, in order.
func (sn *snapshot) packageFiles() []string {
	if sn.main == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, di := range sn.info.Decls[sn.main] {
		if !seen[di.File] {
			seen[di.File] = true
			out = append(out, di.File)
		}
	}
	return out
}

// diagnostics turns the check's errors into protocol diagnostics by
// file. The messages are the compiler's, unchanged. An error with no
// file to show it in (a manifest that does not resolve, a missing
// package) goes to the top of anchor, the document that asked.
//
// In a file with syntax errors only those are shown: the parser dropped
// the statements it could not read, and what the checker says about the
// rest of that file is mostly about their absence.
func (sn *snapshot) diagnostics(anchor string) map[string][]Diagnostic {
	out := map[string][]Diagnostic{}
	syntax := map[string]map[string]bool{}
	for _, e := range sn.errs {
		path, pos := e.File, e.Pos
		t := (*text)(nil)
		if filepath.IsAbs(path) && path != sn.view.dir {
			t = sn.text(path)
		}
		if t == nil {
			// Not in a file: the message is about the package as a whole.
			if t = sn.text(anchor); t == nil {
				continue
			}
			out[anchor] = append(out[anchor], withChapter(Diagnostic{Severity: 1, Source: "deox", Message: e.Msg}, e))
			continue
		}
		syn, ok := syntax[path]
		if !ok {
			syn = map[string]bool{}
			if _, err := parser.ParseFile(path, t.src); err != nil {
				if list, ok := err.(parser.ErrorList); ok {
					for _, pe := range list {
						syn[pe.Pos.String()+":"+pe.Msg] = true
					}
				}
			}
			syntax[path] = syn
		}
		if len(syn) > 0 && !syn[e.Pos.String()+":"+e.Msg] {
			continue
		}
		var r Range
		if pos.IsValid() {
			lo := t.offsetOf(pos)
			r = t.span(lo, t.wordEnd(lo))
		}
		out[path] = append(out[path], withChapter(Diagnostic{Range: r, Severity: 1, Source: "deox", Message: e.Msg}, e))
	}
	// A warning fails nothing and is shown as one (SPEC §10, Warnings).
	if sn.info != nil {
		for _, w := range sn.info.Warnings {
			t := sn.text(w.File)
			if t == nil || !filepath.IsAbs(w.File) {
				continue
			}
			lo := t.offsetOf(w.Pos)
			out[w.File] = append(out[w.File], Diagnostic{Range: t.span(lo, t.wordEnd(lo)), Severity: 2, Source: "deox", Message: w.Msg})
		}
	}
	return out
}

// chapterBase is where an editor opens a chapter of the reference: the
// repository's main branch, which every clone and release has, until
// the website gives the chapters pages of their own.
const chapterBase = "https://github.com/poolpOrg/deox/blob/main/"

// withChapter links d to the chapter of the reference e names, if any.
func withChapter(d Diagnostic, e *checker.Error) Diagnostic {
	if e.Chapter != "" {
		d.Code = e.Chapter
		d.CodeDescription = &CodeDescription{Href: chapterBase + checker.ChapterPath(e.Chapter)}
	}
	return d
}
