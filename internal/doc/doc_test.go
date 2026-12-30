package doc

import (
	"bytes"
	"encoding/xml"
	"errors"
	"flag"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/parser"
	platform "github.com/poolpOrg/deox/internal/target"
)

var update = flag.Bool("update", false, "rewrite the golden files under testdata/golden")

const stdDir = "../../std"

func mustBuild(t *testing.T, path string, opts Options) *Package {
	t.Helper()
	p, err := Build(path, opts)
	if err != nil {
		t.Fatalf("Build(%s): %v", path, err)
	}
	if len(p.Problems) > 0 {
		t.Fatalf("Build(%s): %s", path, strings.Join(p.Problems, "; "))
	}
	return p
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "golden", name)
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/doc -update to write it)", err)
	}
	if got != string(want) {
		t.Errorf("%s differs from the golden file.\n--- got\n%s\n--- want\n%s", name, got, want)
	}
}

// everything returns each declaration of the package, for the full view.
func everything(p *Package) []Item {
	var items []Item
	for _, v := range p.Consts {
		items = append(items, v)
	}
	for _, v := range p.Vars {
		items = append(items, v)
	}
	for _, f := range p.Funcs {
		items = append(items, f)
	}
	for _, t := range p.Types {
		items = append(items, t)
	}
	return items
}

func text(t *testing.T, p *Package) string {
	t.Helper()
	var sb strings.Builder
	if err := WriteText(&sb, p); err != nil {
		t.Fatal(err)
	}
	return sb.String()
}

func items(t *testing.T, p *Package, its []Item) string {
	t.Helper()
	var sb strings.Builder
	if err := WriteItems(&sb, p, its); err != nil {
		t.Fatal(err)
	}
	return sb.String()
}

func TestGoldenText(t *testing.T) {
	shapes := mustBuild(t, "testdata/shapes", Options{})
	golden(t, "shapes.txt", text(t, shapes))
	golden(t, "shapes_full.txt", items(t, shapes, everything(shapes)))
	all := mustBuild(t, "testdata/shapes", Options{All: true})
	golden(t, "shapes_all.txt", text(t, all))
	golden(t, "shapes_all_full.txt", items(t, all, everything(all)))
	use := mustBuild(t, "testdata/use", Options{})
	golden(t, "use_full.txt", text(t, use)+"\n"+items(t, use, everything(use)))
	single := mustBuild(t, "testdata/single.dx", Options{})
	golden(t, "single_full.txt", text(t, single)+"\n"+items(t, single, everything(single)))
}

