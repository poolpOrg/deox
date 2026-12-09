package cgen

import "strings"

// PadsCallsIn reports whether flags for the C compiler define
// DX_PADS_CALLS, which asks deox.h for the calls of dx_pad_push and
// dx_pad_pop in place of the inline push and pop of a frame's pad: as
// -DDX_PADS_CALLS, -DDX_PADS_CALLS=VALUE, or -D followed by either. A
// later -UDX_PADS_CALLS takes it back, as it does for the compiler. The
// driver sets checker.Info.PadsCalls from it, so that the IR takes the
// calls when the C does (padSlotAsm).
func PadsCallsIn(flags []string) bool {
	const name = "DX_PADS_CALLS"
	set := false
	for i := 0; i < len(flags); i++ {
		f := flags[i]
		var def, undef string
		switch {
		case f == "-D" || f == "-U":
			if i+1 == len(flags) {
				continue
			}
			i++
			if f == "-D" {
				def = flags[i]
			} else {
				undef = flags[i]
			}
		case strings.HasPrefix(f, "-D"):
			def = f[2:]
		case strings.HasPrefix(f, "-U"):
			undef = f[2:]
		}
		if def != "" {
			if n, _, _ := strings.Cut(def, "="); n == name {
				set = true
			}
		}
		if undef == name {
			set = false
		}
	}
	return set
}
