package checker

import (
	"strings"
	"testing"
)

// TestWhileTrueNamesLoop: a body with a result that ends in while true
// with no break is refused, as a while is not taken to never end, and
// the error says to write loop, not to add a return. A loop needs none.
func TestWhileTrueNamesLoop(t *testing.T) {
	for _, c := range []struct {
		body string
		want string // a part of the one error, "" for none
	}{
		{"while true {\n        if i > 3 { return i }\n        i += 1\n    }", "write this while true as loop { ... }"},
		{"while (true) { return i }", "write this while true as loop { ... }"},
		{"loop {\n        if i > 3 { return i }\n        i += 1\n    }", ""},
		{"while true { break }", "add a return at the end"},
		{"while i < 3 { return i }", "add a return at the end"},
	} {
		src := "fn f() -> int {\n    let mut i = 0\n    " + c.body + "\n}\nfn main() { println(f()) }\n"
		_, errs := Check(Config{StdRoot: stdRoot}, "loop.dx", []byte(src))
		switch {
		case c.want == "" && len(errs) != 0:
			t.Errorf("%q: %v", c.body, errs)
		case c.want != "" && (len(errs) != 1 || !strings.Contains(errs[0].Error(), c.want)):
			t.Errorf("%q: errors %v, want one with %q", c.body, errs, c.want)
		}
	}
	src := "fn main() {\n    let g = fn() -> int {\n        while true { return 1 }\n    }\n    println(g())\n}\n"
	_, errs := Check(Config{StdRoot: stdRoot}, "closure.dx", []byte(src))
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "closure must return a int on every path; write this while true as loop") {
		t.Errorf("closure: %v", errs)
	}
}
