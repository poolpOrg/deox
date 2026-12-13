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

// TestMacroFlagsAgree holds compileLLVM's C (macroFlags) to the IR's
// form (PadsCallsIn) on every spelling of the flag: each spelling that
// gives the IR the calls reaches the C whole, so that both take one
// form, and a sanitizer's flags stay out.
func TestMacroFlagsAgree(t *testing.T) {
	for _, c := range []struct {
		flags string
		want  string
	}{
		{"-DDX_PADS_CALLS", "-DDX_PADS_CALLS"},
		{"-D DX_PADS_CALLS", "-D DX_PADS_CALLS"},
		{"-fsanitize=thread -D DX_PADS_CALLS=1 -g", "-D DX_PADS_CALLS=1"},
		{"-DDX_PADS_CALLS -U DX_PADS_CALLS", "-DDX_PADS_CALLS -U DX_PADS_CALLS"},
		{"-O2 -fsanitize=address,undefined", ""},
		{"-DDX_PADS_CALLS -D", "-DDX_PADS_CALLS"},
	} {
		in := strings.Fields(c.flags)
		got := macroFlags(in)
		if strings.Join(got, " ") != c.want {
			t.Errorf("macroFlags(%q) = %q, want %q", c.flags, strings.Join(got, " "), c.want)
		}
		if PadsCallsIn(got) != PadsCallsIn(in) {
			t.Errorf("%q: the C's macros %q ask for the calls %v, the IR %v", c.flags, got, PadsCallsIn(got), PadsCallsIn(in))
		}
	}
}
