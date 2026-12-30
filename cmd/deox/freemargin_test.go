package main

import (
	"testing"

	"github.com/poolpOrg/deox/internal/framesplit"
)

// TestFreeStackMargin: the margin a freestanding build splits against is
// the one the runtime is compiled with, $DEOX_CFLAGS's
// -DDX_STACK_MARGIN=N in either spelling, else deox_free.h's 8 KiB
// (#2358). A margin the driver misread would set the split's threshold
// apart from the check's.
func TestFreeStackMargin(t *testing.T) {
	for _, c := range []struct {
		flags []string
		want  int64
	}{
		{nil, 8 * 1024},
		{[]string{"-O2", "-DDX_STACK_MARGIN=65536"}, 65536},
		{[]string{"-D", "DX_STACK_MARGIN=16384", "-O2"}, 16384},
		{[]string{"-DDX_STACK_MARGIN=0x4000"}, 0x4000},
		{[]string{"-DDX_OTHER=65536"}, 8 * 1024},
		{[]string{"-D"}, 8 * 1024},
	} {
		if got := framesplit.FreeMargin(c.flags); got != c.want {
			t.Errorf("FreeMargin(%q) = %d, want %d", c.flags, got, c.want)
		}
	}
}
