package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The tests of #1511: deox fix makes no change that is right for one
// target or one file only, and a clean tree gives it nothing to do.

// writeFiles writes name -> text under dir.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, src := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestFixImportsArePackageWide checks that an import is removed only
// when no file of its package names it, whatever target the file is
// built for: an import serves the package, and one file's import of a
// name another file uses is not unused. Before #1511 deox fix removed
// it from the one file and imported it in the other, and on a package
// whose files split by target it did and undid it round after round.
func TestFixImportsArePackageWide(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	writeFiles(t, dir, map[string]string{
		"a.dx": "import \"strings\"\nimport \"math\"\n\nfn helper() -> int => 1\n",
		"b.dx": "fn main() {\n    println(strings.to_upper(\"x\"))\n    println(f\"{helper()} {other()}\")\n}\n",
		// math is named only in a file built for another system.
		"c_wasi.dx":  "@build(os == \"wasi\")\n\nfn other() -> float => math.sqrt(4.0)\n",
		"c_other.dx": "@build(os != \"wasi\")\n\nfn other() -> float => 2.0\n",
	})
	if out, errs, code := cli(t, cache, dir, "", "fix", "-n", "."); code != 0 || out != "" {
		t.Errorf("deox fix -n on a package whose imports are all used: exit %d\n%s%s", code, out, errs)
	}
	// An import no file names is removed, once: a second run has
	// nothing to do.
	writeFiles(t, dir, map[string]string{"d.dx": "import \"encoding/hex\"\n\nfn unused_here() -> int => 2\n"})
	if out, errs, code := cli(t, cache, dir, "", "fix", "."); code != 0 || out != "d.dx:1: Remove the unused import \"encoding/hex\"\n" {
		t.Errorf("deox fix: exit %d\n%s%s", code, out, errs)
	}
	before, _ := os.ReadFile(filepath.Join(dir, "a.dx"))
	if out, errs, code := cli(t, cache, dir, "", "fix", "-n", "."); code != 0 || out != "" {
		t.Errorf("a second deox fix has something to do: exit %d\n%s%s", code, out, errs)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "a.dx")); string(after) != string(before) {
		t.Errorf("a second deox fix changed a.dx:\n%s", after)
	}
}

// TestFixKeepsNamedArms checks that a pattern that names no variant of
// the subject's enum is not rewritten to `_`: the name is most likely a
// variant misspelled or not in scope, and `_` would change what the
// match means. A lower-case name that binds and is never used is still
// written `_`.
func TestFixKeepsNamedArms(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `enum Op {
    Add
    Sub
}

fn prec(o: Op) -> int {
    return match o {
        Add => 1
        Mul => 2
    }
}

fn twice(n: int) -> int {
    return match n {
        0 => 0
        other => 1
    }
}

fn main() {
    println(f"{prec(Op.Add)} {twice(2)}")
}
`
	writeFiles(t, dir, map[string]string{"main.dx": src})
	out, errs, code := cli(t, cache, dir, "", "fix", "-n", "main.dx")
	if code != 1 || strings.Contains(out, "main.dx:9: write _") || !strings.Contains(out, "main.dx:16: write _") {
		t.Errorf("deox fix -n: exit %d\n%s%s", code, out, errs)
	}
}

// TestFixProgramDirectory checks that a directory of programs, each a
// file with its own main, as examples/ is, is fixed program by program:
// checked as one package their declarations collide, and the fixes the
// collisions call for, `_` for every arm of calc.dx's match among them,
// are wrong for each program.
func TestFixProgramDirectory(t *testing.T) {
	cache, root := t.TempDir(), t.TempDir()
	one := `enum Op {
    Add
    Pow
}

fn prec(o: Op) -> int {
    return match o {
        Add => 1
        Pow => 2
    }
}

fn main() {
    println(f"{prec(Op.Pow)}")
}
`
	two := `enum Op {
    Lt
    Gt
}

fn name(o: Op) -> string {
    return match o {
        Lt => "<"
        Gt => ">"
    }
}

fn main() {
    println(name(Op.Gt))
}
`
	writeFiles(t, root, map[string]string{"progs/one.dx": one, "progs/two.dx": two})
	if out, errs, code := cli(t, cache, root, "", "fix", "-n", "./progs/..."); code != 0 || out != "" {
		t.Errorf("deox fix -n ./progs/...: exit %d\n%s%s", code, out, errs)
	}
	if out, errs, code := cli(t, cache, root, "", "check", "./progs/..."); code != 0 {
		t.Errorf("deox check ./progs/...: exit %d\n%s%s", code, out, errs)
	}
}

