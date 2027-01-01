package checker

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestPrivateTypeCells is the table of a private generic type's marker
// bounds (SPEC §3.1, #608 step 14): every kind of type (a struct, an
// enum, a struct that holds another private type, a `type` declaration)
// crossed with each marker, where that marker is asked (by a field, by
// a method only, by an interface the type claims, or by nothing), and
// whether the bound is written or left bare; each cell a program of its
// own, checked.
//
// testdata/privatetypecells.golden holds two columns per cell: main,
// what the checker said at the merge base of the change (written once
// and kept), and head, what it says now, which the test compares
// against. A cell main accepts stays accepted at the head unless its
// marker is written where a field asks it already (in chainw, Mid's
// written marker asks it of D's field in every column): that is the one
// refusal the inference adds (remove), and the test checks that each
// such cell is refused so and none else is.
//
// DEOX_PRIVATE_TYPE_CELLS=head rewrites the head column from this
// checker, =main the main column (run in a tree with the old checker).
func TestPrivateTypeCells(t *testing.T) {
	// In parallel (#2352): its golden is its own file, written once at its end; a Check shares no state (TestConcurrent).
	t.Parallel()
	const golden = "testdata/privatetypecells.golden"
	type cell struct{ kind, marker, asked, form string }
	var cells []cell
	for _, k := range privKinds {
		for _, m := range privMarkers {
			for _, a := range privAsked {
				if a == "claim" && (k == "enum" || k == "declared") {
					continue
				}
				for _, f := range []string{"bare", "written"} {
					cells = append(cells, cell{k, m.name, a, f})
				}
			}
		}
	}
	got := map[cell]string{}
	for _, c := range cells {
		src := privCellProgram(c.kind, c.marker, c.asked, c.form)
		_, errs := Check(Config{StdRoot: stdRoot}, "cell.dx", []byte(src))
		got[c] = privCellOutcome(errs)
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
			if len(k) != 4 {
				t.Fatalf("%s: malformed cell %q", golden, f[0])
			}
			want[cell{k[0], k[1], k[2], k[3]}] = row{f[1], f[2]}
		}
	}
	if col := os.Getenv("DEOX_PRIVATE_TYPE_CELLS"); col != "" {
		var b strings.Builder
		b.WriteString("# kind marker asked form | main | head: TestPrivateTypeCells (privatetypecells_test.go)\n")
		for _, c := range cells {
			r := want[c]
			switch col {
			case "main":
				r.main = got[c]
			case "head":
				r.head = got[c]
			default:
				t.Fatalf("DEOX_PRIVATE_TYPE_CELLS=%s: want main or head", col)
			}
			fmt.Fprintf(&b, "%s %s %s %s | %s | %s\n", c.kind, c.marker, c.asked, c.form, r.main, r.head)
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
			t.Errorf("%s %s %s %s: %s, the golden head column says %s\n%s", c.kind, c.marker, c.asked, c.form, got[c], r.head, privCellProgram(c.kind, c.marker, c.asked, c.form))
		}
		// In chainw Mid writes the marker too, so D's field asks it
		// whatever else does: D's is the fields' (blake3's Stream).
		redundant := (c.asked == "field" || c.kind == "chainw") && c.form == "written"
		if r.main == "ok" && r.head != "ok" && !(redundant && r.head == "remove") {
			t.Errorf("%s %s %s %s: main accepts it and the head says %s; only a marker written where a field asks it is newly refused", c.kind, c.marker, c.asked, c.form, r.head)
		}
		if redundant && r.main == "ok" && r.head != "remove" {
			t.Errorf("%s %s %s %s: a marker written where a field asks it, and the head says %s, not remove", c.kind, c.marker, c.asked, c.form, r.head)
		}
		if !redundant && r.head == "remove" {
			t.Errorf("%s %s %s %s: refused as written where a field asks it, which it is not", c.kind, c.marker, c.asked, c.form)
		}
		if r.main != r.head {
			changed = append(changed, fmt.Sprintf("%s %s %s %s: %s -> %s", c.kind, c.marker, c.asked, c.form, r.main, r.head))
		}
	}
	sort.Strings(changed)
	for _, s := range changed {
		t.Log(s)
	}
}

// privCellOutcome is a cell's outcome: ok; remove, the refusal of a
// marker written where a field asks it; or another error, the first,
// without its position.
func privCellOutcome(errs []*Error) string {
	if len(errs) == 0 {
		return "ok"
	}
	for _, e := range errs {
		if strings.Contains(e.Msg, "writes no marker bound its fields ask") {
			return "remove"
		}
	}
	msg := privCellNum.ReplaceAllString(errs[0].Msg, "N")
	if i := strings.IndexAny(msg, ";:("); i > 0 {
		msg = msg[:i]
	}
	return "other: " + strings.TrimSpace(msg)
}

var privCellNum = regexp.MustCompile(`\d+`)

// The kinds of private generic type: D is the type, GET a T read from
// a D value d, and, for each way the field is written (FT, the type of
// its one field: T, or a type that asks the marker), how d is made.
//
// The cycles: cycle2 is D holding an Option[E[T]] and E an Option[D[T]],
// cycle3 the same through E and F, both or all three writing the
// bound; chainw is chain with Mid writing it too; selfrec is D holding
// an Option[shared D[T]]. In a cycle, a marker the others write asks
// nothing once they go: a written cycle with no field that asks stays
// as main has it (typebounds.go).
var privKinds = []string{"struct", "enum", "chain", "declared", "cycle2", "cycle3", "chainw", "selfrec"}

