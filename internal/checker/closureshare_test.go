package checker

import (
	"bufio"
	"os"
	"strings"
	"testing"
)

// The table of a function value where shareable is asked (#2222): each
// kind of function value, crossed with what a closure captures and with
// where the value is used. SPEC §6.3: a function value is shareable when
// its captures are and it changes none of them, which the checker knows
// at a closure literal and at a let of one; a value of a written
// function type, a parameter's, a field's or a channel's element, has no
// captures the checker can see, and is not shareable.
//
// The joins of two closures (main's review of #2247): an if's branches,
// one T given two, a list's elements. Each takes the weaker of the two,
// so that a closure that may not cross is never given a type that says
// it may, nor one with captures a type that says it has none. That last
// was main's own bug (plainjoin): its cells main accepted are refused.
//
// testdata/closureshare.golden holds the outcomes main's checker gave
// (DEOX_UPDATE_CLOSURESHARE=1 writes it, at the merge base it was made
// from). Every cell has the outcome closureShareWant says; none main
// accepted is refused, and each main refused that is accepted now is
// logged.

const closureShareGolden = "testdata/closureshare.golden"

// A closure's kind: a named function, a literal with no captures, one
// that captures and changes nothing, and one that changes its copy.
var closureShareKinds = []string{"named", "lit0", "lit", "litchg"}

// What a capturing literal captures: a let of that kind, and the body
// that reads it.
var closureShareCaptures = []struct{ name, let, body string }{
	{"int", "let k = 5", "return k * 2"},
	{"string", `let k = "five"`, "return k.len()"},
	{"list", "let k = [1, 2, 3]", "return k.len()"},
	{"shared", "let k = shared H{ n: 5 }", "return k.n"},
}

// Where the value is used.
var closureShareUses = []string{"bound", "letbound", "task", "reassign", "param", "field", "chan", "ifjoin", "pick", "list", "listbound", "plainjoin", "boxseq", "optseq", "boxseqs"}

const closureSharePrelude = `import "task"

pub fn par[F: fn() -> int + shareable](f: F) -> int {
    let mut r = 0
    with s = task.scope() {
        s.start(fn() { r = f(); return Ok })
        s.wait() or panic("x")
    }
    return r
}

struct H {
    n: int
}

struct Box {
    f: fn() -> int
}

fn seven() -> int => 7

fn pick[F](a: F, b: F) -> F => b

struct Box2[F] {
    f: F
}

pub fn pbox[F: fn() -> int + shareable](b: Box2[F]) -> int {
    let mut r = 0
    with s = task.scope() {
        s.start(fn() { r = (b.f)(); return Ok })
        s.wait() or panic("x")
    }
    return r
}

pub fn popt[F: fn() -> int + shareable](o: Option[F]) -> int {
    let mut r = 0
    with s = task.scope() {
        s.start(fn() {
            match o {
                Some(f) => r = f()
                None    => r = 0
            }
            return Ok
        })
        s.wait() or panic("x")
    }
    return r
}
`

type closureShareCell struct {
	name, src string
	// shareable is whether the value is shareable by SPEC §6.3 where
	// its captures are known.
	shareable bool
	use       string
	kind      string
}

