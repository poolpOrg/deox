// Package doc builds a model of a package's exported API from its source
// and renders it as plain text (`deox doc PATH`) or as a static HTML
// site (`deox doc -html`). It reads the parser's tree and the comments
// beside it; nothing is type-checked, so a package documents even when
// its imports are not at hand. Only what each function uses of the
// world outside the program (docs/capabilities.md) needs a check, and
// is left out when the package does not check.
//
// A doc comment is a run of `///` lines directly above a declaration, a
// struct field, an enum variant or an interface method, above its
// attributes when it has any. The package overview is the `//` comment
// that opens a file (SYNTAX.md §2).
package doc

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/format"
	"github.com/poolpOrg/deox/internal/lexer"
	"github.com/poolpOrg/deox/internal/parser"
	platform "github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/types"
)

// maxSource bounds one source file: far above any real one, and enough
// to refuse a path that is not source at all.
const maxSource = 16 << 20

// Options select what Build keeps.
type Options struct {
	// All keeps unexported declarations and fields too.
	All bool
	// ImportPath names the package; empty derives it from the module
	// manifest above the directory, else from the directory's name.
	ImportPath string
	// Target is the platform whose files are documented (SPEC §8.5):
	// the files its name suffixes select, less those a @build
	// condition leaves out. The zero value is the host.
	Target platform.Target
	// StdRoot, when set, has the package checked against the standard
	// library there, for the capabilities each function uses (Func.Uses).
	// A package that does not check is documented without them.
	StdRoot string
}

// Package is the documented API of one package.
type Package struct {
	Name       string // the last element of ImportPath
	ImportPath string
	Dir        string   // the directory, or the file of a one-file package
	Doc        string   // the overview
	Units      []*Value // unit declarations, unit m and unit N = kg * m / s**2
	Consts     []*Value
	Vars       []*Value
	Funcs      []*Func
	Types      []*Type
	// Problems lists declarations that could not be printed in full;
	// empty for any source the parser accepts today.
	Problems []string
}

// Piece is a fragment of a printed declaration. One with a Name is a
// reference to the type Name of the package imported as Pkg, or of this
// package or the prelude when Pkg is empty; the HTML output links it.
type Piece struct {
	Text string
	Pkg  string
	Name string
}

// Decl is a declaration printed as source.
type Decl []Piece

// String returns the declaration as plain text.
func (d Decl) String() string {
	var sb strings.Builder
	for _, p := range d {
		sb.WriteString(p.Text)
	}
	return sb.String()
}

// Value is a package-level `let` (a constant) or `mut`.
type Value struct {
	Name     string
	Exported bool
	Decl     Decl
	Doc      string
}

// Func is a function, or a method when Recv names its receiver type.
type Func struct {
	Name     string
	Recv     string
	OnType   bool // declared on the type, fn T.name(...), and not a method
	Exported bool
	Decl     Decl
	Doc      string
	// Uses are the capabilities the function's code reaches, as deox.mod
	// writes them (fs net); empty for none, or when the package was not
	// checked.
	Uses string
	// Keeps names the parameters, the receiver among them, that the
	// function keeps with no mode written: read from its body, or from
	// an interface its type claims (SPEC §2.9). The caller's value moves
	// into the call. Empty when the package was not checked.
	Keeps []string
	// Asks are the marker bounds the body of a function that is not
	// pub asks of its type parameters, "T: copyable + equatable" for
	// each: read from the body, since such a function writes none
	// (SPEC §3.1). Empty when the package was not checked.
	Asks []string
	// AsksFrom says where Asks were read: "the body", or "the
	// declaration" when a parameter's or the result's type asks one.
	AsksFrom string
	// Lies names the parameter, the receiver among them, whose part the
	// function's value result is, by its body with nothing written
	// (#608 step 11): a caller reads it where it lies, with no copy
	// unless it keeps it. The signature says -> T either way; this is
	// the cost the word used to tell. Empty when the result is written
	// -> borrow T, is not such a part, or the package was not checked.
	Lies string
	// Lent says the result is a resource or a type parameter's, lent
	// from Lies (#608 step 11, part 5): a caller uses it while that
	// parameter stays as it is, and does not keep it.
	Lent bool
}

