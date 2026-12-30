// Package repl is the session of `deox repl` (docs/repl.md): the inputs
// typed so far, what each means, and the program they add up to, which
// the checker sees after every input.
//
// A session is a script typed one input at a time. Declarations join
// its package; statements are the body of its main, each input a block
// nested in the one before when it declares a name an earlier input
// declared, so that it hides that name as an inner block does (SPEC
// §11.4). An input that is one expression is shown: it is passed to a
// function that borrows it, so that naming a value does not move it.
package repl

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/format"
	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// showFunc borrows the value of an input that is an expression. The
// name cannot be a user's: no deox name starts with two
// underscores in the standard library, and a session that declares it
// is told so.
const showFunc = "__repl_show"

// shownParam is the parameter of showFunc: an error about the value an
// input shows names it, a cascade of the input's own error, and so
// names showFunc, which drops it beside another (#2265's review).
const shownParam = showFunc + "n"

// lineRef is how a message names another place in its file: line N,
// or at N:M.
var lineRef = regexp.MustCompile(`\b(?:line ([0-9]+)|at ([0-9]+):([0-9]+))\b`)

// Session is the inputs accepted so far.
type Session struct {
	cfg   checker.Config
	path  string  // the name the assembled file is checked under
	decls []*decl // in the order they were entered
	stmts []*stmt
	gone  []*stmt // the inputs whose values a restart ended, for :replay
	// taken names the values an input took and then failed, which its
	// error ended (#2046), with that input.
	taken map[string]int
	n     int // the number of the last input

	// redefined counts the redefinitions of each of the session's
	// types, which tell a function's slot from its earlier ones
	// (cgen.REPL.Types).
	redefined map[string]int

	// lastLocs is where each line of the file the last check saw came
	// from, for reading its Info back as inputs.
	lastLocs []loc

	run *running // nil for a session that checks and does not run

	noFast   bool // every input is compiled: the fast path is off
	fastHits int  // the inputs the fast path answered
}

// decl is one declaration of an input.
type decl struct {
	input int
	key   string // what a redefinition replaces: a name, Type.method, or import PATH
	sig   string // what is shown when it is entered; empty for an import
	text  string
	line  int // the line of the input text starts on, from 1
	col   int // the column text starts at on that line
}

// stmt is an input of statements.
type stmt struct {
	input int
	text  string
	names []string    // what its top-level lets declare
	show  bool        // one expression, whose value is shown
	fast  []fastValue // the values of its lets, when the evaluator computed them
}

// New starts a session whose imports resolve as a file of dir would.
func New(cfg checker.Config, dir string) *Session {
	// A later input's let hides an earlier input's: the session's main
	// is the one function where a local may hide another (#1479).
	cfg.Session = true
	return &Session{cfg: cfg, path: filepath.Join(dir, "repl.dx")}
}

// Reply is what an input gets back. More means the input is not
// finished: the caller reads another line, adds it and asks again with
// the whole text.
type Reply struct {
	More  bool
	Lines []string // what was entered, one line a declaration, a value or an expression
	// Data is, line by line, what a shown value's mime_bundle method
	// returned, a MIME type to its data; nil for a line without one.
	Data   []map[string]string
	Errors []string
}

// Eval takes the text of an input. When final, the text is complete
// whatever its state: the caller has no more lines to give.
func (s *Session) Eval(src string, final bool) Reply {
	if strings.TrimSpace(src) == "" {
		return Reply{}
	}
	in, errs, more := s.parse(src, s.n+1)
	if more && !final {
		return Reply{More: true}
	}
	s.n++
	if errs != nil {
		return Reply{Errors: errs}
	}
	switch in := in.(type) {
	case []*decl:
		return s.addDecls(in)
	case *stmt:
		return s.addStmt(in)
	}
	return Reply{}
}

