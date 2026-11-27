// Package editors holds what editors need for aljunalang, and no Go
// code but these tests, which keep the tree-sitter grammar and the
// query files honest against the compiler's own sources.
package editors

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/poolpOrg/aljunalang/internal/token"
)

const grammarDir = "tree-sitter-aljuna"

// maxQuery bounds a grammar or query file the tests read.
const maxQuery = 1 << 20

// corpus is every directory whose .aj files the compiler accepts, so
// the grammar must parse them without an ERROR or a MISSING node.
// internal/checker/testdata/err is left out: what is refused there may
// be refused for its syntax.
var corpus = []string{
	"std",
	"examples",
	"bench",
	"docs/tutorial/code",
	"internal/checker/testdata/ok",
}

func readSmall(t *testing.T, path string) string {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("%v", err)
	}
	if info.Size() > maxQuery {
		t.Fatalf("%s: %d bytes, more than a query file should be", path, info.Size())
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v", err)
	}
	return string(b)
}

// TestGrammarKnowsEveryKeyword fails when the lexer has a keyword that
// grammar.js does not mention: a word added to the language reaches
// the grammar in the same change, or this says which one did not.
func TestGrammarKnowsEveryKeyword(t *testing.T) {
	grammar := readSmall(t, filepath.Join(grammarDir, "grammar.js"))
	words := []string{"with", "from", "in", "link", "borrow", "default", "where",
		"type", "struct", "enum", "interface", "import"}
	for k := token.Kind(0); k < 200; k++ {
		if k.IsKeyword() {
			words = append(words, k.String())
		}
	}
	if len(words) < 40 {
		t.Fatalf("found %d keywords in internal/token, expected more than 40: has the table moved?", len(words))
	}
	for _, w := range words {
		if w == "var" {
			// Reserved only so that the compiler can say it is spelled
			// mut; no program parses with it.
			continue
		}
		if !strings.Contains(grammar, "'"+w+"'") {
			t.Errorf("grammar.js has no '%s': the lexer knows it as a keyword (internal/token)", w)
		}
	}
}

// TestZedQueriesAreTheGrammars holds Zed's copies of the queries to the
// grammar's: Zed reads them from the extension, not from the grammar.
func TestZedQueriesAreTheGrammars(t *testing.T) {
	for _, name := range []string{"highlights.scm", "injections.scm"} {
		want := readSmall(t, filepath.Join(grammarDir, "queries", name))
		got := readSmall(t, filepath.Join("zed", "languages", "aljuna", name))
		if got != want {
			t.Errorf("zed/languages/aljuna/%s differs from %s/queries/%s: copy the grammar's over it", name, grammarDir, name)
		}
	}
}

// treeSitter returns the tree-sitter command line tool, or skips: the
// tests below need it, and a C compiler for it to build the parser.
func treeSitter(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("tree-sitter")
	if err != nil {
		t.Skip("tree-sitter is not installed (npm install -g tree-sitter-cli)")
	}
	return path
}

// run runs tree-sitter in the grammar's directory and returns what it
// printed, less the lines about a configuration file it does not need.
func run(t *testing.T, ts string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, ts, args...)
	cmd.Dir = grammarDir
	out, err := cmd.CombinedOutput()
	var kept []string
	for _, line := range strings.Split(string(out), "\n") {
		switch {
		case strings.Contains(line, "You have not configured any parser directories"),
			strings.HasPrefix(line, "Please run `tree-sitter init-config`"),
			strings.HasPrefix(line, "configuration file to indicate"),
			strings.HasPrefix(line, "language grammars."):
			continue
		}
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, "\n")), err
}

// TestTreeSitterCorpus runs the grammar's own tests: the trees under
// test/corpus and the highlights under test/highlight.
func TestTreeSitterCorpus(t *testing.T) {
	ts := treeSitter(t)
	out, err := run(t, ts, "test")
	if err != nil {
		t.Fatalf("tree-sitter test: %v\n%s", err, out)
	}
}

