package checker

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

// TestEffectBoundCells is the table of what an effect-bounded function
// may be given to drop (docs/effects.md; #2228): each effect the checker
// has, crossed with what is given (a closure that owns a value whose drop
// breaks the effect, the same closure in a struct, a handle, an Option or
// a tuple, the value itself, and closures and a function with nothing
// to drop), crossed with the function generic over it or not, each cell
// a program of its own, checked.
//
// testdata/effectboundcells.golden holds two columns per cell: main,
// what the checker said at the merge base of #2228's fix (6074a1462's
// checker, written once and kept), and head, what it says now, which
// the test compares against. A cell main accepts stays accepted at the
// head unless it is a closure whose environment drops what breaks the
// effect, given to a generic function, the shape #2228 refuses; the
// test checks that too, and that such a closure is refused in every
// generic form. The plain function refuses every closure, since it
// cannot see the value; the generic one sees it, and accepts a function
// with nothing to drop.
//
// DEOX_EFFECT_CELLS=head rewrites the head column from this checker,
// =main the main column (run in a tree with the old checker).
func TestEffectBoundCells(t *testing.T) {
	// In parallel (#2352): its golden is its own file, written once at its end; a Check shares no state (TestConcurrent).
	t.Parallel()
	const golden = "testdata/effectboundcells.golden"
	type cell struct{ eff, what, form string }
	var cells []cell
	for _, e := range effectCellEffects {
		for _, w := range effectCellWhats {
			for _, f := range []string{"generic", "generic-option", "generic-borrow", "plain"} {
				cells = append(cells, cell{e.name, w.name, f})
			}
		}
	}
	got := map[cell]string{}
	for _, c := range cells {
		src := effectCellProgram(c.eff, c.what, c.form)
		_, errs := Check(Config{StdRoot: stdRoot}, "cell.dx", []byte(src))
		got[c] = effectCellOutcome(errs)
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
	if col := os.Getenv("DEOX_EFFECT_CELLS"); col != "" {
		var b strings.Builder
		b.WriteString("# effect what form | main | head: TestEffectBoundCells (effectboundcells_test.go)\n")
		for _, c := range cells {
			r := want[c]
			switch col {
			case "main":
				r.main = got[c]
			case "head":
				r.head = got[c]
			default:
				t.Fatalf("DEOX_EFFECT_CELLS=%s: want main or head", col)
			}
			fmt.Fprintf(&b, "%s %s %s | %s | %s\n", c.eff, c.what, c.form, r.main, r.head)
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
			t.Errorf("%s %s %s: %s, the golden head column says %s\n%s", c.eff, c.what, c.form, got[c], r.head, effectCellProgram(c.eff, c.what, c.form))
		}
		if r.main == "ok" && r.head != "ok" && !effectCellNewlyRefused(c.eff, c.what, c.form) {
			t.Errorf("%s %s %s: main accepts it and the head says %s; only a closure whose environment breaks the effect is newly refused (#2228)", c.eff, c.what, c.form, r.head)
		}
		if (c.form == "generic" || c.form == "generic-option") && effectCellOwns(c.what) && got[c] == "ok" {
			t.Errorf("%s %s %s: accepted, but dropping the closure drops a Bad, whose drop breaks @%s", c.eff, c.what, c.form, c.eff)
		}
		if r.main != r.head {
			changed = append(changed, fmt.Sprintf("%s %s %s: %s -> %s", c.eff, c.what, c.form, r.main, r.head))
		}
	}
	sort.Strings(changed)
	for _, s := range changed {
		t.Log(s)
	}
}

// effectCellOutcome is a cell's outcome: ok, or the first error without
// its position, cut at its first colon or semicolon.
func effectCellOutcome(errs []*Error) string {
	if len(errs) == 0 {
		return "ok"
	}
	msg := closureCellNum.ReplaceAllString(errs[0].Msg, "N")
	if i := strings.IndexAny(msg, ";:"); i > 0 {
		msg = msg[:i]
	}
	return "refused: " + strings.TrimSpace(msg)
}

// An effect, and the body of a drop that breaks it.
type effectCellEffect struct{ name, imports, drop string }

var effectCellEffects = []effectCellEffect{
	{"noblock", "import \"time\"\n", "    time.sleep(time.millisecond)\n"},
	{"noalloc", "", "    discard f\"{b.n}\".len()\n"},
	{"nopanic", "", "    if b.n < 0 {\n        panic(\"negative\")\n    }\n"},
	{"realtime", "import \"time\"\n", "    time.sleep(time.millisecond)\n"},
}

// What is given: the lines that make it, the argument, and the type of
// the plain function's parameter; or, with call, a private generic
// outer[U] whose closure for g captures its u, called by main as call
// says (syntax's review of #2236).
type effectCellWhat struct{ name, setup, arg, param, call string }

const effectCellClosure = "fn() -> int { return b.n }"

var effectCellWhats = []effectCellWhat{
	{"closure", "    let b = Bad{ n: 1 }\n", effectCellClosure, "fn() -> int", ""},
	{"closure-var", "    let b = Bad{ n: 1 }\n    let f = " + effectCellClosure + "\n", "f", "fn() -> int", ""},
	{"struct", "    let b = Bad{ n: 1 }\n", "Holder{ f: " + effectCellClosure + " }", "Holder", ""},
	{"handle", "    let b = Bad{ n: 1 }\n", "shared Holder{ f: " + effectCellClosure + " }", "shared Holder", ""},
	{"option", "    let b = Bad{ n: 1 }\n", "Some(" + effectCellClosure + ")", "Option[fn() -> int]", ""},
	{"tuple", "    let b = Bad{ n: 1 }\n", "(" + effectCellClosure + ", 1)", "(fn() -> int, int)", ""},
	{"named", "    let b = Bad{ n: 1 }\n", "b", "Bad", ""},
	{"fn-named", "", "one", "fn() -> int", ""},
	{"closure-nocap", "", "fn() -> int { return 1 }", "fn() -> int", ""},
	{"closure-int", "    let k = 1\n", "fn() -> int { return k }", "fn() -> int", ""},
	{"closure-u-int", "", "fn() -> int {\n        discard u\n        return 1\n    }", "fn() -> int", "outer(5)"},
	{"closure-u-bad", "", "fn() -> int {\n        discard u\n        return 1\n    }", "fn() -> int", "outer(Bad{ n: 1 })"},
}

// effectCellOwns says whether what is a closure, given bare, whose
// environment holds a Bad: outer(Bad{ n: 1 })'s closure holds one as
// its U.
func effectCellOwns(what string) bool {
	return what == "closure" || what == "closure-var" || what == "closure-u-bad"
}

// effectCellNewlyRefused says whether #2228 may refuse a cell main
// accepted: a generic cell of a closure that owns a Bad, or of one that
// captures anything under an effect that refuses freeing its box, or
// any function given inside an Option[T], whose environment the
// instance does not see.
func effectCellNewlyRefused(eff, what, form string) bool {
	switch {
	case form == "plain" || form == "generic-borrow":
		// A borrowed T is not dropped by the callee (rename's review).
		return false
	case form == "generic-option":
		return true
	case effectCellOwns(what):
		return true
	case what == "closure-int" || what == "closure-u-int":
		return eff != "noblock"
	}
	return false
}

func effectCellProgram(eff, what, form string) string {
	var e effectCellEffect
	for _, x := range effectCellEffects {
		if x.name == eff {
			e = x
		}
	}
	var w effectCellWhat
	for _, x := range effectCellWhats {
		if x.name == what {
			w = x
		}
	}
	var b strings.Builder
	b.WriteString(e.imports)
	b.WriteString("struct Bad {\n    n: int\n}\n\nfn (b: own Bad) drop() {\n" + e.drop + "}\n\n")
	b.WriteString("struct Holder {\n    f: fn() -> int\n}\n\nfn one() -> int => 1\n\n")
	b.WriteString("@" + eff + "\n")
	arg := w.arg
	switch form {
	case "generic":
		b.WriteString("fn g[T](x: T) => drop(x)\n\n")
	case "generic-option":
		b.WriteString("fn g[T](x: Option[T]) => drop(x)\n\n")
		arg = "Some(" + arg + ")"
	case "generic-borrow":
		// Bounded by the effect as written, which the body, borrowing
		// x and never dropping it, does not ask by itself; pub, since
		// a private function's bounds are inferred, not written.
		b.WriteString("pub fn g[T: " + eff + "](x: T) {\n}\n\n")
	default:
		b.WriteString("fn g(x: " + w.param + ") => drop(x)\n\n")
	}
	if w.call != "" {
		b.WriteString("fn outer[U](u: U) {\n    g(" + arg + ")\n}\n\n")
		b.WriteString("fn main() {\n    " + w.call + "\n}\n")
		return b.String()
	}
	b.WriteString("fn main() {\n" + w.setup + "    g(" + arg + ")\n}\n")
	return b.String()
}
