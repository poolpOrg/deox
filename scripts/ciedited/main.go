// Command ciedited says which tests a change to a _test.go file edits,
// for the quick tier (scripts/ci-quick.sh): given the file and the lines
// the change adds, changes or deletes there, it prints, a line each, the
// Test and Example funcs that hold one of those lines; and every Test
// and Example func of the file when a line is in a helper, a func or a
// type, var or const declaration that is not a test (TestMain and
// methods among them), which the tests may use. A line outside every
// declaration (the package clause, the imports, comments between
// declarations) edits none.
//
//	ciedited FILE LINE...
//	ciedited - LINE...    the file on standard input
//
// It reads the file with go/parser, so a raw string's lines, a deox
// program with its own } and type at column 0, are the test's that
// holds it, which a line-by-line reading cannot tell.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: ciedited FILE|- LINE...")
		os.Exit(2)
	}
	name := os.Args[1]
	var src []byte
	var err error
	if name == "-" {
		src, err = io.ReadAll(os.Stdin)
		name = "stdin.go"
	} else {
		src, err = os.ReadFile(name)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ciedited:", err)
		os.Exit(1)
	}
	var lines []int
	for _, a := range os.Args[2:] {
		n, err := strconv.Atoi(a)
		if err != nil {
			fmt.Fprintln(os.Stderr, "ciedited: not a line number:", a)
			os.Exit(2)
		}
		lines = append(lines, n)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		// A file that does not parse: every test it holds counts,
		// as a reading that cannot place the lines.
		fmt.Fprintln(os.Stderr, "ciedited:", err)
		os.Exit(1)
	}
	for _, n := range edited(fset, f, lines) {
		fmt.Println(n)
	}
}

// isTest reports whether d is a top-level Test or Example func that go
// test runs by name (TestMain is not one, nor Testable).
func isTest(d ast.Decl) (string, bool) {
	fd, ok := d.(*ast.FuncDecl)
	if !ok || fd.Recv != nil {
		return "", false
	}
	n := fd.Name.Name
	if n == "TestMain" {
		return "", false
	}
	for _, prefix := range []string{"Test", "Example"} {
		if testName(n, prefix) {
			return n, true
		}
	}
	return "", false
}

// testName is the testing package's rule: the name is the prefix, or
// the prefix and then a rune that is not a lowercase letter (Testable
// is not a test, Test_x and TestX are).
func testName(name, prefix string) bool {
	if !strings.HasPrefix(name, prefix) {
		return false
	}
	if len(name) == len(prefix) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(name[len(prefix):])
	return !unicode.IsLower(r)
}

// edited returns the tests the lines edit, sorted.
func edited(fset *token.FileSet, f *ast.File, lines []int) []string {
	hit := map[string]bool{}
	var all []string
	helper := false
	for _, d := range f.Decls {
		name, test := isTest(d)
		if test {
			all = append(all, name)
		}
		if gd, ok := d.(*ast.GenDecl); ok && gd.Tok == token.IMPORT {
			continue
		}
		from, to := fset.Position(d.Pos()).Line, fset.Position(d.End()).Line
		for _, l := range lines {
			if l < from || l > to {
				continue
			}
			if test {
				hit[name] = true
			} else {
				helper = true
			}
		}
	}
	var out []string
	if helper {
		out = all
	} else {
		for n := range hit {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}
