package checker

import (
	"os"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// TestZeroSizedLayout: the checker's layout of a @c struct holding a
// [0]T is C's (#2492), on the host and on a 32-bit none target:
// testdata/ok/zerosize.dx states gcc's and clang's figures with @size
// and @offset, and checks clean on both. A struct of a [0]u8 alone
// stated at one byte, the size the other empty types have, is refused
// with its real figure, 0.
func TestZeroSizedLayout(t *testing.T) {
	src, err := os.ReadFile("testdata/ok/zerosize.dx")
	if err != nil {
		t.Fatal(err)
	}
	arm, err := target.Parse("none/arm")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		tg   target.Target
	}{{"host", target.Host()}, {"none-arm", arm}} {
		t.Run(c.name, func(t *testing.T) {
			if _, errs := Check(Config{StdRoot: stdRoot, Target: c.tg}, "zerosize.dx", src); len(errs) != 0 {
				t.Errorf("testdata/ok/zerosize.dx for %s: %v", c.name, errs)
			}
			one := strings.Replace(string(src), "@c @size(0) struct OnlyZero", "@c @size(1) struct OnlyZero", 1)
			_, errs := Check(Config{StdRoot: stdRoot, Target: c.tg}, "zerosize.dx", []byte(one))
			if len(errs) != 1 || !strings.Contains(errs[0].Error(), "OnlyZero is 0 bytes as C lays it out, and @size(1) says 1") {
				t.Errorf("OnlyZero stated at 1 byte for %s: %v, want it refused at its 0 bytes", c.name, errs)
			}
		})
	}
}
