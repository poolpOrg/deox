package checker

import (
	"bufio"
	"os"
	"regexp"
	"strings"
	"testing"
)

// The table of an argument given where a parameter of a named type is
// wanted (#2169): each kind a named type is declared over, the argument
// written as a literal, as a value of the type the name is declared
// over, or as a value of the named type, crossed with the call forms: a
// function that is not generic, a generic one with its type argument
// written, and one whose type argument is inferred; for the parameter's
// named type alone, and for a generic named type that mentions the
// call's type parameter. A literal adapts and a value does not (SPEC
// §3.3), whether the call's type arguments are written or inferred.
//
// testdata/namedargs.golden holds the outcomes main's checker gave
// (DEOX_UPDATE_NAMEDARGS=1 writes it, at the merge base it was made
// from). A cell main accepted must be accepted now; one main refused
// may be accepted now, which is the fix, and is logged. Every literal
// cell is accepted now but for the handle, which has no literal, and
// the call where the literal is the only thing that says the T of its
// parameter's KT[T]: once another argument fixes T, a literal for a
// KT[T] is a KT[int] whatever the order of the arguments (the user's
// answer, 2026-12-28), but the literal itself says nothing of T. That
// form, and a closure whose T only the type wanted of the result says,
// are pinned to main's outcome.
// Every value of the declared-over type is still refused.

const namedArgsGolden = "testdata/namedargs.golden"

type namedArgKind struct {
	name string
	// k is what K is declared over, kt what KT[T] is, or "" when the
	// kind cannot mention T.
	k, kt string
	// lit is the literal of K's declared-over type, litT of KT[int]'s;
	// under and underT their types.
	lit, litT     string
	under, underT string
}

var namedArgKinds = []namedArgKind{
	{"fn", "fn(int) -> int", "fn(T) -> T", "fn(x: int) -> int => x + 1", "fn(x: int) -> int => x + 1", "fn(int) -> int", "fn(int) -> int"},
	{"fn-untyped", "fn(int) -> int", "fn(T) -> T", "fn(x) => x + 1", "fn(x) => x + 1", "fn(int) -> int", "fn(int) -> int"},
	{"tuple", "(int, int)", "(T, int)", "(1, 2)", "(1, 2)", "(int, int)", "(int, int)"},
	{"tuple-u8", "(int, u8)", "(T, u8)", "(1, 2)", "(1, 2)", "(int, u8)", "(int, u8)"},
	{"array", "[2]int", "[2]T", "[1, 2]", "[1, 2]", "[2]int", "[2]int"},
	{"string", "string", "", `"a"`, "", "string", ""},
	{"fstring", "string", "", `f"a{1}"`, "", "string", ""},
	{"bool", "bool", "", "true", "", "bool", ""},
	{"number", "int", "", "3", "", "int", ""},
	{"negative", "int", "", "-3", "", "int", ""},
	{"float", "f64", "", "1.5", "", "f64", ""},
	{"handle", "shared Cell", "shared Box[T]", "shared Cell{ n: 1 }", "shared Box[int]{ v: 1 }", "shared Cell", "shared Box[int]"},
}