// TestFixTarget checks deox fix -target: a file built only for another
// system is fixed when that system is named, or with -target all, and
// left alone otherwise.
func TestFixTarget(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	files := map[string]string{
		"main.dx":   "fn main() {\n    println(f\"{count()}\")\n}\n",
		"n_wasi.dx": "@build(os == \"wasi\")\n\nfn count() -> int {\n    var n = 1\n    n += 1\n    return n\n}\n",
		"n_else.dx": "@build(os != \"wasi\")\n\nfn count() -> int => 2\n",
	}
	writeFiles(t, dir, files)
	if out, errs, code := cli(t, cache, dir, "", "fix", "-n", "-target", "linux/amd64", "."); code != 0 || out != "" {
		t.Errorf("deox fix -n -target linux/amd64: exit %d\n%s%s", code, out, errs)
	}
	for _, tgt := range []string{"wasi/wasm32", "all"} {
		if out, errs, code := cli(t, cache, dir, "", "fix", "-n", "-target", tgt, "."); code != 1 || out != "n_wasi.dx:4: Write let mut for var\n" {
			t.Errorf("deox fix -n -target %s: exit %d\n%s%s", tgt, code, out, errs)
		}
	}
	if out, errs, code := cli(t, cache, dir, "", "fix", "-target", "wasi/wasm32", "."); code != 0 {
		t.Fatalf("deox fix -target wasi/wasm32: exit %d\n%s%s", code, out, errs)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "n_wasi.dx")); !strings.Contains(string(got), "    let mut n = 1\n") {
		t.Errorf("n_wasi.dx after the fix:\n%s", got)
	}
}

// TestFixTargetPackageBuilt checks that -target all counts, for a file,
// only the targets that build its package: a test file with no
// condition of its own is not built for a target the package's other
// files all leave out, and that target's lack of a fix does not
// withhold the fix the others agree on (std/os's tests and none/*).
func TestFixTargetPackageBuilt(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	writeFiles(t, dir, map[string]string{
		"lib.dx":      "@build(os == \"linux\" || os == \"darwin\")\n\nimport \"strings\"\n\npub fn one() -> int => strings.to_upper(\"a\").len()\n",
		"lib_test.dx": "@test fn counts() {\n    let n = one()\n    n = 2\n    assert(n == 2 && strings.to_upper(\"b\") == \"B\", \"two\")\n}\n",
	})
	// A target that does not build the package says nothing of its
	// test file: not its fixes, nor its notes (none/*, which has no
	// lib.dx and so no import of strings, would import it).
	out, errs, code := cli(t, cache, dir, "", "fix", "-n", "-target", "all", ".")
	if code != 1 || !strings.Contains(out, "lib_test.dx:2: ") || strings.Contains(out, "Import") || strings.Contains(errs, "right for") {
		t.Errorf("deox fix -n -target all: exit %d\n%s%s", code, out, errs)
	}
}

// TestFixNoneTakesNoTests checks the sweep for a target of the system
// none, which has no test build (#2344): a single-target deox fix leaves
// nothing from test files there, of a package of its own and of std's
// (std/archive's tests import os, and were 254 of the 699 lines none
// left from packages it builds), and examples/mobile/greet, which
// imports task, is not built for none, by its own condition; nor for
// wasi/wasm32, where its exports are JavaScript's and total parks,
// which #2363's condition missed (#2344).
func TestFixNoneTakesNoTests(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	writeFiles(t, dir, map[string]string{
		"lib.dx":      "pub fn one() -> int => 1\n",
		"lib_test.dx": "import \"os\"\n\n@test fn counts() {\n    let ch = chan int(1)\n    ch <- one()\n    assert(os.args().len() > 0, \"args\")\n}\n",
	})
	if out, errs, code := cli(t, cache, dir, "", "fix", "-n", "-target", "none/arm", "."); code != 0 || out != "" || errs != "" {
		t.Errorf("deox fix -n -target none/arm: exit %d\n%s%s", code, out, errs)
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if out, errs, code := cli(t, cache, root, "", "fix", "-n", "-target", "none/arm", "./std/archive/..."); code != 0 || out != "" || errs != "" {
		t.Errorf("deox fix -n -target none/arm ./std/archive/...: exit %d\n%s%s", code, out, errs)
	}
	if out, errs, code := cli(t, cache, root, "", "check", "-target", "none/arm", "./examples/mobile/greet"); code == 0 || !strings.Contains(errs, "no .dx files in ./examples/mobile/greet for none/arm") {
		t.Errorf("deox check -target none/arm ./examples/mobile/greet: exit %d\n%s%s", code, out, errs)
	}
	if out, errs, code := cli(t, cache, root, "", "check", "-target", "wasi/wasm32", "./examples/mobile/greet"); code == 0 || !strings.Contains(errs, "no .dx files in ./examples/mobile/greet for wasi/wasm32") {
		t.Errorf("deox check -target wasi/wasm32 ./examples/mobile/greet: exit %d\n%s%s", code, out, errs)
	}
}

// TestFixOnly checks deox fix -only: only the fixes whose title starts
// with the text given are made.
func TestFixOnly(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := "import \"strings\"\n\nfn main() {\n    var n = 1\n    n += 1\n    println(f\"{n}\")\n}\n"
	writeFiles(t, dir, map[string]string{"main.dx": src})
	if out, errs, code := cli(t, cache, dir, "", "fix", "-only", "Remove the unused import", "main.dx"); code != 0 || out != "main.dx:1: Remove the unused import \"strings\"\n" {
		t.Errorf("deox fix -only: exit %d\n%s%s", code, out, errs)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "main.dx")); !strings.Contains(string(got), "var n = 1") || strings.Contains(string(got), "import") {
		t.Errorf("main.dx after deox fix -only:\n%s", got)
	}
}