// Type is a struct, an enum, an interface or a named type, with the
// methods declared on it.
type Type struct {
	Name     string
	Kind     string // "struct", "enum", "interface", "type"; "" when the package only adds methods to a type declared elsewhere
	Exported bool
	Summary  Decl // one line, members elided
	Decl     Decl // in full: fields, variants or methods, each under its doc comment
	Doc      string
	Methods  []*Func
	// Asks are the marker bounds the fields of a generic type that is
	// not pub ask of its parameters, inferred, as "K: hashable +
	// equatable": the declaration is printed as written (SPEC §3.1).
	Asks []string
	// Members are the fields, variants or interface methods Decl shows,
	// in source order.
	Members []*Member
}

// Member is a struct field, an enum variant or an interface method.
type Member struct {
	Name string
	Kind string // "field", "variant", "method"
	Doc  string
}

// freestandingDocs is the platform a package with no files for the host
// is documented for: a freestanding one, whose std packages it is.
var freestandingDocs = platform.Target{OS: "none", Arch: "riscv32"}

// noPackage says why a directory has no file deox doc documents: it
// holds no .dx file, only tests, or none built for the target.
func noPackage(path string, entries []os.DirEntry) error {
	var dx, tests []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".dx") {
			continue
		}
		dx = append(dx, e.Name())
		if strings.HasSuffix(e.Name(), "_test.dx") {
			tests = append(tests, e.Name())
		}
	}
	switch {
	case len(dx) == 0:
		return fmt.Errorf("doc: no package at %s: it holds no .dx file", path)
	case len(tests) == len(dx):
		return fmt.Errorf("doc: no package at %s: it holds only test files (%d, %s), which deox doc does not document", path, len(tests), strings.Join(tests, ", "))
	}
	return fmt.Errorf("doc: no package at %s: none of its .dx files is built for the target", path)
}

// Build documents the package at path: a directory, read as the compiler
// reads it (the files selected for this platform, without its tests), or
// a single file, a package of its own.
func Build(path string, opts Options) (*Package, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("doc: %w", err)
	}
	var names []string
	dir := path
	base := filepath.Base(path)
	if st.IsDir() {
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil, fmt.Errorf("doc: %w", err)
		}
		if abs, err := filepath.Abs(path); err == nil {
			base = filepath.Base(abs)
		}
		selected := func() {
			names = nil
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".dx") && checker.FileSelectedFor(opts.Target, e.Name()) {
					names = append(names, e.Name())
				}
			}
		}
		selected()
		if len(names) == 0 && opts.Target == (platform.Target{}) {
			// A package for freestanding targets alone, which the host
			// has no files of (std/runtime/switch): documented as one
			// of them builds it.
			opts.Target = freestandingDocs
			selected()
		}
		if len(names) == 0 {
			return nil, noPackage(path, entries)
		}
		// The file named after the package leads, so its overview and its
		// declarations come first, or, where there is none, one named
		// after it with a platform's suffix (switch_none.dx); the rest
		// follow in name order.
		named := slices.Contains(names, base+".dx")
		lead := func(n string) int {
			switch {
			case n == base+".dx":
				return 0
			case !named && strings.HasPrefix(n, base+"_"):
				return 1
			}
			return 2
		}
		sort.SliceStable(names, func(i, j int) bool { return lead(names[i]) < lead(names[j]) })
	} else {
		if !strings.HasSuffix(path, ".dx") {
			return nil, fmt.Errorf("doc: %s is not a .dx file or a package directory", path)
		}
		dir = filepath.Dir(path)
		names = []string{filepath.Base(path)}
		base = strings.TrimSuffix(base, ".dx")
	}

	pkg := &Package{ImportPath: opts.ImportPath, Dir: path}
	if pkg.ImportPath == "" {
		pkg.ImportPath = importPath(dir, st.IsDir(), base)
	}
	pkg.Name = pkg.ImportPath[strings.LastIndexByte(pkg.ImportPath, '/')+1:]

	var files []*source
	for _, name := range names {
		src, err := readSource(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		if st.IsDir() && !buildSelected(opts.Target, src.file) {
			continue
		}
		files = append(files, src)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("doc: no package at %s for %s: a @build condition leaves every file out", path, opts.Target.Resolve())
	}
	b := &builder{pkg: pkg, opts: opts, types: map[string]*Type{}, declared: map[string]bool{}}
	for _, src := range files {
		for _, d := range src.file.Decls {
			switch d := d.(type) {
			case *ast.StructDecl:
				b.declared[d.Name] = true
			case *ast.EnumDecl:
				b.declared[d.Name] = true
			case *ast.InterfaceDecl:
				b.declared[d.Name] = true
			case *ast.TypeDecl:
				b.declared[d.Name] = true
			}
		}
	}
	var overview []string
	for _, src := range files {
		if o := src.overview(); o != "" {
			overview = append(overview, o)
		}
		b.file(src)
	}
	pkg.Doc = strings.Join(overview, "\n\n")
	b.attachMethods()
	if opts.StdRoot != "" && st.IsDir() {
		b.uses(path)
	}
	return pkg, nil
}

