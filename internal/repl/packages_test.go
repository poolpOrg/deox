package repl

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// runSessionIn is runSession with the session's directory given, so
// that a test can put a module manifest and packages of its own there.
func runSessionIn(t *testing.T, dir, in string) (string, string) {
	t.Helper()
	root, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	s := New(checker.Config{StdRoot: root}, dir)
	s.noFast = true
	files := t.TempDir()
	out, err := os.Create(filepath.Join(files, "out"))
	if err != nil {
		t.Fatal(err)
	}
	errs, err := os.Create(filepath.Join(files, "errs"))
	if err != nil {
		t.Fatal(err)
	}
	s.Start(compiler(t), out, errs)
	Run(s, strings.NewReader(in), out, errs, false, nil)
	out.Close()
	errs.Close()
	o, _ := os.ReadFile(out.Name())
	e, _ := os.ReadFile(errs.Name())
	return string(o), string(e)
}

// TestPackageStateAcrossInputs: an imported package's values are the
// session's, not each input's. Each input's unit had its own copy of
// every package's values, so log.set_level in one input was not seen
// by the next, which logged at the level the package starts with. Here
// log is first imported by a later input, after one that ran without it.
func TestPackageStateAcrossInputs(t *testing.T) {
	in := `let a = 1
import "log"
log.set_stamped(false)
log.set_level(log.Level.Debug)
log.debug("seen at debug")
log.set_level(log.Level.Error)
log.info("not seen at info")
log.error("seen at error")
`
	out, errs := runSession(t, in)
	if !strings.Contains(errs, "seen at debug") || !strings.Contains(errs, "seen at error") || strings.Contains(errs, "not seen at info") {
		t.Errorf("the level set in one input was not the next's:\nout:\n%s\nerrs:\n%s", out, errs)
	}
	// Unstamped, as the earlier input set it: no line begins with a year.
	for _, l := range strings.Split(errs, "\n") {
		if strings.HasPrefix(l, "20") {
			t.Errorf("a line is stamped, though an earlier input turned stamps off: %q\n%s", l, errs)
		}
	}
}

// TestPackageStateReset: :reset starts a new host, whose packages are
// fresh: the level an input set before it is gone.
func TestPackageStateReset(t *testing.T) {
	in := `import "log"
log.set_stamped(false)
log.set_level(log.Level.Error)
log.info("not seen before the reset")
:reset
import "log"
log.set_stamped(false)
log.info("seen after the reset")
`
	out, errs := runSession(t, in)
	if strings.Contains(errs, "not seen before the reset") || !strings.Contains(errs, "seen after the reset") {
		t.Errorf("the package was not fresh after :reset:\nout:\n%s\nerrs:\n%s", out, errs)
	}
}

// TestPackageInitPanics: a package's initialiser that panics ends the
// host, as any panic does, and is not taken as having run: the next
// input runs it again in the new host, and panics again, rather than
// reading the package's values as zeros.
func TestPackageInitPanics(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, text string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("deox.mod", "module example.com/replinit\n")
	write("boom/boom.dx", `/// What the package's initialiser computes, which panics.
pub let answer: int = compute()

fn compute() -> int {
    panic("the initialiser panics")
}
`)
	in := `import "example.com/replinit/boom"
boom.answer
boom.answer
`
	out, errs := runSessionIn(t, dir, in)
	if n := strings.Count(errs, "panic: the initialiser panics"); n != 2 {
		t.Errorf("want the initialiser's panic in each of the two inputs, got %d:\nout:\n%s\nerrs:\n%s", n, out, errs)
	}
	if strings.Contains(out, "int = 0") {
		t.Errorf("a value of a package whose initialiser panicked was read as zero:\n%s", out)
	}
}

// A package's value that holds the heap, a list behind a lock (a
// package-level let mut may hold only scalars), grown by a later input
// than the one that made it, then read, cleared and grown again: each
// unit works on what an earlier unit allocated, in the host's storage.
func TestPackageHeapAcrossInputs(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, text string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("deox.mod", "module example.com/replheap\n")
	write("names/names.dx", `import "sync"

let names = sync.mutex([string][])

pub fn add(s: string) => names.lock(fn(l: mut List[string]) { l.push(s) })

/// Adds n names, which grows the list past what it had.
pub fn fill(n: int) {
    for i in 0..n {
        add(f"x{i}")
    }
}

pub fn count() -> int => names.get(fn(l: mut List[string]) -> int => l.len())

pub fn last() -> string => names.get(fn(l: mut List[string]) -> string => l[l.len() - 1])

pub fn clear() => names.lock(fn(l: mut List[string]) { l.clear() })
`)
	in := `import "example.com/replheap/names"
names.add("first")
names.fill(40)
println(f"count {names.count()} last {names.last()}")
names.clear()
names.add("again")
println(f"count {names.count()} last {names.last()}")
`
	out, errs := runSessionIn(t, dir, in)
	first := strings.Index(out, "count 41 last x39")
	again := strings.Index(out, "count 1 last again")
	if first < 0 || again < first {
		t.Errorf("want the list grown across inputs, then cleared and grown again:\nout:\n%s\nerrs:\n%s", out, errs)
	}
	if strings.Contains(errs, "panic") {
		t.Errorf("a panic:\n%s", errs)
	}
}
