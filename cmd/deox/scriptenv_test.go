package main

import (
	"slices"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// TestScriptEnvHoldsTheBuildsVariables: deox run's script key holds every
// variable a build of this machine reads (scriptEnv), so that a run
// after one changes builds again rather than exec the program of the
// value before. The list grew in two pull requests at once, #2452's
// include variables and #2458's SDK ones, and was merged by hand: a
// member dropped in a later merge would pass every other test (rename's
// review of #2452). The compiler's include variables are target's own
// list, so a variable added there is held here too.
func TestScriptEnvHoldsTheBuildsVariables(t *testing.T) {
	want := []string{
		"CC", "DEOX_CFLAGS", "DEOX_CLANG", "DEOX_SYSROOT", "DEOX_TCC", "DEOX_OPENSSL_DIR", "DEOX_STD", "PATH",
		// What the compiler searches for a header (#2426).
		"CPATH", "C_INCLUDE_PATH",
		// Which SDK and which Xcode's clang, on macOS (#2458).
		"SDKROOT", "DEVELOPER_DIR", "TOOLCHAINS",
		// Whether proven operations keep their checks (cgen.ProvenGuard,
		// #2473): the generated text differs.
		"DEOX_PROVEN_GUARD",
	}
	want = append(want, target.IncludeEnv...)
	for _, v := range want {
		if !slices.Contains(scriptEnv, v) {
			t.Errorf("scriptEnv lacks %s: deox run would exec the program of its value before", v)
		}
	}
	seen := map[string]bool{}
	for _, v := range scriptEnv {
		if seen[v] {
			t.Errorf("scriptEnv names %s twice", v)
		}
		seen[v] = true
	}
}