// namedArgForms are the callee and the call, A where the argument goes.
// A t form's parameter is a KT[...]. incaller calls from a generic
// function, whose own type parameter binds the callee's.
var namedArgForms = []struct{ name, decl, call string }{
	{"plain", "fn use_(f: K, x: bool) -> int => 7", "use_(A, true)"},
	{"explicit", "fn use_[T](f: K, x: T) -> int => 7", "use_[bool](A, true)"},
	{"inferred", "fn use_[T](f: K, x: T) -> int => 7", "use_(A, true)"},
	{"inferred-last", "fn use_[T](x: T, f: K) -> int => 7", "use_(true, A)"},
	{"incaller", "fn use_[T](f: K, x: T) -> int => 7\n\nfn outer[U](u: U) -> int => use_(A, u)", "outer(true)"},
	{"tplain", "fn use_(f: KT[int], x: int) -> int => 7", "use_(A, 1)"},
	{"texplicit", "fn use_[T](f: KT[T], x: T) -> int => 7", "use_[int](A, 1)"},
	{"tinferred", "fn use_[T](f: KT[T], x: T) -> int => 7", "use_(A, 1)"},
	{"tinferred-last", "fn use_[T](x: T, f: KT[T]) -> int => 7", "use_(1, A)"},
	{"tonly", "fn use_[T](f: KT[T]) -> int => 7", "use_(A)"},
	{"twant", "fn use_[T](f: KT[T]) -> Option[T] => None\n\nfn wants(o: Option[int]) -> int => 7", "wants(use_(A))"},
	{"twant-closure", "fn use_[T](f: KT[T], g: fn(T) -> T) -> Option[T] => None\n\nfn wants(o: Option[int]) -> int => 7", "wants(use_(A, fn(x) => x))"},
	{"twant-none", "fn use_[T](f: KT[T], o: Option[T]) -> Option[T] => None\n\nfn wants(o: Option[int]) -> int => 7", "wants(use_(A, None))"},
	{"twant-call", "fn use_[T](f: KT[T], o: Option[T]) -> Option[T] => None\n\nfn mk[U]() -> Option[U] => None\n\nfn wants(o: Option[int]) -> int => 7", "wants(use_(A, mk()))"},
	{"twant-lit", "fn use_[T](f: KT[T], p: (T, int)) -> Option[T] => None\n\nfn wants(o: Option[int]) -> int => 7", "wants(use_(A, (1, 2)))"},
	{"twant-float", "fn use_[T](f: KT[T], x: T) -> Option[T] => None\n\nfn wantsf(o: Option[float]) -> int => 7", "wantsf(use_(A, 2))"},
	{"twant-const", "fn use_[T](f: KT[T], x: T) -> Option[T] => None\n\nfn wants(o: Option[int]) -> int => 7", "wants(use_(A, 2))"},
	{"twant-fixed", "fn use_[T](f: KT[T], x: T) -> Option[T] => None\n\nfn two() -> int => 2\n\nfn wants(o: Option[int]) -> int => 7", "wants(use_(A, two()))"},
	{"tclosures", "fn use_[T](f: KT[T], g: fn(T) -> T) -> int => 7", "use_(A, fn(x: int) -> int => x)"},
}

type namedArgCell struct{ name, src string }

func namedArgCells() []namedArgCell {
	var cells []namedArgCell
	for _, k := range namedArgKinds {
		for _, arg := range []string{"lit", "under", "named"} {
			for _, f := range namedArgForms {
				t := strings.HasPrefix(f.name, "t")
				if t && k.kt == "" {
					continue
				}
				lit, under, named := k.lit, k.under, "K"
				if t {
					lit, under, named = k.litT, k.underT, "KT[int]"
				}
				src := "struct Cell {\n    n: int\n}\n\nstruct Box[T] {\n    v: T\n}\n\ntype K = " + k.k + "\n\n"
				if k.kt != "" {
					src += "type KT[T] = " + k.kt + "\n\n"
				}
				src += f.decl + "\n\nfn main() {\n"
				a := lit
				switch arg {
				case "under":
					src += "    let v: " + under + " = " + lit + "\n"
					a = "v"
				case "named":
					src += "    let v = (" + lit + ") as " + named + "\n"
					a = "v"
				}
				call := f.call
				if f.name == "incaller" {
					src = strings.Replace(src, "use_(A, u)", "use_("+lit+", u)", 1)
					if arg != "lit" {
						// The value is the caller's own.
						src = strings.Replace(src, "fn outer[U](u: U) -> int => use_("+lit+", u)", "fn outer[U](v: "+map[string]string{"under": under, "named": named}[arg]+", u: U) -> int => use_(v, u)", 1)
						call = "outer(v, true)"
					}
				} else {
					call = strings.Replace(call, "A", a, 1)
				}
				src += "    println(f\"{" + call + "}\")\n}\n"
				cells = append(cells, namedArgCell{k.name + " " + arg + " " + f.name, src})
			}
		}
	}
	return cells
}

// namedArgUnadapted are the literal cells that stay refused, by kind or
// by kind and form.
var namedArgUnadapted = map[string]bool{
	// A handle has no literal: shared Cell{ n: 1 } is a value.
	"handle": true,
}