func closureShareCells() []closureShareCell {
	var cells []closureShareCell
	for _, kind := range closureShareKinds {
		type form struct {
			capture, let, lit string
			shareable         bool
		}
		var forms []form
		switch kind {
		case "named":
			forms = []form{{"-", "", "seven", true}}
		case "lit0":
			forms = []form{{"-", "", "fn() -> int { return 3 }", true}}
		case "lit":
			for _, c := range closureShareCaptures {
				forms = append(forms, form{c.name, c.let, "fn() -> int { " + c.body + " }", c.name != "shared"})
			}
		case "litchg":
			forms = []form{{"int", "let mut k = 5", "fn() -> int {\n        k += 1\n        return k\n    }", false}}
		}
		for _, f := range forms {
			for _, use := range closureShareUses {
				var body string
				switch use {
				case "bound":
					body = "println(f\"{par(" + f.lit + ")}\")"
				case "letbound":
					body = "let f = " + f.lit + "\n    println(f\"{par(f)}\")"
				case "task":
					body = "let f = " + f.lit + "\n    let g = task.group()\n    g.start(fn() { println(f\"{f()}\") })"
				case "reassign":
					// A variable whose first closure is shareable, given
					// this one: it stays shareable only if this one is.
					body = "let k0 = 1\n    let mut f = fn() -> int { return k0 * 2 }\n    f = " + f.lit + "\n    println(f\"{par(f)}\")"
				case "param":
					body = "println(f\"{call(" + f.lit + ")}\")"
				case "field":
					body = "let b = Box{ f: " + f.lit + " }\n    let g = task.group()\n    g.start(fn() { println(f\"{(b.f)()}\") })"
				case "ifjoin":
					// An if that joins a closure that may cross with this
					// one: the join is shareable only if both are (main's
					// review of #2247).
					body = "let k0 = 1\n    let d = if k0 > 9 { fn() -> int { return k0 * 2 } } else { " + f.lit + " }\n    println(f\"{par(d)}\")"
				case "pick":
					// Two closures for one T of a function with no bound:
					// T is the weaker, and nothing crosses.
					body = "let k0 = 1\n    let c = pick(fn() -> int { return k0 * 2 }, " + f.lit + ")\n    println(f\"{c()}\")"
				case "list":
					// A list of a closure that may cross and this one:
					// nothing crosses.
					body = "let k0 = 1\n    let fs = [fn() -> int { return k0 * 2 }, " + f.lit + "]\n    println(f\"{fs.len()}\")"
				case "listbound":
					// The same list's first element at the bound: the
					// elements' type says nothing of their captures.
					body = "let k0 = 1\n    let fs = [fn() -> int { return k0 * 2 }, " + f.lit + "]\n    println(f\"{par(fs[0])}\")"
				case "plainjoin":
					// An if that joins a closure with no captures with this
					// one, then copies the result: on main the join took the
					// first branch's Plain, and a closure with captures was
					// copied as one with none, its environment freed twice
					// (an ASan use-after-free on main 6074a1462).
					body = "let k0 = 1\n    let d = if k0 > 9 { fn() -> int { return 3 } } else { " + f.lit + " }\n    let e = d\n    println(f\"{d()} {e()}\")"
				case "boxseq":
					// A Box of a closure with no captures made first, then
					// one of this closure, given at a bound over Box[F]:
					// the instance is this closure's own (#2249's key, with
					// Shares, the leader's ask on #2247).
					body = "let a = Box2{ f: fn() -> int { return 3 } }\n    discard a\n    let d = Box2{ f: " + f.lit + " }\n    println(f\"{pbox(d)}\")"
				case "boxseqs":
					// A Box made first of a closure that may cross, then
					// one of this closure: one that may not is not given
					// the first's instance.
					body = "let k0 = 1\n    let a = Box2{ f: fn() -> int { return k0 * 2 } }\n    discard a\n    let d = Box2{ f: " + f.lit + " }\n    println(f\"{pbox(d)}\")"
				case "optseq":
					// The same with Some.
					body = "let a = Some(fn() -> int { return 3 })\n    discard a\n    let d = Some(" + f.lit + ")\n    println(f\"{popt(d)}\")"
				case "chan":
					body = "let c = chan fn() -> int(1)\n    c <- " + f.lit + "\n    let g = <-c"
				}
				src := closureSharePrelude
				if use == "param" {
					// A parameter of a written function type, handed on.
					src += "\nfn call(f: fn() -> int) -> int => par(f)\n"
				}
				src += "\nfn main() {\n"
				if f.let != "" {
					src += "    " + f.let + "\n"
				}
				src += "    " + body + "\n}\n"
				cells = append(cells, closureShareCell{name: kind + " " + f.capture + " " + use, src: src, shareable: f.shareable, use: use, kind: kind})
			}
		}
	}
	return cells
}