// uses checks the package in dir and sets what each function uses and
// what it keeps.
func (b *builder) uses(dir string) {
	info, errs := checker.CheckDir(checker.Config{StdRoot: b.opts.StdRoot, Target: b.opts.Target}, dir)
	if len(errs) > 0 || info.Caps == nil {
		return
	}
	abs := func(d string) string {
		if a, err := filepath.Abs(d); err == nil {
			d = a
		}
		if r, err := filepath.EvalSymlinks(d); err == nil {
			d = r
		}
		return d
	}
	want := abs(dir)
	sets := map[string]checker.Cap{}
	keeps := map[string][]string{}
	asks := map[string][]string{}
	asksFrom := map[string]string{}
	lies := map[string]string{}
	lent := map[string]bool{}
	unwritten := map[string]bool{}
	for fn, fc := range info.Caps.Funcs {
		if fn.Pkg == nil || fn.Decl == nil || abs(fn.Pkg.Dir) != want {
			continue
		}
		key := fn.Name()
		if fn.Recv != nil {
			key = fn.Recv.Obj.Name() + "." + key
		} else if fn.Decl.Owner != nil && len(fn.Decl.Owner.Path) > 0 {
			key = fn.Decl.Owner.Path[len(fn.Decl.Owner.Path)-1] + "." + key
		}
		sets[key] = fc.Set
		// The same function may be met twice: the prelude, checked as
		// every package's and as the directory documented. Its names
		// are said once.
		var names []string
		for _, k := range info.Keeps(fn) {
			names = append(names, k.Name)
		}
		keeps[key] = names
		asks[key] = info.Asks(fn)
		asksFrom[key] = info.AsksFrom(fn)
		if in, ok := info.Lies[fn]; ok && (fn.LiesInferred || fn.LiesLent) && fn.Sig != nil && in.Param == fn.Sig.From {
			lies[key] = in.Param
			lent[key] = fn.LiesLent
		}
		if lentBuiltin(fn) {
			lies[key], lent[key] = fn.Sig.From, true
			unwritten[key] = true
		}
	}
	set := func(f *Func) {
		key := f.Name
		if f.Recv != "" {
			key = f.Recv + "." + key
		}
		if c := sets[key]; c != 0 {
			f.Uses = c.String()
		}
		f.Keeps = keeps[key]
		f.Asks = asks[key]
		f.AsksFrom = asksFrom[key]
		f.Lies = lies[key]
		f.Lent = lent[key]
		if unwritten[key] {
			f.Decl = unwriteBorrow(f.Decl)
		}
	}
	typeAsks := map[string][]string{}
	for tn := range info.TypeAsked {
		if tn.Pkg != nil && abs(tn.Pkg.Dir) == want {
			typeAsks[tn.Name()] = info.TypeAsks(tn)
		}
	}
	for _, f := range b.pkg.Funcs {
		set(f)
	}
	for _, t := range b.pkg.Types {
		t.Asks = typeAsks[t.Name]
		for _, m := range t.Methods {
			set(m)
		}
	}
}