// TestFixCleanTree checks that deox fix has nothing to do on the tree,
// on every system the tree is built for (#1511): a fix it would make is
// either a change that belongs in the tree or a wrong fix.
//
// Its status is 1 where an error is left with no fix on every system
// that checks the file (#2331). A program that imports a C header this
// host does not have (llamacpp's llama.h, grid's SDL3/SDL.h: which ones
// depends on the host) leaves the failed import and what follows from
// it; those lines are taken, the header named in the log
// (cleanTreeLeft). Any line of a file with no failed C import fails the
// test: a program that stops checking everywhere is seen.
func TestFixCleanTree(t *testing.T) {
	if testing.Short() {
		t.Skip("checks std on every system")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	out, errs, code := cli(t, t.TempDir(), root, "", "fix", "-n", "-target", "all", "./std/...", "./examples/...")
	if out != "" || code != 0 && code != 1 {
		t.Fatalf("deox fix -n -target all ./std/... ./examples/...: exit %d\n%s%s", code, out, errs)
	}
	taken, refused := cleanTreeLeft(errs)
	for _, l := range taken {
		t.Log(l)
	}
	for _, l := range refused {
		t.Errorf("deox fix -n -target all: a line of a file with no failed C import:\n%s", l)
	}
	if code == 1 && len(taken) == 0 && len(refused) == 0 {
		t.Errorf("deox fix -n -target all: exit 1 with nothing left to say:\n%s", errs)
	}
}

// cleanTreeLeft sorts what deox fix said on stderr, one entry for each
// "deox fix: " line and the lines a message of more than one line
// continues it with (the C compiler's words for a header not found).
// An entry of a file whose own import of a C header failed on this host
// (cannot import "X.h": no header X.h) is taken, with the header named:
// the import's line, and every other line of the file, which follows
// from it. The rest are refused.
func cleanTreeLeft(errs string) (taken, refused []string) {
	var entries []string
	for _, line := range strings.Split(strings.TrimRight(errs, "\n"), "\n") {
		if strings.HasPrefix(line, "deox fix: ") || len(entries) == 0 {
			entries = append(entries, line)
		} else {
			entries[len(entries)-1] += "\n" + line
		}
	}
	fileOf := func(e string) string {
		rest := strings.TrimPrefix(e, "deox fix: ")
		file, _, _ := strings.Cut(rest, ":")
		return file
	}
	missing := map[string]string{} // file: the header it could not import
	for _, e := range entries {
		_, msg, ok := strings.Cut(e, ": no fix for: ")
		if !ok {
			continue
		}
		if h, ok := strings.CutPrefix(msg, `cannot import "`); ok {
			if name, rest, ok := strings.Cut(h, `"`); ok && strings.HasSuffix(name, ".h") && strings.HasPrefix(rest, ": no header "+name) {
				missing[fileOf(e)] = name
			}
		}
	}
	for _, e := range entries {
		if e == "" {
			continue
		}
		if h, ok := missing[fileOf(e)]; ok && strings.Contains(e, ": no fix for: ") {
			taken = append(taken, fmt.Sprintf("%s (%s is not on this host)", e, h))
		} else {
			refused = append(refused, e)
		}
	}
	return taken, refused
}

// TestCleanTreeLeft: what TestFixCleanTree takes. A file whose import of
// a C header failed on this host keeps every line it left, the
// import's message of several lines read as one; a line of a file with
// no failed C import, or whose failed import is of a deox package, is
// refused (#2331: grid's SDL3/SDL.h on a runner without SDL3).
func TestCleanTreeLeft(t *testing.T) {
	errs := strings.Join([]string{
		`deox fix: examples/grid/main.dx:14:1: no fix for: cannot import "SDL3/SDL.h": no header SDL3/SDL.h, beside the package or where clang looks: <stdin>:1:10: fatal error: 'SDL3/SDL.h' file not found`,
		`    1 | #include <SDL3/SDL.h>`,
		`      |          ^~~~~~~~~~~~`,
		`1 error generated.`,
		`deox fix: examples/grid/main.dx:100:19: no fix for: undefined: SDL`,
		`deox fix: examples/grid/main.dx:101:57: no fix for: expected a type argument`,
		`deox fix: examples/other.dx:3:5: no fix for: undefined: x`,
		`deox fix: examples/net.dx:1:1: no fix for: cannot import "os": no .dx files in std/os for none/amd64`,
		`deox fix: examples/net.dx:4:9: no fix for: undefined: os`,
	}, "\n") + "\n"
	taken, refused := cleanTreeLeft(errs)
	if len(taken) != 3 {
		t.Errorf("taken %d, want grid's 3:\n%s", len(taken), strings.Join(taken, "\n"))
	}
	for _, l := range taken {
		if !strings.HasPrefix(l, "deox fix: examples/grid/main.dx:") || !strings.HasSuffix(l, "(SDL3/SDL.h is not on this host)") {
			t.Errorf("taken: %s", l)
		}
	}
	if len(taken) > 0 && !strings.Contains(taken[0], "1 error generated.") {
		t.Errorf("the import's message is not read as one entry: %q", taken[0])
	}
	want := []string{"deox fix: examples/other.dx:3:5:", "deox fix: examples/net.dx:1:1:", "deox fix: examples/net.dx:4:9:"}
	if len(refused) != len(want) {
		t.Fatalf("refused %d, want %d:\n%s", len(refused), len(want), strings.Join(refused, "\n"))
	}
	for i, w := range want {
		if !strings.HasPrefix(refused[i], w) {
			t.Errorf("refused[%d] = %q, want %s...", i, refused[i], w)
		}
	}
}

// TestFixSharedWord checks the break of #608 step 12, part 1: shared is
// a keyword, so a program written before it with x25519.shared,
// x448.shared, ecdh's key.shared or a kernel's tile: shared [N]T no
// longer parses, and deox fix writes agree and group, after which the
// program checks.
func TestFixSharedWord(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `import "crypto/ecdh"
import "crypto/x25519"
import "crypto/x448"
import "gpu"

@kernel(workgroup: 8) fn rotate(i: int, xs: []u32, out: mut []u32, tile: shared [8]u32) {
    let l = gpu.local_index()
    tile[l] = xs[i]
    gpu.barrier()
    out[i] = tile[(l + 1) % 8]
}

fn main() {
    let a = x25519.shared("a secret of thirty-two bytes....", x25519.public_key("another of thirty-two bytes.....") or "") or ""
    let b = x448.shared(a, a) or ""
    let k = ecdh.generate(ecdh.Curve.P256) or return
    let c = k.shared(k.public_key() or "") or ""
    println(f"{a.len()} {b.len()} {c.len()}")
}
`
	writeFiles(t, dir, map[string]string{"main.dx": src})
	if _, _, code := cli(t, cache, dir, "", "check", "main.dx"); code == 0 {
		t.Fatalf("deox check accepts shared as a name")
	}
	out, errs, code := cli(t, cache, dir, "", "fix", "main.dx")
	if code != 0 {
		t.Fatalf("deox fix: exit %d\n%s%s", code, out, errs)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "main.dx"))
	for _, want := range []string{"tile: group [8]u32", "x25519.agree(", "x448.agree(", "k.agree("} {
		if !strings.Contains(string(got), want) {
			t.Errorf("deox fix wrote no %q:\n%s", want, got)
		}
	}
	if out, errs, code := cli(t, cache, dir, "", "check", "main.dx"); code != 0 {
		t.Errorf("deox check after deox fix: exit %d\n%s%s", code, out, errs)
	}
}

