package main

import (
	"regexp"
	"strconv"
	"testing"
)

// TestAsmUnchecked builds testdata/freestanding/asmunchecked for the
// Cortex-M33 and riscv32's virt under both backends and runs it (#2447).
// sym(f.unchecked) names the entry of an @export @nopanic function that
// calls its body without checking that its bound is there: with about
// 1 KiB left above the margin, less than the function's bound and more
// than its frame, a function written in assembly calls it through that
// entry and gets its result; through its usual entry, sym(f), the same
// call is a stack overflow. Hosted targets refuse sym(f.unchecked)
// (internal/checker's TestAsmUnchecked).
func TestAsmUnchecked(t *testing.T) {
	want := regexp.MustCompile(`^room ([0-9]+)\nunchecked 41\npanic: stack overflow\n`)
	boardRigs(t, []string{"cortexm33", "virt"}, func(r *boardRig) {
		out, code := r.boot(r.build("testdata/freestanding/asmunchecked", "asmunchecked", "", false), "-icount", "shift=0")
		m := want.FindStringSubmatch(out)
		if m == nil || code == 0 {
			r.t.Errorf("asmunchecked on %s: exit %d\n%s\nwant the unchecked entry's 41, then a stack overflow through the usual one", r.chip.Machine, code, out)
			return
		}
		if room, _ := strconv.Atoi(m[1]); room > 1200 {
			r.t.Errorf("asmunchecked on %s: %d bytes above the margin, want under 1200", r.chip.Machine, room)
		}
	})
}