// Type is the type of the expression src in the session, which it
// leaves as it was.
func (s *Session) Type(src string) Reply {
	in, errs, _ := s.parse(src, s.n+1)
	if errs != nil {
		return Reply{Errors: errs}
	}
	st, ok := in.(*stmt)
	if !ok || !st.show {
		return Reply{Errors: []string{":type takes an expression, such as :type xs.len()"}}
	}
	stmts := append(s.stmts[:len(s.stmts):len(s.stmts)], st)
	info, errs := s.check(s.decls, stmts, st.input)
	if errs != nil {
		st.show = false
		if _, plain := s.check(s.decls, stmts, st.input); plain == nil {
			return Reply{Lines: []string{"()"}}
		}
		return Reply{Errors: errs}
	}
	if t := shownType(info, st.input, s); t != nil {
		return Reply{Lines: []string{t.String()}}
	}
	return Reply{Lines: []string{"()"}}
}

// Reset forgets every input, and ends the values of a running session.
func (s *Session) Reset() {
	s.Quit()
	run := s.run
	*s = Session{cfg: s.cfg, path: s.path, run: run, noFast: s.noFast}
}

// parse reads an input: declarations ([]*decl) or statements (*stmt).
// more reports that it stopped at the end of the text, which another
// line may finish.
func (s *Session) parse(src string, input int) (in any, errs []string, more bool) {
	src = strings.TrimRight(src, " \t\r\n")
	f, ferr := parser.ParseFile(s.path, []byte(src))
	wrapped := "fn __repl_input() {\n" + src + "\n}\n"
	g, serr := parser.ParseFile(s.path, []byte(wrapped))
	values := false
	if ferr == nil {
		for _, d := range f.Decls {
			if _, ok := d.(*ast.ValueDecl); ok {
				values = true
			}
		}
	}
	switch {
	case ferr == nil && len(f.Decls) > 0 && !values:
		ds, errs := s.declsOf(f, src, input)
		return ds, errs, false
	case serr == nil:
		body := g.Decls[0].(*ast.FuncDecl).Body
		st := &stmt{input: input, text: src}
		for _, x := range body.Stmts {
			if l, ok := x.(*ast.LetStmt); ok {
				st.names = append(st.names, bound(l.Pattern)...)
			}
		}
		if len(body.Stmts) == 1 {
			_, st.show = body.Stmts[0].(*ast.ExprStmt)
		}
		return st, nil, false
	case ferr == nil:
		return nil, []string{fmt.Sprintf("[%d]: an input is declarations or statements, not both; enter each let as an input of its own, after the declarations", input)}, false
	}
	// Which reading the input meant: the one its first word starts. An
	// error past the input's end is put at its end.
	lines := strings.Split(src, "\n")
	end := func(line, col int, msg string) string {
		if line > len(lines) {
			line, col = len(lines), len(lines[len(lines)-1])+1
			msg = strings.TrimSuffix(msg, "found }")
		}
		msg = strings.TrimSuffix(msg, "found EOF")
		if strings.HasSuffix(msg, ", ") {
			msg += "found the end of the input"
		}
		return fmt.Sprintf("[%d]:%d:%d: %s", input, line, col, msg)
	}
	el, shift := serr.(parser.ErrorList), 1
	if declStart(src) {
		el, shift = ferr.(parser.ErrorList), 0
	}
	for _, e := range el {
		if e.Pos.Line-shift > len(lines) || strings.HasSuffix(e.Msg, "found EOF") {
			more = true
		}
		errs = append(errs, end(e.Pos.Line-shift, e.Pos.Col, e.Msg))
	}
	return nil, errs, more
}

// declStart reports whether src starts as a declaration does.
func declStart(src string) bool {
	w := strings.TrimSpace(src)
	if strings.HasPrefix(w, "@") {
		return true
	}
	if i := strings.IndexAny(w, " \t\n({[\""); i >= 0 {
		w = w[:i]
	}
	switch w {
	case "fn", "pub", "extern", "import", "struct", "enum", "interface", "type", "unit", "link":
		return true
	}
	return false
}

