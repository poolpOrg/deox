package main

import (
	"path/filepath"

	"github.com/poolpOrg/deox/internal/irharden"
)

// irHardening returns the attributes for every function of the IR and
// the module flags, from the flags of the C unit, cached by the clang
// and the flags that matter (internal/irharden, which internal/testrun
// uses too). Nothing when clang does not answer.
func irHardening(tc toolchain, flags []string, cache string) (attrs, modFlags []string) {
	args := irharden.Args(tc.ir, flags)
	saved := filepath.Join(cache, "obj", objectKey(tc.target, tc.ir[0], args, "", irharden.Source)+".probe.ll")
	return irharden.Probe(tc.ir, flags, saved)
}

// parseProbe and passSanitizer are internal/irharden's, under the
// names this package's tests know them by.
func parseProbe(ll string) (attrs, modFlags []string) { return irharden.Parse(ll) }

func passSanitizer(flags []string) bool { return irharden.PassSanitizer(flags) }
