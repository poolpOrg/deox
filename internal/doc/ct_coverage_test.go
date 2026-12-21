package doc

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/parser"
)

// ctPromise is how a doc comment promises constant time: "constant
// time", "takes the same time", "in time that does not depend on" or
// "in time that depends on their length alone". "Not constant time" is
// not a promise.
var ctPromise = regexp.MustCompile(`(?i)constant[- ]time|takes\s+the\s+same\s+time|in\s+time\s+that\s+(does\s+not\s+depend|depends\s+on\s+[^.]*\balone)`)

var ctDenial = regexp.MustCompile(`(?i)not\s+constant[- ]time`)

// ctPromised are the promises docs/assurance.md (piece 3) names, which
// must stay promises: rewording one of these doc comments so that it no
// longer reads as one would otherwise drop its test from the coverage
// without a word.
var ctPromised = []string{
	"crypto/aesgcm.Cipher.open",
	"crypto/aesgcm.open",
	"crypto/bcrypt.verify",
	"crypto/chacha20poly1305.open",
	"crypto/curve25519.base_mul",
	"crypto/curve25519.x25519",
	"crypto/curve25519.x25519_base",
	"crypto/ed25519.sign",
	"crypto/hmac.Mac.verify",
	"crypto/hmac.equal",
	"crypto/hmac.verify",
	"crypto/password.verify",
	"crypto/poly1305.verify",
	"crypto/subtle.equal",
	"crypto/x25519.agree",
}

// ctPromises are the exported functions and methods of the package in
// dir whose doc comment promises constant time, as pkg.name or
// pkg.Type.name.
func ctPromises(t *testing.T, dir, path string) []string {
	t.Helper()
	p, err := Build(dir, Options{ImportPath: path})
	if err != nil {
		t.Fatalf("Build(%s): %v", dir, err)
	}
	promises := func(doc string) bool { return ctPromise.MatchString(ctDenial.ReplaceAllString(doc, "")) }
	var out []string
	for _, f := range p.Funcs {
		if f.Exported && promises(f.Doc) {
			out = append(out, path+"."+f.Name)
		}
	}
	for _, ty := range p.Types {
		for _, m := range ty.Methods {
			if m.Exported && promises(m.Doc) {
				out = append(out, path+"."+ty.Name+"."+m.Name)
			}
		}
	}
	return out
}

// ctTests are the `@ct_test` functions of the package's test files, by
// name.
func ctTests(t *testing.T, dir string) map[string]*ast.FuncDecl {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "*_test.dx"))
	tests := map[string]*ast.FuncDecl{}
	for _, name := range files {
		for _, fd := range parseFuncs(t, name) {
			if fd.Body != nil && hasCtTest(fd.Attrs) {
				tests[fd.Name] = fd
			}
		}
	}
	return tests
}

// ctDecls are the functions and methods of the package's other files,
// as name or Type.name, for the names of their parameters.
func ctDecls(t *testing.T, dir string) map[string]*ast.FuncDecl {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "*.dx"))
	decls := map[string]*ast.FuncDecl{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.dx") {
			continue
		}
		for _, fd := range parseFuncs(t, name) {
			key := fd.Name
			if fd.Receiver != nil {
				key = receiverType(fd.Receiver) + "." + key
			}
			decls[key] = fd
		}
	}
	return decls
}

func parseFuncs(t *testing.T, name string) []*ast.FuncDecl {
	t.Helper()
	src, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	f, err := parser.ParseFile(name, src)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var out []*ast.FuncDecl
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok {
			out = append(out, fd)
		}
	}
	return out
}

// receiverType is the name of the type a receiver is of, through any
// mode or borrow written on it.
func receiverType(p *ast.Param) string {
	name := ""
	walkNodes(reflect.ValueOf(p.Type), func(n any) bool {
		if nt, ok := n.(*ast.NamedType); ok && name == "" && len(nt.Path) > 0 {
			name = nt.Path[len(nt.Path)-1]
		}
		return name == ""
	})
	return name
}

// ctCalls are the names a `@ct_test` function calls: f for f(...), and
// .m for x.m(...). A test calls its own package's functions unqualified,
// so x.f(...) is always a method.
func ctCalls(fd *ast.FuncDecl) []string {
	var names []string
	walkCalls(reflect.ValueOf(fd.Body), func(c *ast.CallExpr) {
		switch fun := callee(c.Fun).(type) {
		case *ast.Ident:
			names = append(names, fun.Name)
		case *ast.SelectorExpr:
			names = append(names, "."+fun.Sel)
		}
	})
	return names
}

// ctVaries says whether the test passes what it is given, its one
// parameter, on to the parameter of fn named input, or to the receiver
// when input names it: whether some call of fn in the test has, in
// that place, an expression that reads the parameter, or a local made
// from it. A local is made from it when a let binds it, an assignment
// writes it, or a method is called on it as a statement of its own,
// with an expression that reads the parameter or such a local, as far
// as that reaches; a name a let binds anew from anything else, over
// the parameter or another binding, is not one. A test that fixes the
// input the table names and varies another one fails this: what #1862
// found ML-KEM's first timing test doing.
func ctVaries(test, fn *ast.FuncDecl, call, input string) bool {
	return ctVariesVia(test, fn, call, input, nil)
}