// lentBuiltin says whether fn is a builtin whose written -> borrow T
// is a lent result: one with no body, which the word is the only way
// to say, read by a caller as part 5 reads one with a body (#608 step
// 11). deox doc prints it as the others are, -> T with the note, so
// that a reader copies the spelling that is written: the prelude's
// List.get and Map.get. What an arena made is a borrow by its type,
// arena.make's, and stays printed as written.
func lentBuiltin(fn *types.Func) bool {
	if fn == nil || fn.Decl == nil || fn.Sig == nil || !fn.Sig.ResultBorrow || fn.Sig.ResultMut || fn.Sig.From == "" {
		return false
	}
	if _, ok := fn.Decl.Result.(*ast.BorrowType); !ok {
		return false
	}
	if fn.Pkg != nil && fn.Pkg.Path == "arena" {
		return false
	}
	for _, a := range fn.Decl.Attrs {
		if a.Name == "builtin" {
			return true
		}
	}
	return false
}

// unwriteBorrow is d with its result's written "-> borrow " printed
// "-> ".
func unwriteBorrow(d Decl) Decl {
	out := make(Decl, len(d))
	copy(out, d)
	// The result's, the last: a parameter of a fn type before it may
	// write one of its own.
	for i := len(out) - 1; i >= 0; i-- {
		if at := strings.LastIndex(out[i].Text, "-> borrow "); at >= 0 {
			out[i].Text = out[i].Text[:at] + "-> " + out[i].Text[at+len("-> borrow "):]
			break
		}
	}
	return out
}

// buildSelected reports whether a file's @build conditions hold for t.
// A condition that does not evaluate keeps its file, as in a build,
// where it is an error said once.
func buildSelected(t platform.Target, f *ast.File) bool {
	for _, a := range f.Attrs {
		if a.Name != "build" || len(a.Args) != 1 {
			continue
		}
		if ok, err := checker.EvalBuild(t, nil, a.Args[0]); err == nil && !ok {
			return false
		}
	}
	return true
}

// importPath names the package in dir: the module prefix and the path
// below the module root when a manifest is found, else the base name.
func importPath(dir string, isDir bool, base string) string {
	m, err := checker.FindModule(dir)
	if err != nil || m == nil || m.Prefix == "" || !isDir {
		return base
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return base
	}
	rel, err := filepath.Rel(m.Root, abs)
	if err != nil || strings.HasPrefix(rel, "..") {
		return base
	}
	if rel == "." {
		return m.Prefix
	}
	return m.Prefix + "/" + filepath.ToSlash(rel)
}

// source is one parsed file with its comments indexed by line.
type source struct {
	file *ast.File
	// doc and plain hold the text of the `///` and `//` comments that
	// stand alone on their line, without the slashes.
	doc     map[int]string
	plain   map[int]string
	imports map[string]string // local name -> import path
	script  bool              // the first line is #!
}

func readSource(path string) (*source, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("doc: %w", err)
	}
	defer f.Close()
	src, err := io.ReadAll(io.LimitReader(f, maxSource+1))
	if err != nil {
		return nil, fmt.Errorf("doc: reading %s: %w", path, err)
	}
	if len(src) > maxSource {
		return nil, fmt.Errorf("doc: %s is larger than %d bytes; not reading it as source", path, maxSource)
	}
	return parseSource(path, src)
}

func parseSource(path string, src []byte) (*source, error) {
	file, comments, err := parser.ParseFileComments(path, src)
	if err != nil {
		// A file that does not parse has no trustworthy tree: say why
		// instead of documenting half of it.
		return nil, fmt.Errorf("doc: %s does not parse: %w", path, err)
	}
	s := &source{file: file, doc: map[int]string{}, plain: map[int]string{}, imports: map[string]string{}}
	for _, c := range comments {
		if c.Block || !aloneOnLine(src, c) {
			continue
		}
		switch {
		case strings.HasPrefix(c.Text, "#!"):
			// The line that makes the file a script: the overview
			// starts under it.
			s.script = true
		case strings.HasPrefix(c.Text, "////"):
			// A rule of slashes is decoration, not documentation.
		case strings.HasPrefix(c.Text, "///"):
			s.doc[c.Pos.Line] = strings.TrimPrefix(strings.TrimPrefix(c.Text, "///"), " ")
		default:
			s.plain[c.Pos.Line] = strings.TrimPrefix(strings.TrimPrefix(c.Text, "//"), " ")
		}
	}
	for _, d := range file.Decls {
		if imp, ok := d.(*ast.ImportDecl); ok {
			name := imp.Alias
			if name == "" {
				name = imp.Path[strings.LastIndexByte(imp.Path, '/')+1:]
			}
			s.imports[name] = imp.Path
		}
	}
	return s, nil
}

