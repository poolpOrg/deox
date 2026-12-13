package cgen

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// Invalid simulator inputs must panic before allocating a large state or
// touching amplitudes. Compile the native fixture once per backend.
func TestQuantumInvalidInputs(t *testing.T) {
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			src, err := os.ReadFile("testdata/quantum_invalid.dx")
			if err != nil {
				t.Fatal(err)
			}
			var bin string
			if backend == "c" {
				bin = compile(t, "quantum_invalid.dx", src)
			} else {
				info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "quantum_invalid.dx", src)
				if len(errs) != 0 {
					t.Fatal(errs)
				}
				c, ll, err := GenerateLLVM(info)
				if err != nil {
					t.Fatal(err)
				}
				bin = compileLLVM(t, c, ll, Links(info)...)
			}
			cases := map[string]string{
				"count-low": "quantum: invalid qubit count", "count-high": "quantum: invalid qubit count",
				"budget": "quantum: state exceeds byte budget", "negative-budget": "quantum: state exceeds byte budget",
				"target-low": "quantum: invalid qubit index", "target-high": "quantum: invalid qubit index",
				"control-low": "quantum: invalid qubit index", "control-high": "quantum: invalid qubit index",
				"equal": "quantum: control equals target", "measure-target": "quantum: invalid qubit index",
				"sample-low": "quantum: invalid measurement sample", "sample-high": "quantum: invalid measurement sample",
				"sample-nan": "quantum: invalid measurement sample", "sample-inf": "quantum: invalid measurement sample",
				"amplitude-low": "index out of range", "amplitude-high": "index out of range",
				"gate": "quantum: non-unitary gate", "controlled-gate": "quantum: non-unitary gate",
			}
			for name, want := range cases {
				t.Run(name, func(t *testing.T) {
					out, err := exec.Command(bin, name).CombinedOutput()
					if err == nil || !strings.Contains(string(out), "panic: "+want) {
						t.Fatalf("want %q, got %v: %s", want, err, out)
					}
				})
			}
		})
	}
}
