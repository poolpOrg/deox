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
				"sampling-count":           "quantum: shot count must be nonnegative",
				"sampling-budget":          "quantum: state exceeds byte budget",
				"sampling-negative-budget": "quantum: state exceeds byte budget",
				"sampling-fallback-budget": "quantum: state exceeds byte budget",
				"sampling-normalization":   "quantum: state not normalized",

				"density-count-low":       "quantum: density needs 1..15 qubits",
				"density-count-high":      "quantum: density needs 1..15 qubits",
				"density-budget":          "quantum: state exceeds byte budget",
				"density-negative-budget": "quantum: state exceeds byte budget",
				"density-row":             "quantum: density index out of range",
				"density-column":          "quantum: density index out of range",
				"density-wire":            "quantum: invalid qubit index",
				"density-control":         "quantum: control equals target",
				"density-gate":            "quantum: non-unitary gate",
				"density-dephase-nan":     "quantum: noise probability outside [0, 1]",
				"density-dephase-low":     "quantum: noise probability outside [0, 1]",
				"density-damp-high":       "quantum: noise probability outside [0, 1]",
				"density-damp-inf":        "quantum: noise probability outside [0, 1]",
				"density-noise-wire":      "quantum: invalid qubit index",
				"density-reduced-wire":    "quantum: invalid qubit index",
				"density-sample-nan":      "quantum: invalid measurement sample",
				"density-sample-high":     "quantum: invalid measurement sample",

				"modulus":            "quantum: modular synthesis needs a modulus in 2..256",
				"mod-coprime":        "quantum: multiplier must be in 1..modulus and coprime to it",
				"mod-fit":            "quantum: modulus must fit a register of at most eight wires",
				"mod-width":          "quantum: modulus must fit a register of at most eight wires",
				"order-precision":    "quantum: order precision must leave room for the work register",
				"recover-precision":  "quantum: phase precision must be in 1..30",
				"recover-sample":     "quantum: phase sample does not fit its precision",
				"shor-range":         "quantum: Shor reference accepts integers in 2..255",
				"shor-count":         "quantum: Shor attempts must be nonnegative",
				"shor-budget":        "quantum: state exceeds byte budget",
				"qft-empty":          "quantum: register must not be empty",
				"qft-repeat":         "quantum: repeated register wire",
				"qft-wire":           "quantum: invalid qubit index",
				"mark-basis":         "quantum: marked basis value does not fit the register",
				"phase-length":       "quantum: one unitary power is needed per estimate wire",
				"phase-overlap":      "quantum: a unitary power uses an estimate wire",
				"phase-nonunitary":   "quantum: phase estimation needs unitary powers",
				"grover-count":       "quantum: Grover iterations must be nonnegative",
				"grover-oracle":      "quantum: Grover needs a unitary phase oracle",
				"circuit-count":      "quantum: circuit needs 1..30 qubits",
				"circuit-bits":       "quantum: circuit needs 0..30 classical bits",
				"circuit-wire":       "quantum: invalid qubit index",
				"circuit-bit":        "quantum: classical bit index out of range",
				"circuit-duplicate":  "quantum: repeated control wire",
				"circuit-overlap":    "quantum: control equals target",
				"circuit-gate":       "quantum: non-unitary gate",
				"circuit-swap":       "quantum: control equals target",
				"circuit-append":     "quantum: circuit sizes differ",
				"circuit-size":       "quantum: circuit and state sizes differ",
				"circuit-nonunitary": "quantum: use run for a circuit with measurement or conditions",
				"circuit-shots":      "quantum: shot count must be nonnegative",
				"count-low":          "quantum: invalid qubit count", "count-high": "quantum: invalid qubit count",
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