// ctVariesVia is ctVaries, where the test may also reach fn through one
// helper of its package's test files, a function of helpers, given an
// expression made from its parameter: mldsa's timing_key(b), which
// builds the key with make_key. The helper is held to the same rule,
// its parameter in place of the test's, and goes no deeper.
func ctVariesVia(test, fn *ast.FuncDecl, call, input string, helpers map[string]*ast.FuncDecl) bool {
	if len(test.Params) != 1 {
		return false
	}
	return variesFrom(test.Body, test.Params[0].Name, fn, call, input, helpers, 1)
}

func variesFrom(body *ast.Block, param string, fn *ast.FuncDecl, call, input string, helpers map[string]*ast.FuncDecl, depth int) bool {
	at := -1
	if fn.Receiver == nil || fn.Receiver.Name != input {
		at = -2
		for i, p := range fn.Params {
			if p.Name == input {
				at = i
			}
		}
		if at == -2 {
			return false
		}
	}
	// A name bound anew, by a let that does not read the parameter, over
	// the parameter or over another let of the same name, is shadowed:
	// `let key = "fixed"` in a test of key. Taint is by name, so such a
	// name is banned outright, wherever it is bound, and the taint is
	// worked out again without it: that can fail a good test, never pass
	// one that fixes its input. A local declared once and then filled,
	// `let mut s = [56]Secret[u8]{}` and `s[i] = k[i]`, is not shadowed.
	binds := map[string]int{param: 1}
	walkNodes(reflect.ValueOf(body), func(n any) bool {
		if l, ok := n.(*ast.LetStmt); ok {
			for _, name := range boundNames(l.Pattern) {
				binds[name]++
			}
		}
		return true
	})
	banned := map[string]bool{}
	var tainted map[string]bool
	reads := func(e any) bool {
		found := false
		walkNodes(reflect.ValueOf(e), func(n any) bool {
			if id, ok := n.(*ast.Ident); ok && tainted[id.Name] {
				found = true
			}
			return !found
		})
		return found
	}
	for {
		tainted = map[string]bool{}
		if !banned[param] {
			tainted[param] = true
		}
		for changed := true; changed; {
			changed = false
			mark := func(names ...string) {
				for _, n := range names {
					if n != "" && !tainted[n] && !banned[n] {
						tainted[n] = true
						changed = true
					}
				}
			}
			walkNodes(reflect.ValueOf(body), func(n any) bool {
				switch n := n.(type) {
				case *ast.LetStmt:
					if n.Value != nil && reads(n.Value) {
						mark(boundNames(n.Pattern)...)
					}
				case *ast.AssignStmt:
					if reads(n.RHS) {
						mark(rootName(n.LHS))
					}
				case *ast.ExprStmt:
					// x.m(...) as a statement of its own, its result unused,
					// is called for what it does to x: sb.push_byte(b[i]).
					if c, ok := n.X.(*ast.CallExpr); ok {
						if sel, ok := c.Fun.(*ast.SelectorExpr); ok {
							for _, a := range c.Args {
								if reads(a.Value) {
									mark(rootName(sel.X))
								}
							}
						}
					}
				}
				return true
			})
		}
		shadowed := false
		walkNodes(reflect.ValueOf(body), func(n any) bool {
			if l, ok := n.(*ast.LetStmt); ok && !(l.Value != nil && reads(l.Value)) {
				for _, name := range boundNames(l.Pattern) {
					if tainted[name] && !banned[name] && binds[name] > 1 {
						banned[name] = true
						shadowed = true
					}
				}
			}
			return true
		})
		if !shadowed {
			break
		}
	}
	ok := false
	walkCalls(reflect.ValueOf(body), func(c *ast.CallExpr) {
		var recv ast.Expr
		switch fun := callee(c.Fun).(type) {
		case *ast.Ident:
			if fun.Name != call {
				return
			}
		case *ast.SelectorExpr:
			if "."+fun.Sel != call {
				return
			}
			recv = fun.X
		default:
			return
		}
		if at == -1 {
			ok = ok || recv != nil && reads(recv)
			return
		}
		for i, a := range c.Args {
			if a.Name == input || a.Name == "" && i == at {
				ok = ok || reads(a.Value)
			}
		}
	})
	if ok || depth == 0 {
		return ok
	}
	walkCalls(reflect.ValueOf(body), func(c *ast.CallExpr) {
		id, isID := callee(c.Fun).(*ast.Ident)
		if !isID || ok {
			return
		}
		h := helpers[id.Name]
		if h == nil || h.Body == nil {
			return
		}
		for i, a := range c.Args {
			if a.Name == "" && i < len(h.Params) && reads(a.Value) {
				ok = ok || variesFrom(h.Body, h.Params[i].Name, fn, call, input, helpers, depth-1)
			}
		}
	})
	return ok
}

// callee is what a call calls: f of f(...) and of f[T](...), the type
// arguments of a generic taken off.
func callee(fun ast.Expr) ast.Expr {
	if ix, ok := fun.(*ast.IndexExpr); ok {
		return ix.X
	}
	return fun
}

