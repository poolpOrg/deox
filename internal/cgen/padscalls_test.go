package cgen

import (
	"strings"
	"testing"
)

// TestPadsCallsIn holds PadsCallsIn to the compiler's reading of -D and
// -U: the last word on DX_PADS_CALLS wins, and only that name counts.
func TestPadsCallsIn(t *testing.T) {
	for _, c := range []struct {
		flags string
		want  bool
	}{
		{"", false},
		{"-O2 -g", false},
		{"-DDX_PADS_CALLS", true},
		{"-DDX_PADS_CALLS=1", true},
		{"-D DX_PADS_CALLS", true},
		{"-fsanitize=thread -DDX_PADS_CALLS -g", true},
		{"-DDX_PADS_CALLS -UDX_PADS_CALLS", false},
		{"-DDX_PADS_CALLS -U DX_PADS_CALLS", false},
		{"-UDX_PADS_CALLS -DDX_PADS_CALLS", true},
		{"-DDX_PADS_CALLSX", false},
		{"-DDX_PADS", false},
		{"-D", false},
	} {
		if got := PadsCallsIn(strings.Fields(c.flags)); got != c.want {
			t.Errorf("PadsCallsIn(%q) = %v, want %v", c.flags, got, c.want)
		}
	}
}
