package checker

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestClosureChangeCells is the table of what a closure may change of what
// it captures (SPEC §2.9, "Closures"; #1416, #2155): every way to change
// something through a capture, crossed with every kind of capture and the
// three forms a closure takes, each cell a program of its own, checked.
//
// testdata/closurecells.golden holds two columns per cell: main, what the
// checker said at the merge base of #2155's fix (6a5d2043e's checker,
// written once and kept), and head, what it says now, which the test
// compares against. A cell main accepts stays accepted at the head unless
// it is the assignment of the whole captured variable, the shape #2155
// refuses: the test checks that too, so a refusal the rule adds anywhere
// else fails here and not in a user's program.
//
// DEOX_CLOSURE_CELLS=head rewrites the head column from this checker,
// =main the main column (run in a tree with the old checker).
func TestClosureChangeCells(t *testing.T) {
	// In parallel (#2352): its golden is its own file, written once at its end; a Check shares no state (TestConcurrent).
	t.Parallel()
	const golden = "testdata/closurecells.golden"
	type cell struct{ form, kind, op string }
	var cells []cell
	for _, f := range closureForms {
		for _, k := range closureKinds {
			for _, o := range closureOps {
				cells = append(cells, cell{f.name, k.name, o.name})
			}
		}
	}
	got := map[cell]string{}
	for _, c := range cells {
		src := closureCellProgram(c.form, c.kind, c.op)
		_, errs := Check(Config{StdRoot: stdRoot}, "cell.dx", []byte(src))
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
	if col := os.Getenv("DEOX_CLOSURE_CELLS"); col != "" {
		var b strings.Builder
		b.WriteString("# form kind op | main | head: TestClosureChangeCells (closurecells_test.go)\n")
		for _, c := range cells {
			r := want[c]
			switch col {
			case "main":
				r.main = got[c]
			case "head":
				r.head = got[c]
			default:
				t.Fatalf("DEOX_CLOSURE_CELLS=%s: want main or head", col)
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
			t.Errorf("%s %s %s: %s, the golden head column says %s\n%s", c.form, c.kind, c.op, got[c], r.head, closureCellProgram(c.form, c.kind, c.op))
		}
		if r.main == "ok" && r.head != "ok" && c.op != "assign" {
			t.Errorf("%s %s %s: main accepts it and the head says %s; only the assignment of the whole capture is newly refused (#2155)", c.form, c.kind, c.op, r.head)
		}
		if r.main != r.head {
			changed = append(changed, fmt.Sprintf("%s %s %s: %s -> %s", c.form, c.kind, c.op, r.main, r.head))
		}
	}
	sort.Strings(changed)
	for _, s := range changed {
		t.Log(s)
	}
}

// closureCellOutcome is a cell's outcome: ok; copy, the refusal of
// #1416's shape; or another error, the first, without its position.
func closureCellOutcome(errs []*Error) string {
	if len(errs) == 0 {
		return "ok"
	}
	for _, e := range errs {
		if strings.Contains(e.Msg, "keeps its own copy of it") {
			return "copy"
		}
	}
	msg := closureCellNum.ReplaceAllString(errs[0].Msg, "N")
	if i := strings.IndexAny(msg, ";:("); i > 0 {
		msg = msg[:i]
	}
	return "other: " + strings.TrimSpace(msg)
}

var closureCellNum = regexp.MustCompile(`\d+`)

type closureForm struct{ name, tmpl string }

// The three forms: stored and the variable read after it, stored and
// not read after, passed to a borrowed parameter and read after.
var closureForms = []closureForm{
	{"stored-read", "    let mut f = fn() { OP }\n    f()\n    println(f\"{READ}\")\n"},
	{"stored", "    let mut f = fn() { OP }\n    f()\n"},
	{"passed", "    run(fn() { OP })\n    println(f\"{READ}\")\n"},
}

// A kind of capture: how c is declared, the place P of the Cell the
// operations change (or, for an Option, the binding that names it), how
// the code outside reads c, and the whole of c assigned.
type closureKind struct{ name, decl, place, read, whole string }

var closureKinds = []closureKind{
	{"handle", "let mut c = shared mk()", "c", "c.n", "c = shared mk()"},
	{"tuple", "let mut c = (1, shared mk())", "c.1", "c.1.n", "c = (2, shared mk())"},
	{"struct", "let mut c = Box{ k: 1, h: shared mk() }", "c.h", "c.h.n", "c = Box{ k: 2, h: shared mk() }"},
	{"option", "let mut c = Some(shared mk())", "", "c.is_some()", "c = None"},
	{"list", "let mut c = [shared mk()]", "c[0]", "c.len()", "c = [shared mk()]"},
	{"value", "let mut c = mk()", "c", "c.n", "c = mk()"},
	{"valueholding", "let mut c = Pair{ v: mk(), h: shared mk() }", "c.v", "c.v.n", "c = Pair{ v: mk(), h: shared mk() }"},
}

type closureOp struct{ name, tmpl string }

// The ways to change something through a capture, written on P; assign
// and drop act on the whole of c. nested goes through a second handle,
// P.inner, a shared Inner; valuenested through a value field, P.vin, an
// Inner held by value.
var closureOps = []closureOp{
	{"field", "P.n = 9"},
	{"compound", "P.n += 4"},
	{"method", "P.bump()"},
	{"fieldmethod", "P.xs.push(2)"},
	{"index", "P.xs[0] = 5"},
	{"mutparam", "bumpit(&P)"},
	{"mutfield", "bumpn(&P.n)"},
	{"nested", "P.inner.m = 3"},
	{"valuenested", "P.vin.m = 3"},
	{"take", "discard P.slot.take()"},
	{"consume", "discard P.eat()"},
	{"drop", "drop(c)"},
	{"assign", "WHOLE"},
}

func closureCellProgram(form, kind, op string) string {
	var f closureForm
	var k closureKind
	var o closureOp
	for _, x := range closureForms {
		if x.name == form {
			f = x
		}
	}
	for _, x := range closureKinds {
		if x.name == kind {
			k = x
		}
	}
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
		// An Option: the operation is made on the handle its binding
		// names.
		body = "if let Some(p) = c { " + strings.ReplaceAll(o.tmpl, "P", "p") + " }"
	default:
		body = strings.ReplaceAll(o.tmpl, "P", k.place)
	}
	main := strings.ReplaceAll(strings.ReplaceAll(f.tmpl, "OP", body), "READ", k.read)
	return closureCellPrelude + "fn main() {\n    " + k.decl + "\n" + main + "}\n"
}

const closureCellPrelude = `struct Inner {
    m: int
}

struct Cell {
    n: int
    xs: List[int]
    inner: shared Inner
    vin: Inner
    slot: Option[int]
}

fn (c: mut Cell) bump() {
    c.n += 1
}

fn (c: Cell) eat() -> int {
    let n = c.n
    drop(c)
    return n
}

fn bumpit(c: mut Cell) {
    c.n += 1
}

fn bumpn(n: mut int) {
    n += 1
}

struct Box {
    k: int
    h: shared Cell
}

struct Pair {
    v: Cell
    h: shared Cell
}

fn run(f: fn()) => f()

fn mk() -> Cell => Cell{ n: 1, xs: [1], inner: shared Inner{ m: 1 }, vin: Inner{ m: 1 }, slot: Some(1) }

`
