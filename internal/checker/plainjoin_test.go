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
//   - the join: an if, or a match; or none, seq: a value made of the
//     first closure, then d of the second, the instance seen first;
//   - which branch captures: the first, the second, both, or neither;
//   - where the function type sits: bare, in an Option, in a tuple, in
//     a generic struct's field (main's review of #2257: an instance
//     was shared by Box[F] of a closure with captures and one without);
//   - what is done with the value: copied (let e = d, both called), put
//     twice in a list, or called once.
//
// testdata/plainjoin.golden holds the outcomes main's checker gave
// (DEOX_UPDATE_PLAINJOIN=1 writes it, at the merge base it was made
// from). A value is copied, or put twice, only when no branch
// captures; a call is accepted in every cell. The cells main accepted
// and that are refused now are the unsafe ones: logged, and listed in
// the pull request.

const plainJoinGolden = "testdata/plainjoin.golden"

type plainJoinCell struct {
	name, src string
	captures  bool // a branch captures (for seq, d's own closure)
	use       string
	where     string
}

func plainJoinCells() []plainJoinCell {
	const prelude = `fn cb(f: fn() -> int) -> int => f()

// Generic, as cs is: a written Option[fn() -> int] would make the
// instance first, without the mark, before any literal does.
fn co[F: fn() -> int](o: Option[F]) -> int {
    match o {
        Some(f) => return f()
        None    => return 0
    }
}

fn ct(t: (fn() -> int, int)) -> int => t.0() + t.1

struct Box[F] {
    f: F
}

fn cs[F: fn() -> int](b: Box[F]) -> int => (b.f)()
`
	plain := "fn() -> int { return 3 }"
	capt := "fn() -> int { return s.len() }"
	var cells []plainJoinCell
	for _, join := range []string{"if", "match", "seq"} {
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
				{"struct", "Box{ f: %s }", "cs"},
			} {
				wa := strings.Replace(where.wrap, "%s", a, 1)
				wb := strings.Replace(where.wrap, "%s", b, 1)
				var d string
				switch join {
				case "if":
					d = "let d = if k < 9 { " + wa + " } else { " + wb + " }"
				case "seq":
					// No join: the instance made first, by a, and d after
					// it, of the second closure (the leader's ask on #2257:
					// which closure the instance saw first).
					d = "let a = " + wa + "\n    discard a\n    let d = " + wb
				default:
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
						captures: which != "neither" && (join != "seq" || which != "first"),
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
	// In parallel (#2352): its golden is its own file, written once at its end; a Check shares no state (TestConcurrent).
	t.Parallel()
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
	unsafe, newly := 0, 0
	for _, c := range cells {
		m, ok := main[c.name]
		if !ok {
			t.Errorf("%s: not in %s", c.name, plainJoinGolden)
			continue
		}
		got := plainJoinOutcome(t, c.src)
		// An Option of a function is moved, not copied, on main even
		// when no branch captures: Some(f) shared one instance with
		// Some of a closure with captures. With an instance of its own
		// it is copied, as a bare one is: newly accepted, and safe.
		want := c.use == "called" || !c.captures
		switch {
		case want && got != "ok":
			t.Errorf("%s: want it accepted, got %s\n%s", c.name, got, c.src)
		case !want && got == "ok":
			t.Errorf("%s: a closure with captures copied as one without: want it refused\n%s", c.name, c.src)
		case m == "ok" && got != "ok":
			unsafe++
			t.Logf("refused, unsafe on main: %s (now %s)", c.name, got)
		case m != "ok" && got == "ok" && !c.captures:
			newly++
			t.Logf("newly accepted, no branch captures: %s (main: %s)", c.name, m)
		case m != "ok" && got == "ok":
			t.Errorf("%s: main refused it (%s), and it is accepted now\n%s", c.name, m, c.src)
		}
	}
	t.Logf("%d cells, %d unsafe on main and refused now, %d newly accepted with no captures", len(cells), unsafe, newly)
}