// boundNames are the names a pattern binds.
func boundNames(p ast.Pattern) []string {
	var names []string
	walkNodes(reflect.ValueOf(p), func(n any) bool {
		if b, ok := n.(*ast.BindPat); ok {
			names = append(names, b.Name)
		}
		return true
	})
	return names
}

// rootName is the local an assignment or a method call writes through:
// x of x, x[i], x.f, &x and the like.
func rootName(e ast.Expr) string {
	for {
		switch x := e.(type) {
		case *ast.Ident:
			return x.Name
		case *ast.IndexExpr:
			e = x.X
		case *ast.SelectorExpr:
			e = x.X
		case *ast.UnaryExpr:
			e = x.X
		case *ast.RefExpr:
			e = x.X
		default:
			return ""
		}
	}
}

func hasCtTest(attrs []*ast.Attr) bool {
	for _, a := range attrs {
		if a.Name == "ct_test" {
			return true
		}
	}
	return false
}

// walkCalls calls visit on every call under v.
func walkCalls(v reflect.Value, visit func(*ast.CallExpr)) {
	walkNodes(v, func(n any) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			visit(c)
		}
		return true
	})
}

// walkNodes calls visit on every pointer node under v, whatever the node
// types between: the AST has no walker of its own. visit returning
// false stops the walk below that node.
func walkNodes(v reflect.Value, visit func(any) bool) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return
		}
		if v.Kind() == reflect.Pointer && v.CanInterface() && !visit(v.Interface()) {
			return
		}
		walkNodes(v.Elem(), visit)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				walkNodes(v.Field(i), visit)
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			walkNodes(v.Index(i), visit)
		}
	}
}

// ctRow is a timing test a row of the table names, and the input of
// the function it varies: a parameter's name, or the receiver's.
type ctRow struct{ test, input string }

