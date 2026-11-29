package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

var updateSandbox = flag.Bool("update-sandbox", false, "rewrite testdata/sandbox/promises.golden")

// TestSandboxPromises holds -sandbox to a golden list: for one program
// per capability, the promises it pledges on OpenBSD, or why it is
// refused (docs/hardening.md, step 4). No CI runner is an OpenBSD
// machine, so this list is what -sandbox is checked against until a
// program has been run so there; a change to it is a change to what a
// sandboxed program may do, to be read as such.
func TestSandboxPromises(t *testing.T) {
	std, _ := filepath.Abs("../../std")
	progs, _ := filepath.Glob("testdata/sandbox/*.dx")
	var got strings.Builder
	for _, prog := range progs {
		src, err := os.ReadFile(prog)
		if err != nil {
			t.Fatal(err)
		}
		info, errs := checker.Check(checker.Config{StdRoot: std, Target: target.Target{OS: "openbsd", Arch: "amd64"}}, prog, src)
		if len(errs) > 0 {
			t.Fatalf("%s: %v", prog, errs[0])
		}
		name := strings.TrimSuffix(filepath.Base(prog), ".dx")
		if p, err := pledgeOf(info); err != nil {
			fmt.Fprintf(&got, "%s: refused: %s\n", name, err)
		} else {
			fmt.Fprintf(&got, "%s: %s\n", name, p)
		}
	}
	golden := "testdata/sandbox/promises.golden"
	if *updateSandbox {
		if err := os.WriteFile(golden, []byte(got.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != string(want) {
		t.Errorf("the promises changed (go test -run TestSandboxPromises -update-sandbox rewrites %s):\n%s\nwant\n%s", golden, got.String(), want)
	}
}

// TestSandboxRefusals checks that deox build -sandbox says why it
// cannot build what it cannot pledge, here for this machine when it is
// not OpenBSD.
func TestSandboxRefusals(t *testing.T) {
	if target.Host().OS == "openbsd" {
		t.Skip("builds for another system than OpenBSD")
	}
	t.Parallel()
	src, _ := filepath.Abs("testdata/sandbox/none.dx")
	cmd := exec.Command(driver(t), "build", "-sandbox", "-o", filepath.Join(t.TempDir(), "p"), src)
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t))
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "only OpenBSD has pledge(2)") {
		t.Errorf("deox build -sandbox for %s: %v\n%s", target.Host(), err, out)
	}
}