// A marker, the argument type that meets it, a value of that type, the
// field type that asks it (ASK[T]), a value of that type, and the body
// of need[U](u: U) -> bool, which asks it of U.
//
// An enum and a `type` declaration claim no interface, so their claim
// cells are not in the table.
type privMarker struct{ name, arg, val, ask, askVal, need string }

var privMarkers = []privMarker{
	{"copyable", "int", "1", "Need[T]", "Need[A]{ x: V }", "let a = u\n    return true"},
	{"equatable", "int", "1", "Need[T]", "Need[A]{ x: V }", "return u == u"},
	{"ordered", "int", "1", "Need[T]", "Need[A]{ x: V }", "return u < u"},
	{"hashable", "int", "1", "Set[T]", "[A]{}", "return hash.of(u) > 0"},
	{"numeric", "int", "1", "Need[T]", "Need[A]{ x: V }", "return u as f64 > 0.0"},
	{"floating", "float", "1.5", "Need[T]", "Need[A]{ x: V }", "return (u * 0.5) as f64 > 0.0"},
}

// Where the marker is asked: by the field (its type asks it), by a
// method's body only, by a method the type's interface claim needs, or
// by nothing.
var privAsked = []string{"field", "method", "claim", "nothing"}

func privCellProgram(kind, marker, asked, form string) string {
	var m privMarker
	for _, x := range privMarkers {
		if x.name == marker {
			m = x
		}
	}
	bound := ""
	if form == "written" {
		bound = ": " + marker
	}
	ft, fv := "T", m.val
	if asked == "field" {
		ft = m.ask
		fv = strings.ReplaceAll(strings.ReplaceAll(m.askVal, "A", m.arg), "V", m.val)
	}
	claim := ""
	if asked == "claim" {
		claim = " : Probe"
	}
	var b strings.Builder
	b.WriteString("import \"hash\"\n\n")
	b.WriteString("interface Probe {\n    fn m() -> bool\n}\n\n")
	fmt.Fprintf(&b, "pub struct Need[T: %s] {\n    x: T\n}\n\n", marker)
	fmt.Fprintf(&b, "fn need[U](u: U) -> bool {\n    %s\n}\n\n", m.need)
	var get, make string
	switch kind {
	case "struct":
		fmt.Fprintf(&b, "struct D[T%s]%s {\n    f: %s\n}\n\n", bound, claim, ft)
		get = "d.f"
		make = fmt.Sprintf("D[%s]{ f: %s }", m.arg, fv)
	case "enum":
		fmt.Fprintf(&b, "enum D[T%s]%s { E(%s), N }\n\n", bound, claim, ft)
		get = ""
		make = fmt.Sprintf("E(%s)", fv)
	case "chain":
		fmt.Fprintf(&b, "struct Mid[T] {\n    f: %s\n}\n\n", ft)
		fmt.Fprintf(&b, "struct D[T%s]%s {\n    c: Mid[T]\n}\n\n", bound, claim)
		get = "d.c.f"
		make = fmt.Sprintf("D[%s]{ c: Mid[%s]{ f: %s } }", m.arg, m.arg, fv)
	case "declared":
		fmt.Fprintf(&b, "type D[T%s] = (%s, int)\n\n", bound, ft)
		get = "d.0"
		make = fmt.Sprintf("(%s, 1)", fv)
	case "cycle2":
		fmt.Fprintf(&b, "struct D[T%s]%s {\n    f: %s\n    c: Option[E[T]]\n}\n\n", bound, claim, ft)
		fmt.Fprintf(&b, "struct E[T%s] {\n    d: Option[D[T]]\n}\n\n", bound)
		get = "d.f"
		make = fmt.Sprintf("D[%s]{ f: %s, c: None }", m.arg, fv)
	case "cycle3":
		fmt.Fprintf(&b, "struct D[T%s]%s {\n    f: %s\n    c: Option[E[T]]\n}\n\n", bound, claim, ft)
		fmt.Fprintf(&b, "struct E[T%s] {\n    g: Option[F[T]]\n}\n\n", bound)
		fmt.Fprintf(&b, "struct F[T%s] {\n    d: Option[D[T]]\n}\n\n", bound)
		get = "d.f"
		make = fmt.Sprintf("D[%s]{ f: %s, c: None }", m.arg, fv)
	case "chainw":
		fmt.Fprintf(&b, "struct Mid[T%s] {\n    f: %s\n}\n\n", bound, ft)
		fmt.Fprintf(&b, "struct D[T%s]%s {\n    c: Mid[T]\n}\n\n", bound, claim)
		get = "d.c.f"
		make = fmt.Sprintf("D[%s]{ c: Mid[%s]{ f: %s } }", m.arg, m.arg, fv)
	case "selfrec":
		fmt.Fprintf(&b, "struct D[T%s]%s {\n    f: %s\n    next: Option[shared D[T]]\n}\n\n", bound, claim, ft)
		get = "d.f"
		make = fmt.Sprintf("D[%s]{ f: %s, next: None }", m.arg, fv)
	}
	if asked == "method" || asked == "claim" {
		// The method reads a T, which the field holds bare.
		if kind == "enum" {
			b.WriteString("fn (d: D[T]) m() -> bool => match d {\n    E(v) => need(v)\n    N    => false\n}\n\n")
		} else {
			fmt.Fprintf(&b, "fn (d: D[T]) m() -> bool => need(%s)\n\n", get)
		}
	}
	b.WriteString("fn main() {\n")
	fmt.Fprintf(&b, "    let d: D[%s] = %s\n", m.arg, make)
	if asked == "method" || asked == "claim" {
		b.WriteString("    println(f\"{d.m()}\")\n")
	} else {
		fmt.Fprintf(&b, "    println(f\"{need(%s)}\")\n", m.val)
	}
	b.WriteString("}\n")
	return b.String()
}
