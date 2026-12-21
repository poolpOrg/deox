package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func editedIn(t *testing.T, src string, lines ...int) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x_test.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	return edited(fset, f, nil, lines)
}

// A raw string holding a deox program, with its own } and type at
// column 0, belongs to the test that holds it; a backquote in a "…"
// string or a rune moves nothing; a helper's line edits the tests that
// call it, an unused helper's none; TestMain's or a type's edits every
// test; the package clause and the imports none.
func TestCases(t *testing.T) {
	src := `package x

import "testing"

func TestMain(m *testing.M) {
	m.Run()
}

func TestBounds(t *testing.T) {
	src := ` + "`" + `
fn main() {
}
type X = int
` + "`" + `
	check(t, src)
}

func TestTick(t *testing.T) { _ = "` + "`" + `" }

func TestRune(t *testing.T) {
	_ = '` + "`" + `'
	_ = "` + "```" + `"
}

func check(t *testing.T, s string) {
}

type kept int

func ExampleKept() {
}

func Testable() {
}
`
	all := []string{"ExampleKept", "TestBounds", "TestRune", "TestTick"}
	for _, c := range []struct {
		what string
		line int
		want []string
	}{
		{"a column-0 } in a raw string", 12, []string{"TestBounds"}},
		{"a type line in a raw string", 13, []string{"TestBounds"}},
		{"the line after the raw string", 15, []string{"TestBounds"}},
		{"a one-line test with a backquote in a string", 18, []string{"TestTick"}},
		{"a backquote rune and a ``` string", 21, []string{"TestRune"}},
		{"the test after them", 22, []string{"TestRune"}},
		{"a helper", 26, []string{"TestBounds"}},
		{"TestMain", 6, all},
		{"a type", 28, all},
		{"an Example", 31, []string{"ExampleKept"}},
		{"Testable, an unused helper by the testing package's rule", 34, nil},
		{"the import", 3, nil},
		{"the package clause", 1, nil},
		{"TestMain's closing brace", 7, all},
		{"a blank line between decls", 8, nil},
	} {
		if got := editedIn(t, src, c.line); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s (line %d): %v, want %v", c.what, c.line, got, c.want)
		}
	}
}

// In the files whose backquotes defeated a line-by-line reading (in
// strings, runes and ``` sequences), each test's func line, and the
// line after it, edit that test alone.
func TestRepositoryFiles(t *testing.T) {
	funcLine := regexp.MustCompile(`^func ((Test|Example)[A-Za-z0-9_]*)\(`)
	for _, name := range []string{
		"internal/cgen/alloc_test.go",
		"mentions_test.go",
		"internal/doc/doc_test.go",
		"internal/checker/cmdlit_test.go",
		"internal/tutorial/reference_test.go",
		"internal/tutorial/tutorial_test.go",
	} {
		src, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for i, l := range strings.Split(string(src), "\n") {
			m := funcLine.FindStringSubmatch(l)
			if m == nil || m[1] == "TestMain" {
				continue
			}
			n++
			if got := editedIn(t, string(src), i+1, i+2); !reflect.DeepEqual(got, []string{m[1]}) {
				t.Errorf("%s:%d: %v, want [%s]", name, i+1, got, m[1])
			}
		}
		if n == 0 {
			t.Errorf("%s: no tests found", name)
		}
	}
}

func parseAll(t *testing.T, fset *token.FileSet, srcs ...string) []*ast.File {
	t.Helper()
	var out []*ast.File
	for i, src := range srcs {
		f, err := parser.ParseFile(fset, fmt.Sprintf("f%d_test.go", i), src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, f)
	}
	return out
}

// #1965's shape: a helper in a file that also holds whole-std tests,
// called by two small tests, one of them in another file of the
// package and through a second helper. A line of the helper edits the
// two; the std tests, which call neither, are not run. A helper named
// by a method, by TestMain or by a var's initializer edits every test
// of the file, as a change to those would.
func TestCallers(t *testing.T) {
	edit := `package x

import "testing"

func TestStdPackages(t *testing.T) { runStd(t) }

func TestStdPackagesEffects(t *testing.T) { runStd(t) }

func runStd(t *testing.T) {}

func cyclesMode() string {
	return "cycles"
}

func TestCtCycles(t *testing.T) { _ = cyclesMode() }

type counter struct{}

func (counter) read() string { return viaMethod() }

func viaMethod() string { return "" }

var fromVar = viaVar()

func viaVar() int { return 0 }
`
	other := `package x

import "testing"

func wrap() string { return cyclesMode() }

func TestCtStats(t *testing.T) { _ = wrap() }

func TestUnrelated(t *testing.T) {}
`
	all := []string{"TestCtCycles", "TestStdPackages", "TestStdPackagesEffects"}
	for _, c := range []struct {
		what string
		line int
		want []string
	}{
		{"the helper two small tests reach", 12, []string{"TestCtCycles", "TestCtStats"}},
		{"the helper the std tests call", 9, []string{"TestStdPackages", "TestStdPackagesEffects"}},
		{"a test's own line", 15, []string{"TestCtCycles"}},
		{"a helper a method names", 21, all},
		{"a method", 19, all},
		{"a helper a var's initializer names", 25, all},
		{"a type", 17, all},
	} {
		fset := token.NewFileSet()
		files := parseAll(t, fset, edit, other)
		if got := edited(fset, files[0], files[1:], []int{c.line}); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s (line %d): %v, want %v", c.what, c.line, got, c.want)
		}
	}
}

// An external test file (package x_test) calls an exported helper of
// x's own _test.go files, the export_test.go idiom: it is one of the
// package's files for the graph, and its tests are the helper's
// callers.
func TestCallersExternal(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"x", "x", true}, {"x", "x_test", true}, {"x_test", "x", true}, {"x", "y_test", false}, {"x", "y", false}} {
		if got := samePackage(c.a, c.b); got != c.want {
			t.Errorf("samePackage(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
	edit := `package x

func Exported() int {
	return 1
}
`
	ext := `package x_test

import "testing"

func TestExt(t *testing.T) { _ = x.Exported() }
`
	fset := token.NewFileSet()
	files := parseAll(t, fset, edit, ext)
	if got := edited(fset, files[0], files[1:], []int{4}); !reflect.DeepEqual(got, []string{"TestExt"}) {
		t.Errorf("an exported helper's line: %v, want [TestExt]", got)
	}
}