// ctTable reads the table of docs/threat-model.md's "The promises of
// constant time": for each row, pkg.name or pkg.Type.name and the
// timing tests it names, each with the input it varies, the fourth
// column naming one for each test of the third, in their order.
func ctTable(t *testing.T) map[string][]ctRow {
	t.Helper()
	text, err := os.ReadFile(filepath.Join("..", "..", "docs", "threat-model.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(text), "\n## The promises of constant time\n")
	if !ok {
		t.Fatal("docs/threat-model.md has no section \"The promises of constant time\"")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	cell := regexp.MustCompile("`([^`]+)`")
	rows := map[string][]ctRow{}
	for _, line := range strings.Split(section, "\n") {
		cells := strings.Split(strings.Trim(line, "|"), "|")
		if !strings.HasPrefix(line, "| `crypto/") || len(cells) != 4 {
			continue
		}
		pkg := cell.FindStringSubmatch(cells[0])
		fn := cell.FindStringSubmatch(cells[1])
		if pkg == nil || fn == nil {
			t.Fatalf("docs/threat-model.md: a row that is not | `pkg` | `function` | `tests` | `inputs` |: %s", line)
		}
		key := pkg[1] + "." + fn[1]
		if _, dup := rows[key]; dup {
			t.Errorf("docs/threat-model.md lists %s twice", key)
		}
		var tests []ctRow
		inputs := cell.FindAllStringSubmatch(cells[3], -1)
		for i, m := range cell.FindAllStringSubmatch(cells[2], -1) {
			r := ctRow{test: m[1]}
			if i < len(inputs) {
				r.input = inputs[i][1]
			}
			tests = append(tests, r)
		}
		if len(tests) == 0 {
			t.Errorf("docs/threat-model.md lists %s with no timing test", key)
		}
		if len(inputs) != len(tests) {
			t.Errorf("docs/threat-model.md lists %s with %d timing tests and %d inputs: name the input each varies, in the same order", key, len(tests), len(inputs))
		}
		rows[key] = tests
	}
	if len(rows) == 0 {
		t.Fatal("docs/threat-model.md's table of promises has no row")
	}
	return rows
}

// TestCtCoverage holds std/crypto to its doc comments and to the table
// of docs/threat-model.md (docs/assurance.md, steps 6 and 7): every
// exported function or method whose doc comment promises constant time
// has a row, every row is such a promise, and every timing test a row
// names is a `@ct_test` of its package that calls the function, which
// `deox test -ct` times, and passes what it is given on to the input
// the row names for it (ctVaries); and the promises the sketch names
// are still promises.
func TestCtCoverage(t *testing.T) {
	root := filepath.Join(stdDir, "crypto")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	table := ctTable(t)
	found := map[string]bool{}
	for _, e := range entries {
		// crypto/internal holds packages only std/crypto imports, which
		// promise nothing to a program: their callers' doc comments do.
		if !e.IsDir() || e.Name() == "internal" {
			continue
		}
		dir := filepath.Join(root, e.Name())
		path := "crypto/" + e.Name()
		promises := ctPromises(t, dir, path)
		tests := ctTests(t, dir)
		decls := ctDecls(t, dir)
		for _, p := range promises {
			found[p] = true
			rows, ok := table[p]
			if !ok {
				t.Errorf("%s promises constant time in its doc comment, and docs/threat-model.md's table does not list it: add its row, with the `@ct_test` of %s that calls it", p, path)
				continue
			}
			name := strings.TrimPrefix(p, path+".")
			parts := strings.Split(name, ".")
			want := parts[len(parts)-1]
			if len(parts) == 2 {
				want = "." + want
			}
			fn := decls[name]
			if fn == nil {
				t.Errorf("%s: no declaration of %s in %s", p, name, dir)
				continue
			}
			for _, r := range rows {
				test, ok := tests[r.test]
				if !ok {
					t.Errorf("docs/threat-model.md names %s as a timing test of %s, and %s has no `@ct_test` of that name", r.test, p, dir)
					continue
				}
				if !slices.Contains(ctCalls(test), want) {
					t.Errorf("docs/threat-model.md names %s as a timing test of %s, and it does not call it", r.test, p)
					continue
				}
				if r.input != "" && !ctVaries(test, fn, want, r.input) {
					t.Errorf("docs/threat-model.md says %s varies %s's %s, and it does not pass its input there: name the input it varies, or make it vary that one", r.test, p, r.input)
				}
			}
		}
	}
	for p := range table {
		if !found[p] {
			t.Errorf("docs/threat-model.md lists %s, whose doc comment does not promise constant time: take the row out, or say so again in the doc comment", p)
		}
	}
	missing := []string{}
	for _, p := range ctPromised {
		if !found[p] {
			missing = append(missing, p)
		}
	}
	sort.Strings(missing)
	for _, p := range missing {
		t.Errorf("%s no longer promises constant time in its doc comment, which docs/assurance.md's coverage counts on: say so again (\"in time that does not depend on ...\"), or take it out of ctPromised and the sketch", p)
	}
}

// TestCtVaries holds ctVaries to the cases it decides: a test that
// passes its input on, directly or through a local it fills, varies
// it; one that shadows its parameter with a fixed value, or passes its
// input to another parameter, does not.
func TestCtVaries(t *testing.T) {
	src := []byte(`
fn agree(secret: string, peer: string) -> string { return secret + peer }

@ct_test(4)
fn direct(peer: string) { discard agree("fixed", peer) }

@ct_test(4)
fn filled(k: string) {
    let mut s = ""
    for i in 0..4 { s.push_byte(k[i]) }
    discard agree("fixed", s)
}

@ct_test(4)
fn shadowed(peer: string) {
    let peer = "fixed"
    discard agree("fixed", peer)
}

@ct_test(4)
fn elsewhere(peer: string) { discard agree(peer, "fixed") }
`)
	f, err := parser.ParseFile("varies_test.dx", src)
	if err != nil {
		t.Fatal(err)
	}
	fns := map[string]*ast.FuncDecl{}
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok {
			fns[fd.Name] = fd
		}
	}
	for _, c := range []struct {
		test string
		want bool
	}{{"direct", true}, {"filled", true}, {"shadowed", false}, {"elsewhere", false}} {
		if got := ctVaries(fns[c.test], fns["agree"], "agree", "peer"); got != c.want {
			t.Errorf("ctVaries(%s, agree's peer) = %v, want %v", c.test, got, c.want)
		}
	}
}

// ctGraph is a package's functions, from its files other than tests, by
// name or Type.name, and the fields of its structs and enum variants by
// type name, for which of them hold a secret.
type ctGraph struct {
	decls  map[string][]*ast.FuncDecl
	fields map[string][]*ast.Field
	// imports are the names each function's file imports, with their
	// paths: crypto/sha3 as sha3, or under the name given it.
	imports map[*ast.FuncDecl]map[string]string
}

func ctPackageGraph(t *testing.T, dir string) *ctGraph {
	t.Helper()
	g := newCtGraph()
	files, _ := filepath.Glob(filepath.Join(dir, "*.dx"))
	for _, name := range files {
		if strings.HasSuffix(name, "_test.dx") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(name, src)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		g.add(f)
	}
	return g
}

func newCtGraph() *ctGraph {
	return &ctGraph{decls: map[string][]*ast.FuncDecl{}, fields: map[string][]*ast.Field{}, imports: map[*ast.FuncDecl]map[string]string{}}
}

// add puts a file's functions and types in the graph.
func (g *ctGraph) add(f *ast.File) {
	imports := map[string]string{}
	for _, d := range f.Decls {
		if im, ok := d.(*ast.ImportDecl); ok {
			alias := im.Alias
			if alias == "" {
				alias = im.Path[strings.LastIndex(im.Path, "/")+1:]
			}
			imports[alias] = im.Path
		}
	}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			g.imports[d] = imports
			key := d.Name
			if d.Receiver != nil {
				key = receiverType(d.Receiver) + "." + key
			}
			g.decls[key] = append(g.decls[key], d)
		case *ast.StructDecl:
			g.fields[d.Name] = append(g.fields[d.Name], d.Fields...)
		case *ast.EnumDecl:
			for _, v := range d.Variants {
				g.fields[d.Name] = append(g.fields[d.Name], v.Fields...)
			}
		}
	}
}

