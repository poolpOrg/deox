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

// #1965's shape: a helper in a file that also holds whole-std tests,
// called by two small tests, one through a second helper. A line of the
// helper edits the two; the std tests, which call neither, are not
// edited. A helper named by a method or by a var's initializer edits
// every test of the file, as a change to those would. A test of another
// file that calls the helper is not edited: the unit shares run it
// -short, as every test of the package.
func TestCallers(t *testing.T) {
	src := `package x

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

func wrap() string { return cyclesMode() }

func TestCtStats(t *testing.T) { _ = wrap() }
`
	all := []string{"TestCtCycles", "TestCtStats", "TestStdPackages", "TestStdPackagesEffects"}
	for _, c := range []struct {
		what string
		line int
		want []string
	}{
		{"the helper two small tests reach, one through wrap", 12, []string{"TestCtCycles", "TestCtStats"}},
		{"the helper the std tests call", 9, []string{"TestStdPackages", "TestStdPackagesEffects"}},
		{"a test's own line", 15, []string{"TestCtCycles"}},
		{"a helper a method names", 21, all},
		{"a method", 19, all},
		{"a helper a var's initializer names", 25, all},
		{"a type", 17, all},
	} {
		if got := editedIn(t, src, c.line); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s (line %d): %v, want %v", c.what, c.line, got, c.want)
		}
	}
}

// -kinds: a test whose own func holds a changed line is "own"; one that
// reaches a changed helper alone is "reached" (#2306: a hostBuilds line
// made the whole-std tests edited, and arm64's share ran out of time).
func TestKinds(t *testing.T) {
	src := `package x

import "testing"

func TestStdPackagesEffects(t *testing.T) { hostBuilds(t) }

func TestSmall(t *testing.T) {
	hostBuilds(t)
}

func hostBuilds(t *testing.T) {
	t.Helper()
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x_test.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	// Line 8 is in TestSmall, line 12 in hostBuilds.
	own := editedKinds(fset, f, []int{8, 12})
	if got := edited(fset, f, []int{8, 12}); !reflect.DeepEqual(got, []string{"TestSmall", "TestStdPackagesEffects"}) {
		t.Fatalf("edited: %v", got)
	}
	if !own["TestSmall"] || own["TestStdPackagesEffects"] {
		t.Errorf("own: %v, want TestSmall alone", own)
	}
}
