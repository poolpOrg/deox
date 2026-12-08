package checker

import (
	"strings"
	"testing"
)

// TestDowncastSecretModule checks that a type with a @secret field is
// read out of a box in its own package only (SPEC §3.8):
// testdata/modules/secretdown reads a keys.Key in package keys, which
// is let through, and in main, directly, through a generic function's
// instance and through a generic type's method's, which are refused; a
// keys.Plain is read anywhere.
func TestDowncastSecretModule(t *testing.T) {
	_, errs := CheckDir(Config{StdRoot: stdRoot}, "testdata/modules/secretdown")
	want := map[int]string{
		23: "as? keys.Key: keys.Key's field k is @secret; a value with @secret fields is read out of a box only in its own package",
		25: "this instance of first has keys.Key for T, whose as? T at 4:18 is refused: keys.Key's field k is @secret",
		26: "this instance of peek has keys.Key for T, whose as? T at 15:18 is refused: keys.Key's field k is @secret",
	}
	for _, e := range errs {
		w, ok := want[e.Pos.Line]
		if !ok || !strings.Contains(e.Msg, w) {
			t.Errorf("unexpected error: %v", e)
			continue
		}
		delete(want, e.Pos.Line)
	}
	for line, w := range want {
		t.Errorf("line %d: expected an error containing %q", line, w)
	}
}