// TestFixDropCopy checks the fix of `.copy()` on a value, refused since
// #608 step 9e: deox fix takes `.copy()` out, the receiver kept as it
// was written. A task.Group is a value since step 12, part 6 (its state
// is a sync.Frozen), so a program written before that copied it; after
// the fix it checks.
func TestFixDropCopy(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `import "task"

fn main() {
    let g = task.group()
    let held = g.copy()
    let xs = [1, 2, 3]
    let ys = (xs).copy()
    g.start(fn() {
        if !held.is_cancelled() { println(f"{ys.len()}") }
    })
    g.wait()
}
`
	writeFiles(t, dir, map[string]string{"main.dx": src})
	if _, _, code := cli(t, cache, dir, "", "check", "main.dx"); code == 0 {
		t.Fatalf("deox check accepts .copy() on a value")
	}
	if out, errs, code := cli(t, cache, dir, "", "fix", "main.dx"); code != 0 {
		t.Fatalf("deox fix: exit %d\n%s%s", code, out, errs)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "main.dx"))
	for _, want := range []string{"let held = g\n", "let ys = (xs)\n"} {
		if !strings.Contains(string(got), want) {
			t.Errorf("deox fix wrote no %q:\n%s", want, got)
		}
	}
	if out, errs, code := cli(t, cache, dir, "", "check", "main.dx"); code != 0 {
		t.Errorf("deox check after deox fix: exit %d\n%s%s", code, out, errs)
	}
}