// declsOf splits a file of declarations into one decl each.
func (s *Session) declsOf(f *ast.File, src string, input int) ([]*decl, []string) {
	offs := lineOffsets(src)
	var ds []*decl
	for i, d := range f.Decls {
		at := start(d)
		end := len(src)
		if i+1 < len(f.Decls) {
			end = offs[start(f.Decls[i+1]).Line-1] + start(f.Decls[i+1]).Col - 1
		}
		from := offs[at.Line-1] + at.Col - 1
		if i == 0 {
			from, at.Line, at.Col = 0, 1, 1
		}
		x := &decl{input: input, text: src[from:end], line: at.Line, col: at.Col}
		switch d := d.(type) {
		case *ast.FuncDecl:
			x.key = d.Name
			if d.Receiver != nil {
				x.key = typeName(d.Receiver.Type) + "." + d.Name
			} else if d.Owner != nil {
				x.key = typeName(d.Owner) + "." + d.Name
			}
			if x.key == "main" {
				return nil, []string{fmt.Sprintf("[%d]:%s: fn main cannot be declared in a session: the session is main's body; enter its statements as inputs, or :save the session and add main to the file", input, d.At)}
			}
			if d.Asm != nil {
				// Each input is a unit of its own, and each would define
				// the function again.
				return nil, []string{fmt.Sprintf("[%d]:%s: %s is written in assembly, which a session does not take: write it in a file", input, d.At, d.Name)}
			}
			sig := src[offs[d.At.Line-1]+d.At.Col-1:]
			if d.Body != nil {
				sig = src[offs[d.At.Line-1]+d.At.Col-1 : offs[d.Body.At.Line-1]+d.Body.At.Col-1]
			} else if i+1 < len(f.Decls) {
				sig = src[offs[d.At.Line-1]+d.At.Col-1 : end]
			}
			x.sig = strings.Join(strings.Fields(sig), " ")
		case *ast.ImportDecl:
			x.key = "import " + d.Alias + " " + d.Path
		case *ast.LinkDecl:
			x.key = "link " + d.Lib
		case *ast.StructDecl:
			x.key, x.sig = d.Name, "struct "+d.Name
		case *ast.EnumDecl:
			x.key, x.sig = d.Name, "enum "+d.Name
		case *ast.InterfaceDecl:
			x.key, x.sig = d.Name, "interface "+d.Name
		case *ast.TypeDecl:
			x.key, x.sig = d.Name, "type "+d.Name
		case *ast.UnitDecl:
			x.key, x.sig = d.Name, "unit "+d.Name
		}
		if x.key == showFunc {
			return nil, []string{fmt.Sprintf("[%d]:%s: %s is the session's own; choose another name", input, d.Pos(), showFunc)}
		}
		ds = append(ds, x)
	}
	return ds, nil
}

// addDecls checks the session with the declarations, each replacing an
// earlier one of its name, and keeps them when it checks.
func (s *Session) addDecls(ds []*decl) Reply {
	keep := map[string]bool{}
	for _, d := range ds {
		keep[d.key] = true
	}
	var decls, replaced []*decl
	for _, d := range s.decls {
		if keep[d.key] {
			replaced = append(replaced, d)
		} else {
			decls = append(decls, d)
		}
	}
	decls = append(decls, ds...)
	input := ds[0].input
	for _, d := range replaced {
		if !strings.HasPrefix(d.sig, "fn ") && !strings.HasPrefix(d.key, "import ") {
			if vs := s.liveWith(d.key); len(vs) > 0 {
				return Reply{Errors: []string{fmt.Sprintf("[%d]: %s cannot be redefined while %s holds one: its bytes are laid out for the old %s; choose another name, or :reset", input, d.key, strings.Join(vs, ", "), d.key)}}
			}
		}
	}
	_, errs := s.checkRedefined(decls, s.stmts, input, replaced)
	if errs != nil {
		return Reply{Errors: errs}
	}
	s.decls = decls
	for _, d := range replaced {
		if d.sig != "" && !strings.HasPrefix(d.sig, "fn ") {
			if s.redefined == nil {
				s.redefined = map[string]int{}
			}
			s.redefined[d.key]++
		}
	}
	var r Reply
	for _, d := range ds {
		if d.sig != "" {
			r.Lines = append(r.Lines, d.sig)
		}
	}
	return r
}

