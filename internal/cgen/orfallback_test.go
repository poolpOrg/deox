package cgen

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// orFallbackSource binds by let what an or over a borrowed Option gives,
// l.get(i) or mk(i): the element where the list has one, a value the
// fallback makes where it has not (#1652). The let borrows, so what the
// fallback made is dropped where the binding's scope ends, and the
// element is not: each stage runs ten times and reports the boxes it
// left alive. Stages: the fallback taken, the element found (whose
// drop would free the list's own), in a loop body each iteration, with
// a break and a continue out of it, an early return, and a match and a
// destructuring let over the same or, which already dropped it.
const orFallbackSource = `import "os"
import "runtime"

struct Res {
    name: string
    b: ref int
}

fn mk(i: int) -> Res => Res{ name: "made", b: ref i }

@noinline fn taken(l: List[Res], i: int) -> int {
    let y = l.get(i) or mk(i)
    return y.name.len()
}

@noinline fn looped(l: List[Res]) -> int {
    let mut n = 0
    for k in 0..6 {
        let y = l.get(k) or mk(k)
        if k == 2 { continue }
        if k == 4 { break }
        n += y.name.len()
    }
    return n
}

@noinline fn early(l: List[Res], i: int) -> int {
    let y = l.get(i) or mk(i)
    if y.name.len() > 1 { return 1 }
    return 0
}

@noinline fn matched(l: List[Res], i: int) -> int {
    return match l.get(i) or mk(i) {
        Res{ name, b: _ } => name.len()
    }
}

@noinline fn destructured(l: List[Res], i: int) -> int {
    let Res{ name, b: _ } = l.get(i) or mk(i)
    return name.len()
}

fn main() {
    let what = os.args()[1]
    let mut l: List[Res] = []
    l.push(mk(1))
    let before = runtime.live_boxes()
    let mut n = 0
    for _ in 0..10 {
        if what == "taken" { n += taken(l, 5) }
        if what == "found" { n += taken(l, 0) }
        if what == "looped" { n += looped(l) }
        if what == "early" { n += early(l, 5) }
        if what == "matched" { n += matched(l, 5) }
        if what == "destructured" { n += destructured(l, 5) }
    }
    println(f"{what} {n} {runtime.live_boxes() - before} {l[0].name}")
}
`

// TestOrFallbackDropped holds a let bound to a borrowed or to dropping
// what its fallback made (#1652): the C backend left one box per call,
// as the flag it set was never read; the LLVM backend dropped it. No
// box is left on either, the list's element stays whole, and, under
// AddressSanitizer when the run is, nothing is freed twice.
func TestOrFallbackDropped(t *testing.T) {
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "orfallback.dx", []byte(orFallbackSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	want := map[string]string{
		"taken": "40", "found": "40", "looped": "120", "early": "10",
		"matched": "40", "destructured": "40",
	}
	run := func(t *testing.T, bin string) {
		for what, n := range want {
			cmd := exec.Command(bin, what)
			cmd.Env = os.Environ()
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Errorf("%s: %v\n%s", what, err, out)
				continue
			}
			if got, line := strings.TrimSpace(string(out)), what+" "+n+" 0 made"; got != line {
				t.Errorf("%s: got %q, want %q (the third field is the boxes left alive)", what, got, line)
			}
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
		bc, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		run(t, compileLLVM(t, bc, ll, Links(info)...))
	})
}
