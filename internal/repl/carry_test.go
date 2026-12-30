package repl

import (
	"strings"
	"testing"
)

// TestSessionCarryIsNoRead runs sessions with a stored closure that
// changes its copy of a variable (SPEC §2.9, #1416): the REPL's own
// carry of the variable into the next input, and its show of a value
// an input declares, are not the read after the closure that the rule
// refuses (#2253). A read an input writes is, in that input or a later
// one, and the message names it by input, never by a line the session
// wrote.
func TestSessionCarryIsNoRead(t *testing.T) {
	cases := []struct {
		name, in, out string
		errs          []string // each in the errors, in order
		not           []string // none of these in them
	}{
		{"a stored closure and no read", `let mut x = 0
let mut fs = [fn()][]
fs.push(fn() { x += 1 })
fs[0]()
fs.len()
`, "x: int = 0\nfs: List[fn()] = []\nint = 1\n", nil, []string{"line "}},
		{"a closure a let keeps, shown", `let mut z = 0
let h = fn() { z += 1 }
`, "z: int = 0\nh: fn() = <fn()>\n", nil, []string{"line "}},
		{"a read in a later input", `let mut x = 0
let mut fs = [fn()][]
fs.push(fn() { x += 1 })
x
`, "x: int = 0\nfs: List[fn()] = []\n", []string{"[4]:1: x is changed inside the closure at [3]:1:9, which keeps its own copy of it", "and read here after it"}, []string{"line ", "[3]:1:9: x"}},
		{"a later read in a call, shown", `let mut x = 0
let mut fs = [fn()][]
fs.push(fn() { x += 1 })
println(f"{x}")
`, "x: int = 0\nfs: List[fn()] = []\n", []string{"[4]:1: x is changed inside the closure at [3]:1:9", "and read here after it"}, []string{"line ", "returns nothing", "\n["}},
		{"a read in the closure's own input", `let mut y = 0
let mut gs = [fn()][]
gs.push(fn() { y += 1 }); println(f"{y}")
`, "y: int = 0\ngs: List[fn()] = []\n", []string{"y is changed inside this closure", "read at [3]:1 after it"}, []string{"line "}},
		{"a read in the loop's next round", `let mut w = [int][]
for i in 0..3 {
    if w.len() > 1 => println("two seen")
    let mut note = fn() { w.push(i) }
    note()
}
`, "w: List[int] = []\n", []string{"w is changed inside this closure", "read at [2]:2 in the loop's next round"}, []string{"line "}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			out, errs := runSession(t, c.in+":quit\n")
			if out != c.out {
				t.Errorf("printed\n%s\nwant\n%s\n(errors\n%s)", out, c.out, errs)
			}
			at := 0
			for _, w := range c.errs {
				i := strings.Index(errs[at:], w)
				if i < 0 {
					t.Errorf("errors\n%s\nwant %q (in order)", errs, w)
					break
				}
				at += i + len(w)
			}
			if len(c.errs) == 0 && errs != "" {
				t.Errorf("errors\n%s\nwant none", errs)
			}
			for _, w := range c.not {
				if strings.Contains(errs, w) {
					t.Errorf("errors\n%s\nname %q", errs, w)
				}
			}
		})
	}
}