// checkRedefined checks, and says of an earlier input that no longer
// checks that the redefinition is what broke it.
func (s *Session) checkRedefined(decls []*decl, stmts []*stmt, input int, replaced []*decl) (*checker.Info, []string) {
	info, errs := s.check(decls, stmts, input)
	if errs == nil || len(replaced) == 0 {
		return info, errs
	}
	for _, e := range errs {
		if !strings.HasPrefix(e, fmt.Sprintf("[%d]", input)) {
			names := make([]string, len(replaced))
			for i, d := range replaced {
				names[i] = strings.TrimPrefix(d.key, "import ")
			}
			return nil, []string{fmt.Sprintf("[%d]: %s cannot be redefined so, since an earlier input no longer checks with it: %s; keep what the earlier inputs use, choose another name, or :reset", input, strings.Join(names, ", "), e)}
		}
	}
	return info, errs
}

// addStmt checks the session with the statements and keeps them.
func (s *Session) addStmt(st *stmt) Reply {
	stmts := append(s.stmts[:len(s.stmts):len(s.stmts)], st)
	info, errs := s.check(s.decls, stmts, st.input)
	if errs != nil && st.show {
		// An expression with no value, a call of print, is a statement.
		st.show = false
		if info2, errs2 := s.check(s.decls, stmts, st.input); errs2 == nil {
			info, errs = info2, nil
		} else {
			st.show = true
		}
	}
	if errs != nil {
		return Reply{Errors: errs}
	}
	if s.run != nil {
		if lines, ok := s.fast(st, info); ok {
			s.stmts = append(s.stmts, st)
			return Reply{Lines: lines}
		}
		lines, data, errs, kept := s.runInput(st, info)
		if kept {
			s.stmts = append(s.stmts, st)
		}
		return Reply{Lines: lines, Data: data, Errors: errs}
	}
	s.stmts = stmts
	var r Reply
	if st.show {
		if t := shownType(info, st.input, s); t != nil {
			r.Lines = append(r.Lines, t.String())
		}
		return r
	}
	r.Lines = letTypes(info, st.input, s)
	return r
}

// loc is where a line of the assembled file came from: an input and its
// line and column offset, or nothing for the lines the session writes.
type loc struct {
	input int
	line  int
	col   int // added to the columns of the input's first line
}

// file is an assembled session: its text and where each line came from.
type file struct {
	b    strings.Builder
	locs []loc
}

func (f *file) synth(line string) {
	f.b.WriteString(line + "\n")
	f.locs = append(f.locs, loc{})
}

func (f *file) text(input, line, col int, text string) {
	text = strings.TrimRight(text, "\n")
	for i, l := range strings.Split(text, "\n") {
		f.b.WriteString(l + "\n")
		c := 0
		if i == 0 {
			c = col - 1
		}
		f.locs = append(f.locs, loc{input: input, line: line + i, col: c})
	}
}

// assemble writes the session as a program. A shown expression is the
// call of showFunc that borrows it, or, when save, a comment, since a
// program does not show values.
func assemble(decls []*decl, stmts []*stmt, save bool) *file {
	f := &file{}
	for _, d := range decls {
		f.text(d.input, d.line, d.col, d.text)
	}
	if !save {
		f.synth("fn " + showFunc + "[T](" + shownParam + ": T) {}")
	}
	f.synth("fn main() -> Result[(), Error] {")
	depth := 0
	declared := map[string]bool{}
	for _, st := range stmts {
		for _, n := range st.names {
			if declared[n] {
				f.synth("{")
				depth++
				declared = map[string]bool{}
				break
			}
		}
		for _, n := range st.names {
			declared[n] = true
		}
		switch {
		case st.show && save:
			for _, l := range strings.Split(strings.TrimRight(st.text, "\n"), "\n") {
				f.synth("// " + l)
			}
		case st.show:
			f.synth(showFunc + "(")
			f.text(st.input, 1, 1, st.text)
			f.synth(")")
		default:
			f.text(st.input, 1, 1, st.text)
		}
	}
	for ; depth > 0; depth-- {
		f.synth("}")
	}
	f.synth("return Ok")
	f.synth("}")
	return f
}

