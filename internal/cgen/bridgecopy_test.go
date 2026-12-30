package cgen

import (
	"fmt"
	"path/filepath"
	"sort"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestBridgeCopies: no bridge of the LLVM backend's test builds of
// std's crypto packages and net/quic copies a secret from a caller that
// does not scrub. A bridge passes what it does not take by address by
// value, a copy the C compiler makes in the bridge's own frame; called
// from an IR function that holds no secret, the bridge calls the
// callee's scrubbing entry, and the copy lies above that entry's scrub.
// So it was for AES-GCM's Cipher, read through a ref for seal and open:
// its AES schedule, the h fields and H's powers stayed below the call
// on every CPU path, until a bridged build passed a large borrowed
// parameter by address (#2395). A survey of these builds then found
// that call and no other; this holds it at none, at build time, for the
// next call of that shape, whatever its frames test would read.
//
// The control: results still cross by value, from callers that scrub,
// since a caller that receives a secret holds one (HMAC's new, ML-KEM's
// from_seed): the test must see those, or it sees nothing.
func TestBridgeCopies(t *testing.T) {
	if testing.Short() {
		t.Skip("generates the LLVM test builds of the crypto packages")
	}
	std := "../../std"
	dirs, err := filepath.Glob(filepath.Join(std, "crypto", "*"))
	if err != nil {
		t.Fatal(err)
	}
	dirs = append(dirs, filepath.Join(std, "net", "quic"))
	var bad []string
	scrubbing := 0
	built := 0
	for _, dir := range dirs {
		if tests, _ := filepath.Glob(filepath.Join(dir, "*_test.dx")); len(tests) == 0 {
			continue
		}
		info, errs := checker.CheckDir(checker.Config{StdRoot: std, Test: true}, dir)
		if len(errs) > 0 {
			t.Errorf("%s: %v", dir, errs[0])
			continue
		}
		pkg, _ := filepath.Rel(std, dir)
		bridgeCopySink = func(callee, what, typ string, size int64, callerScrubs bool) {
			if callerScrubs {
				scrubbing++
				return
			}
			bad = append(bad, fmt.Sprintf("%s: %s %s of %s, %d bytes", filepath.ToSlash(pkg), what, typ, callee, size))
		}
		_, _, err := GenerateLLVMTests(info)
		bridgeCopySink = nil
		if err != nil {
			t.Errorf("%s: %v", dir, err)
			continue
		}
		built++
	}
	if built < 20 {
		t.Fatalf("%d packages built, want the crypto packages and net/quic", built)
	}
	sort.Strings(bad)
	for _, b := range bad {
		t.Errorf("a bridge copies a secret from a caller that does not scrub, above the scrub (#2395): %s", b)
	}
	if scrubbing == 0 {
		t.Errorf("no bridge copy from a caller that scrubs: the survey sees nothing")
	}
	t.Logf("%d packages, %d copies from callers that scrub", built, scrubbing)
}
