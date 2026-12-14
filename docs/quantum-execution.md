# Quantum circuit execution optimizations

## Explicit gate fusion

`Circuit.fused()` and `Unitary.fused()` produce a new description with
adjacent gates composed when their target and positive control mask match.
For gates A then B, the product is B A, including its global phase. This
matters for controlled gates: a phase on the controlled subspace is observable.
The original description and both register widths remain unchanged.

```dx file=code/quantum_fusion.dx
import "quantum"

fn main() {
    let mut c = quantum.circuit(1, 0)
    c.apply(quantum.h(), 0)
    c.apply(quantum.h(), 0)
    c.apply(quantum.x(), 0)
    let fused = c.fused()
    println(c.operations().len())
    println(fused.operations().len())
}
```

```text output=code/quantum_fusion.dx
3
1
```

The pass is linear in instruction count. It neither reorders gates nor
crosses measurement, reset, classical conditions, or a target/control change.
It does not delete identities or discard phases. Each fused group contains
at most 32 input instructions, and each candidate product must pass the same
unitarity check as a gate builder. If a candidate fails, both gates remain
separate. Reapplying the pass may combine previously bounded groups.

Fusion changes floating-point evaluation order, so amplitudes are compared
within tolerance. Near a probability boundary it can change a seeded result.
It is never implicit in `run`, `shots` or device execution. Choose it explicitly
when this tradeoff is acceptable. The gate-only result can also be passed to
`quantum/device.simulate_f32`; device tests exercise fused Fourier programs.

## Measuring fusion

Run `deox test -bench std/quantum` and
`deox test -backend llvm -bench std/quantum`. `circuit_unfused` and
`circuit_fused` prepare a 16-qubit state and run 128 alternating X/Z rotations,
eight consecutive gates on each wire. Fusion reduces this to 16 gates.
The description and its fusion are prepared once per calibrated batch;
state preparation and execution are inside each measured iteration.

On an Apple M4 Pro, one C benchmark run took 5.80 ms unfused and 0.727 ms
fused. This is a deliberately fusible workload, not a universal circuit
speedup. Circuits whose adjacent targets change may see no reduction.
Correctness tests compare all basis amplitudes across targets and controls,
check noncommuting products and global phase, dynamic barriers, copied
circuits, bounded groups and rejected near-tolerance products.
