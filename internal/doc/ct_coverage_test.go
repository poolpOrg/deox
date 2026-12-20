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
		switch fun := c.Fun.(type) {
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
// the parameter or another binding, is not one. A test that fixes the input the table names and varies another
// one fails this: what #1862 found ML-KEM's first timing test doing.
func ctVaries(test, fn *ast.FuncDecl, call, input string) bool {
	if len(test.Params) != 1 {
		return false
	}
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
	binds := map[string]int{test.Params[0].Name: 1}
	walkNodes(reflect.ValueOf(test.Body), func(n any) bool {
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
		if !banned[test.Params[0].Name] {
			tainted[test.Params[0].Name] = true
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
			walkNodes(reflect.ValueOf(test.Body), func(n any) bool {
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
		walkNodes(reflect.ValueOf(test.Body), func(n any) bool {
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
	walkCalls(reflect.ValueOf(test.Body), func(c *ast.CallExpr) {
		var recv ast.Expr
		switch fun := c.Fun.(type) {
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
	return ok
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