// closureShareWant is the outcome a cell must have: accepted where the
// value is shareable and the checker can see its captures, refused
// everywhere else.
func closureShareWant(c closureShareCell) bool {
	if c.kind == "named" && (c.use == "ifjoin" || c.use == "plainjoin") {
		// A bare function's name as an if's branch is refused on main
		// as well ("this call returns nothing"), a matter of its own.
		return false
	}
	switch c.use {
	case "bound", "letbound", "task", "reassign", "ifjoin", "boxseq", "optseq", "boxseqs":
		return c.shareable
	case "pick", "list":
		return true
	case "plainjoin":
		return c.kind == "named" || c.kind == "lit0"
	}
	return false
}

// closureShareMainBug says a cell main accepted is refused now because
// main's checker let it through unsound: a closure with captures joined
// with one without took the Plain type, and was copied as one with none.
func closureShareMainBug(c closureShareCell) bool {
	return c.use == "plainjoin" && c.kind != "named" && c.kind != "lit0"
}

func closureShareOutcome(t *testing.T, src string) string {
	_, errs := checkSource(t, src)
	if len(errs) == 0 {
		return "ok"
	}
	return "refused " + strings.Join(strings.Fields(errs[0].Msg), " ")
}

func TestClosureShareable(t *testing.T) {
	cells := closureShareCells()
	if os.Getenv("DEOX_UPDATE_CLOSURESHARE") != "" {
		var b strings.Builder
		for _, c := range cells {
			b.WriteString(c.name + "\t" + closureShareOutcome(t, c.src) + "\n")
		}
		if err := os.WriteFile(closureShareGolden, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	golden, err := os.Open(closureShareGolden)
	if err != nil {
		t.Fatal(err)
	}
	defer golden.Close()
	main := map[string]string{}
	sc := bufio.NewScanner(golden)
	for sc.Scan() {
		cell, outcome, ok := strings.Cut(sc.Text(), "\t")
		if !ok {
			t.Fatalf("%s: a line with no tab: %q", closureShareGolden, sc.Text())
		}
		main[cell] = outcome
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if len(main) != len(cells) {
		t.Errorf("%s has %d cells, the table %d", closureShareGolden, len(main), len(cells))
	}
	newly, mainBug := 0, 0
	for _, c := range cells {
		m, ok := main[c.name]
		if !ok {
			t.Errorf("%s: not in %s", c.name, closureShareGolden)
			continue
		}
		got := closureShareOutcome(t, c.src)
		switch {
		case m == "ok" && got != "ok" && closureShareMainBug(c):
			mainBug++
			t.Logf("refused, main's bug: %s (now %s)", c.name, got)
		case m == "ok" && got != "ok":
			t.Errorf("%s: main accepted it, now %s\n%s", c.name, got, c.src)
		case closureShareWant(c) && got != "ok":
			t.Errorf("%s: shareable where its captures are known, but %s\n%s", c.name, got, c.src)
		case !closureShareWant(c) && got == "ok":
			t.Errorf("%s: must be refused, but it is accepted\n%s", c.name, c.src)
		case m != "ok" && got == "ok":
			newly++
			t.Logf("newly accepted: %s (main: %s)", c.name, m)
		}
		if c.use == "chan" {
			// The channel's refusal alone: the send and the receive on
			// it add nothing (#2222's third box).
			if _, errs := checkSource(t, c.src); len(errs) != 1 {
				t.Errorf("%s: want the channel's refusal alone, got %d errors: %v", c.name, len(errs), errs)
			}
		}
	}
	t.Logf("%d cells, %d newly accepted, %d refused that main accepted unsound", len(cells), newly, mainBug)
}