// TestFixSaysNoFix: deox fix's three outcomes (#2331). A file with
// nothing to fix is left as it is, and the status is 0. A file whose
// errors all have a fix is fixed, and the status is 0. A file with an
// error that spells no edit, a pointer builtin called outside unsafe,
// keeps it: deox fix says, for each, that it has no fix, rather than
// nothing at all, makes the fixes it has, and the status is 1, as the
// package still does not check. With several targets an error is said,
// and the status 1, only where every target that checks the file
// leaves it; with one, every error is.
func TestFixSaysNoFix(t *testing.T) {
	const (
		clean   = "fn main() {\n    println(\"hi\")\n}\n"
		fixable = "import \"strings\"\n\nfn main() {\n    println(\"hi\")\n}\n"
		left    = "import \"ffi\"\nimport \"strings\"\n\nfn main() {\n    let p = ffi.ptr_at[u8](16)\n    discard p\n}\n"
	)
	// os has no files for none/amd64: an error of that system only.
	const oneOfThree = "import \"os\"\n\nfn main() {\n    println(os.args().len())\n}\n"
	for _, tc := range []struct {
		name, src, after, says string
		code                   int
		args                   []string
	}{
		{"nothing to fix", clean, clean, "", 0, nil},
		{"all fixed", fixable, "fn main() {\n    println(\"hi\")\n}\n", "", 0, nil},
		{"one left", left, "import \"ffi\"\n\nfn main() {\n    let p = ffi.ptr_at[u8](16)\n    discard p\n}\n",
			"deox fix: main.dx:4:27: no fix for: ffi.ptr_at makes a raw pointer of an integer", 1, nil},
		// With several targets, an error is said where every target
		// that checks the file leaves it, as a fix is made.
		{"left on every target", left, "import \"ffi\"\n\nfn main() {\n    let p = ffi.ptr_at[u8](16)\n    discard p\n}\n",
			"deox fix: main.dx:4:27: no fix for: ffi.ptr_at makes a raw pointer of an integer", 1, []string{"-target", "linux/amd64,linux/arm64,none/amd64"}},
		{"left on one of three", oneOfThree, oneOfThree, "", 0, []string{"-target", "linux/amd64,linux/arm64,none/amd64"}},
		{"left on the one target", oneOfThree, oneOfThree, "deox fix: main.dx:1:1: no fix for: cannot import \"os\"", 1, []string{"-target", "none/amd64"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache, dir := t.TempDir(), t.TempDir()
			path := filepath.Join(dir, "main.dx")
			if err := os.WriteFile(path, []byte(tc.src), 0o644); err != nil {
				t.Fatal(err)
			}
			_, errs, code := cli(t, cache, dir, "", append(append([]string{"fix"}, tc.args...), "main.dx")...)
			if code != tc.code {
				t.Errorf("deox fix: exit %d, want %d\n%s", code, tc.code, errs)
			}
			if tc.says == "" && strings.Contains(errs, "no fix for") || tc.says != "" && !strings.Contains(errs, tc.says) {
				t.Errorf("deox fix: want %q on stderr, which says:\n%s", tc.says, errs)
			}
			if b, _ := os.ReadFile(path); string(b) != tc.after {
				t.Errorf("main.dx after deox fix:\n%s\nwant:\n%s", b, tc.after)
			}
		})
	}
}
