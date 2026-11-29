package checker

import (
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// TestHalfInC checks where a 16-bit float crosses into C by value
// (docs/f16.md, step 4): on amd64 and arm64, whose C ABIs pass a
// _Float16 and a __bf16 in a vector register, in a C function, a C
// function pointer type and an @export function; on any other target
// each is refused with the u16 to pass instead.
func TestHalfInC(t *testing.T) {
	const src = `extern "c" fn halve(x: f16) -> bf16
extern "c" fn apply(f: extern "c" fn(bf16) -> i32) -> i32

@export("half_cb")
fn cb(x: f16) -> int {
    return 0
}

fn main() {}
`
	for _, c := range []struct {
		tg   target.Target
		want []string
	}{
		{target.Target{OS: "linux", Arch: "amd64"}, nil},
		{target.Target{OS: "linux", Arch: "arm64"}, nil},
		{target.Target{OS: "darwin", Arch: "arm64"}, nil},
		{target.Target{OS: "wasi", Arch: "wasm32"}, []string{
			"1:21: parameter x of a C function is an f16 by value, which C on wasi/wasm32 cannot pass, having no _Float16 or __bf16 there: pass f16.to_bits(x), a u16, and take a uint16_t in C",
			"1:32: the result of a C function is a bf16 by value",
			"2:38: parameter 1 of a C function is a bf16 by value",
			"4:1: parameter x of a C function is an f16 by value",
		}},
		{target.Target{OS: "linux", Arch: "riscv64"}, []string{
			"1:21: parameter x of a C function is an f16 by value, which C on linux/riscv64 cannot pass",
		}},
	} {
		_, errs := Check(Config{StdRoot: stdRoot, Target: c.tg}, "half.dx", []byte(src))
		var got []string
		for _, e := range errs {
			got = append(got, e.Error())
		}
		all := strings.Join(got, "\n")
		if c.want == nil && len(errs) > 0 {
			t.Errorf("%s: %s", c.tg, all)
		}
		for _, w := range c.want {
			if !strings.Contains(all, w) {
				t.Errorf("%s: no error %q in:\n%s", c.tg, w, all)
			}
		}
	}
}