// refs are the functions of the package the function key refers to, by
// name: f, called or not (a function value is a reference too), and,
// for x.m, every method or associated function m of every type of the
// package, whatever x is. Two functions of one name, as an
// architecture's file and the others' declare, are one node with both
// bodies. By name, the graph has every edge the code has, and more:
// what it does not know it counts as a reference.
func (g *ctGraph) refs(key string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(k string) {
		if !seen[k] && k != key {
			seen[k] = true
			out = append(out, k)
		}
	}
	for _, d := range g.decls[key] {
		// A parameter or a local of the function's own, ctx of sign(msg,
		// ctx), is not the package's function of that name.
		local := map[string]bool{}
		for _, p := range d.Params {
			local[p.Name] = true
		}
		if d.Receiver != nil {
			local[d.Receiver.Name] = true
		}
		walkNodes(reflect.ValueOf(d.Body), func(n any) bool {
			if l, ok := n.(*ast.LetStmt); ok {
				for _, name := range boundNames(l.Pattern) {
					local[name] = true
				}
			}
			return true
		})
		walkNodes(reflect.ValueOf(d.Body), func(n any) bool {
			switch n := n.(type) {
			case *ast.Ident:
				if _, ok := g.decls[n.Name]; ok && !local[n.Name] {
					add(n.Name)
				}
			case *ast.SelectorExpr:
				// pkg.f is another package's: importCalls follows it.
				if id, ok := n.X.(*ast.Ident); ok && g.imports[d][id.Name] != "" {
					return true
				}
				for k := range g.decls {
					if strings.HasSuffix(k, "."+n.Sel) {
						add(k)
					}
				}
			}
			return true
		})
	}
	sort.Strings(out)
	return out
}

var ctBuiltinTypes = map[string]bool{
	"u8": true, "u16": true, "u32": true, "u64": true, "u128": true,
	"i8": true, "i16": true, "i32": true, "i64": true, "i128": true,
	"int": true, "uint": true, "bool": true, "Secret": true, "Simd": true,
}

var ctBuiltinMethods = map[string]bool{
	"len": true, "push": true, "push_byte": true, "reserve": true, "pop": true,
}

// importCalls are the packages the function key calls into with an
// argument made from a secret it is given: a parameter or its receiver
// of a type that holds one, or a local made from such, as ctVaries
// makes locals. What it does not know, it counts.
func (g *ctGraph) importCalls(key string) []string {
	seen := map[string]bool{}
	var out []string
	for _, d := range g.decls[key] {
		tainted := map[string]bool{}
		ps := d.Params
		if d.Receiver != nil {
			ps = append([]*ast.Param{d.Receiver}, ps...)
		}
		for _, p := range ps {
			if g.secretType(p.Type, map[string]bool{}) {
				tainted[p.Name] = true
			}
		}
		reads := func(e any) bool {
			found := false
			walkNodes(reflect.ValueOf(e), func(n any) bool {
				if id, ok := n.(*ast.Ident); ok && tainted[id.Name] {
					found = true
				}
				return !found
			})
			return found
		}
		for changed := true; changed; {
			changed = false
			mark := func(names ...string) {
				for _, n := range names {
					if n != "" && !tainted[n] {
						tainted[n] = true
						changed = true
					}
				}
			}
			walkNodes(reflect.ValueOf(d.Body), func(n any) bool {
				switch n := n.(type) {
				case *ast.LetStmt:
					if n.Value != nil && reads(n.Value) {
						mark(boundNames(n.Pattern)...)
					}
				case *ast.AssignStmt:
					if reads(n.RHS) {
						mark(rootName(n.LHS))
					}
				// What a loop, a match or an if let or while let binds
				// from a secret holds it too: for b in key, Some(k) of
				// a secret Option.
				case *ast.ForStmt:
					if reads(n.Iter) {
						mark(boundNames(n.Pattern)...)
					}
				case *ast.MatchExpr:
					if reads(n.Subject) {
						for _, arm := range n.Arms {
							mark(boundNames(arm.Pattern)...)
						}
					}
				case *ast.IfStmt:
					if n.Let != nil && reads(n.Cond) {
						mark(boundNames(n.Let)...)
					}
				case *ast.WhileStmt:
					if n.Let != nil && reads(n.Cond) {
						mark(boundNames(n.Let)...)
					}
				case *ast.ExprStmt:
					if c, ok := n.X.(*ast.CallExpr); ok {
						if sel, ok := c.Fun.(*ast.SelectorExpr); ok {
							for _, a := range c.Args {
								if reads(a.Value) {
									mark(rootName(sel.X))
								}
							}
						}
					}
				}
				return true
			})
		}
		walkCalls(reflect.ValueOf(d.Body), func(c *ast.CallExpr) {
			sel, ok := c.Fun.(*ast.SelectorExpr)
			if !ok {
				return
			}
			// pkg.f(...), or x.m(...) where the package has no method m:
			// a method of another package's type, a hasher's update.
			// A number's or a vector's own operations (u32.wrapping_add,
			// Simd[...].splat) and a string's or a List's (len, push) are
			// the language's, held by the checker, not another package.
			if ctBuiltinMethods[sel.Sel] || ctBuiltinTypes[rootName(sel.X)] {
				return
			}
			target := ""
			if id, ok := sel.X.(*ast.Ident); ok && g.imports[d][id.Name] != "" {
				target = g.imports[d][id.Name]
			} else {
				target = "." + sel.Sel
				for k := range g.decls {
					if strings.HasSuffix(k, "."+sel.Sel) {
						return
					}
				}
			}
			given := reads(sel.X) && target[0] == '.'
			for _, a := range c.Args {
				given = given || reads(a.Value)
			}
			if given && !seen[target] {
				seen[target] = true
				out = append(out, target)
			}
		})
	}
	sort.Strings(out)
	return out
}

