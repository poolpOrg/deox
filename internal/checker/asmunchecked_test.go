package checker

import (
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// TestAsmUnchecked holds sym(f.unchecked) (#2447): on a freestanding
// target, the entry of an @export @nopanic function that does not check
// its bound, refused for any other function and any other name after
// the dot; on a target with tasks, refused for every function, since a
// call from assembly there is entered as a C callback is and may run on
// a task's stack, the one stack whose check the entry would skip.
func TestAsmUnchecked(t *testing.T) {
	src := []byte(`@export("guarded")
@nopanic
fn guarded() { }

@export("shown")
fn shown() { }

@nopanic
fn quiet() { }

extern "c" fn names() asm {
    arm {
        "bl {a}"
        "bl {b}"
        "bl {c}"
        "bl {d}"
        "bx lr"
        a = sym(guarded.unchecked)
        b = sym(shown.unchecked)
        c = sym(quiet.unchecked)
        d = sym(guarded.raw)
    }
    amd64 {
        "call {a}"
        "ret"
        a = sym(guarded.unchecked)
    }
}

fn main() {
    unsafe { names() }
}
`)
	for _, c := range []struct {
		tg   target.Target
		want map[int]string
	}{
		{target.Target{OS: "none", Board: "cortexm33", Arch: "arm"}, map[int]string{
			19: "sym(shown.unchecked) names the entry of an @export @nopanic function that does not check its bound, and shown is not one",
			20: "sym(quiet.unchecked) names the entry of an @export @nopanic function that does not check its bound, and quiet is not one",
			21: "guarded.raw names nothing: of a function, sym takes the function, sym(guarded), or the entry of an @export @nopanic one that does not check its bound, sym(guarded.unchecked)",
		}},
		// Every block is checked, the arm one too: each sym(.unchecked)
		// is refused here, and the misspelt one as on none.
		{target.Target{OS: "linux", Arch: "amd64"}, map[int]string{
			18: "sym(guarded.unchecked) is for a freestanding target's assembly, on a stack it accounts for itself, and linux/amd64 has tasks",
			19: "sym(shown.unchecked) is for a freestanding target's assembly",
			20: "sym(quiet.unchecked) is for a freestanding target's assembly",
			21: "guarded.raw names nothing",
			26: "sym(guarded.unchecked) is for a freestanding target's assembly, on a stack it accounts for itself, and linux/amd64 has tasks",
		}},
	} {
		_, errs := Check(Config{StdRoot: stdRoot, Target: c.tg}, "m.dx", src)
		want := map[int]string{}
		for k, v := range c.want {
			want[k] = v
		}
		for _, e := range errs {
			if w, ok := want[e.Pos.Line]; ok && strings.Contains(e.Msg, w) {
				delete(want, e.Pos.Line)
				continue
			}
			t.Errorf("%s: unexpected %v", c.tg, e)
		}
		for line, w := range want {
			t.Errorf("%s: line %d: no error %q", c.tg, line, w)
		}
	}
}
