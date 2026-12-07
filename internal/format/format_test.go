package format

import (
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/lexer"
	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/token"
)

var update = flag.Bool("update", false, "rewrite the golden files from what the formatter prints")

// sources lists the .dx files under root, in a stable order.
func sources(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() && strings.HasSuffix(path, ".dx") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	return files
}

// roundTrip checks what must hold of any file that parses: the output
// parses to the same tree, keeps every comment, and formats to itself.
// It returns the output, or nil when src does not parse.
func roundTrip(t *testing.T, path string, src []byte) []byte {
	t.Helper()
	before, comments, err := parser.ParseFileComments(path, src)
	if err != nil {
		return nil // an error test, left alone
	}
	out, err := Source(path, src)
	if err != nil {
		t.Errorf("%s: %v", path, err)
		return nil
	}
	after, comments2, err := parser.ParseFileComments(path, out)
	if err != nil {
		t.Errorf("%s: formatted output does not parse: %v\n%s", path, err, out)
		return nil
	}
	canonArms(reflect.ValueOf(before))
	canonArms(reflect.ValueOf(after))
	if a, b := ast.Sprint(before), ast.Sprint(after); a != b {
		t.Errorf("%s: formatting changed the tree\n--- before\n%s\n--- after\n%s\n--- output\n%s", path, a, b, out)
		return nil
	}
	if len(comments) != len(comments2) {
		t.Errorf("%s: %d comments before, %d after\n%s", path, len(comments), len(comments2), out)
		return nil
	}
	for i := range comments {
		if comments[i].Text != comments2[i].Text {
			t.Errorf("%s: comment %d was %q and is now %q", path, i, comments[i].Text, comments2[i].Text)
			return nil
		}
	}
	// A block comment written before something on its line stays before
	// it (SYNTAX §20b): what follows it on its line is the same token.
	was, now := beforeTokens(src, comments), beforeTokens(out, comments2)
	for i, tok := range was {
		if now[i] != tok {
			t.Errorf("%s: comment %d, %s, stood before %s and now before %s\n%s", path, i, comments[i].Text, tok, orEnd(now[i]), out)
			return nil
		}
	}
	again, err := Source(path, out)
	if err != nil {
		t.Errorf("%s: second pass: %v", path, err)
		return nil
	}
	if string(again) != string(out) {
		t.Errorf("%s: not idempotent\n--- first\n%s\n--- second\n%s", path, out, again)
		return nil
	}
	return out
}

// beforeTokens is, for each block comment on one line that has code
// after it on that line, by the comment's index, the token that follows
// it there; a closing delimiter is not counted.
func beforeTokens(src []byte, comments []lexer.Comment) map[int]string {
	var toks []token.Token
	lx := lexer.New(src)
	for {
		tok := lx.Next()
		if tok.Kind == token.EOF {
			break
		}
		if tok.Kind != token.NEWLINE {
			toks = append(toks, tok)
		}
	}
	out := map[int]string{}
	for i, c := range comments {
		if !c.Block || strings.Contains(c.Text, "\n") {
			continue
		}
		end := token.Pos{Line: c.Pos.Line, Col: c.Pos.Col + len(c.Text)}
		for _, tok := range toks {
			if tok.Pos.Line < end.Line || tok.Pos.Line == end.Line && tok.Pos.Col < end.Col {
				continue
			}
			// One before a closer goes to the end of the last element's
			// line when the list is broken, the closer below it.
			if tok.Pos.Line == end.Line && tok.Kind != token.RPAREN && tok.Kind != token.RBRACK && tok.Kind != token.RBRACE {
				out[i] = tok.String()
			}
			break
		}
	}
	return out
}

func orEnd(s string) string {
	if s == "" {
		return "the end of its line"
	}
	return s
}

// Every source file in the repository formats to something that parses
// to the same tree, keeps every comment, and formats to itself: the
// canonical trees, and the driver's test programs, the code of the
// documentation and the site's snippets, which need not be canonical
// but must survive a `deox fmt`.
func TestRoundTrip(t *testing.T) {
	var files []string
	for _, root := range append(treeRoots(t), "../../cmd", "../../docs", "../../htdocs") {
		files = append(files, sources(t, root)...)
	}
	if len(files) < 20 {
		t.Fatalf("found only %d files", len(files))
	}
	for _, path := range files {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		roundTrip(t, path, src)
	}
}