func fixtureSite(t *testing.T) map[string]string {
	t.Helper()
	files, err := Site([]*Package{
		mustBuild(t, "testdata/shapes", Options{}),
		mustBuild(t, "testdata/use", Options{}),
		mustBuild(t, "testdata/single.dx", Options{}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestGoldenHTML(t *testing.T) {
	files := fixtureSite(t)
	var names []string
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	want := []string{"example.com.docs.shapes.html", "example.com.docs.use.html", "index.html", "single.html"}
	if strings.Join(names, " ") != strings.Join(want, " ") {
		t.Fatalf("pages are %v, want %v", names, want)
	}
	for _, name := range names {
		golden(t, name, files[name])
	}
}

func TestImportPathAndNames(t *testing.T) {
	shapes := mustBuild(t, "testdata/shapes", Options{})
	if shapes.ImportPath != "example.com/docs/shapes" || shapes.Name != "shapes" {
		t.Errorf("import path %q, name %q; want the module prefix and the directory", shapes.ImportPath, shapes.Name)
	}
	single := mustBuild(t, "testdata/single.dx", Options{})
	if single.ImportPath != "single" {
		t.Errorf("a one-file package is named after its file, got %q", single.ImportPath)
	}
}

func TestVisibility(t *testing.T) {
	p := mustBuild(t, "testdata/shapes", Options{})
	for _, hidden := range []string{"hidden_limit", "cache_hits", "helper", "secret", "secret.leak", "Point.private_method", "only_in_tests", "origin_is_zero"} {
		if len(p.Find(hidden)) != 0 {
			t.Errorf("%s is documented without -all", hidden)
		}
	}
	out := items(t, p, everything(p))
	if strings.Contains(out, "cells:") {
		t.Errorf("a private field is printed without -all:\n%s", out)
	}
	all := mustBuild(t, "testdata/shapes", Options{All: true})
	for _, shown := range []string{"hidden_limit", "cache_hits", "helper", "secret", "secret.leak", "Point.private_method"} {
		if len(all.Find(shown)) == 0 {
			t.Errorf("%s is missing with -all", shown)
		}
	}
	// Test files are another build, with or without -all.
	if len(all.Find("only_in_tests")) != 0 {
		t.Errorf("a declaration of a _test file is documented")
	}
	if !strings.Contains(items(t, all, everything(all)), "cells: List[T]") {
		t.Errorf("-all does not print private fields")
	}
}

func TestFind(t *testing.T) {
	p := mustBuild(t, "testdata/shapes", Options{})
	one := func(name string) Item {
		t.Helper()
		got := p.Find(name)
		if len(got) != 1 {
			t.Fatalf("Find(%q) returned %d items, want 1", name, len(got))
		}
		return got[0]
	}
	if f, ok := one("pick").(*Func); !ok || f.Decl.String() != "pub fn pick(a: Grid[int], b: Grid[int], i: int) -> borrow Option[int] from a" {
		t.Errorf("pick: %v", one("pick"))
	}
	if m, ok := one("Grid.get").(*Func); !ok || m.Recv != "Grid" || m.Doc != "The cell at i, borrowed from the grid." {
		t.Errorf("Grid.get: %+v", one("Grid.get"))
	}
	if _, ok := one("Shape").(*Type); !ok {
		t.Errorf("Shape is not a type")
	}
	// A bare method name finds the methods of every type that has one.
	if got := p.Find("area"); len(got) != 2 {
		t.Errorf("Find(area) returned %d items, want the methods of Grid and Shape", len(got))
	}
	if got := p.Find("nothing"); len(got) != 0 {
		t.Errorf("Find(nothing) returned %d items", len(got))
	}
}

func TestDocAttachment(t *testing.T) {
	p := mustBuild(t, "testdata/single.dx", Options{})
	docs := map[string]string{}
	for _, f := range p.Funcs {
		docs[f.Name] = f.Doc
	}
	if docs["twice"] != "Twice x." {
		t.Errorf("twice: %q", docs["twice"])
	}
	if docs["plain"] != "" {
		t.Errorf("a // comment was taken for a doc comment: %q", docs["plain"])
	}
	if docs["detached"] != "" {
		t.Errorf("a doc comment above a blank line was attached: %q", docs["detached"])
	}
	if p.Doc != "A package of one file." {
		t.Errorf("overview: %q", p.Doc)
	}
	undoc := strings.Join(p.Undocumented(), " ")
	if undoc != "plain detached" {
		t.Errorf("Undocumented() = %q", undoc)
	}
	if missing := strings.Join(p.Missing(), " "); missing != undoc {
		t.Errorf("Missing() = %q", missing)
	}
}

// write puts files into a new directory named name and returns it.
func write(t *testing.T, name string, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for file, content := range files {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestMissing checks what counts as undocumented: every kind of exported
// name, members under their type, and nothing that is private or that
// has its comment.
func TestMissing(t *testing.T) {
	dir := write(t, "gaps", map[string]string{"gaps.dx": `// Gaps.

pub let limit = 3
/// Documented.
pub let other = 4
let hidden = 5

pub struct Point {
    pub x: int
    /// Documented.
    pub y: int
    z: int
}

/// Documented.
pub enum Shade {
    Dark
    /// Documented.
    Light
}

pub interface Named {
    fn name() -> string
    /// Documented.
    fn title() -> string
}

struct Private {
    pub open: int
}

pub type Id = int

pub fn (p: Point) norm() -> int { return 0 }
pub fn (p: Private) leak() -> int { return 0 }
pub fn free() { }
fn local() { }
`})
	p, err := Build(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := "limit Point Point.x Named Named.name Id free Point.norm"
	if got := strings.Join(p.Missing(), " "); got != want {
		t.Errorf("Missing() = %q, want %q", got, want)
	}
	if got := strings.Join(p.Variants(), " "); got != "Shade.Dark" {
		t.Errorf("Variants() = %q", got)
	}
}

func TestOverviewRule(t *testing.T) {
	dir := write(t, "pkg", map[string]string{
		"a.dx":   "// From a.\npub fn a() { }\n",
		"pkg.dx": "// The package.\n//\n// Second paragraph.\n\n// Not the overview: below a blank line.\npub fn p() { }\n",
		"z.dx":   "/// A doc comment opens this file: it belongs to z.\npub fn z() { }\n",
		"y.dx":   "import \"io\" // not alone on its line\n// nor is this the first line\npub fn y() { }\n",
	})
	p := mustBuild(t, dir, Options{})
	want := "The package.\n\nSecond paragraph.\n\nFrom a."
	if p.Doc != want {
		t.Errorf("overview is %q, want %q", p.Doc, want)
	}
	if got := p.Find("z"); len(got) != 1 || got[0].(*Func).Doc != "A doc comment opens this file: it belongs to z." {
		t.Errorf("the /// comment that opens z.dx did not document z")
	}
	if p.Synopsis() != "The package." {
		t.Errorf("synopsis: %q", p.Synopsis())
	}
}

func TestMethodsOnForeignType(t *testing.T) {
	// The checker refuses this outside the declaring package; the
	// generator reads unchecked source and must still file the method.
	dir := write(t, "ext", map[string]string{"ext.dx": "/// Louder.\npub fn (s: string) shout() -> string { return s }\npub fn (xs: []int) total() -> int { return 0 }\n"})
	p := mustBuild(t, dir, Options{})
	out := text(t, p)
	for _, want := range []string{"// methods on string\n    pub fn (s: string) shout() -> string\n", "// methods on []int\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if len(p.Find("string.shout")) != 1 {
		t.Errorf("string.shout is not found")
	}
	files, err := Site([]*Package{p})
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "ext.html", files["ext.html"])
}

func TestBuildErrors(t *testing.T) {
	broken := write(t, "broken", map[string]string{"broken.dx": "pub fn (\n"})
	if _, err := Build(broken, Options{}); err == nil || !strings.Contains(err.Error(), "does not parse") {
		t.Errorf("a file that does not parse: %v", err)
	}
	empty := write(t, "empty", map[string]string{"notes.txt": "x", "empty_test.dx": "@test fn t() { }\n"})
	if _, err := Build(empty, Options{}); err == nil || !strings.Contains(err.Error(), "no package") {
		t.Errorf("a directory without source: %v", err)
	}
	if _, err := Build(filepath.Join(empty, "notes.txt"), Options{}); err == nil {
		t.Errorf("a file that is not .dx was accepted")
	}
	if _, err := Build(filepath.Join(empty, "missing"), Options{}); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing path: %v", err)
	}
}

func TestSitePageCollision(t *testing.T) {
	a := &Package{Name: "b", ImportPath: "a/b"}
	b := &Package{Name: "b", ImportPath: "a.b"}
	if _, err := Site([]*Package{a, b}); err == nil {
		t.Errorf("two packages that share a page name were both written")
	}
	files, err := Site([]*Package{{Name: "index", ImportPath: "index"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Errorf("a package named index overwrote the index: %d files", len(files))
	}
}

func TestDocHTML(t *testing.T) {
	cases := []struct{ in, want string }{
		{"One line.", "<p>One line.</p>\n"},
		{"Two\nlines.\n\nNext.", "<p>Two\nlines.</p>\n<p>Next.</p>\n"},
		{"Use `a < b` here.", "<p>Use <code>a &lt; b</code> here.</p>\n"},
		{"A lone ` stays.", "<p>A lone ` stays.</p>\n"},
		{"An empty `` pair too, before `code`.", "<p>An empty `` pair too, before <code>code</code>.</p>\n"},
		{"<script>alert('x')</script> & more", "<p>&lt;script&gt;alert(&#39;x&#39;)&lt;/script&gt; &amp; more</p>\n"},
		{"Code:\n\n    let x = 1\n      if x < 2 { }\n\n    more\n\nAfter.", "<p>Code:</p>\n<pre><code>let x = 1\n  if x &lt; 2 { }\n\nmore</code></pre>\n<p>After.</p>\n"},
		{"```\n<b>raw</b>\n\n- not a list\n```\ntail", "<pre><code>&lt;b&gt;raw&lt;/b&gt;\n\n- not a list</code></pre>\n<p>tail</p>\n"},
		{"```\nnever closed", "<pre><code>never closed</code></pre>\n"},
		{"- one\n- two `x`\n  continued\n* three", "<ul>\n<li>one</li>\n<li>two <code>x</code>\ncontinued</li>\n<li>three</li>\n</ul>\n"},
		{"1. first\n2) second", "<ol>\n<li>first</li>\n<li>second</li>\n</ol>\n"},
		// A marker inside a paragraph is prose: std writes "* for any run".
		{"Matches with\n* for any run.", "<p>Matches with\n* for any run.</p>\n"},
		{"[link](javascript:alert(1)) <a href=x>", "<p>[link](javascript:alert(1)) &lt;a href=x&gt;</p>\n"},
		{"bad \x00 byte \xff end", "<p>bad \ufffd byte \ufffd end</p>\n"},
		{"", ""},
	}
	for _, c := range cases {
		var sb strings.Builder
		docHTML(&sb, c.in)
		if sb.String() != c.want {
			t.Errorf("docHTML(%q)\n got %q\nwant %q", c.in, sb.String(), c.want)
		}
	}
}

// wellFormed parses a page back as strict XML, which every page is
// written to be, and returns the ids it declares and the links it makes.
func wellFormed(t *testing.T, name, page string) (ids map[string]bool, hrefs []string) {
	t.Helper()
	ids = map[string]bool{}
	d := xml.NewDecoder(strings.NewReader(page))
	d.Strict = true
	depth, sawHTML := 0, false
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("%s is not well-formed: %v", name, err)
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			depth++
			if tok.Name.Local == "html" {
				sawHTML = true
			}
			if tok.Name.Local == "script" {
				t.Errorf("%s holds a script element", name)
			}
			for _, a := range tok.Attr {
				switch {
				case a.Name.Local == "id":
					if ids[a.Value] {
						t.Errorf("%s declares the id %q twice", name, a.Value)
					}
					ids[a.Value] = true
				case a.Name.Local == "href":
					hrefs = append(hrefs, a.Value)
				case strings.HasPrefix(a.Name.Local, "on"):
					t.Errorf("%s holds an event handler attribute %s", name, a.Name.Local)
				}
			}
		case xml.EndElement:
			depth--
		}
	}
	if depth != 0 || !sawHTML {
		t.Errorf("%s: unbalanced or without an html element", name)
	}
	if !strings.HasPrefix(page, "<!DOCTYPE html>\n") {
		t.Errorf("%s does not start with a doctype", name)
	}
	return ids, hrefs
}

// checkSite parses every page back and follows every link.
func checkSite(t *testing.T, files map[string]string) map[string]map[string]bool {
	t.Helper()
	ids := map[string]map[string]bool{}
	links := map[string][]string{}
	for name, page := range files {
		ids[name], links[name] = wellFormed(t, name, page)
	}
	for name, hrefs := range links {
		for _, href := range hrefs {
			page, frag, _ := strings.Cut(href, "#")
			if u, err := url.PathUnescape(frag); err == nil {
				frag = u
			}
			if page == "" {
				page = name
			}
			target, ok := ids[page]
			if !ok {
				t.Errorf("%s links to %s, which is not a page of the site", name, href)
				continue
			}
			if frag != "" && !target[frag] {
				t.Errorf("%s links to %s, which is not an anchor there", name, href)
			}
		}
	}
	return ids
}

func TestHTMLFixtures(t *testing.T) {
	files := fixtureSite(t)
	ids := checkSite(t, files)
	shapes := files["example.com.docs.shapes.html"]
	single := files["single.html"]
	for name, page := range files {
		if strings.Contains(strings.ToLower(page), "<script") {
			t.Errorf("%s: a <script> from a doc comment reached the page", name)
		}
	}
	for _, want := range []string{
		"&lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt; &amp; <code>a &lt; b</code>", // the overview
		"<pre><code>let p = shapes.origin()\nif p.x &lt; 1.0 { println(&#34;&lt;left&gt;&#34;) }</code></pre>",
		"<li>a Shape is an enum over them,\nand this line continues the item.</li>",
		"g.get(0) or panic(&#34;&lt;empty&gt;&#34;)", // a fenced block
		// Option is the prelude's, which is not in this set: no link.
		"pub fn (g: Grid[T]) get(i: int) -&gt; borrow Option[T]",
	} {
		if !strings.Contains(shapes, want) {
			t.Errorf("the shapes page lacks %q", want)
		}
	}
	if !strings.Contains(single, "&lt;script&gt;alert(1)&lt;/script&gt; and &#34;quotes&#34;") {
		t.Errorf("the <script> of a doc comment is not escaped in single.html")
	}
	// Anchors per declaration.
	for _, id := range []string{"sides", "drawn", "origin", "Point", "Point.norm2", "Point.is_origin", "Grid.get", "Shape", "Sized", "Layer", "Layer.above", "printf"} {
		if !ids["example.com.docs.shapes.html"][id] {
			t.Errorf("the shapes page has no anchor %q", id)
		}
	}
	// Links from signatures: within the page, and across pages through
	// an import under its own name and under an alias.
	if !strings.Contains(shapes, `pub fn origin() -&gt; <a href="#Point">Point</a>`) {
		t.Errorf("origin's result does not link to Point")
	}
	use := files["example.com.docs.use.html"]
	for _, want := range []string{
		`<a href="example.com.docs.shapes.html#Shape">shapes.Shape</a>`,
		`<a href="example.com.docs.shapes.html#Layer">sh.Layer</a>`,
		`Option[io.Error]`, // io is not in the set
		`pub fn same[Point](a: Point, b: Point) -&gt; <a href="#Drawing">Drawing</a>`,
	} {
		if !strings.Contains(use, want) {
			t.Errorf("the use page lacks %q", want)
		}
	}
	if !strings.Contains(files["index.html"], `<a href="example.com.docs.use.html">example.com/docs/use</a></td><td>A package that uses another, for links between pages.`) {
		t.Errorf("the index lacks the use package and its synopsis")
	}
	// One stylesheet, inline, answering both colour schemes.
	if strings.Count(shapes, "<style>") != 1 || !strings.Contains(shapes, "prefers-color-scheme: dark") || strings.Contains(shapes, "<link") {
		t.Errorf("the page's stylesheet is not one inline sheet with a dark scheme")
	}
}

// stdPackages returns the directories under std that hold source.
func stdPackages(t *testing.T) []string {
	t.Helper()
	dirs := stdDirs(t, stdDir)
	if len(dirs) < 20 {
		t.Fatalf("only %d packages under %s", len(dirs), stdDir)
	}
	return dirs
}

// exported lists, straight from the parser, what the package exports:
// names at package level, and Type.method for methods of exported types.
func exported(t *testing.T, dir string) (names []string, funcs int) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var decls []ast.Decl
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".dx") || strings.HasSuffix(e.Name(), "_test.dx") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		// Only what this host's build takes, by name and by @build
		// (std/ffi's long32.dx is a 32-bit target's, #2294).
		if !checker.FileBuiltFor(platform.Host(), filepath.Join(dir, e.Name()), src) {
			continue
		}
		f, err := parser.ParseFile(e.Name(), src)
		if err != nil {
			t.Fatal(err)
		}
		decls = append(decls, f.Decls...)
	}
	pubTypes := map[string]bool{}
	for _, d := range decls {
		switch d := d.(type) {
		case *ast.StructDecl:
			pubTypes[d.Name] = d.Pub
		case *ast.EnumDecl:
			pubTypes[d.Name] = d.Pub
		case *ast.InterfaceDecl:
			pubTypes[d.Name] = d.Pub
		case *ast.TypeDecl:
			pubTypes[d.Name] = d.Pub
		}
	}
	for name, pub := range pubTypes {
		if pub {
			names = append(names, name)
		}
	}
	for _, d := range decls {
		switch d := d.(type) {
		case *ast.ValueDecl:
			if d.Pub {
				names = append(names, d.Name)
			}
		case *ast.FuncDecl:
			if !d.Pub {
				continue
			}
			if d.Owner != nil {
				// A function declared on a type is listed with it.
				if pubTypes[d.Owner.Path[0]] {
					names = append(names, d.Owner.Path[0]+"."+d.Name)
					funcs++
				}
			} else if d.Receiver == nil {
				names = append(names, d.Name)
				funcs++
			} else if nt, ok := d.Receiver.Type.(*ast.NamedType); ok && pubTypes[nt.Path[0]] {
				names = append(names, nt.Path[0]+"."+d.Name)
				funcs++
			}
		}
	}
	sort.Strings(names)
	return names, funcs
}

// reparse checks that a printed declaration is source the parser takes,
// and that printing what it parsed gives the same text again.
func reparse(t *testing.T, where string, d Decl, exact bool) {
	t.Helper()
	src := d.String()
	s, err := parseSource(where, []byte(src))
	if err != nil {
		t.Errorf("%s is printed as %q, which is not source: %v", where, src, err)
		return
	}
	b := &builder{pkg: &Package{}, opts: Options{All: true}, types: map[string]*Type{}, declared: map[string]bool{}}
	b.file(s)
	b.attachMethods()
	var again []string
	for _, f := range b.pkg.Funcs {
		again = append(again, f.Decl.String())
	}
	for _, typ := range b.pkg.Types {
		if typ.Kind != "" {
			again = append(again, typ.Decl.String())
		}
		for _, m := range typ.Methods {
			again = append(again, m.Decl.String())
		}
	}
	if exact && (len(again) != 1 || again[0] != src) {
		t.Errorf("%s: printed as\n%s\nwhich parses and prints as\n%s", where, src, strings.Join(again, "\n"))
	}
}

// stdUndocumented is the allow-list of TestStd: exported std names, as
// `package.name` or `package.Type.member`, that deliberately carry no doc
// comment, each with the reason. Keep it short; the rule is that every
// exported name is documented.
var stdUndocumented = map[string]string{}

// TestStd runs the generator over the standard library: every package
// builds, every exported declaration the parser sees is in the model, in
// the text and on its page under its own anchor, every signature printed
// is source that parses back to itself, and the site is well-formed with
// no dangling link. It also fails when a package has no overview or an
// exported function, method, type, value, public field or interface
// method has no doc comment. Enum variants may go without one; run with
// -v for those, per package.
func TestStd(t *testing.T) {
	var pkgs []*Package
	total := 0
	excused := map[string]bool{}
	for _, name := range stdPackages(t) {
		dir := filepath.Join(stdDir, name)
		p, err := Build(dir, Options{ImportPath: name})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for _, problem := range p.Problems {
			t.Errorf("%s: could not render: %s", name, problem)
		}
		pkgs = append(pkgs, p)
		summary := text(t, p)
		names, funcs := exported(t, dir)
		for _, want := range names {
			found := p.Find(want)
			if len(found) != 1 {
				t.Errorf("%s: exported %s is found %d times in the model", name, want, len(found))
				continue
			}
			var line string
			switch it := found[0].(type) {
			case *Value:
				line = lastLine(it.Decl.String())
			case *Func:
				line = lastLine(it.Decl.String())
			case *Type:
				line = it.Summary.String()
				// With private fields left out the text still parses,
				// but not back to itself.
				reparse(t, name+"."+want, it.Decl, false)
			}
			if line == "" || !strings.Contains(summary, line+"\n") {
				t.Errorf("%s: exported %s is not in the text output (as %q)", name, want, line)
			}
			if strings.Contains(line, "<?>") {
				t.Errorf("%s: %s is printed with a placeholder: %s", name, want, line)
			}
		}
		all, err := Build(dir, Options{All: true, ImportPath: name})
		if err != nil {
			t.Errorf("%s with -all: %v", name, err)
			continue
		}
		for _, f := range all.Funcs {
			reparse(t, name+"."+f.Name, f.Decl, true)
		}
		for _, typ := range all.Types {
			// A type declared elsewhere, string for the prelude's
			// pushes, has methods here and no declaration.
			if typ.Kind != "" {
				reparse(t, name+"."+typ.Name, typ.Decl, true)
			}
			for _, m := range typ.Methods {
				reparse(t, name+"."+typ.Name+"."+m.Name, m.Decl, true)
			}
		}
		// The library stays documented: an overview for every package
		// and a doc comment on every exported name, except the names
		// stdUndocumented excuses.
		if p.Doc == "" {
			t.Errorf("%s: no package overview: open %s/%s.dx with a `//` comment saying what the package is for (SYNTAX.md §2)", name, name, name)
		}
		missing := 0
		for _, m := range p.Missing() {
			if _, ok := stdUndocumented[name+"."+m]; ok {
				excused[name+"."+m] = true
				continue
			}
			missing++
			t.Errorf("%s.%s is exported and has no /// doc comment", name, m)
		}
		total += missing
		variants := p.Variants()
		t.Logf("%-8s %3d of %3d exported functions and methods documented; %d enum variants without a comment %v", name, funcs-len(p.Undocumented()), funcs, len(variants), variants)
	}
	t.Logf("total    %3d undocumented", total)
	for name, why := range stdUndocumented {
		if why == "" {
			t.Errorf("stdUndocumented[%q] gives no reason", name)
		}
		if !excused[name] {
			t.Errorf("stdUndocumented lists %s, which is documented or gone: remove it", name)
		}
	}

	files, err := Site(pkgs)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != len(pkgs)+1 {
		t.Errorf("%d pages for %d packages", len(files), len(pkgs))
	}
	ids := checkSite(t, files)
	for _, p := range pkgs {
		names, _ := exported(t, filepath.Join(stdDir, p.ImportPath))
		for _, want := range names {
			if !ids[pageName(p.ImportPath)][want] {
				t.Errorf("%s has no anchor for %s", pageName(p.ImportPath), want)
			}
		}
	}
	// Links across std pages: a prelude type from another package, and
	// a type through an import.
	if !strings.Contains(files["strings.html"], `<a href="prelude.html#List">List</a>`) {
		t.Errorf("strings.html does not link List to the prelude")
	}
	if !strings.Contains(files["os.html"], `<a href="io.html#Error">io.Error</a>`) {
		t.Errorf("os.html does not link io.Error to io")
	}
}

func run(t *testing.T, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	var out, errb bytes.Buffer
	status = Main(args, func() string { return stdDir }, &out, &errb)
	return out.String(), errb.String(), status
}

func TestCommand(t *testing.T) {
	ok := func(want string, args ...string) string {
		t.Helper()
		out, errs, status := run(t, args...)
		if status != 0 || errs != "" {
			t.Fatalf("deox doc %v: status %d, stderr %q", args, status, errs)
		}
		if !strings.Contains(out, want) {
			t.Errorf("deox doc %v lacks %q:\n%s", args, want, out)
		}
		return out
	}
	// A directory, a name beside it, and the same in one word.
	ok("package shapes // import \"example.com/docs/shapes\"\n", "testdata/shapes")
	a := ok("pub fn (g: Grid[T]) get(i: int) -> borrow Option[T]\n    The cell at i, borrowed from the grid.\n", "testdata/shapes", "Grid.get")
	if b := ok("", "testdata/shapes.Grid.get"); a != b {
		t.Errorf("PATH NAME and PATH.NAME differ:\n%s\n%s", a, b)
	}
	ok("pub fn twice(x: int) -> int\n    Twice x.\n", "testdata/single.dx", "twice")
	ok("pub fn twice(x: int) -> int\n    Twice x.\n", "testdata/single.dx.twice")
	// The standard library by import path.
	ok("pub fn split(s: string, sep: string) -> List[string]\n    The pieces of s between occurrences of sep: one more than there are\n    occurrences, so an empty s gives one empty piece. An empty sep splits\n    s into its bytes, one to a piece, and an empty s into no pieces.\n", "strings.split")
	ok("package strings\n", "strings")
	ok("pub fn (l: mut List[T]) push(x: own T)\n", "prelude.List.push")
	ok("pub fn (l: mut List[T]) push(x: own T)\n", "prelude", "List.push")
	// The summaries start in one column, past the longest name, so
	// the gap after a name moves when a package is added.
	if list := ok("", "std"); !strings.Contains(strings.Join(strings.Fields(list), " "), " encoding/hex Hexadecimal text for bytes. ") {
		t.Errorf("deox doc std lacks encoding/hex and its summary:\n%s", list)
	}
	// A package inside a std tree, by path, is named as an import names it.
	ok("package hex // import \"encoding/hex\"\n", filepath.Join(stdDir, "encoding", "hex"))
	// -all.
	ok("fn helper() -> int\n", "-all", "testdata/shapes", "helper")
	// -brief.
	ok("package strings\nfn join(parts: List[string], sep: string) -> string  // parts joined with sep between them.\n", "-brief", "strings", "join")

	fail := func(wantStatus int, want string, args ...string) {
		t.Helper()
		out, errs, status := run(t, args...)
		if status != wantStatus || out != "" || !strings.Contains(errs, want) {
			t.Errorf("deox doc %v: status %d, stdout %q, stderr %q; want status %d and %q", args, status, out, errs, wantStatus, want)
		}
	}
	fail(1, "helper is not exported from package example.com/docs/shapes; -all shows it", "testdata/shapes", "helper")
	fail(1, "declares no nothing", "testdata/shapes", "nothing")
	fail(1, "is not a file, a directory or a standard library package", "no/such/thing")
	fail(1, "is not a file, a directory or a standard library package", "../../std/encoding/hex/../../../etc")
	// A standard library import path does not leave the library.
	fail(1, "is not a file, a directory or a standard library package", "../internal/doc")
	fail(2, "usage: deox doc", "-html", "testdata/shapes")
	fail(2, "usage: deox doc", "-o", "x", "testdata/shapes")
	fail(2, "usage: deox doc")
	fail(2, "usage: deox doc", "a", "b", "c")
	fail(1, "declares no nothing, zip", "-brief", "testdata/shapes", "pick", "nothing", "zip")
	fail(1, "std is every package", "-brief", "std", "split")
	fail(2, "usage: deox doc", "-brief", "testdata/shapes")
	fail(2, "usage: deox doc", "-brief", "-html", "-o", "x", "testdata/shapes", "pick")
}

func TestBrief(t *testing.T) {
	p := mustBuild(t, "testdata/shapes", Options{})
	brief := func(names ...string) (string, error) {
		var sb strings.Builder
		err := WriteBrief(&sb, p, names)
		return sb.String(), err
	}
	got, err := brief("pick", "Grid.get", "sides", "Point")
	if err != nil {
		t.Fatal(err)
	}
	want := `package shapes // import "example.com/docs/shapes"
fn pick(a: Grid[int], b: Grid[int], i: int) -> borrow Option[int] from a  // A cell of a, never of b.
fn (g: Grid[T]) get(i: int) -> borrow Option[T]  // The cell at i, borrowed from the grid.
let sides: int = 4  // The number of sides of a rectangle.
struct Point { ... }  // A point of the plane.
    fn (p: Point) norm2() -> f64  // The square of the distance from the origin.
    fn (p: mut Point) scale(k: f64)
    fn (p: Point) into_tuple() -> (f64, f64)  // The point's coordinates, as a tuple.
    fn (p: Point) is_origin() -> bool  // A method declared in another file than its type.
`
	if got != want {
		t.Errorf("brief form:\n--- got\n%s--- want\n%s", got, want)
	}
	// Every name that is not there is named, and nothing is printed.
	if got, err := brief("pick", "nothing", "Grid.none"); err == nil || got != "" || err.Error() != "doc: package example.com/docs/shapes declares no nothing, Grid.none" {
		t.Errorf("missing names: %q, %v", got, err)
	}
}

func TestFirstSentence(t *testing.T) {
	for doc, want := range map[string]string{
		"":                                 "",
		"One.":                             "One.",
		"One line\ncontinued. Two.":        "One line continued.",
		"A value, e.g.x, here. Two.":       "A value, e.g.x, here.",
		"No period\n\nA second paragraph.": "No period",
		"Ends at `x.y`. Then more.":        "Ends at `x.y`.",
	} {
		if got := FirstSentence(doc); got != want {
			t.Errorf("FirstSentence(%q) = %q, want %q", doc, got, want)
		}
	}
}

func TestCommandHTML(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "site")
	out, errs, status := run(t, "-html", "-o", dir, "std", "testdata/shapes", "testdata/use", "encoding/hex")
	if status != 0 || errs != "" {
		t.Fatalf("status %d, stderr %q", status, errs)
	}
	if out != filepath.Join(dir, "index.html")+"\n" {
		t.Errorf("stdout %q", out)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[e.Name()] = string(data)
	}
	// Every std package once (hex was named twice), the two fixtures,
	// and the index.
	if want := len(stdPackages(t)) + 3; len(files) != want {
		t.Errorf("%d files written, want %d", len(files), want)
	}
	checkSite(t, files)
	// With the prelude and io in the set, the fixture's references to
	// them are links now.
	if !strings.Contains(files["example.com.docs.shapes.html"], `<a href="io.html#Writer">io.Writer</a>`) {
		t.Errorf("shapes does not link io.Writer into the std pages")
	}
	if !strings.Contains(files["example.com.docs.shapes.html"], `<a href="prelude.html#Option">Option</a>`) {
		t.Errorf("shapes does not link Option to the prelude")
	}
}

// stdDirs returns the packages under root, as paths relative to it
// written with slashes, crypto/sha256: the directories that hold .dx
// files, but testdata.
func stdDirs(t *testing.T, root string) []string {
	t.Helper()
	var dirs []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "testdata" {
			return filepath.SkipDir
		}
		if !d.IsDir() || path == root {
			return nil
		}
		if dx, _ := filepath.Glob(filepath.Join(path, "*.dx")); len(dx) > 0 {
			rel, _ := filepath.Rel(root, path)
			dirs = append(dirs, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("reading the standard library: %v", err)
	}
	return dirs
}

// TestFieldOrder checks that a struct whose fields carry tags is printed
// with them, and is said to have its field order as part of its API:
// code that walks the fields, json.encode, sees them in that order
// (docs/reflection.md, step 7). A struct without tags says nothing.
func TestFieldOrder(t *testing.T) {
	dir := t.TempDir()
	src := `/// A user.
pub struct User {
    @tag("json", "user_id")
    pub id: int
    pub name: string
}

/// A point.
pub struct Point {
    pub x: int
    pub y: int
}
`
	if err := os.WriteFile(filepath.Join(dir, "users.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	p := mustBuild(t, filepath.Join(dir, "users.dx"), Options{})
	user := items(t, p, p.Find("User"))
	for _, want := range []string{`@tag("json", "user_id")`, "in the order they are declared: reordering them changes what that code writes"} {
		if !strings.Contains(user, want) {
			t.Errorf("User is printed without %q:\n%s", want, user)
		}
	}
	if point := items(t, p, p.Find("Point")); strings.Contains(point, "reordering") {
		t.Errorf("Point has no tags, and is said to have its order as API:\n%s", point)
	}
}

// TestDocAsks documents a package whose private generic functions
// write no bound: what each body asks of its type parameters is read
// by the checker, and the three text forms say it beside the
// declaration, which stays as it is written (SPEC §3.1, #608 step 14).
// A pub function states its bounds and has nothing added; a package
// that is not checked says nothing of it. A bound asked by a parameter's
// type, in the signature, is said as one asked by the body is.
func TestDocAsks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	const src = `/// Two of x.
fn twice[T](x: T) -> (T, T) => (x, x)

/// Whether xs has x.
fn has[T](xs: List[T], x: T) -> bool {
    for y in xs {
        if y == x { return true }
    }
    return false
}

/// The same twice, if they differ from y.
fn both[T](x: T, y: T) -> (T, T) {
    if x == y { return (y, y) }
    return (x, x)
}

struct Box[T] {
    items: List[T]
}

/// How many keys m has.
fn keys[K, V](m: Map[K, V]) -> int => m.len()

/// Whether the box has x.
fn (b: Box[T]) holds(x: T) -> bool => has(b.items, x)

/// Stated.
pub fn two[T: copyable](x: T) -> (T, T) => twice(x)

/// Entries by key.
struct Cache[K, V] {
    m: Map[K, V]
}

fn main() {
    println(f"{two(1).0} {has([1], 1)} {Box{ items: [2] }.holds(2)} {both(1, 2).0} {keys([int, int]{})}")
    println(f"{Cache[int, int]{ m: [int, int]{} }.m.len()}")
}
`
	if err := os.WriteFile(filepath.Join(dir, "asks.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := Build(dir, Options{StdRoot: "../../std", All: true})
	if err != nil {
		t.Fatal(err)
	}
	got := text(t, p)
	for _, want := range []string{
		"fn twice[T](x: T) -> (T, T)  // asks T: copyable\n",
		"fn has[T](xs: List[T], x: T) -> bool  // asks T: equatable\n",
		"fn both[T](x: T, y: T) -> (T, T)  // asks T: equatable + copyable\n",
		"    fn (b: Box[T]) holds(x: T) -> bool  // asks T: equatable\n",
		"fn keys[K, V](m: Map[K, V]) -> int  // asks K: hashable + equatable\n",
		"pub fn two[T: copyable](x: T) -> (T, T)\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the page has no %q:\n%s", want, got)
		}
	}
	if full := items(t, p, p.Find("twice")); !strings.Contains(full, "    Two of x.\n\n    Asks T: copyable: read from the body, and a call's type must meet it.\n") {
		t.Errorf("deox doc -all twice:\n%s", full)
	}
	// Asked by a parameter's type, so read from the declaration.
	if full := items(t, p, p.Find("keys")); !strings.Contains(full, "    How many keys m has.\n\n    Asks K: hashable + equatable: read from the declaration, and a call's type must meet it.\n") {
		t.Errorf("deox doc -all keys:\n%s", full)
	}
	// A private type's parameters, asked by its fields (Q3).
	if !strings.Contains(got, "  // asks K: hashable + equatable\n") || !strings.Contains(got, "struct Cache[K, V]") {
		t.Errorf("the page does not say what Cache's fields ask:\n%s", got)
	}
	if full := items(t, p, p.Find("Cache")); !strings.Contains(full, "    Entries by key.\n\n    Asks K: hashable + equatable: read from its fields, and an instance's type must meet it.\n") {
		t.Errorf("deox doc -all Cache:\n%s", full)
	}
	var sb strings.Builder
	if err := WriteBrief(&sb, p, []string{"has", "two"}); err != nil || !strings.Contains(sb.String(), "-> bool  // Whether xs has x. Asks T: equatable.\n") || strings.Contains(sb.String(), "Stated. Asks") {
		t.Errorf("deox doc -brief has two: %v\n%s", err, sb.String())
	}
	q, err := Build(dir, Options{All: true})
	if err != nil {
		t.Fatal(err)
	}
	if plain := text(t, q); strings.Contains(plain, "// asks") {
		t.Errorf("a package that is not checked says what a body asks:\n%s", plain)
	}
}

// TestDocKeeps documents a package none of whose functions writes a
// mode: what each keeps is read from its body by the checker, and the
// three text forms say it beside the declaration, which stays as it is
// written (SPEC §2.9). Not checked, the package says nothing of it.
func TestDocKeeps(t *testing.T) {
	t.Parallel()
	const dir = "../checker/testdata/modules/keeps/store"
	p, err := Build(dir, Options{StdRoot: "../../std"})
	if err != nil {
		t.Fatal(err)
	}
	got := text(t, p)
	for _, want := range []string{
		"    pub fn (s: mut Server) serve(c: Conn)  // keeps c\n",
		"    pub fn (s: Server) stop() -> Stopped  // keeps s\n",
		"pub fn id(c: Conn) -> int\n",
		"    pub fn (c: own Conn) drop()\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the page of store has no %q:\n%s", want, got)
		}
	}
	if full := items(t, p, p.Find("Server.serve")); !strings.Contains(full, "    Serves c until the server stops.\n\n    Keeps c: the caller's value moves into the call.\n") {
		t.Errorf("deox doc store Server.serve:\n%s", full)
	}
	var sb strings.Builder
	if err := WriteBrief(&sb, p, []string{"Server.stop", "id"}); err != nil || !strings.Contains(sb.String(), "stop() -> Stopped  // Ends the server, with what it holds. Keeps s.\n") || strings.Contains(sb.String(), "The id of c. Keeps") {
		t.Errorf("deox doc -brief store Server.stop id: %v\n%s", err, sb.String())
	}
	q, err := Build(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if plain := text(t, q); strings.Contains(plain, "// keeps") {
		t.Errorf("a package that was not checked says what it keeps:\n%s", plain)
	}
}

// TestDocLies documents a package whose results are a part of a
// parameter by their bodies, with nothing written (#608 step 11): the
// signature says -> T, and the three text forms say beside it the cost
// `-> borrow T` used to tell. A result made anew says nothing, and
// neither does a package that was not checked.
func TestDocLies(t *testing.T) {
	t.Parallel()
	const dir = "testdata/lies"
	p, err := Build(dir, Options{StdRoot: "../../std"})
	if err != nil {
		t.Fatal(err)
	}
	got := text(t, p)
	for _, want := range []string{
		"    pub fn (r: Row) name() -> string  // a part of r: no copy unless kept\n",
		"pub fn first(xs: List[string]) -> string  // a part of xs: no copy unless kept\n",
		"pub fn label(r: Row) -> string\n",
		"    pub fn (b: Buffered[R]) source() -> R  // lent from b: used while b stays, not kept\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the page of lies has no %q:\n%s", want, got)
		}
	}
	if full := items(t, p, p.Find("Row.name")); !strings.Contains(full, "    The row's name.\n\n    Its result is a part of r, read from its body: a caller reads it where it lies, with no copy unless it keeps it.\n") {
		t.Errorf("deox doc lies Row.name:\n%s", full)
	}
	if full := items(t, p, p.Find("Buffered.source")); !strings.Contains(full, "Its result is lent from b, read from its body: a caller uses it while b stays as it is, and does not keep or move it.\n") {
		t.Errorf("deox doc lies Buffered.source:\n%s", full)
	}
	var sb strings.Builder
	if err := WriteBrief(&sb, p, []string{"first", "label"}); err != nil || !strings.Contains(sb.String(), "fn first(xs: List[string]) -> string  // The first of xs. A part of xs: no copy unless kept.\n") || strings.Contains(sb.String(), "made anew. A part") {
		t.Errorf("deox doc -brief lies first label: %v\n%s", err, sb.String())
	}
	q, err := Build(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if plain := text(t, q); strings.Contains(plain, "no copy unless kept") {
		t.Errorf("a package that was not checked says where a result lies:\n%s", plain)
	}
}

// TestDocLentBuiltins checks that a builtin whose written -> borrow T
// is a lent result is printed as one with a body is: -> T, with the
// note (#608 step 11). A reader, a model among them, copies the
// spelling the page shows, and -> borrow T on a body is refused. What
// an arena made keeps its word: a borrow by its type.
func TestDocLentBuiltins(t *testing.T) {
	t.Parallel()
	p, err := Build("../../std/prelude", Options{ImportPath: "prelude", StdRoot: "../../std"})
	if err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	if err := WriteBrief(&sb, p, []string{"List.get", "Map.get", "List.first"}); err != nil {
		t.Fatal(err)
	}
	got := sb.String()
	for _, want := range []string{
		"fn (l: List[T]) get(i: int) -> Option[T]  // ",
		"Lent from l: used while l stays, not kept.\n",
		"fn (m: Map[K, V]) get(k: K) -> Option[V]  // ",
		"Lent from m: used while m stays, not kept.\n",
		"fn (l: List[T]) first() -> Option[T]  // The first element. Lent from l: used while l stays, not kept.\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("deox doc -brief prelude List.get Map.get List.first has no %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "-> borrow") {
		t.Errorf("a lent builtin is printed with the word:\n%s", got)
	}
	a, err := Build("../../std/arena", Options{ImportPath: "arena", StdRoot: "../../std"})
	if err != nil {
		t.Fatal(err)
	}
	sb.Reset()
	if err := WriteBrief(&sb, a, []string{"Arena.make"}); err != nil || !strings.Contains(sb.String(), "-> borrow T") {
		t.Errorf("deox doc -brief arena Arena.make: %v\n%s", err, sb.String())
	}
}

// TestDocKeepsOnce documents the prelude, which its check meets twice,
// as every package's prelude and as the directory documented: no
// function says a kept parameter twice. (Once std's modes are read
// from bodies, #608 step 10, List.insert keeps x and Set.insert keeps
// x; before, the prelude writes every mode and nothing is said.)
func TestDocKeepsOnce(t *testing.T) {
	t.Parallel()
	p, err := Build("../../std/prelude", Options{ImportPath: "prelude", StdRoot: "../../std"})
	if err != nil {
		t.Fatal(err)
	}
	check := func(f *Func) {
		seen := map[string]bool{}
		for _, k := range f.Keeps {
			if seen[k] {
				t.Errorf("%s.%s keeps %v: %s twice", f.Recv, f.Name, f.Keeps, k)
			}
			seen[k] = true
		}
	}
	for _, f := range p.Funcs {
		check(f)
	}
	for _, ty := range p.Types {
		for _, m := range ty.Methods {
			check(m)
		}
	}
}

// TestDocUses documents the package os, checked for linux/amd64, with
// what each function uses (docs/capabilities.md), against the golden
// os_uses.txt; and the same package, not checked, without it.
func TestDocUses(t *testing.T) {
	t.Parallel()
	linux := platform.Target{OS: "linux", Arch: "amd64"}
	p, err := Build("../../std/os", Options{ImportPath: "os", StdRoot: "../../std", Target: linux})
	if err != nil {
		t.Fatal(err)
	}
	got := text(t, p)
	golden(t, "os_uses.txt", got)
	for _, want := range []string{
		"pub fn open(path: string) -> Result[File, io.Error]  // uses fs\n",
		"pub fn env(name: string) -> string?  // uses env\n",
		"pub fn args() -> List[string]\n",
		"pub fn temp_dir() -> string  // uses env\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the page of os has no %q", want)
		}
	}
	var sb strings.Builder
	if err := WriteItems(&sb, p, p.Find("open")); err != nil || !strings.Contains(sb.String(), "    Uses fs (docs/capabilities.md).\n") {
		t.Errorf("deox doc os open: %v\n%s", err, sb.String())
	}
	sb.Reset()
	if err := WriteBrief(&sb, p, []string{"open", "args"}); err != nil || !strings.Contains(sb.String(), " Uses fs.\n") || strings.Contains(sb.String(), "args() -> List[string]  // The command line: the program's name as it was run, then its arguments. Uses") {
		t.Errorf("deox doc -brief os open args: %v\n%s", err, sb.String())
	}
	q, err := Build("../../std/os", Options{ImportPath: "os", Target: linux})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text(t, q), "// uses") {
		t.Errorf("os documented without a check says what it uses")
	}
}

// TestSecretResultSignature holds deox doc to the signature the source
// wrote for a function whose result holds a secret: the slot its
// caller passes the result through is the C backend's (#1624, cgen's
// resultByPtr), not a parameter of the language.
func TestSecretResultSignature(t *testing.T) {
	dir := t.TempDir()
	src := "/// The words.\npub fn keys(b: u64) -> Keys => Keys{ k: [4]u64{} }\n\n/// Words.\npub struct Keys {\n    @secret k: [4]u64\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "keys.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	p := mustBuild(t, filepath.Join(dir, "keys.dx"), Options{})
	var sb strings.Builder
	if err := WriteText(&sb, p); err != nil {
		t.Fatal(err)
	}
	out := sb.String()
	if !strings.Contains(out, "fn keys(b: u64) -> Keys") || strings.Contains(out, "r_out") {
		t.Errorf("deox doc prints:\n%s\nwant fn keys(b: u64) -> Keys, and no slot", out)
	}
}
