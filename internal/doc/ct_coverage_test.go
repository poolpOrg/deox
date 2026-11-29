package doc

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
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
	"crypto/x25519.shared",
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

// ctCalls are the names each `@ct_test` function of the package's test
// files calls: f for f(...), and .m for x.m(...). A test calls its own
// package's functions unqualified, so x.f(...) is always a method.
func ctCalls(t *testing.T, dir string) map[string][]string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "*_test.dx"))
	calls := map[string][]string{}
	for _, name := range files {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(name, src)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil || !hasCtTest(fd.Attrs) {
				continue
			}
			var names []string
			walkCalls(reflect.ValueOf(fd.Body), func(c *ast.CallExpr) {
				switch fun := c.Fun.(type) {
				case *ast.Ident:
					names = append(names, fun.Name)
				case *ast.SelectorExpr:
					names = append(names, "."+fun.Sel)
				}
			})
			calls[fd.Name] = names
		}
	}
	return calls
}

func hasCtTest(attrs []*ast.Attr) bool {
	for _, a := range attrs {
		if a.Name == "ct_test" {
			return true
		}
	}
	return false
}

// walkCalls calls visit on every call under v, whatever the node types
// between: the AST has no walker of its own.
func walkCalls(v reflect.Value, visit func(*ast.CallExpr)) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return
		}
		if c, ok := v.Interface().(*ast.CallExpr); ok {
			visit(c)
		}
		walkCalls(v.Elem(), visit)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				walkCalls(v.Field(i), visit)
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			walkCalls(v.Index(i), visit)
		}
	}
}

// TestCtCoverage holds std/crypto to its doc comments (docs/assurance.md,
// step 6): every exported function or method whose doc comment promises
// constant time is called by a `@ct_test` of its package, which `deox
// test -ct` times; and the promises the sketch names are still promises.
func TestCtCoverage(t *testing.T) {
	root := filepath.Join(stdDir, "crypto")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name())
		path := "crypto/" + e.Name()
		promises := ctPromises(t, dir, path)
		if len(promises) == 0 {
			continue
		}
		calls := ctCalls(t, dir)
		for _, p := range promises {
			found[p] = true
			parts := strings.Split(strings.TrimPrefix(p, path+"."), ".")
			want := parts[len(parts)-1]
			if len(parts) == 2 {
				want = "." + want
			}
			var by []string
			for test, names := range calls {
				for _, n := range names {
					if n == want {
						by = append(by, test)
						break
					}
				}
			}
			if len(by) == 0 {
				t.Errorf("%s promises constant time in its doc comment, and no `@ct_test` of %s calls it: add one to %s's tests", p, path, dir)
			}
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