// TestTreeSitterParsesTheTree parses every .aj file the compiler
// accepts and fails on any ERROR or MISSING node.
func TestTreeSitterParsesTheTree(t *testing.T) {
	ts := treeSitter(t)
	var files []string
	for _, dir := range corpus {
		n := 0
		root := filepath.Join("..", dir)
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() && strings.HasSuffix(path, ".aj") {
				abs, err := filepath.Abs(path)
				if err != nil {
					return fmt.Errorf("%s: %w", path, err)
				}
				files = append(files, abs)
				n++
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walking %s: %v", dir, err)
		}
		if n == 0 {
			t.Errorf("%s: no .aj files: has the directory moved?", dir)
		}
		t.Logf("%s: %d files", dir, n)
	}
	list := filepath.Join(t.TempDir(), "paths")
	if err := os.WriteFile(list, []byte(strings.Join(files, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("%v", err)
	}
	// --quiet prints one line for each file whose tree has an error,
	// and --stat the totals.
	out, err := run(t, ts, "parse", "--quiet", "--stat", "--paths", list)
	want := fmt.Sprintf("Total parses: %d; successful parses: %d; failed parses: 0;", len(files), len(files))
	if !strings.Contains(out, want) {
		if len(out) > 8000 {
			out = out[:8000] + "\n..."
		}
		t.Fatalf("tree-sitter parse (%v): expected %q, got:\n%s", err, want, out)
	}
	t.Logf("%d files parse with no ERROR and no MISSING node", len(files))
}

// TestTreeSitterQueries compiles every query file against the grammar,
// the ones written for Helix and for Zed included.
func TestTreeSitterQueries(t *testing.T) {
	ts := treeSitter(t)
	sample, err := filepath.Abs(filepath.Join("..", "examples", "tar.aj"))
	if err != nil {
		t.Fatalf("%v", err)
	}
	var queries []string
	for _, dir := range []string{filepath.Join(grammarDir, "queries"), filepath.Join("zed", "languages", "aljuna")} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() && strings.HasSuffix(path, ".scm") {
				queries = append(queries, path)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walking %s: %v", dir, err)
		}
	}
	if len(queries) < 8 {
		t.Fatalf("found %d query files, expected at least 8", len(queries))
	}
	for _, q := range queries {
		abs, err := filepath.Abs(q)
		if err != nil {
			t.Fatalf("%v", err)
		}
		out, err := run(t, ts, "query", abs, sample)
		if err != nil {
			t.Errorf("%s does not compile: %v\n%s", q, err, firstLines(out, 10))
		}
	}
}

// TestTreeSitterParserIsCurrent regenerates the parser and compares it
// with the one committed under src/, which editors build without ever
// running the generator. Another release of tree-sitter writes another
// parser.c, so this only speaks when the installed one is the release
// that wrote it.
func TestTreeSitterParserIsCurrent(t *testing.T) {
	ts := treeSitter(t)
	const wrote = "0.27."
	version, err := run(t, ts, "--version")
	if err != nil {
		t.Fatalf("tree-sitter --version: %v", err)
	}
	if !regexp.MustCompile(`^tree-sitter ` + regexp.QuoteMeta(wrote)).MatchString(version) {
		t.Skipf("src/parser.c was written by tree-sitter %sx and this is %q", wrote, version)
	}
	dir := t.TempDir()
	grammar, err := filepath.Abs(filepath.Join(grammarDir, "grammar.js"))
	if err != nil {
		t.Fatalf("%v", err)
	}
	out, err := run(t, ts, "generate", "--abi", "14", "--output", dir, grammar)
	if err != nil {
		t.Fatalf("tree-sitter generate: %v\n%s", err, out)
	}
	for _, name := range []string{"parser.c", "grammar.json", "node-types.json"} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("%v", err)
		}
		want, err := os.ReadFile(filepath.Join(grammarDir, "src", name))
		if err != nil {
			t.Fatalf("%v", err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("src/%s is not what grammar.js generates: run `tree-sitter generate --abi 14` in editors/%s and commit src/", name, grammarDir)
		}
	}
}

func firstLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = append(lines[:n], "...")
	}
	return strings.Join(lines, "\n")
}
