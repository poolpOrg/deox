package checker

import (
	"strings"
	"testing"
)

// TestCapturingClosureNotCopied holds the invariant the cycle collector's
// trace of a closure's environment relies on (#1995, SPEC §2.9's
// closures): a function value with an environment of its own has one
// owner. Copying one, by .copy() or by a struct copy of a holder, is
// refused; a closure that captures nothing, or a function named as a
// value, is copied where it is taken, and the original stays usable.
func TestCapturingClosureNotCopied(t *testing.T) {
	refused := map[string]string{
		"by .copy()": `
fn make(n: int) -> fn() -> int {
    return fn() -> int { return n }
}

fn main() {
    let f = make(1)
    let g = f.copy()
    discard g()
}
`,
		"a holder copied": `
struct Holder {
    f: fn() -> int
}

fn main() {
    let n = 2
    let h = Holder{ f: fn() -> int { return n } }
    let k = h.copy()
    discard (k.f)()
}
`,
	}
	for name, src := range refused {
		_, errs := Check(Config{StdRoot: "../../std"}, "copy.dx", []byte(src))
		found := false
		for _, e := range errs {
			if strings.Contains(e.Error(), "cannot be copied") {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: a capturing closure was copied, errors %v", name, errs)
		}
	}
	plain := `
fn one() -> int => 1

fn main() {
    let f = fn() -> int { return 3 }
    let g = f
    let h = one
    let k = h
    discard f() + g() + h() + k()
}
`
	if _, errs := Check(Config{StdRoot: "../../std"}, "plain.dx", []byte(plain)); len(errs) != 0 {
		t.Errorf("a function value with no environment: %v", errs)
	}
}
