package checker

import (
	"fmt"
	"strings"
	"testing"
)

// TestPrintFormatHint: println("x = {}", x) is valid, its arguments
// joined by a space, and is warned of as a format deox does not do; the
// f-string is spelled out when the pairs are {} and as many as what
// follows. A literal with braces and nothing after it, and one without
// a closing brace, say nothing.
func TestPrintFormatHint(t *testing.T) {
	for _, c := range []struct {
		call string
		want string // the warning, "" for none
	}{
		{`println("x = {}", x)`, `println does not format: it prints its arguments joined by a space; write println(f"x = {x}")`},
		{`print("{} and {}", x, name)`, `write print(f"{x} and {name}")`},
		{`println("{x}", x)`, `write an f-string, f"... {x} ..."`},
		{`println("{} and {}", x)`, `write an f-string`},
		{`println("braces {}")`, ""},
		{`println("{", x)`, ""},
		{`println("x =", x)`, ""},
		{`println(f"x = {x}")`, ""},
	} {
		src := "fn main() {\n    let x = 1\n    let name = \"ada\"\n    " + c.call + "\n    println(name)\n}\n"
		info, errs := Check(Config{StdRoot: stdRoot}, "hint.dx", []byte(src))
		if len(errs) != 0 {
			t.Errorf("%s: %v", c.call, errs)
			continue
		}
		var got []string
		for _, w := range info.Warnings {
			got = append(got, fmt.Sprintf("%s: %s", w.Pos, w.Msg))
		}
		switch {
		case c.want == "" && len(got) != 0:
			t.Errorf("%s: warned %v", c.call, got)
		case c.want != "" && (len(got) != 1 || !strings.Contains(got[0], c.want)):
			t.Errorf("%s: warnings %v, want one with %q", c.call, got, c.want)
		}
	}
}
