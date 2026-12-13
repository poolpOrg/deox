package cgen

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestKernelTraps runs the kernels of ../gpugen/testdata/traps.dx on a
// Vulkan device (Mesa's lavapipe in CI): a check that fails on the
// device panics on the host with the check's message, where it is, and
// the invocation, as it would on the processor.
func TestKernelTraps(t *testing.T) {
	needCC(t)
	if !haveLibrary(t, "vulkan") {
		t.Skip("no Vulkan loader to link")
	}
	src, err := os.ReadFile("../gpugen/testdata/traps.dx")
	if err != nil {
		t.Fatal(err)
	}
	bin := compile(t, "traps.dx", src)
	for _, tc := range []struct {
		arg  string
		want []string
	}{
		{"peek", []string{"panic: index out of range\n  in kernel main.peek (", "traps.dx:10), invocation 299\n"}},
		{"grow", []string{"panic: integer overflow in +\n  in main.bump, in the kernel main.grow (", "traps.dx:13), invocation 2"}},
	} {
		out, err := exec.Command(bin, tc.arg).CombinedOutput()
		if err == nil {
			t.Errorf("%s: exited 0: %s", tc.arg, out)
			continue
		}
		for _, w := range tc.want {
			if !strings.Contains(string(out), w) {
				t.Errorf("%s: no %q in\n%s", tc.arg, w, out)
			}
		}
		if strings.Contains(string(out), "not reached") {
			t.Errorf("%s: the program went on after the dispatch", tc.arg)
		}
	}
}
