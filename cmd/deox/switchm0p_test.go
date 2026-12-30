package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSwitchCortexM0p: std/runtime/switch does not serve the Cortex-M0+
// (docs/freestanding.md, #2374). The M0+ is arm too, so the package's
// arm entry is selected and the program checks, unlike
// TestSwitchOtherArch's architectures, which stop at the check; then
// the entry, Thumb-2 with the FPU's registers, is refused by the M0+'s
// assembler, which takes Thumb-1 alone, and the build fails, under both
// backends. The M33 builds the same program, as the control.
func TestSwitchCortexM0p(t *testing.T) {
	// A freestanding build joins its objects with ld.lld, as
	// TestArmAtomics's do: without either tool this skips, and quick's
	// edited pass runs it again with the driver job's tools.
	for _, tool := range []string{"clang", "ld.lld"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	dir := t.TempDir()
	src := "import \"ffi\"\nimport \"runtime/switch\"\n\n@align(16) let mut stack: [4096]u32 = [4096]u32{}\n\nfn worker() {\n    loop { }\n}\n\nfn main() {\n    unsafe { discard switch.start(ffi.address(&stack[0]), 4096 * 4, worker) }\n    switch.run(1000, 0)\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	if out, errs, code := cli(t, cache, dir, "", "check", "-target", "none-cortexm0p/arm", "main.dx"); code != 0 {
		t.Errorf("deox check -target none-cortexm0p/arm: exit %d, want the program to check\n%s%s", code, out, errs)
	}
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			obj := filepath.Join(dir, "m33-"+backend+".o")
			if out, errs, code := cli(t, cache, dir, "", "build", "-backend="+backend, "-target", "none-cortexm33/arm", "-o", obj, "main.dx"); code != 0 {
				t.Fatalf("deox build -target none-cortexm33/arm: exit %d\n%s%s", code, out, errs)
			}
			obj = filepath.Join(dir, "m0p-"+backend+".o")
			out, errs, code := cli(t, cache, dir, "", "build", "-backend="+backend, "-target", "none-cortexm0p/arm", "-o", obj, "main.dx")
			const want = "instruction requires: thumb2"
			if code == 0 || !strings.Contains(out+errs, want) {
				t.Errorf("deox build -target none-cortexm0p/arm: exit %d, want the assembler's refusal, %q\n%s%s", code, want, out, errs)
			}
		})
	}
}
