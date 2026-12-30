package checker

import (
	"bufio"
	"os"
	"strings"
	"testing"
)

// The table of two closures joined where one captures nothing (#2249):
// a closure without captures has the Plain type, copied as a plain
// struct (SPEC §2.9), and a join that gave a closure with captures that
// type copied its environment, freed twice. Crossed:
//   - the join: an if, or a match;
//   - which branch captures: the first, the second, both, or neither;
//   - where the function type sits: bare, in an Option, in a tuple;
//   - what is done with the value: copied (let e = d, both called), put
//     twice in a list, or called once.
//
// testdata/plainjoin.golden holds the outcomes main's checker gave
// (DEOX_UPDATE_PLAINJOIN=1 writes it, at the merge base it was made
// from). A value is copied, or put twice, only when no branch
// captures and it is not an Option, which main moves; a call is
// accepted in every cell. The cells main accepted
// and that are refused now are the unsafe ones: logged, and listed in
// the pull request.

const plainJoinGolden = "testdata/plainjoin.golden"

type plainJoinCell struct {
	name, src string
	captures  bool // a branch captures
	use       string
	where     string
}

func plainJoinCells() []plainJoinCell {
	const prelude = `fn cb(f: fn() -> int) -> int => f()

fn co(o: Option[fn() -> int]) -> int {
    match o {
        Some(f) => return f()
        None => return 0
    }
}

fn ct(t: (fn() -> int, int)) -> int => t.0() + t.1
`
	plain := "fn() -> int { return 3 }"
	capt := "fn() -> int { return s.len() }"
	var cells []plainJoinCell
	for _, join := range []string{"if", "match"} {
		for _, which := range []string{"first", "second", "both", "neither"} {
			a, b := plain, plain
			switch which {
			case "first":
				a = capt
			case "second":
				b = capt
			case "both":
				a, b = capt, capt
			}
			for _, where := range []struct{ name, wrap, call string }{
				{"bare", "%s", "cb"},
				{"option", "Some(%s)", "co"},
				{"tuple", "(%s, 1)", "ct"},
			} {
				wa := strings.Replace(where.wrap, "%s", a, 1)
				wb := strings.Replace(where.wrap, "%s", b, 1)
				var d string
				if join == "if" {
					d = "let d = if k < 9 { " + wa + " } else { " + wb + " }"
				} else {
					d = "let d = match k {\n        0 => " + wa + "\n        _ => " + wb + "\n    }"
				}
				for _, use := range []struct{ name, body string }{
					{"copied", "let e = d\n    println(f\"{" + where.call + "(d)} {" + where.call + "(e)}\")"},
					{"twice", "let l = [d, d]\n    println(f\"{l.len()}\")"},
					{"called", "println(f\"{" + where.call + "(d)}\")"},
				} {
					src := prelude + "\nfn main() {\n    let s = \"a string long enough to live on the heap, not inline\"\n    let k = s.len()\n    " + d + "\n    " + use.body + "\n}\n"
					cells = append(cells, plainJoinCell{
						name:     join + " " + which + " " + where.name + " " + use.name,
						src:      src,
						captures: which != "neither",
						use:      use.name,
						where:    where.name,
					})
				}
			}
		}
	}
	return cells
}

func plainJoinOutcome(t *testing.T, src string) string {
	_, errs := checkSource(t, src)
	if len(errs) == 0 {
		return "ok"
	}
	return "refused " + strings.Join(strings.Fields(errs[0].Msg), " ")
}

func TestPlainJoin(t *testing.T) {
	cells := plainJoinCells()
	if os.Getenv("DEOX_UPDATE_PLAINJOIN") != "" {
		var b strings.Builder
		for _, c := range cells {
			b.WriteString(c.name + "\t" + plainJoinOutcome(t, c.src) + "\n")
		}
		if err := os.WriteFile(plainJoinGolden, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	golden, err := os.Open(plainJoinGolden)
	if err != nil {
		t.Fatal(err)
	}
	defer golden.Close()
	main := map[string]string{}
	sc := bufio.NewScanner(golden)
	for sc.Scan() {
		cell, outcome, ok := strings.Cut(sc.Text(), "\t")
		if !ok {
			t.Fatalf("%s: a line with no tab: %q", plainJoinGolden, sc.Text())
		}
		main[cell] = outcome
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if len(main) != len(cells) {
		t.Errorf("%s has %d cells, the table %d", plainJoinGolden, len(main), len(cells))
	}
	unsafe := 0
	for _, c := range cells {
		m, ok := main[c.name]
		if !ok {
			t.Errorf("%s: not in %s", c.name, plainJoinGolden)
			continue
		}
		got := plainJoinOutcome(t, c.src)
		// An Option of a function is moved, not copied, on main even
		// when no branch captures (Some(f) does not keep the mark),
		// and is still: only the call is accepted there.
		want := c.use == "called" || (!c.captures && c.where != "option")
		switch {
		case want && got != "ok":
			t.Errorf("%s: want it accepted, got %s\n%s", c.name, got, c.src)
		case !want && got == "ok":
			t.Errorf("%s: a closure with captures copied as one without: want it refused\n%s", c.name, c.src)
		case m == "ok" && got != "ok":
			unsafe++
			t.Logf("refused, unsafe on main: %s (now %s)", c.name, got)
		case m != "ok" && got == "ok":
			t.Errorf("%s: main refused it (%s), and it is accepted now\n%s", c.name, m, c.src)
		}
	}
	t.Logf("%d cells, %d unsafe on main and refused now", len(cells), unsafe)
}
