// Command ciedited says which tests a change to a _test.go file edits,
// for the quick tier (scripts/ci-quick.sh): given the file and the lines
// the change adds, changes or deletes there, it prints, a line each, the
// Test and Example funcs that hold one of those lines. A line in a
// helper, a top-level func that is not a test, edits the file's tests
// that reach it: those that name it, or name a helper of the file that
// does (#1965: one helper's line in internal/testrun's testrun_test.go
// ran the whole-std tests the file also holds, which call no part of
// it). Tests in the package's other files that reach it are not edited:
// a changed _test.go puts its package in the unit shares, where they run
// -short, skips allowed, as every test of the package does; main runs
// them whole. (Following the callers through the package's files made
// one line of cmd/deox's driver helper edit 258 tests, run whole and
// unskipped.) A line in what a name cannot follow edits every Test and
// Example func of the file, as before: a type, var or const
// declaration, TestMain, an init func, a method (an interface may reach
// it), or a helper that one of those names. A line outside every
// declaration (the package clause, the imports, comments between
// declarations) edits none.
//
//	ciedited FILE LINE...
//	ciedited - LINE...    the file on standard input
//	ciedited -kinds FILE|- LINE...
//
// With -kinds each line is the test and how the change reaches it:
// "own" when a changed line is in the test's func, "reached" when only
// a helper it calls changed, or a declaration a name cannot follow
// (scripts/ci-quick.sh leaves a reached test whose time is past the
// share's to main and the heavy part, #2306's TestStdPackagesEffects).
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
	args := os.Args[1:]
	kinds := false
	if len(args) > 0 && args[0] == "-kinds" {
		kinds = true
		args = args[1:]
	}
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "usage: ciedited [-kinds] FILE|- LINE...")
		os.Exit(2)
	}
	name := args[0]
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
	for _, a := range args[1:] {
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
	own := editedKinds(fset, f, lines)
	for _, n := range edited(fset, f, lines) {
		switch {
		case !kinds:
			fmt.Println(n)
		case own[n]:
			fmt.Println(n, "own")
		default:
			fmt.Println(n, "reached")
		}
	}
}

// editedKinds returns the tests of f that hold one of the lines in
// their own func: the rest of what edited returns reach a change.
func editedKinds(fset *token.FileSet, f *ast.File, lines []int) map[string]bool {
	own := map[string]bool{}
	for _, d := range f.Decls {
		name, test := isTest(d)
		if !test {
			continue
		}
		from, to := fset.Position(d.Pos()).Line, fset.Position(d.End()).Line
		for _, l := range lines {
			if l >= from && l <= to {
				own[name] = true
			}
		}
	}
	return own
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

// edited returns the tests the lines of f edit, sorted.
func edited(fset *token.FileSet, f *ast.File, lines []int) []string {
	hit := map[string]bool{}
	var all []string
	whole := false
	var helpers []string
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
			switch {
			case test:
				hit[name] = true
			case isHelper(d):
				helpers = append(helpers, d.(*ast.FuncDecl).Name.Name)
			default:
				whole = true
			}
		}
	}
	if !whole && len(helpers) > 0 {
		tests, reachedOther := callers(f, helpers)
		if reachedOther {
			whole = true
		}
		for _, n := range tests {
			hit[n] = true
		}
	}
	var out []string
	if whole {
		for _, n := range all {
			hit[n] = true
		}
	}
	for n := range hit {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// isHelper reports whether d is a top-level func a name graph can
// follow: not a test, not TestMain, not init, not a method.
func isHelper(d ast.Decl) bool {
	fd, ok := d.(*ast.FuncDecl)
	if !ok || fd.Recv != nil {
		return false
	}
	if _, test := isTest(d); test {
		return false
	}
	return fd.Name.Name != "TestMain" && fd.Name.Name != "init"
}

// callers returns the tests of f that reach one of the helpers, naming
// it or a helper of f that does, and whether something a name graph
// cannot follow names one of them on the way (a method, TestMain, an
// init, a var or const or type declaration): then every test of f
// counts, as for a change there.
func callers(f *ast.File, helpers []string) (tests []string, other bool) {
	// uses[x]: the top-level declarations whose bodies name x; a
	// helper's own name in its declaration is not a use.
	type decl struct {
		name   string
		test   bool
		helper bool
	}
	uses := map[string][]decl{}
	for _, d := range f.Decls {
		if gd, ok := d.(*ast.GenDecl); ok && gd.Tok == token.IMPORT {
			continue
		}
		var me decl
		if fd, ok := d.(*ast.FuncDecl); ok {
			me.name = fd.Name.Name
		}
		_, me.test = isTest(d)
		me.helper = isHelper(d)
		seen := map[string]bool{}
		ast.Inspect(d, func(n ast.Node) bool {
			if fd, ok := n.(*ast.FuncDecl); ok && fd == d {
				// Not the declaration's own name.
				if fd.Recv != nil {
					ast.Inspect(fd.Recv, func(m ast.Node) bool { return visit(m, seen) })
				}
				if fd.Type != nil {
					ast.Inspect(fd.Type, func(m ast.Node) bool { return visit(m, seen) })
				}
				if fd.Body != nil {
					ast.Inspect(fd.Body, func(m ast.Node) bool { return visit(m, seen) })
				}
				return false
			}
			return visit(n, seen)
		})
		for x := range seen {
			uses[x] = append(uses[x], me)
		}
	}
	done := map[string]bool{}
	queue := append([]string(nil), helpers...)
	found := map[string]bool{}
	for len(queue) > 0 {
		h := queue[0]
		queue = queue[1:]
		if done[h] {
			continue
		}
		done[h] = true
		for _, u := range uses[h] {
			switch {
			case u.test:
				found[u.name] = true
			case u.helper:
				queue = append(queue, u.name)
			default:
				other = true
			}
		}
	}
	for n := range found {
		tests = append(tests, n)
	}
	sort.Strings(tests)
	return tests, other
}

// visit records an identifier's name in seen.
func visit(n ast.Node, seen map[string]bool) bool {
	if id, ok := n.(*ast.Ident); ok {
		seen[id.Name] = true
	}
	return true
}
