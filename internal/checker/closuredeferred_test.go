package checker

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

// TestClosureDeferredCells is the table of a deferred read of what an
// escaping closure changes in its copy (SPEC §2.9, "Closures"; #1416,
// #2155, #2231): an onexit or onerror written above the closure runs
// when its block ends, after the closure, and reads the variable where
// the change never shows. Each deferred form is crossed with every kind
// of capture and every way to change it that TestClosureChangeCells
// lists; each cell is a program of its own, checked.
//
// testdata/closuredeferred.golden holds two columns per cell: main,
// what the checker said at the merge base of #2231's fix (8be714524,
// written once and kept), and head, what it says now, which the test
// compares against. A deferred read that runs after the closure has the
// outcome of the plain read after it (the stored-read cell of
// TestClosureChangeCells), and the controls, a deferred read whose
// block ends before the closure is made and a closure passed to a
// borrowed parameter, keep main's outcome.
//
// DEOX_CLOSURE_DEFERRED=head rewrites the head column from this
// checker, =main the main column (run in a tree with the old checker).
func TestClosureDeferredCells(t *testing.T) {
	// In parallel (#2352): its golden is its own file, written once at its end; a Check shares no state (TestConcurrent).
	t.Parallel()
	const golden = "testdata/closuredeferred.golden"
	type cell struct{ form, kind, op string }
	var cells []cell
	for _, f := range deferredForms {
		for _, k := range closureKinds {
			for _, o := range closureOps {
				cells = append(cells, cell{f.name, k.name, o.name})
			}
		}
	}
	got := map[cell]string{}
	for _, c := range cells {
		_, errs := Check(Config{StdRoot: stdRoot}, "cell.dx", []byte(deferredCellProgram(c.form, c.kind, c.op)))
		got[c] = closureCellOutcome(errs)
	}
	type row struct{ main, head string }
	want := map[cell]row{}
	if data, err := os.ReadFile(golden); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			f := strings.Split(line, "|")
			if len(f) != 3 {
				t.Fatalf("%s: malformed line %q", golden, line)
			}
			for i := range f {
				f[i] = strings.TrimSpace(f[i])
			}
			k := strings.Fields(f[0])
			if len(k) != 3 {
				t.Fatalf("%s: malformed cell %q", golden, f[0])
			}
			want[cell{k[0], k[1], k[2]}] = row{f[1], f[2]}
		}
	}
	if col := os.Getenv("DEOX_CLOSURE_DEFERRED"); col != "" {
		var b strings.Builder
		b.WriteString("# form kind op | main | head: TestClosureDeferredCells (closuredeferred_test.go)\n")
		for _, c := range cells {
			r := want[c]
			switch col {
			case "main":
				r.main = got[c]
			case "head":
				r.head = got[c]
			default:
				t.Fatalf("DEOX_CLOSURE_DEFERRED=%s: want main or head", col)
			}
			fmt.Fprintf(&b, "%s %s %s | %s | %s\n", c.form, c.kind, c.op, r.main, r.head)
		}
		if err := os.WriteFile(golden, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	var changed []string
	for _, c := range cells {
		r, ok := want[c]
		if !ok {
			t.Errorf("%v: no row in %s", c, golden)
			continue
		}
		if got[c] != r.head {
			t.Errorf("%s %s %s: %s, the golden head column says %s\n%s", c.form, c.kind, c.op, got[c], r.head, deferredCellProgram(c.form, c.kind, c.op))
		}
		var f deferredForm
		for _, x := range deferredForms {
			if x.name == c.form {
				f = x
			}
		}
		if f.after {
			// Read after the closure: as the plain read after it is.
			_, errs := Check(Config{StdRoot: stdRoot}, "cell.dx", []byte(closureCellProgram("stored-read", c.kind, c.op)))
			if plain := closureCellOutcome(errs); r.head == "ok" && plain == "copy" || r.head == "copy" && plain != "copy" {
				t.Errorf("%s %s %s: %s, and the plain read after the closure says %s", c.form, c.kind, c.op, r.head, plain)
			}
		} else if r.main != r.head {
			t.Errorf("%s %s %s: a control, main says %s and the head %s", c.form, c.kind, c.op, r.main, r.head)
		}
		if r.main != r.head {
			// A cell main refused for another reason (a mut argument
			// through a handle) gains #1416's refusal beside it, as the
			// plain read after the closure has it.
			if r.head != "copy" {
				t.Errorf("%s %s %s: %s -> %s; the only change is a deferred read newly refused as #1416's shape", c.form, c.kind, c.op, r.main, r.head)
			}
			changed = append(changed, fmt.Sprintf("%s %s %s: %s -> %s", c.form, c.kind, c.op, r.main, r.head))
		}
	}
	sort.Strings(changed)
	for _, s := range changed {
		t.Log(s)
	}
}

// A deferred form: where the onexit or onerror stands against the
// closure, and whether its read runs after the closure is made.
type deferredForm struct {
	name  string
	after bool
	tmpl  string
}

var deferredForms = []deferredForm{
	// Above the closure, in its block.
	{"onexit", true, "    onexit println(f\"{READ}\")\n    let mut f = fn() { OP }\n    f()\n"},
	{"onerror", true, "    onerror println(f\"{READ}\")\n    let mut f = fn() { OP }\n    f()\n"},
	// Above it, with the closure made in a block inside.
	{"onexit-outer", true, "    onexit println(f\"{READ}\")\n    if c_on {\n        let mut f = fn() { OP }\n        f()\n    }\n"},
	// The deferred read inside a closure passed to a borrowed
	// parameter, which reads the variable where it lies.
	{"onexit-passed-read", true, "    onexit run(fn() { println(f\"{READ}\") })\n    let mut f = fn() { OP }\n    f()\n"},
	// Controls: the onexit's block ends before the closure is made, and
	// a closure passed to a borrowed parameter, which changes the
	// variable itself.
	{"onexit-inner", false, "    if c_on {\n        onexit println(f\"{READ}\")\n    }\n    let mut f = fn() { OP }\n    f()\n"},
	{"onexit-passed", false, "    onexit println(f\"{READ}\")\n    run(fn() { OP })\n"},
}

// deferredCellProgram is TestClosureChangeCells' program for a kind and
// an operation, in a function that returns a Result, so that onerror
// has an exit to run on.
func deferredCellProgram(form, kind, op string) string {
	var f deferredForm
	for _, x := range deferredForms {
		if x.name == form {
			f = x
		}
	}
	var k closureKind
	for _, x := range closureKinds {
		if x.name == kind {
			k = x
		}
	}
	var o closureOp
	for _, x := range closureOps {
		if x.name == op {
			o = x
		}
	}
	body := o.tmpl
	switch {
	case op == "assign":
		body = k.whole
	case op == "drop":
	case k.place == "":
		body = "if let Some(p) = c { " + strings.ReplaceAll(o.tmpl, "P", "p") + " }"
	default:
		body = strings.ReplaceAll(o.tmpl, "P", k.place)
	}
	work := strings.ReplaceAll(strings.ReplaceAll(f.tmpl, "OP", body), "READ", k.read)
	return closureCellPrelude + "fn work(c_on: bool) -> int! {\n    " + k.decl + "\n" + work + "    return Ok(1)\n}\n\n" +
		"fn main() {\n    match work(true) {\n        Ok(v)  => println(f\"{v}\")\n        Err(e) => println(e.message())\n    }\n}\n"
}