// aloneOnLine reports whether only blanks precede the comment on its line.
func aloneOnLine(src []byte, c lexer.Comment) bool {
	for i := c.Pos.Offset - 1; i >= 0 && i < len(src) && src[i] != '\n'; i-- {
		if src[i] != ' ' && src[i] != '\t' && src[i] != '\r' {
			return false
		}
	}
	return true
}

// docAbove returns the doc comment that ends on the line above line.
func (s *source) docAbove(line int) string {
	first := line
	for {
		if _, ok := s.doc[first-1]; !ok {
			break
		}
		first--
	}
	lines := make([]string, 0, line-first)
	for l := first; l < line; l++ {
		lines = append(lines, s.doc[l])
	}
	return strings.Join(lines, "\n")
}

// overview returns the `//` comment that opens the file: the lines from
// the first one down to the first line that is not such a comment.
func (s *source) overview() string {
	var lines []string
	first := 1
	if s.script {
		first = 2
	}
	for l := first; ; l++ {
		text, ok := s.plain[l]
		if !ok {
			break
		}
		lines = append(lines, text)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// firstLine is where a declaration starts: its first attribute when it
// has attributes, which is where its doc comment ends.
func firstLine(at int, attrs []*ast.Attr) int {
	for _, a := range attrs {
		if a.At.Line < at {
			at = a.At.Line
		}
	}
	return at
}

type builder struct {
	pkg      *Package
	opts     Options
	types    map[string]*Type
	declared map[string]bool // every type name of the package, exported or not
	methods  []*Func
}

func (b *builder) problem(format string, args ...any) {
	b.pkg.Problems = append(b.pkg.Problems, fmt.Sprintf(format, args...))
}

func (b *builder) printer(s *source, where string, tparams ...[]*ast.TypeParam) *printer {
	p := &printer{imports: s.imports, tparams: map[string]bool{}, where: where, problem: b.problem}
	for _, tps := range tparams {
		for _, tp := range tps {
			p.tparams[tp.Name] = true
		}
	}
	return p
}

func (b *builder) file(s *source) {
	for _, d := range s.file.Decls {
		switch d := d.(type) {
		case *ast.ValueDecl:
			if !d.Pub && !b.opts.All {
				continue
			}
			p := b.printer(s, d.Name)
			p.attrs(d.Attrs)
			p.value(d)
			v := &Value{Name: d.Name, Exported: d.Pub, Decl: p.out, Doc: s.docAbove(firstLine(d.At.Line, d.Attrs))}
			if d.Mutable {
				b.pkg.Vars = append(b.pkg.Vars, v)
			} else {
				b.pkg.Consts = append(b.pkg.Consts, v)
			}
		case *ast.FuncDecl:
			if !d.Pub && !b.opts.All {
				continue
			}
			f := &Func{Name: d.Name, Exported: d.Pub, Doc: s.docAbove(firstLine(d.At.Line, d.Attrs))}
			p := b.printer(s, d.Name, d.TypeParams)
			if d.Receiver != nil && d.Receiver.Type != nil {
				f.Recv = receiverName(d.Receiver.Type)
				// The receiver's type arguments are the type's parameters
				// under the names this method gives them.
				if nt, ok := d.Receiver.Type.(*ast.NamedType); ok {
					for _, a := range nt.Args {
						if at, ok := a.(*ast.NamedType); ok && len(at.Path) == 1 && len(at.Args) == 0 && !b.declared[at.Path[0]] {
							p.tparams[at.Path[0]] = true
						}
					}
				}
				p.where = f.Recv + "." + d.Name
			}
			if d.Owner != nil {
				// A function declared on a type is listed with the type,
				// among its methods; the names it gives the type's
				// parameters are parameters here too.
				f.Recv, f.OnType = receiverName(d.Owner), true
				for _, a := range d.Owner.Args {
					if at, ok := a.(*ast.NamedType); ok && len(at.Path) == 1 && !b.declared[at.Path[0]] {
						p.tparams[at.Path[0]] = true
					}
				}
				p.where = f.Recv + "." + d.Name
			}
			p.attrs(d.Attrs)
			p.funcSig(d, false)
			f.Decl = p.out
			if f.Recv != "" {
				b.methods = append(b.methods, f)
			} else {
				b.pkg.Funcs = append(b.pkg.Funcs, f)
			}
		case *ast.StructDecl:
			if d.Pub || b.opts.All {
				b.structType(s, d)
			}
		case *ast.EnumDecl:
			if d.Pub || b.opts.All {
				b.enumType(s, d)
			}
		case *ast.InterfaceDecl:
			if d.Pub || b.opts.All {
				b.interfaceType(s, d)
			}
		case *ast.TypeDecl:
			if !d.Pub && !b.opts.All {
				continue
			}
			p := b.printer(s, d.Name, d.TypeParams)
			p.text(pub(d.Pub) + "type " + d.Name)
			p.typeParams(d.TypeParams)
			p.text(" = ")
			p.typ(d.Type)
			summary := p.out
			full := b.printer(s, d.Name)
			full.attrs(d.Attrs)
			b.addType(&Type{Name: d.Name, Kind: "type", Exported: d.Pub, Summary: summary,
				Decl: append(full.out, summary...), Doc: s.docAbove(firstLine(d.At.Line, d.Attrs))})
		case *ast.UnitDecl:
			if !d.Pub && !b.opts.All {
				continue
			}
			text := pub(d.Pub) + "unit " + d.Name
			if d.Expr != nil {
				text += " = " + format.UnitExpr(d.Expr)
			}
			b.pkg.Units = append(b.pkg.Units, &Value{Name: d.Name, Exported: d.Pub, Decl: Decl{{Text: text}}, Doc: s.docAbove(d.At.Line)})
		case *ast.ImportDecl, *ast.LinkDecl:
		default:
			b.problem("%s: a declaration of a kind this generator does not know (%T)", s.file.Name, d)
		}
	}
}

func (b *builder) addType(t *Type) {
	b.types[t.Name] = t
	b.pkg.Types = append(b.pkg.Types, t)
}

func (b *builder) structType(s *source, d *ast.StructDecl) {
	p := b.printer(s, d.Name, d.TypeParams)
	p.text(pub(d.Pub) + "struct " + d.Name)
	p.typeParams(d.TypeParams)
	if len(d.Implements) > 0 {
		p.text(" : ")
		p.typeList(d.Implements, ", ")
	}
	head := p.out
	p = b.printer(s, d.Name, d.TypeParams)
	p.attrs(d.Attrs)
	p.out = append(p.out, head...)
	hidden := 0
	shown := 0
	var members []*Member
	for _, f := range d.Fields {
		if !f.Pub && !b.opts.All {
			hidden++
			continue
		}
		if shown == 0 {
			p.text(" {\n")
		}
		shown++
		doc := s.docAbove(f.At.Line)
		if f.Pub {
			members = append(members, &Member{Name: f.Name, Kind: "field", Doc: doc})
		}
		// A field's attributes go before its doc comment, which stands
		// right above the field: what docAbove reads it from.
		if len(f.Attrs) > 0 {
			p.text("    ")
			p.attrs(f.Attrs)
		}
		p.docLines(doc)
		mut := ""
		if f.Mut {
			mut = "mut "
		}
		p.text("    " + pub(f.Pub) + mut + f.Name + ": ")
		p.typ(f.Type)
		p.text("\n")
	}
	switch {
	case hidden > 0 && shown == 0:
		p.text(" {\n    // private fields omitted\n}")
	case hidden > 0:
		p.text("    // private fields omitted\n}")
	case shown > 0:
		p.text("}")
	default:
		p.text(" { }")
	}
	summary := append(Decl{}, head...)
	if len(d.Fields) > 0 {
		summary = append(summary, Piece{Text: " { ... }"})
	} else {
		summary = append(summary, Piece{Text: " { }"})
	}
	tdoc := s.docAbove(firstLine(d.At.Line, d.Attrs))
	if tagged(d) {
		// Tags are for code that walks the fields, json.encode and
		// rows.scan, which sees them in declaration order: the order is
		// then what such code writes or reads, and part of the API.
		note := "Its fields are tagged for code that walks them, such as json.encode, which sees them in the order they are declared: reordering them changes what that code writes."
		if tdoc != "" {
			tdoc += "\n\n"
		}
		tdoc += note
	}
	b.addType(&Type{Name: d.Name, Kind: "struct", Exported: d.Pub, Summary: summary, Decl: p.out,
		Doc: tdoc, Members: members})
}

// tagged reports whether a field of the struct carries a @tag.
func tagged(d *ast.StructDecl) bool {
	for _, f := range d.Fields {
		for _, a := range f.Attrs {
			if a.Name == "tag" {
				return true
			}
		}
	}
	return false
}

func (b *builder) enumType(s *source, d *ast.EnumDecl) {
	p := b.printer(s, d.Name, d.TypeParams)
	p.text(pub(d.Pub) + "enum " + d.Name)
	p.typeParams(d.TypeParams)
	head := p.out
	p = b.printer(s, d.Name, d.TypeParams)
	p.attrs(d.Attrs)
	p.out = append(p.out, head...)
	var members []*Member
	if len(d.Variants) == 0 {
		p.text(" { }")
	} else {
		p.text(" {\n")
		for _, v := range d.Variants {
			doc := s.docAbove(v.At.Line)
			members = append(members, &Member{Name: v.Name, Kind: "variant", Doc: doc})
			p.docLines(doc)
			p.text("    " + v.Name)
			if len(v.Fields) > 0 {
				p.text("(")
				for i, f := range v.Fields {
					if i > 0 {
						p.text(", ")
					}
					if f.Name != "" {
						p.text(f.Name + ": ")
					}
					p.typ(f.Type)
				}
				p.text(")")
			}
			p.text("\n")
		}
		p.text("}")
	}
	summary := append(Decl{}, head...)
	if len(d.Variants) > 0 {
		summary = append(summary, Piece{Text: " { ... }"})
	} else {
		summary = append(summary, Piece{Text: " { }"})
	}
	b.addType(&Type{Name: d.Name, Kind: "enum", Exported: d.Pub, Summary: summary, Decl: p.out,
		Doc: s.docAbove(firstLine(d.At.Line, d.Attrs)), Members: members})
}

func (b *builder) interfaceType(s *source, d *ast.InterfaceDecl) {
	p := b.printer(s, d.Name, d.TypeParams)
	p.text(pub(d.Pub) + "interface " + d.Name)
	p.typeParams(d.TypeParams)
	head := p.out
	p = b.printer(s, d.Name, d.TypeParams)
	// An associated type is a name of the interface's own, not a type
	// to link to.
	for _, a := range d.AssocTypes {
		p.tparams[a.Name] = true
	}
	p.attrs(d.Attrs)
	p.out = append(p.out, head...)
	var members []*Member
	if len(d.AssocTypes)+len(d.Methods) == 0 {
		p.text(" { }")
	} else {
		p.text(" {\n")
		for _, a := range d.AssocTypes {
			p.text("    type " + a.Name)
			if len(a.Bounds) > 0 {
				p.text(": ")
				p.typeList(a.Bounds, " + ")
			}
			p.text("\n")
		}
		for _, m := range d.Methods {
			doc := s.docAbove(m.At.Line)
			members = append(members, &Member{Name: m.Name, Kind: "method", Doc: doc})
			p.docLines(doc)
			p.text("    ")
			saved := p.tparams
			p.tparams = map[string]bool{}
			for k := range saved {
				p.tparams[k] = true
			}
			for _, tp := range m.TypeParams {
				p.tparams[tp.Name] = true
			}
			p.where = d.Name + "." + m.Name
			p.funcSig(m, true)
			p.tparams = saved
			p.text("\n")
		}
		p.text("}")
	}
	summary := append(Decl{}, head...)
	if len(d.AssocTypes)+len(d.Methods) > 0 {
		summary = append(summary, Piece{Text: " { ... }"})
	} else {
		summary = append(summary, Piece{Text: " { }"})
	}
	b.addType(&Type{Name: d.Name, Kind: "interface", Exported: d.Pub, Summary: summary, Decl: p.out,
		Doc: s.docAbove(firstLine(d.At.Line, d.Attrs)), Members: members})
}

// attachMethods files each method under its receiver type. A method of a
// type the package hides is hidden with it; a method of a type declared
// elsewhere (the prelude adds methods to built-in types) gets an entry
// of its own, after the declared types.
func (b *builder) attachMethods() {
	for _, m := range b.methods {
		t := b.types[m.Recv]
		if t == nil {
			if b.declared[m.Recv] {
				continue
			}
			t = &Type{Name: m.Recv, Exported: true}
			b.addType(t)
		}
		t.Methods = append(t.Methods, m)
	}
}

// receiverName is the name a method is filed under: the receiver's type
// without its arguments, looking through a handle.
func receiverName(t ast.Type) string {
	switch t := t.(type) {
	case *ast.NamedType:
		return strings.Join(t.Path, ".")
	case *ast.RefType:
		return receiverName(t.Elem)
	}
	p := &printer{tparams: map[string]bool{}, problem: func(string, ...any) {}}
	p.typ(t)
	return p.out.String()
}

func pub(b bool) string {
	if b {
		return "pub "
	}
	return ""
}

// Item is what Find returns: a *Value, a *Func or a *Type.
type Item any

// Find returns the declarations called name: a constant, a variable, a
// function or a type; `Type.method` for one method; and, when nothing at
// package level has the name, every method called that.
func (p *Package) Find(name string) []Item {
	var items []Item
	if tn, mn, ok := strings.Cut(name, "."); ok {
		for _, t := range p.Types {
			if t.Name != tn {
				continue
			}
			for _, m := range t.Methods {
				if m.Name == mn {
					items = append(items, m)
				}
			}
		}
		return items
	}
	for _, v := range p.Units {
		if v.Name == name {
			items = append(items, v)
		}
	}
	for _, v := range p.Consts {
		if v.Name == name {
			items = append(items, v)
		}
	}
	for _, v := range p.Vars {
		if v.Name == name {
			items = append(items, v)
		}
	}
	for _, f := range p.Funcs {
		if f.Name == name {
			items = append(items, f)
		}
	}
	for _, t := range p.Types {
		if t.Name == name {
			items = append(items, t)
		}
	}
	if len(items) > 0 {
		return items
	}
	for _, t := range p.Types {
		for _, m := range t.Methods {
			if m.Name == name {
				items = append(items, m)
			}
		}
	}
	return items
}

// Undocumented returns the exported functions and methods that have no
// doc comment, methods as `Type.method`.
func (p *Package) Undocumented() []string {
	var names []string
	for _, f := range p.Funcs {
		if f.Exported && f.Doc == "" {
			names = append(names, f.Name)
		}
	}
	for _, t := range p.Types {
		if !t.Exported {
			continue
		}
		for _, m := range t.Methods {
			if m.Exported && m.Doc == "" {
				names = append(names, t.Name+"."+m.Name)
			}
		}
	}
	return names
}

// Missing returns every exported name that has no doc comment: values,
// functions, declared types, methods, public struct fields and interface
// methods, members as `Type.member`. Enum variants are left out, since a
// variant's name often says all there is to say; Variants lists those.
func (p *Package) Missing() []string {
	var names []string
	for _, vs := range [][]*Value{p.Units, p.Consts, p.Vars} {
		for _, v := range vs {
			if v.Exported && v.Doc == "" {
				names = append(names, v.Name)
			}
		}
	}
	for _, t := range p.Types {
		if !t.Exported {
			continue
		}
		if t.Kind != "" && t.Doc == "" {
			names = append(names, t.Name)
		}
		for _, m := range t.Members {
			if m.Kind != "variant" && m.Doc == "" {
				names = append(names, t.Name+"."+m.Name)
			}
		}
	}
	return append(names, p.Undocumented()...)
}

// Variants returns the variants of exported enums that have no doc
// comment, as `Enum.Variant`.
func (p *Package) Variants() []string {
	var names []string
	for _, t := range p.Types {
		if !t.Exported {
			continue
		}
		for _, m := range t.Members {
			if m.Kind == "variant" && m.Doc == "" {
				names = append(names, t.Name+"."+m.Name)
			}
		}
	}
	return names
}

// Synopsis is the first sentence of the overview, on one line.
func (p *Package) Synopsis() string {
	para, _, _ := strings.Cut(p.Doc, "\n\n")
	para = strings.Join(strings.Fields(para), " ")
	for i := 0; i < len(para); i++ {
		if para[i] == '.' && (i+1 == len(para) || para[i+1] == ' ') {
			return para[:i+1]
		}
	}
	return para
}