// namedArgPinned are the forms, or kinds and forms, whose outcome is
// main's, whatever it is: they wait on the user (#2169).
var namedArgPinned = map[string]bool{
	// The literal for a KT[T] is all that says T.
	"tonly": true,
	// Only the type wanted of the result says T: accepted for tuples
	// and arrays on main, which take the type wanted of them, refused
	// for a closure.
	"fn twant": true, "fn-untyped twant": true,
	// The same, beside an untyped closure whose parameter types come
	// from the result's T: it says nothing of T either.
	"twant-closure": true,
	// Beside an argument whose T, too, only the result says: None, a
	// generic call, a literal, and a constant whose default type is not
	// the result's T.
	"twant-none": true, "twant-call": true, "twant-lit": true, "twant-float": true,
}

// namedArgOutcome is "ok", or "refused" and the first error.
func namedArgOutcome(t *testing.T, src string) string {
	_, errs := checkSource(t, src)
	if len(errs) == 0 {
		return "ok"
	}
	return "refused " + strings.Join(strings.Fields(errs[0].Msg), " ")
}

// namedArgWording is an outcome with inference's wording of a refused
// argument read as the argument check's: since #2172 an argument refused
// against a parameter type with no type parameter left in it gets the
// check's message alone, "in argument p of f" where main's first was
// "for parameter p of f", the same argument and the same types. A
// pinned cell keeps main's outcome; the wording is not what waits. Only
// those words change, the parameter's and the function's names kept: a
// message that differs otherwise, a hint the check adds among it, does
// not match. TestNamedArgs logs how many pinned cells match only so.
func namedArgWording(s string) string {
	return namedArgForParam.ReplaceAllString(s, "in argument $1 of $2")
}

var namedArgForParam = regexp.MustCompile(`for parameter (\S+) of (\S+)`)

// TestNamedArgs: no cell main's checker accepted is refused now, a
// literal is accepted in every call form, and a value of the type a
// name is declared over is not.
func TestNamedArgs(t *testing.T) {
	cells := namedArgCells()
	if os.Getenv("DEOX_UPDATE_NAMEDARGS") != "" {
		var b strings.Builder
		for _, c := range cells {
			b.WriteString(c.name + "\t" + namedArgOutcome(t, c.src) + "\n")
		}
		if err := os.WriteFile(namedArgsGolden, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	golden, err := os.Open(namedArgsGolden)
	if err != nil {
		t.Fatal(err)
	}
	defer golden.Close()
	want := map[string]string{}
	sc := bufio.NewScanner(golden)
	for sc.Scan() {
		cell, outcome, ok := strings.Cut(sc.Text(), "\t")
		if !ok {
			t.Fatalf("%s: a line with no tab: %q", namedArgsGolden, sc.Text())
		}
		want[cell] = outcome
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if len(want) != len(cells) {
		t.Errorf("%s has %d cells, the table %d", namedArgsGolden, len(want), len(cells))
	}
	newly, reworded := 0, 0
	for _, c := range cells {
		w, ok := want[c.name]
		if !ok {
			t.Errorf("%s: not in %s", c.name, namedArgsGolden)
			continue
		}
		got := namedArgOutcome(t, c.src)
		f := strings.Fields(c.name)
		kind, arg, form := f[0], f[1], f[2]
		switch {
		case w == "ok" && got != "ok":
			t.Errorf("%s: main accepted it, now %s\n%s", c.name, got, c.src)
		case (namedArgPinned[form] || namedArgPinned[kind+" "+form]) && namedArgWording(got) != namedArgWording(w):
			t.Errorf("%s: pinned to main's outcome, which waits on the user\n\tmain: %s\n\tnow:  %s\n%s", c.name, w, got, c.src)
		case (namedArgPinned[form] || namedArgPinned[kind+" "+form]) && got != w:
			// main's outcome, in the argument check's words (#2172).
			reworded++
		case arg == "lit" && !namedArgUnadapted[kind] && !namedArgUnadapted[kind+" "+form] && !namedArgPinned[form] && !namedArgPinned[kind+" "+form] && got != "ok":
			t.Errorf("%s: a literal adapts in every call form, but %s\n%s", c.name, got, c.src)
		case arg == "under" && got == "ok":
			t.Errorf("%s: a value of the declared-over type is converted, but it is accepted\n%s", c.name, c.src)
		case w != "ok" && got == "ok":
			newly++
			t.Logf("newly accepted: %s (main: %s)", c.name, w)
		}
	}
	t.Logf("%d cells, %d newly accepted, %d pinned cells matched in the argument check's words (#2172)", len(cells), newly, reworded)
}
