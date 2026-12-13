package cgen

import (
	"os/exec"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// ifaceCowSource changes interface values through a mut method after
// they were copied (#1497, step 3): each copy is a value of its own, so
// a change through one is not seen through another. A copy shares its
// box until one of them is changed, which then takes a box of its own:
// a variable, a temporary (a copy, a call's result, an if's, a match's
// or a block's value), a match binding,
// a variable moved,
// an element of a list, a copy given
// where another interface with the same methods is wanted (a forwarding
// box, whose value is an interface value with a box of its own), a
// copied value given to a mut parameter, and a value never copied, whose
// box is changed in place.
const ifaceCowSource = `interface Bump {
    fn bump(mut)
    fn get() -> int
}

interface Knock {
    fn bump(mut)
    fn get() -> int
}

struct Plain {
    n: int
    tags: List[string]
}

fn (p: mut Plain) bump() {
    p.n += 1
    p.tags.push(f"t{p.n}")
}

fn (p: Plain) get() -> int => p.n * 100 + p.tags.len()

fn poke(x: mut Bump) {
    x.bump()
}

fn dup(x: Bump) -> Bump {
    let d = x
    return d
}

fn main() {
    let mut a: Bump = Plain{ n: 1, tags: [] }
    let b = a.copy()
    a.bump()
    println(f"direct: a {a.get()} b {b.get()}")
    b.copy().bump()
    dup(b.copy()).bump()
    let pick = b.get() == 100
    (if pick { b.copy() } else { b.copy() }).bump()
    (match pick {
        true  => b.copy()
        false => b.copy()
    }).bump()
    ({ b.copy() }).bump()
    println(f"temporaries: b {b.get()}")
    let mut o: Option[Bump] = Some(b.copy())
    match mut o {
        Some(v) => v.bump()
        None    => {}
    }
    let inner = o or panic("none")
    println(f"binding: o {inner.get()} b {b.get()}")
    let mut c = a
    let d = c.copy()
    c.bump()
    c.bump()
    println(f"moved: c {c.get()} d {d.get()}")
    let mut l = [Bump][b.copy(), b.copy()]
    let mut e = l[0].copy()
    e.bump()
    l[1].bump()
    println(f"list: e {e.get()} l0 {l[0].get()} l1 {l[1].get()}")
    let mut k: Knock = d.copy()
    let k2 = k.copy()
    k.bump()
    println(f"forwarded: k {k.get()} k2 {k2.get()} d {d.get()}")
    let mut q: Bump = Plain{ n: 7, tags: [] }
    let q2 = q.copy()
    poke(&q)
    println(f"param: q {q.get()} q2 {q2.get()}")
    let mut once: Bump = Plain{ n: 9, tags: [] }
    once.bump()
    println(f"alone: {once.get()}")
}
`

const ifaceCowWant = "direct: a 201 b 100\n" +
	"temporaries: b 100\n" +
	"binding: o 201 b 100\n" +
	"moved: c 403 d 201\n" +
	"list: e 201 l0 100 l1 201\n" +
	"forwarded: k 302 k2 201 d 201\n" +
	"param: q 801 q2 700\n" +
	"alone: 1001\n"

// TestIfaceCopyOnWrite holds a mut call through an interface value to
// changing that value alone (#1497, step 3), on both backends.
func TestIfaceCopyOnWrite(t *testing.T) {
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "ifacecow.dx", []byte(ifaceCowSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	run := func(t *testing.T, bin string) {
		t.Helper()
		got, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, got)
		}
		if string(got) != ifaceCowWant {
			t.Errorf("got:\n%s\nwant:\n%s", got, ifaceCowWant)
		}
	}
	t.Run("c", func(t *testing.T) {
		t.Parallel()
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		run(t, compileC(t, c, Links(info)...))
	})
	t.Run("llvm", func(t *testing.T) {
		t.Parallel()
		if _, err := exec.LookPath(clangPath()); err != nil {
			t.Skip("no clang")
		}
		c, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		run(t, compileLLVM(t, c, ll, Links(info)...))
	})
}