// secretType says whether a value of the type holds a secret: a
// Secret[...] anywhere in it, or a struct or enum of the package with
// such a field, as far as the fields go. A type parameter is not
// known, nor a type of another package.
func (g *ctGraph) secretType(ty any, seen map[string]bool) bool {
	found := false
	walkNodes(reflect.ValueOf(ty), func(n any) bool {
		nt, ok := n.(*ast.NamedType)
		if !ok || found || len(nt.Path) == 0 {
			return !found
		}
		name := nt.Path[len(nt.Path)-1]
		if name == "Secret" {
			found = true
			return false
		}
		if fs, ok := g.fields[name]; ok && len(nt.Path) == 1 && !seen[name] {
			seen[name] = true
			for _, f := range fs {
				if g.secretType(f.Type, seen) {
					found = true
					return false
				}
			}
		}
		return true
	})
	return found
}

// takesSecret says whether the function key is given a secret: a
// parameter or its receiver of a type that holds one.
func (g *ctGraph) takesSecret(key string) bool {
	for _, d := range g.decls[key] {
		ps := d.Params
		if d.Receiver != nil {
			ps = append([]*ast.Param{d.Receiver}, ps...)
		}
		for _, p := range ps {
			if g.secretType(p.Type, map[string]bool{}) {
				return true
			}
		}
	}
	return false
}

// uncovered walks the package from entry without entering funcs, and
// gives what it reached and the work on a secret that no timing test of
// the row reaches: the functions given a secret that are neither one of
// funcs nor on a path from entry to one, and the packages (a path) and
// other packages' methods (.m) any reached function outside funcs gives
// a secret to.
func (g *ctGraph) uncovered(entry string, funcs, outside []string) (map[string]bool, []string) {
	in := map[string]bool{}
	for _, f := range funcs {
		in[f] = true
	}
	// What the row puts outside the promise stops the walk as a timed
	// function does: its reason speaks for what it calls.
	stop := map[string]bool{}
	for _, o := range outside {
		stop[o] = true
	}
	reached := map[string]bool{entry: true}
	edges := map[string][]string{}
	for queue := []string{entry}; len(queue) > 0; queue = queue[1:] {
		k := queue[0]
		if in[k] || stop[k] {
			continue
		}
		edges[k] = g.refs(k)
		for _, r := range edges[k] {
			if !reached[r] {
				reached[r] = true
				queue = append(queue, r)
			}
		}
	}
	// On a path: what reaches one of funcs.
	onPath := map[string]bool{}
	for changed := true; changed; {
		changed = false
		for k, rs := range edges {
			if onPath[k] {
				continue
			}
			for _, r := range rs {
				if in[r] || onPath[r] {
					onPath[k] = true
					changed = true
					break
				}
			}
		}
	}
	seen := map[string]bool{}
	var bad []string
	for k := range reached {
		if in[k] || stop[k] {
			continue
		}
		if !onPath[k] && g.takesSecret(k) {
			bad = append(bad, k)
		}
		// What any of them, on the path too, gives another package.
		for _, c := range g.importCalls(k) {
			if !seen[c] && !stop[c] {
				seen[c] = true
				bad = append(bad, c)
			}
		}
	}
	sort.Strings(bad)
	return reached, bad
}

// ctOutside is a function or package a package-wide row puts outside
// the promise, with its reason: "declassify" or "public by design",
// which the package's time paragraph must name; "public parts only",
// with the one sentence that says what it reads; "untimed" with the
// issue that will time it; or "timed in" another package, which has
// timing tests of its own. With "with what it calls" the walk stops
// there, and the reason speaks for its callees too.
type ctOutside struct {
	name, reason, why string
	stops             bool
}

// ctPackageRow is a row of the table of package-wide promises.
type ctPackageRow struct {
	pkg, operation, entry string
	tests                 []ctRow // the test and the input it varies
	funcs                 []string
	outside               []ctOutside
}

var ctOutsideEntry = regexp.MustCompile("`([^`]+)` \\(([a-z ,]+)(?:: ([^()]*))?\\)")

