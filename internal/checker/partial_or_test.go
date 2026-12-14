package checker

import (
	"strings"
	"testing"
)

// TestOrOnBareOption checks a function whose result type is written
// without its argument, `-> Option`, called on the left of `or`: what
// an editor shows while the type is being typed. The checker reports
// it and goes on; it once read the missing argument and panicked.
func TestOrOnBareOption(t *testing.T) {
	src := "fn decode(s: string) -> Option {\n    return None\n}\n\nfn main() {\n    let v = decode(\"a\") or \"\"\n    println(v)\n}\n"
	for _, partial := range []bool{false, true} {
		_, errs := Check(Config{StdRoot: stdRoot, Partial: partial}, "bare.dx", []byte(src))
		found := false
		for _, e := range errs {
			found = found || strings.Contains(e.Msg, "Option")
		}
		if !found {
			t.Errorf("partial=%v: errors %v, want one about Option", partial, errs)
		}
	}
}
