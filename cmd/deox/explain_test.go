package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestExplain checks deox explain (SPEC §10, #608 step 15): the copies
// of testdata/explain/copies.dx, one a line with its place, what is
// copied, its type and why, and none for a value that is lent or whose
// copy is its last use; the parameters a body keeps, the bounds it asks
// and the adapters of testdata/explain/inferred.dx, each with the line
// that decided it, and none for what the source writes; the copies of
// testdata/explain/loopcopy.dx that a change in the same loop forces,
// with what each turn costs, and none where the copy ends before the
// change, a field is read, or the change is after the loop; those of
// testdata/explain/rmwcopy.dx that are read, changed and written back
// in one loop, and none written back after it or elsewhere; the
// pattern bindings of testdata/explain/narrows.dx that take the name of
// the local their subject is (#1479); a program that
// makes none; a stored closure that changes its own copy of a
// capture; one that does not check; and the usage.
func TestExplain(t *testing.T) {
	cache := t.TempDir()
	for _, name := range []string{"copies", "inferred", "loopcopy", "rmwcopy", "narrows", "returned", "firstchange", "copyprobe"} {
		want, err := os.ReadFile(filepath.Join("testdata", "explain", name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		if out, errs, code := cli(t, cache, filepath.Join("testdata", "explain"), "", "explain", name+".dx"); code != 0 || out != string(want) {
			t.Errorf("deox explain %s.dx: exit %d\n%s%s\nwant\n%s", name, code, out, errs, want)
		}
	}
	dir := t.TempDir()
	write := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Lent to a call, and moved at its last use: nothing to list.
	write("none.dx", "fn size(xs: List[string]) -> int => xs.len()\n\nfn main() {\n    let xs = [f\"a{1}\"]\n    let n = size(xs)\n    let ys = xs\n    println(f\"{n} {ys.len()}\")\n}\n")
	if out, errs, code := cli(t, cache, dir, "", "explain", "none.dx"); code != 0 || out != "nothing is decided that the source does not write\n" {
		t.Errorf("deox explain none.dx: exit %d\n%s%s", code, out, errs)
	}
	// A shared T copied where it is taken (#608 step 12, part 2): an
	// increment, not a buffer's copy, so not listed as a copy; a let of
	// one says that the two names reach one object (step 15), and its
	// copies into a list say nothing.
	write("handles.dx", "struct Node {\n    v: int\n}\n\nfn main() {\n    let a = shared Node{ v: 1 }\n    let b = a\n    let xs = [shared Node][a, b]\n    println(f\"{a.v} {b.v} {xs.len()}\")\n}\n")
	if out, errs, code := cli(t, cache, dir, "", "explain", "handles.dx"); code != 0 || out != "handles.dx:7:9: b is a copy of the handle a, an increment: both reach one Node, so a change through either is seen through the other\n" {
		t.Errorf("deox explain handles.dx: exit %d\n%s%s", code, out, errs)
	}
	// The same through a named handle type, which is copied as the
	// handle it names (#2153).
	write("namedhandles.dx", "type NodeRef = shared Node\n\nstruct Node {\n    v: int\n}\n\nfn main() {\n    let a = shared Node{ v: 1 } as NodeRef\n    let b = a\n    println(f\"{(a as shared Node).v} {(b as shared Node).v}\")\n}\n")
	if out, errs, code := cli(t, cache, dir, "", "explain", "namedhandles.dx"); code != 0 || out != "namedhandles.dx:9:9: b is a copy of the handle a, an increment: both reach one Node, so a change through either is seen through the other\n" {
		t.Errorf("deox explain namedhandles.dx: exit %d\n%s%s", code, out, errs)
	}
	// A sync.Frozen's copy moves an atomic count (#608 step 12, part 6):
	// listed, unlike a shared T's.
	write("frozen.dx", "import \"sync\"\n\nfn main() {\n    let f = sync.frozen([1, 2, 3])\n    let g = f\n    println(f\"{f.get().len()} {g.get().len()}\")\n}\n")
	if out, errs, code := cli(t, cache, dir, "", "explain", "frozen.dx"); code != 0 || out != "frozen.dx:5:13: f, a sync.Frozen[List[int]], is copied to bind to g\n" {
		t.Errorf("deox explain frozen.dx: exit %d\n%s%s", code, out, errs)
	}
	// A stored closure that changes its own copy, never read outside
	// after it (#1416): allowed, and listed.
	write("tick.dx", "fn main() {\n    let mut count = 0\n    let mut tick = fn() -> int {\n        count += 1\n        return count\n    }\n    println(f\"{tick()} {tick()}\")\n}\n")
	if out, errs, code := cli(t, cache, dir, "", "explain", "tick.dx"); code != 0 || !strings.Contains(out, "tick.dx:3:20: this closure changes its own copy of count, of type int: it is stored, not passed to a borrowed parameter, so the change is not seen outside it") {
		t.Errorf("deox explain tick.dx: exit %d\n%s%s", code, out, errs)
	}
	write("bad.dx", "fn main() {\n    println(nowhere)\n}\n")
	if out, errs, code := cli(t, cache, dir, "", "explain", "bad.dx"); code != 1 || out != "" || !strings.Contains(errs, "undefined: nowhere") {
		t.Errorf("deox explain bad.dx: exit %d\n%s%s", code, out, errs)
	}
	if _, errs, code := cli(t, cache, dir, "", "explain"); code != 2 || !strings.Contains(errs, "usage: deox explain PATH") {
		t.Errorf("deox explain: exit %d\n%s", code, errs)
	}
}

// TestExplainCopiesRun ties what deox explain says of a shared buffer's
// copy to the program as it runs (#608 step 15): copyprobe.dx, whose
// notes TestExplain checks, reads the buffers' addresses around each
// change explain names. The control shows that a probe copies a buffer
// still shared; each case then shows, by the address of the side that
// keeps the buffer read first, that the change explain names made the
// copy, and by the other side's, that it moved. Under both backends.
func TestExplainCopiesRun(t *testing.T) {
	backends := []string{"-backend=c"}
	if _, err := exec.LookPath("clang"); err == nil {
		backends = append(backends, "-backend=llvm")
	}
	cache := t.TempDir()
	want := "control: true\ncopy side: true true\nsource side: true true\nstruct field: true true\nother field: true true\nby method: true true\n"
	for _, backend := range backends {
		if out, errs, code := cli(t, cache, filepath.Join("testdata", "explain"), "", "run", backend, "copyprobe.dx"); code != 0 || out != want {
			t.Errorf("deox run %s copyprobe.dx: exit %d\n%s%s\nwant\n%s", backend, code, out, errs, want)
		}
	}
}