// The awkward shapes under testdata/roundtrip, as written and not as the
// formatter would write them (.dxin, so that TestTreeIsFormatted leaves
// them alone): comments inside signatures, expressions, calls and match
// arms, stacked attributes, long chains and nested closures, braces in
// plain, interpolated and raw strings, tabs and non-ASCII text, `=>`
// bodies that are a match or a block, trailing commas, and a file with
// no final newline; and each again with CRLF line ends, made here since
// the repository checks text out with LF (.gitattributes). Each must
// round-trip. Where a comment lands on its line is not asserted, only
// that it is kept, in order.
func TestRoundTripAwkward(t *testing.T) {
	files, err := filepath.Glob("testdata/roundtrip/*.dxin")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 6 {
		t.Fatalf("found only %d files", len(files))
	}
	for _, path := range files {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		crlf := []byte(strings.ReplaceAll(string(src), "\n", "\r\n"))
		for _, text := range [][]byte{src, crlf} {
			if roundTrip(t, path, text) == nil && !t.Failed() {
				t.Errorf("%s does not parse", path)
			}
		}
	}
}

// Each rule of SYNTAX.md §20b has a pair under testdata/golden: NAME.input
// is formatted and compared with NAME.dx, which must also format to
// itself. Run with -update to rewrite the .dx files, and read the diff.
func TestGolden(t *testing.T) {
	inputs, err := filepath.Glob("testdata/golden/*.input")
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) == 0 {
		t.Fatal("no golden inputs")
	}
	for _, in := range inputs {
		golden := strings.TrimSuffix(in, ".input") + ".dx"
		t.Run(filepath.Base(golden), func(t *testing.T) {
			src, err := os.ReadFile(in)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := parser.ParseFileComments(in, src); err != nil {
				t.Fatalf("the input does not parse: %v", err)
			}
			out := roundTrip(t, in, src)
			if out == nil {
				return
			}
			if *update {
				if err := os.WriteFile(golden, out, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if string(out) != string(want) {
				t.Errorf("%s formats to\n%s\n--- want\n%s", in, out, want)
			}
			if again := roundTrip(t, golden, want); again != nil && string(again) != string(want) {
				t.Errorf("%s is not in canonical form: it formats to\n%s", golden, again)
			}
		})
	}
}

// A source that already holds the bytes the printer would mark its
// columns with is formatted with others.
func TestMarksAvoidSource(t *testing.T) {
	src := "fn f() {\n    a()     // one \x01\n    bb() // two \x02\n}\n"
	want := "fn f() {\n    a()   // one \x01\n    bb()  // two \x02\n}\n"
	out, err := Source("marks.dx", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

// treeRoots are the directories whose .dx files are expected to be in
// canonical form: the library, the examples, the benchmarks, and the
// test data of every package, and the tasks of the reference eval.
func treeRoots(t *testing.T) []string {
	t.Helper()
	roots := []string{"../../std", "../../examples", "../../bench", "../../tools", "../refeval/tasks"}
	data, err := filepath.Glob("../*/testdata")
	if err != nil {
		t.Fatal(err)
	}
	return append(roots, data...)
}

// The tree is in canonical form: `deox fmt` would change no file.
// Files under a testdata/err directory are deliberately odd and exempt,
// as is any file that does not parse.
func TestTreeIsFormatted(t *testing.T) {
	var stale []string
	for _, root := range treeRoots(t) {
		for _, path := range sources(t, root) {
			if strings.Contains(filepath.ToSlash(path), "/testdata/err/") {
				continue
			}
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			out, err := Source(path, src)
			if err != nil {
				continue
			}
			if string(out) != string(src) {
				stale = append(stale, path)
			}
		}
	}
	if len(stale) > 0 {
		t.Errorf("%d files are not formatted; run `deox fmt` on:\n%s", len(stale), strings.Join(stale, "\n"))
	}
}

// canonArms writes every match arm whose body is a block of one
// statement as the formatter may print it, without the braces (#835): an
// expression as itself, an assignment or a send as a bare block. The
// two are one tree to the checker; the formatter changes the one into
// the other.
func canonArms(v reflect.Value) {
	switch v.Kind() {
	case reflect.Interface, reflect.Ptr:
		if v.IsNil() {
			return
		}
		if arm, ok := v.Interface().(*ast.MatchArm); ok {
			if be, ok := arm.Body.(*ast.BlockExpr); ok && len(be.Block.Stmts) == 1 {
				if es, ok := be.Block.Stmts[0].(*ast.ExprStmt); ok {
					arm.Body = es.X
				} else {
					be.Bare = true
				}
			}
		}
		canonArms(v.Elem())
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				canonArms(v.Field(i))
			}
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			canonArms(v.Index(i))
		}
	}
}
