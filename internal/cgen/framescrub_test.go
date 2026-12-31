package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/framesplit"
	"github.com/poolpOrg/deox/internal/target"
)

// TestFrameDynamicIsScrubPad pins what the frame check (#2358,
// internal/framesplit) takes a "dynamic" frame to be: the scrub entry's
// pad below its frame, DX_SCRUB_PAD bytes, the one variable-length array
// of the runtime and of generated C. framesplit.ScrubPad is the macro's
// value, and every -Wvla the compiler finds, in the hosted runtime and in
// a program whose functions scrub, is DX_SCRUB_BELOW's. Another one would
// be a frame whose size the check reads too small.
func TestFrameDynamicIsScrubPad(t *testing.T) {
	core, err := os.ReadFile("runtime/deox_core.h")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^#define DX_SCRUB_PAD (\d+)$`).FindSubmatch(core)
	if m == nil {
		t.Fatal("deox_core.h defines no DX_SCRUB_PAD as a number")
	}
	if n, _ := strconv.Atoi(string(m[1])); n != framesplit.ScrubPad {
		t.Errorf("DX_SCRUB_PAD is %d, framesplit.ScrubPad %d", n, framesplit.ScrubPad)
	}
	needCC(t)
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "scrub.dx", []byte(scrubSource()))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c, "DX_SCRUB_BELOW()") {
		t.Fatal("the program has no scrub entry: the test would see no pad")
	}
	dir := t.TempDir()
	h, rt := Runtime()
	for name, text := range map[string]string{"deox.h": h, "deox.c": rt, "prog.c": c} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cc := target.HostCCEnv(target.OnPath)
	pads := 0
	for _, unit := range []string{"deox.c", "prog.c"} {
		args := append([]string{"-std=gnu11", "-fsyntax-only", "-Wvla", "-fdiagnostics-color=never", "-I", dir}, target.Host().CFlags()...)
		out, err := exec.Command(cc, append(args, filepath.Join(dir, unit))...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s %s: %v\n%s", cc, unit, err, out)
		}
		// One diagnostic: its warning line and the notes under it, up to
		// the next warning.
		for _, d := range regexp.MustCompile(`(?m)^\S.*: warning: `).Split(string(out), -1)[1:] {
			first, _, _ := strings.Cut(d, "\n")
			if !strings.Contains(first, "[-Wvla") {
				continue
			}
			if !strings.Contains(d, "DX_SCRUB_BELOW") {
				t.Errorf("%s: a variable-length array that is not the scrub pad:\n%s", unit, d)
				continue
			}
			pads++
		}
	}
	if pads == 0 {
		t.Errorf("no -Wvla on DX_SCRUB_BELOW: the compiler did not report the pad, so the test sees nothing")
	}
}
