package format

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/parser"
)

// Every source file in the repository formats to something that parses
// to the same tree, keeps every comment, and formats to itself.
func TestRoundTrip(t *testing.T) {
	var files []string
	for _, root := range []string{"../../std", "../../examples", "../../bench", "../checker/testdata"} {
		filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() && strings.HasSuffix(path, ".aj") {
				files = append(files, path)
			}
			return nil
		})
	}
	if len(files) < 20 {
		t.Fatalf("found only %d files", len(files))
	}
	for _, path := range files {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		before, comments, err := parser.ParseFileComments(path, src)
		if err != nil {
			continue // an error test, left alone
		}
		out, err := Source(path, src)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		after, comments2, err := parser.ParseFileComments(path, out)
		if err != nil {
			t.Errorf("%s: formatted output does not parse: %v\n%s", path, err, out)
			continue
		}
		if a, b := ast.Sprint(before), ast.Sprint(after); a != b {
			t.Errorf("%s: formatting changed the tree\n--- before\n%s\n--- after\n%s\n--- output\n%s", path, a, b, out)
			continue
		}
		if len(comments) != len(comments2) {
			t.Errorf("%s: %d comments before, %d after\n%s", path, len(comments), len(comments2), out)
			continue
		}
		again, err := Source(path, out)
		if err != nil {
			t.Errorf("%s: second pass: %v", path, err)
			continue
		}
		if string(again) != string(out) {
			t.Errorf("%s: not idempotent\n--- first\n%s\n--- second\n%s", path, out, again)
		}
	}
}
