package main

import (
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
	return edited(fset, f, lines)
}

// A raw string holding a deox program, with its own } and type at
// column 0, belongs to the test that holds it; a backquote in a "…"
// string or a rune moves nothing; a helper's line, TestMain's or a
// type's edits every test; the package clause and the imports none.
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
		{"a helper", 26, all},
		{"TestMain", 6, all},
		{"a type", 28, all},
		{"an Example", 31, []string{"ExampleKept"}},
		{"Testable, a helper by the testing package's rule", 34, all},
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