// check checks the session made of decls and stmts, and returns the
// errors as positions in the inputs. An error on a line the session
// wrote is given to input.
func (s *Session) check(decls []*decl, stmts []*stmt, input int) (*checker.Info, []string) {
	f := assemble(decls, stmts, false)
	info, cerrs := checker.Check(s.cfgFor(f), s.path, []byte(f.b.String()))
	s.lastLocs = f.locs
	if len(cerrs) == 0 {
		return info, nil
	}
	values := map[string]int{}
	for _, st := range stmts {
		for _, n := range st.names {
			values[n] = st.input
		}
	}
	var errs []string
	seen := map[string]bool{}
	for _, e := range cerrs {
		msg := e.Msg
		if e.File != s.path {
			errs = append(errs, e.Error())
			continue
		}
		l := loc{input: input}
		if i := e.Pos.Line - 1; i >= 0 && i < len(f.locs) && f.locs[i].input != 0 {
			l = f.locs[i]
		}
		if name, ok := strings.CutPrefix(msg, "undefined: "); ok {
			if in, ok := values[name]; ok && l.input != 0 && isDecl(decls, l.input) {
				msg = fmt.Sprintf("%s is a value of the session (input %d), which a function cannot see; take it as a parameter", name, in)
			} else if in := s.goneInput(name); !ok && in != 0 {
				msg = fmt.Sprintf("%s is gone: it was a value of input %d, lost when the session restarted; compute it again, or :replay", name, in)
			}
		}
		msg = inputRefs(msg, f.locs)
		var text string
		if at, ok := laterRead(msg, l, input, e.Pos.Col+l.col); ok {
			// A closure of an earlier input, read by this one: the error
			// is this input's, where it reads (#2253).
			text = at
		} else if l.line == 0 {
			text = fmt.Sprintf("[%d]: %s", l.input, msg)
		} else {
			text = fmt.Sprintf("[%d]:%d:%d: %s", l.input, l.line, e.Pos.Col+l.col, msg)
		}
		if !seen[text] {
			seen[text] = true
			errs = append(errs, text)
		}
	}
	// The call that shows a value adds its own complaint about one that
	// has an error already.
	if len(errs) > 1 {
		kept := errs[:0]
		for _, e := range errs {
			if !strings.Contains(e, showFunc) {
				kept = append(kept, e)
			}
		}
		errs = kept
	}
	return nil, errs
}

// goneInput is the input whose let declared name, among those a
// restart dropped, or 0.
func (s *Session) goneInput(name string) int {
	for i := len(s.gone) - 1; i >= 0; i-- {
		if s.gone[i].declares(name) {
			return s.gone[i].input
		}
	}
	return 0
}

func isDecl(decls []*decl, input int) bool {
	for _, d := range decls {
		if d.input == input {
			return true
		}
	}
	return false
}

