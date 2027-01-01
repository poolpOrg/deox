package checker

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

// TestSecretInferCells is the table of a public value beside a secret in
// a generic call (SPEC §4.6 and the Inference paragraph; #2229): the
// public value is taken as a Secret[T] where one is wanted, whatever
// the order of the arguments, and only in a slot where a call of a
// function that is not generic would widen it.
//
// The shapes:
//   - two: pick[T](a: T, b: T) -> T;
//   - three: pick3[T](a: T, b: T, c: T) -> T, the secret in the middle;
//   - pair: two[T, U](a: T, b: T, u: U) -> T, U fixed public by a third
//     argument;
//   - slice: sl[T](a: T, b: []T) -> T;
//   - mut: mu[T](a: T, b: mut T) -> T;
//   - list: li[T](a: T, b: List[T]) -> T.
//
// Each in both orders (the secret first, the public value first), with
// the public value written as a constant, a typed constant, a variable,
// an index, a field and a call, the call's type arguments written or
// inferred. A cell is accepted when its result is a secret the program
// declassifies.
//
// testdata/secretinfer.golden holds two columns per cell: main, what
// the checker said at the merge base of #2229's fix (27dd73aba's
// checker, written once and kept), and head, what it says now, which
// the test compares against. A cell main accepts stays accepted. The
// widening shapes (two, three, pair) are accepted in every form, and
// the slots §4.6 keeps public (slice, mut, list) stay refused when
// inferred.
//
// DEOX_SECRET_CELLS=head rewrites the head column from this checker,
// =main the main column (run in a tree with the old checker).
func TestSecretInferCells(t *testing.T) {
	// In parallel (#2352): its golden is its own file, written once at its end; a Check shares no state (TestConcurrent).
	t.Parallel()
	const golden = "testdata/secretinfer.golden"
	type cell struct{ shape, order, how, mode string }
	var cells []cell
	for _, s := range secretShapes {
		for _, o := range []string{"secret-first", "public-first"} {
			for _, h := range secretHows {
				if !s.widens && h.name != "var" {
					continue
				}
				for _, m := range []string{"inferred", "explicit"} {
					cells = append(cells, cell{s.name, o, h.name, m})
				}
			}
		}
	}
	got := map[cell]string{}
	for _, c := range cells {
		src := secretCellProgram(c.shape, c.order, c.how, c.mode)
		_, errs := Check(Config{StdRoot: stdRoot}, "cell.dx", []byte(src))
		got[c] = secretCellOutcome(errs)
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
	if col := os.Getenv("DEOX_SECRET_CELLS"); col != "" {
		var b strings.Builder
		b.WriteString("# shape order how mode | main | head: TestSecretInferCells (secretinfer_test.go)\n")
		for _, c := range cells {
			r := want[c]
			switch col {
			case "main":
				r.main = got[c]
			case "head":
				r.head = got[c]
			default:
				t.Fatalf("DEOX_SECRET_CELLS=%s: want main or head", col)
			}
			fmt.Fprintf(&b, "%s %s %s %s | %s | %s\n", c.shape, c.order, c.how, c.mode, r.main, r.head)
		}
		if err := os.WriteFile(golden, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	widens := map[string]bool{}
	for _, s := range secretShapes {
		widens[s.name] = s.widens
	}
	var changed []string
	for _, c := range cells {
		r, ok := want[c]
		if !ok {
			t.Errorf("%v: no row in %s", c, golden)
			continue
		}
		if got[c] != r.head {
			t.Errorf("%s %s %s %s: %s, the golden head column says %s\n%s", c.shape, c.order, c.how, c.mode, got[c], r.head, secretCellProgram(c.shape, c.order, c.how, c.mode))
		}
		if r.main == "ok" && r.head != "ok" {
			t.Errorf("%s %s %s %s: main accepts it and the head says %s", c.shape, c.order, c.how, c.mode, r.head)
		}
		if widens[c.shape] && r.head != "ok" {
			t.Errorf("%s %s %s %s: the public value is not taken as a secret: %s", c.shape, c.order, c.how, c.mode, r.head)
		}
		if !widens[c.shape] && c.mode == "inferred" && r.head == "ok" {
			t.Errorf("%s %s %s %s: a slot §4.6 keeps public is widened", c.shape, c.order, c.how, c.mode)
		}
		if r.main != r.head {
			changed = append(changed, fmt.Sprintf("%s %s %s %s: %s -> %s", c.shape, c.order, c.how, c.mode, r.main, r.head))
		}
	}
	sort.Strings(changed)
	for _, s := range changed {
		t.Log(s)
	}
}

// secretCellOutcome is a cell's outcome: ok, or the first error without
// its position, its numbers as N, cut at its first colon or semicolon.
func secretCellOutcome(errs []*Error) string {
	if len(errs) == 0 {
		return "ok"
	}
	msg := closureCellNum.ReplaceAllString(errs[0].Msg, "N")
	if i := strings.IndexAny(msg, ";:"); i > 0 {
		msg = msg[:i]
	}
	return "refused: " + strings.TrimSpace(msg)
}

// A shape: its function, how it is called with the secret S and the
// public P in each order, the explicit callee, and whether §4.6 widens
// the public value there.
type secretShape struct {
	name, decl, secretFirst, publicFirst string
	widens                               bool
}

var secretShapes = []secretShape{
	{"two", "fn pick[T](a: T, b: T) -> T => b\n", "pick(S, P)", "pick(P, S)", true},
	{"three", "fn pick3[T](a: T, b: T, c: T) -> T => b\n", "pick3(S, P, P)", "pick3(P, S, P)", true},
	{"pair", "fn two[T, U](a: T, b: T, u: U) -> T => b\n", "two(S, P, p)", "two(P, S, p)", true},
	{"slice", "fn sl[T](a: T, b: []T) -> T => a\n\nfn sl2[T](b: []T, a: T) -> T => a\n", "sl(S, xs[..])", "sl2(xs[..], S)", false},
	{"mut", "fn mu[T](a: T, b: mut T) -> T => a\n\nfn mu2[T](b: mut T, a: T) -> T => a\n", "mu(S, &m)", "mu2(&m, S)", false},
	{"list", "fn li[T](a: T, b: List[T]) -> T => a\n\nfn li2[T](b: List[T], a: T) -> T => a\n", "li(S, ys)", "li2(ys, S)", false},
}

// How the public value is written.
type secretHow struct{ name, expr string }

var secretHows = []secretHow{
	{"const", "9"},
	{"typed", "9 as u8"},
	{"var", "p"},
	{"index", "xs[0]"},
	{"field", "h.v"},
	{"call", "pubv()"},
}

func secretCellProgram(shape, order, how, mode string) string {
	var s secretShape
	for _, x := range secretShapes {
		if x.name == shape {
			s = x
		}
	}
	var h secretHow
	for _, x := range secretHows {
		if x.name == how {
			h = x
		}
	}
	call := s.secretFirst
	if order == "public-first" {
		call = s.publicFirst
	}
	call = strings.ReplaceAll(call, "S", "k")
	call = strings.ReplaceAll(call, "P", h.expr)
	if mode == "explicit" {
		i := strings.Index(call, "(")
		args := "[Secret[u8]]"
		if shape == "pair" {
			args = "[Secret[u8], u8]"
		}
		call = call[:i] + args + call[i:]
	}
	var b strings.Builder
	b.WriteString("struct H {\n    v: u8\n}\n\nfn pubv() -> u8 => 9\n\n")
	b.WriteString(s.decl)
	b.WriteString("\nfn main() {\n")
	b.WriteString("    let k: Secret[u8] = 7 as u8\n    let p: u8 = 9\n    let mut m: u8 = 9\n    let xs = [9 as u8, 1 as u8]\n    let ys: List[u8] = [9 as u8]\n    let h = H{ v: 9 }\n")
	b.WriteString("    let r = " + call + "\n")
	b.WriteString("    println(f\"{declassify(r)} {p} {m} {xs[0]} {ys.len()} {h.v}\")\n}\n")
	return b.String()
}