// ctPackageTable reads docs/threat-model.md's table of package-wide
// promises: the rows of seven cells under "The promises of constant
// time".
func ctPackageTable(t *testing.T) []ctPackageRow {
	t.Helper()
	text, err := os.ReadFile(filepath.Join("..", "..", "docs", "threat-model.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, _ := strings.Cut(string(text), "\n## The promises of constant time\n")
	section, _, _ = strings.Cut(section, "\n## ")
	cell := regexp.MustCompile("`([^`]+)`")
	all := func(c string) []string {
		var out []string
		for _, m := range cell.FindAllStringSubmatch(c, -1) {
			out = append(out, m[1])
		}
		return out
	}
	var rows []ctPackageRow
	for _, line := range strings.Split(section, "\n") {
		cells := strings.Split(strings.Trim(line, "|"), "|")
		if !strings.HasPrefix(line, "| `crypto/") || len(cells) != 7 {
			continue
		}
		r := ctPackageRow{operation: strings.TrimSpace(cells[1])}
		if p := all(cells[0]); len(p) == 1 {
			r.pkg = p[0]
		}
		if e := all(cells[2]); len(e) == 1 {
			r.entry = e[0]
		}
		tests, inputs := all(cells[3]), all(cells[5])
		r.funcs = all(cells[4])
		if r.pkg == "" || r.entry == "" || len(tests) == 0 || len(tests) != len(r.funcs) || len(tests) != len(inputs) {
			t.Errorf("docs/threat-model.md: a package-wide row needs a package, an entry, and as many functions and inputs as timing tests, one each in their order: %s", line)
			continue
		}
		for i := range tests {
			r.tests = append(r.tests, ctRow{test: tests[i], input: inputs[i]})
		}
		for _, m := range ctOutsideEntry.FindAllStringSubmatch(cells[6], -1) {
			o := ctOutside{name: m[1], reason: m[2], why: strings.TrimSpace(m[3])}
			if r, ok := strings.CutSuffix(o.reason, " with what it calls"); ok {
				o.reason, o.stops = strings.TrimSuffix(r, ","), true
			}
			r.outside = append(r.outside, o)
		}
		if n := strings.Count(cells[6], "`"); n != 2*len(r.outside) {
			t.Errorf("docs/threat-model.md: %s %s: an entry outside the promise is not `name` (reason: why): %s", r.pkg, r.operation, cells[6])
		}
		rows = append(rows, r)
	}
	return rows
}

// ctTimeParagraph is the paragraph of a package's overview that says
// what is promised about time.
func ctTimeParagraph(t *testing.T, dir, path string) string {
	t.Helper()
	p, err := Build(dir, Options{ImportPath: path})
	if err != nil {
		t.Fatalf("Build(%s): %v", dir, err)
	}
	for _, para := range strings.Split(p.Doc, "\n\n") {
		if strings.Contains(para, "What is promised about time") {
			return strings.Join(strings.Fields(para), " ")
		}
	}
	return ""
}

// TestCtPackageCoverage holds the table of package-wide promises to the
// packages (docs/threat-model.md): each row's operation is one its
// package's time paragraph names; its entry is exported; each timing
// test passes its input on to its function, directly or through one
// helper of the test files or one function of the package (ctVaries);
// each function is reached from the entry; and every work on a secret
// that the walk from the entry finds outside those functions
// (ctGraph.uncovered) is put outside the promise, by name and with its
// reason, and nothing is put there that the walk does not find.
func TestCtPackageCoverage(t *testing.T) {
	rows := ctPackageTable(t)
	if len(rows) == 0 {
		t.Fatal("docs/threat-model.md has no package-wide row")
	}
	for _, r := range rows {
		what := r.pkg + " " + r.operation
		dir := filepath.Join(stdDir, r.pkg)
		para := ctTimeParagraph(t, dir, r.pkg)
		if !strings.Contains(strings.ToLower(para), strings.ToLower(r.operation)) {
			t.Errorf("%s: the package's time paragraph does not name %q", what, r.operation)
		}
		g := ctPackageGraph(t, dir)
		if ds := g.decls[r.entry]; len(ds) == 0 || !ds[0].Pub {
			t.Errorf("%s: the entry %s is not an exported function of %s", what, r.entry, r.pkg)
			continue
		}
		tests := ctTests(t, dir)
		helpers := map[string]*ast.FuncDecl{}
		files, _ := filepath.Glob(filepath.Join(dir, "*_test.dx"))
		for _, name := range files {
			for _, fd := range parseFuncs(t, name) {
				if fd.Receiver == nil && !hasCtTest(fd.Attrs) {
					helpers[fd.Name] = fd
				}
			}
		}
		for k, ds := range g.decls {
			if !strings.Contains(k, ".") && helpers[k] == nil {
				helpers[k] = ds[0]
			}
		}
		for i, row := range r.tests {
			test, ok := tests[row.test]
			fn := g.decls[r.funcs[i]]
			if !ok || len(fn) == 0 {
				t.Errorf("%s: no `@ct_test` %s, or no function %s, in %s", what, row.test, r.funcs[i], r.pkg)
				continue
			}
			call := r.funcs[i]
			if j := strings.LastIndex(call, "."); j >= 0 {
				call = call[j:]
			}
			if !ctVariesVia(test, fn[0], call, row.input, helpers) {
				t.Errorf("%s: %s does not pass its input on to %s's %s", what, row.test, r.funcs[i], row.input)
			}
		}
		var outside []string
		for _, o := range r.outside {
			if o.stops {
				outside = append(outside, o.name)
			}
		}
		reached, bad := g.uncovered(r.entry, r.funcs, outside)
		all, _ := g.uncovered(r.entry, nil, nil)
		for _, f := range r.funcs {
			if !all[f] {
				t.Errorf("%s: %s is not reached from %s: it is not part of that operation", what, f, r.entry)
			}
		}
		flagged := map[string]bool{}
		for _, b := range bad {
			flagged[b] = true
		}
		accounted := map[string]bool{}
		for _, o := range r.outside {
			accounted[o.name] = true
			short := o.name[strings.LastIndex(o.name, ".")+1:]
			switch {
			case o.reason == "declassify" || o.reason == "public by design":
				if !strings.Contains(para, "`"+short+"`") {
					t.Errorf("%s: %s is put outside the promise as %s, and the package's time paragraph does not name `%s`", what, o.name, o.reason, short)
				}
			case o.reason == "public parts only":
				if len(strings.Fields(o.why)) < 4 {
					t.Errorf("%s: %s is public parts only without the sentence saying what it reads", what, o.name)
				}
			case o.reason == "untimed":
				if !regexp.MustCompile(`#[0-9]+`).MatchString(o.why) {
					t.Errorf("%s: %s is untimed without the issue that will time it", what, o.name)
				}
			case o.reason == "timed in":
				if len(ctTests(t, filepath.Join(stdDir, o.why))) == 0 {
					t.Errorf("%s: %s is timed in %s, which has no `@ct_test`", what, o.name, o.why)
				}
			default:
				t.Errorf("%s: %s has the reason %q, not one of declassify, public by design, public parts only, untimed, timed in", what, o.name, o.reason)
			}
			if !flagged[o.name] && !(o.stops && reached[o.name]) {
				t.Errorf("%s: %s is put outside the promise, and the walk from %s does not find it there: take it out", what, o.name, r.entry)
			}
		}
		for _, b := range bad {
			if !accounted[b] {
				t.Errorf("%s: %s works on a secret outside the row's timed functions: time it, or put it outside the promise with its reason", what, b)
			}
		}
	}
}

// TestCtGraph holds the walk of TestCtPackageCoverage to the way it
// errs: by name, it finds more than the code does, never less, so a
// row that leaves secret work out fails, whatever shape the work takes.
func TestCtGraph(t *testing.T) {
	parse := func(name, src string) *ast.File {
		f, err := parser.ParseFile(name, []byte(src))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return f
	}
	g := newCtGraph()
	g.add(parse("a.dx", `
import "crypto/sha3"

struct Key { s: [32]Secret[u8] }

pub fn op(k: Key) -> int {
    timed(k)
    helper(k.s[0])
    let f = by_value
    discard f(k)
    k.method()
    let mut h = sha3.new256()
    h.update_secret(k.s[..])
    return twice(1)
}

fn timed(k: Key) { }
fn helper(x: Secret[u8]) { }
fn by_value(k: Key) -> int { return 0 }
fn (k: Key) method() { }
fn twice(n: int) -> int { return n }

// A secret passed on through a loop's or a match's binding.
pub fn looped(k: Key) {
    let mut h = sha3.new256()
    for b in k.s { h.write_byte(b) }
}
pub fn matched(o: Option[Key]) {
    let mut h = sha3.new256()
    match o {
        Some(k) => h.absorb_key(k.s[..])
        None    => { }
    }
}
// And through an if let's and a while let's.
pub fn iflet(o: Option[Key]) {
    let mut h = sha3.new256()
    if let Some(k) = o { h.absorb_iflet(k.s[..]) }
}
pub fn whilelet(o: Option[Key]) {
    let mut h = sha3.new256()
    let mut p = o
    while let Some(k) = p {
        h.absorb_whilelet(k.s[..])
        p = None
    }
}
`))
	// A second declaration of twice, as an architecture's file has one:
	// the graph walks both bodies.
	g.add(parse("b.dx", `
fn twice(n: int) -> int { return in_b(n) }
fn in_b(n: int) -> int { return n }
fn (k: Key) also(x: Secret[u8]) { }
`))
	_, bad := g.uncovered("op", []string{"timed"}, nil)
	want := []string{".update_secret", "Key.method", "by_value", "helper"}
	if strings.Join(bad, " ") != strings.Join(want, " ") {
		t.Errorf("a row of op timing only timed leaves out %v, want %v: a helper given the secret, a function called as a value, a method and another package's method on it", bad, want)
	}
	for _, c := range []struct{ entry, want string }{{"looped", ".write_byte"}, {"matched", ".absorb_key"}, {"iflet", ".absorb_iflet"}, {"whilelet", ".absorb_whilelet"}} {
		if _, bad := g.uncovered(c.entry, nil, nil); !slices.Contains(bad, c.want) {
			t.Errorf("%s gives a secret to %s through a binding, and the walk finds %v", c.entry, c.want, bad)
		}
	}
	reached, _ := g.uncovered("op", nil, nil)
	if !reached["in_b"] {
		t.Error("in_b, called by the second twice, is not reached: two functions of one name are one node with both bodies")
	}
	if !g.takesSecret("Key.method") || !g.takesSecret("timed") {
		t.Error("a receiver or a parameter of a struct with a secret field is not seen as a secret")
	}
	if g.takesSecret("twice") {
		t.Error("twice, given an int, is seen as given a secret")
	}
}
