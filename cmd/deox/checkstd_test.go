package main

import (
	"strings"
	"testing"
)

// TestCheckStdTree: a package of a standard library source tree is
// checked against that tree, not the embedded copy, so its @builtin
// declarations are the library's own (CI checks std that way).
func TestCheckStdTree(t *testing.T) {
	cache := t.TempDir()
	for _, dir := range []string{"../../std/runtime/sim", "../../std/os/", "../../std/crypto/sha256"} {
		out, err := deox(t, cache, []string{"DEOX_STD="}, "check", dir)
		if err != nil || strings.TrimSpace(out) != "ok" {
			t.Errorf("deox check %s: %v\n%s", dir, err, out)
		}
	}
}
