// Package editors holds what editors need for deox, and no Go
// code but these tests, which keep the tree-sitter grammar and the
// query files honest against the compiler's own sources.
package editors

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/token"
)

const grammarDir = "tree-sitter-deox"

// maxQuery bounds a grammar or query file the tests read.
const maxQuery = 1 << 20

// corpus is every directory whose .dx files the compiler accepts, so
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

// errCorpus is the fixtures a compiler stage refuses: the checker's,
// refused for their types, and the parser's. Each that the Go parser
// takes still has to parse here, since an editor shows it as written
// (#2165); errSyntax names those that cannot.
var errCorpus = []string{
	"internal/checker/testdata/err",
	"internal/parser/testdata/errors",
}

// errSyntax is the fixtures of errCorpus that tree-sitter does not
// parse: each is a deliberate syntax error, which the Go parser refuses
// too (TestTreeSitterParsesTheTree checks that both ways).
var errSyntax = map[string]bool{
	"internal/checker/testdata/err/borrowmut.dx":     true,
	"internal/checker/testdata/err/fnptrattr.dx":     true,
	"internal/checker/testdata/err/secretvariant.dx": true,
	"internal/checker/testdata/err/selectdiscard.dx": true,
	"internal/checker/testdata/err/toplevelimpl.dx":  true,
	"internal/checker/testdata/err/typeconst.dx":     true,
	"internal/checker/testdata/err/weakkeyword.dx":   true,
	"internal/parser/testdata/errors/message01.dx":   true,
	"internal/parser/testdata/errors/message02.dx":   true,
	"internal/parser/testdata/errors/message03.dx":   true,
	"internal/parser/testdata/errors/message06.dx":   true,
	"internal/parser/testdata/errors/message07.dx":   true,
	"internal/parser/testdata/errors/message08.dx":   true,
	"internal/parser/testdata/errors/message09.dx":   true,
	"internal/parser/testdata/errors/message10.dx":   true,
	"internal/parser/testdata/errors/message11.dx":   true,
	"internal/parser/testdata/errors/message12.dx":   true,
	"internal/parser/testdata/errors/message13.dx":   true,
	"internal/parser/testdata/errors/message14.dx":   true,
	"internal/parser/testdata/errors/message15.dx":   true,
	"internal/parser/testdata/errors/message20.dx":   true,
	"internal/parser/testdata/errors/message21.dx":   true,
	"internal/parser/testdata/errors/message23.dx":   true,
	"internal/parser/testdata/errors/message27.dx":   true,
	"internal/parser/testdata/errors/message28.dx":   true,
	"internal/parser/testdata/errors/message30.dx":   true,
	"internal/parser/testdata/errors/message31.dx":   true,
	"internal/parser/testdata/errors/message32.dx":   true,
	"internal/parser/testdata/errors/message33.dx":   true,
	"internal/parser/testdata/errors/message34.dx":   true,
	"internal/parser/testdata/errors/message35.dx":   true,
	"internal/parser/testdata/errors/message36.dx":   true,
	"internal/parser/testdata/errors/message37.dx":   true,
	"internal/parser/testdata/errors/message38.dx":   true,
	"internal/parser/testdata/errors/message39.dx":   true,
	"internal/parser/testdata/errors/message40.dx":   true,
	"internal/parser/testdata/errors/message41.dx":   true,
	"internal/parser/testdata/errors/message42.dx":   true,
	"internal/parser/testdata/errors/message45.dx":   true,
	"internal/parser/testdata/errors/message46.dx":   true,
	"internal/parser/testdata/errors/message47.dx":   true,
	"internal/parser/testdata/errors/message48.dx":   true,
	"internal/parser/testdata/errors/message49.dx":   true,
	"internal/parser/testdata/errors/recovery.dx":    true,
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
	words := []string{"with", "from", "in", "link", "borrow", "where",
		"type", "struct", "enum", "interface", "import", "unit"}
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
		got := readSmall(t, filepath.Join("zed", "languages", "deox", name))
		if got != want {
			t.Errorf("zed/languages/deox/%s differs from %s/queries/%s: copy the grammar's over it", name, grammarDir, name)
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
	return runIn(t, ts, grammarDir, args...)
}

// runIn is run in the grammar directory dir, with the parser built into
// libDir(dir). A command that loads the parser (test, parse, query)
// fails the test if no parser is in that directory afterwards: a
// tree-sitter that ignores TREE_SITTER_LIBDIR would have loaded the
// shared one, whichever grammar built it.
func runIn(t *testing.T, ts, dir string, args ...string) (string, error) {
	t.Helper()
	lib := libDir(t, ts, dir)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, ts, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TREE_SITTER_LIBDIR="+lib)
	out, err := cmd.CombinedOutput()
	if len(args) > 0 && (args[0] == "test" || args[0] == "parse" || args[0] == "query") {
		if _, serr := os.Stat(filepath.Join(lib, "deox.so")); serr != nil {
			t.Fatalf("tree-sitter %s built no parser in %s: does this tree-sitter ignore TREE_SITTER_LIBDIR? (%v)\n%s", args[0], lib, serr, out)
		}
	}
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

// libKeep is how long a parser directory nobody has used is kept.
const libKeep = 21 * 24 * time.Hour

// libName is the name of a directory libDir makes: nothing else under
// its root is ever removed.
var libName = regexp.MustCompile(`^[0-9a-f]{16}$`)

var (
	libMu   sync.Mutex
	libDirs = map[string]string{}
)

// libDir is where tree-sitter keeps the parser it builds from the
// grammar in dir: <root>/<hash>, the hash of tree-sitter's version and
// the parser's sources. tree-sitter's own default,
// ~/.cache/tree-sitter/lib/deox.so, is keyed by the language's name
// alone and rebuilt only when src/parser.c or src/scanner.c is newer
// than it: a checkout whose sources are older than another checkout's
// last build would run that other grammar's parser, and pass or fail
// on it. Another tree-sitter gets another directory, so the check in
// runIn sees a fresh one.
//
// root is tree-sitter/ in the checkout's own git directory (a worktree
// has its own, removed with it), else deox/tree-sitter/ in the user's
// cache. The directory in use is touched, and the others under root
// that nobody has used for libKeep are removed when it is first asked
// for.
func libDir(t *testing.T, ts, dir string) string {
	t.Helper()
	libMu.Lock()
	defer libMu.Unlock()
	if lib, ok := libDirs[dir]; ok {
		return lib
	}
	version, err := exec.Command(ts, "--version").Output()
	if err != nil {
		t.Fatalf("tree-sitter --version: %v", err)
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s\n", bytes.TrimSpace(version))
	names, err := filepath.Glob(filepath.Join(dir, "src", "tree_sitter", "*.h"))
	if err != nil {
		t.Fatalf("%v", err)
	}
	names = append([]string{filepath.Join(dir, "src", "parser.c"), filepath.Join(dir, "src", "scanner.c")}, names...)
	for _, name := range names {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("%v", err)
		}
		fmt.Fprintf(h, "%s %d\n", filepath.Base(name), len(b))
		h.Write(b)
	}
	root := libRoot(t)
	lib := filepath.Join(root, hex.EncodeToString(h.Sum(nil))[:16])
	if err := os.MkdirAll(lib, 0o755); err != nil {
		t.Fatalf("%v", err)
	}
	now := time.Now()
	if err := os.Chtimes(lib, now, now); err != nil {
		t.Fatalf("%v", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("%v", err)
	}
	for _, e := range entries {
		if !e.IsDir() || !libName.MatchString(e.Name()) || filepath.Join(root, e.Name()) == lib {
			continue
		}
		if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > libKeep {
			if err := os.RemoveAll(filepath.Join(root, e.Name())); err != nil {
				t.Logf("%v", err)
			}
		}
	}
	libDirs[dir] = lib
	return lib
}

// libRoot is the directory libDir keeps its parsers under.
func libRoot(t *testing.T) string {
	t.Helper()
	if out, err := exec.Command("git", "rev-parse", "--absolute-git-dir").Output(); err == nil {
		if gd := strings.TrimSpace(string(out)); gd != "" {
			return filepath.Join(gd, "tree-sitter")
		}
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatalf("tree-sitter's library directory: %v", err)
	}
	return filepath.Join(cache, "deox", "tree-sitter")
}

// TestTreeSitterLibDirPerGrammar builds two grammars that differ in
// src/parser.c alone: each gets its own parser, and running the first
// again neither rebuilds it nor loads the second's.
func TestTreeSitterLibDirPerGrammar(t *testing.T) {
	ts := treeSitter(t)
	other := filepath.Join(t.TempDir(), grammarDir)
	if err := os.CopyFS(other, os.DirFS(grammarDir)); err != nil {
		t.Fatalf("%v", err)
	}
	parser := filepath.Join(other, "src", "parser.c")
	b, err := os.ReadFile(parser)
	if err != nil {
		t.Fatalf("%v", err)
	}
	if err := os.WriteFile(parser, append(b, "\n// another grammar (editors_test.go)\n"...), 0o644); err != nil {
		t.Fatalf("%v", err)
	}
	sample := filepath.Join(t.TempDir(), "a.dx")
	if err := os.WriteFile(sample, []byte("fn main() {}\n"), 0o644); err != nil {
		t.Fatalf("%v", err)
	}
	parse := func(dir string) os.FileInfo {
		t.Helper()
		if out, err := runIn(t, ts, dir, "parse", "--quiet", sample); err != nil {
			t.Fatalf("tree-sitter parse in %s: %v\n%s", dir, err, out)
		}
		info, err := os.Stat(filepath.Join(libDir(t, ts, dir), "deox.so"))
		if err != nil {
			t.Fatalf("%v", err)
		}
		return info
	}
	first := parse(grammarDir)
	second := parse(other)
	if libDir(t, ts, grammarDir) == libDir(t, ts, other) {
		t.Fatalf("two grammars share %s", libDir(t, ts, other))
	}
	again := parse(grammarDir)
	if !again.ModTime().Equal(first.ModTime()) || again.Size() != first.Size() {
		t.Errorf("the first grammar's parser changed (%v %d bytes, was %v %d bytes) after the second's was built (%v)",
			again.ModTime(), again.Size(), first.ModTime(), first.Size(), second.ModTime())
	}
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

// TestTreeSitterParsesTheTree parses every .dx file the compiler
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
			if !d.IsDir() && strings.HasSuffix(path, ".dx") {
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
			t.Errorf("%s: no .dx files: has the directory moved?", dir)
		}
		t.Logf("%s: %d files", dir, n)
	}
	// The err fixtures: each the Go parser takes joins the list; each
	// in errSyntax must exist, and both parsers must refuse it: a
	// fixture fixed, or a grammar that comes to parse it, leaves the
	// list.
	listed := map[string]bool{}
	var syntax []string
	for _, dir := range errCorpus {
		n := 0
		paths, err := filepath.Glob(filepath.Join("..", dir, "*.dx"))
		if err != nil {
			t.Fatalf("%v", err)
		}
		for _, path := range paths {
			rel := filepath.ToSlash(filepath.Join(dir, filepath.Base(path)))
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v", err)
			}
			_, perr := parser.ParseFile(path, src)
			if errSyntax[rel] {
				listed[rel] = true
				if perr == nil {
					t.Errorf("%s is in errSyntax, but the Go parser takes it: remove it there, and tree-sitter must parse it", rel)
				}
				abs, err := filepath.Abs(path)
				if err != nil {
					t.Fatalf("%v", err)
				}
				syntax = append(syntax, abs)
				continue
			}
			abs, err := filepath.Abs(path)
			if err != nil {
				t.Fatalf("%v", err)
			}
			files = append(files, abs)
			n++
		}
		if n == 0 {
			t.Errorf("%s: no .dx files: has the directory moved?", dir)
		}
		t.Logf("%s: %d files, %d left out as syntax errors", dir, n, len(paths)-n)
	}
	for rel := range errSyntax {
		if !listed[rel] {
			t.Errorf("errSyntax names %s, which is no .dx file of errCorpus", rel)
		}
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
		t.Fatalf("tree-sitter parse (%v): expected %q, got:\n%s\n(an err fixture that is a deliberate syntax error, which the Go parser refuses, goes in errSyntax)", err, want, out)
	}
	t.Logf("%d files parse with no ERROR and no MISSING node", len(files))

	// Each errSyntax file must give tree-sitter an ERROR or MISSING
	// node too; --quiet names each such file, so one it does not name
	// parsed.
	list = filepath.Join(t.TempDir(), "syntax")
	if err := os.WriteFile(list, []byte(strings.Join(syntax, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("%v", err)
	}
	out, _ = run(t, ts, "parse", "--quiet", "--stat", "--paths", list)
	want = fmt.Sprintf("Total parses: %d; successful parses: 0; failed parses: %d;", len(syntax), len(syntax))
	if !strings.Contains(out, want) {
		top, err := filepath.Abs("..")
		if err != nil {
			t.Fatalf("%v", err)
		}
		for _, abs := range syntax {
			if !strings.Contains(out, abs) {
				rel, err := filepath.Rel(top, abs)
				if err != nil {
					rel = abs
				}
				t.Errorf("%s is in errSyntax, but tree-sitter parses it: remove it there", filepath.ToSlash(rel))
			}
		}
		t.Fatalf("tree-sitter parse of errSyntax: expected %q, got:\n%s", want, out)
	}
	t.Logf("%d errSyntax files give an ERROR or MISSING node", len(syntax))
}

// TestTreeSitterQueries compiles every query file against the grammar,
// the ones written for Helix and for Zed included.
func TestTreeSitterQueries(t *testing.T) {
	ts := treeSitter(t)
	sample, err := filepath.Abs(filepath.Join("..", "examples", "tar.dx"))
	if err != nil {
		t.Fatalf("%v", err)
	}
	var queries []string
	for _, dir := range []string{filepath.Join(grammarDir, "queries"), filepath.Join("zed", "languages", "deox")} {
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