// Source is the session as a program: what :save writes and :list
// prints, formatted as deox fmt would.
func (s *Session) Source() (string, error) {
	f := assemble(s.decls, s.stmts, true)
	out, err := format.Source(s.path, renameHidden(s.cfg, s.path, []byte(f.b.String())))
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// renameHidden gives each input's let that hides an earlier input's a
// name of its own, x2, with its uses: in the session a later let hides
// an earlier one, and in a program a local may not hide another of its
// function (#1479). The checker's fix renames it.
func renameHidden(cfg checker.Config, path string, src []byte) []byte {
	cfg.Session = false
	for range 64 {
		_, errs := checker.Check(cfg, path, src)
		var edits []token.Edit
		for _, e := range errs {
			if e.Fix != nil && strings.HasPrefix(e.Fix.Title, "Rename it ") && strings.Contains(e.Msg, " of the same function") {
				edits = e.Fix.Edits
				break
			}
		}
		if edits == nil {
			return src
		}
		sort.Slice(edits, func(i, j int) bool { return edits[i].Off > edits[j].Off })
		for _, ed := range edits {
			src = append(src[:ed.Off:ed.Off], append([]byte(ed.New), src[ed.End:]...)...)
		}
	}
	return src
}

// mainBody is the body of the session's main in info.
func mainBody(info *checker.Info) *ast.Block {
	for fd := range info.Funcs {
		if fd.Name == "main" && fd.Receiver == nil && fd.Owner == nil && fd.Body != nil {
			if fn := info.Funcs[fd]; fn != nil && fn.Pkg != nil && fn.Pkg.IsMain {
				return fd.Body
			}
		}
	}
	return nil
}

// shownType is the type of the value input shows.
func shownType(info *checker.Info, input int, s *Session) types.Type {
	var t types.Type
	walkInput(info, s, input, func(x ast.Stmt) {
		es, ok := x.(*ast.ExprStmt)
		if !ok {
			return
		}
		if call, ok := es.X.(*ast.CallExpr); ok && len(call.Args) == 1 {
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == showFunc {
				t = info.Types[call.Args[0].Value]
			}
		}
	})
	return t
}

// letTypes is a line `name: type` for each name input's lets declare.
func letTypes(info *checker.Info, input int, s *Session) []string {
	var lines []string
	walkInput(info, s, input, func(x ast.Stmt) {
		l, ok := x.(*ast.LetStmt)
		if !ok {
			return
		}
		for _, p := range bindPats(l.Pattern) {
			if v := info.Defs[p]; v != nil && p.Name != "_" {
				lines = append(lines, p.Name+": "+v.Type.String())
			}
		}
	})
	return lines
}

// walkInput visits the top-level statements of main that input wrote,
// in the file the last check saw, where each statement's line says
// which input it is.
func walkInput(info *checker.Info, s *Session, input int, visit func(ast.Stmt)) {
	body := mainBody(info)
	if body == nil {
		return
	}
	var walk func(b *ast.Block)
	walk = func(b *ast.Block) {
		for _, x := range b.Stmts {
			if blk, ok := x.(*ast.Block); ok && s.synthetic(blk.At) {
				walk(blk)
				continue
			}
			if stmtInput(x, s, input) {
				visit(x)
			}
		}
	}
	walk(body)
}

// cfgFor is the session's configuration for checking f, told which of
// its lines the session wrote (checker.Config.Synthetic): a read there
// is the REPL's carry or show of a value, not the program's (#2253).
func (s *Session) cfgFor(f *file) checker.Config {
	cfg := s.cfg
	locs := f.locs
	cfg.Synthetic = func(p token.Pos) bool {
		return p.Line >= 1 && p.Line <= len(locs) && locs[p.Line-1].input == 0
	}
	return cfg
}

// inputRefs rewrites the places msg names in the assembled file, line N
// or at L:C, as the inputs they are in, [I]:L; a place on a line the
// session wrote is left as it is.
func inputRefs(msg string, locs []loc) string {
	return lineRef.ReplaceAllStringFunc(msg, func(m string) string {
		sub := lineRef.FindStringSubmatch(m)
		n, _ := strconv.Atoi(sub[1] + sub[2])
		if n < 1 || n > len(locs) || locs[n-1].input == 0 {
			return m
		}
		at := locs[n-1]
		if sub[1] != "" {
			return fmt.Sprintf("[%d]:%d", at.input, at.line)
		}
		col, _ := strconv.Atoi(sub[3])
		return fmt.Sprintf("at [%d]:%d:%d", at.input, at.line, col+at.col)
	})
}

// readAt is where a closure's copy refusal names its read once
// inputRefs has written it as an input's place (closurecopy.go).
var readAt = regexp.MustCompile(`read at \[([0-9]+)\]:([0-9]+) `)

// laterRead is the refusal msg, of a stored closure at l, col its
// column, as input's own error when the read it names is in input and
// the closure in an earlier one: placed at the read, the closure named
// by its place.
func laterRead(msg string, l loc, input, col int) (string, bool) {
	sub := readAt.FindStringSubmatch(msg)
	if sub == nil || l.input == 0 || l.input == input || !strings.Contains(msg, "inside this closure") {
		return "", false
	}
	if in, _ := strconv.Atoi(sub[1]); in != input {
		return "", false
	}
	msg = strings.Replace(msg, "inside this closure", fmt.Sprintf("inside the closure at [%d]:%d:%d", l.input, l.line, col), 1)
	msg = strings.Replace(msg, sub[0], "read here ", 1)
	return fmt.Sprintf("[%s]:%s: %s", sub[1], sub[2], msg), true
}

// synthetic reports whether the session wrote the line of p.
func (s *Session) synthetic(p token.Pos) bool {
	return p.Line-1 < len(s.lastLocs) && s.lastLocs[p.Line-1].input == 0
}

func stmtInput(x ast.Stmt, s *Session, input int) bool {
	l := x.Pos().Line - 1
	if l < 0 || l >= len(s.lastLocs) {
		return false
	}
	if s.lastLocs[l].input == input {
		return true
	}
	// The call of showFunc is on a line of its own, before the input.
	return s.lastLocs[l].input == 0 && l+1 < len(s.lastLocs) && s.lastLocs[l+1].input == input
}

// bound is the names a pattern binds.
func bound(p ast.Pattern) []string {
	var names []string
	for _, b := range bindPats(p) {
		if b.Name != "_" {
			names = append(names, b.Name)
		}
	}
	return names
}

func bindPats(p ast.Pattern) []*ast.BindPat {
	switch p := p.(type) {
	case *ast.BindPat:
		return []*ast.BindPat{p}
	case *ast.TuplePat:
		var bs []*ast.BindPat
		for _, e := range p.Elems {
			bs = append(bs, bindPats(e)...)
		}
		return bs
	case *ast.StructPat:
		var bs []*ast.BindPat
		for _, f := range p.Fields {
			bs = append(bs, bindPats(f.Pat)...)
		}
		return bs
	case *ast.VariantPat:
		var bs []*ast.BindPat
		for _, a := range p.Args {
			bs = append(bs, bindPats(a)...)
		}
		return bs
	case *ast.AtPat:
		return append([]*ast.BindPat{p.Bind}, bindPats(p.Pat)...)
	}
	return nil
}

func typeName(t ast.Type) string {
	switch t := t.(type) {
	case *ast.NamedType:
		return strings.Join(t.Path, ".")
	case *ast.RefType:
		return typeName(t.Elem)
	}
	return "?"
}

// start is where a declaration's text starts: at its first attribute.
func start(d ast.Decl) (p token.Pos) {
	p = d.Pos()
	var attrs []*ast.Attr
	switch d := d.(type) {
	case *ast.FuncDecl:
		attrs = d.Attrs
	case *ast.StructDecl:
		attrs = d.Attrs
	case *ast.EnumDecl:
		attrs = d.Attrs
	case *ast.InterfaceDecl:
		attrs = d.Attrs
	case *ast.TypeDecl:
		attrs = d.Attrs
	}
	for _, a := range attrs {
		if a.At.Offset < p.Offset {
			p = a.At
		}
	}
	return p
}

func lineOffsets(src string) []int {
	offs := []int{0}
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			offs = append(offs, i+1)
		}
	}
	return offs
}
