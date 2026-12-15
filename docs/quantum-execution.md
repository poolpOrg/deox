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
fused; LLVM took 18.71 ms and 2.37 ms in a separate run.
This is a deliberately fusible workload, not a universal circuit
speedup. Circuits whose adjacent targets change may see no reduction.
Correctness tests compare all basis amplitudes across targets and controls,
check noncommuting products and global phase, dynamic barriers, copied
circuits, bounded groups and rejected near-tolerance products.

## Prepare once for terminal measurements

`Circuit.sample_shots(count, seed, max_bytes)` recognizes circuits consisting
of a unitary prefix followed only by computational-basis measurements.
It prepares the state once, turns its amplitudes into a cumulative probability
table in the same storage, then draws a full basis index for each shot by
binary search. Explicit measurements map that index to classical bits in
instruction order: repeated measurements agree, later writes overwrite earlier
ones, unmeasured wires are marginalized, and unwritten classical bits stay zero.
No implicit measurements are added to the returned result.

```dx file=code/quantum_sampling.dx
import "quantum"

fn main() {
    let mut c = quantum.circuit(2, 2)
    c.apply(quantum.h(), 0)
    c.controlled(quantum.x(), 0, 1)
    c.measure(0, 0)
    c.measure(1, 1)
    let outcomes = c.fused().sample_shots(1024, 42, 64)
    for value in outcomes { assert(value == 0 || value == 3, "Bell correlation") }
    println(outcomes.len())
}
```

```text output=code/quantum_sampling.dx
1024
```

A reset or classical condition anywhere, or a gate after any measurement,
selects the existing `shots` implementation. That fallback preserves exact
seeded results and RNG consumption. There is no state reuse across dynamic
shots. On the optimized path there is one RNG float per shot instead of one
per measurement: the distribution is equivalent, but the seeded list generally
differs from `shots`. `sample_shots` is reproducible with its own seed/algorithm.
The existing `shots` API and the provider-neutral local adapter are unchanged.
Fusion is independent and opt-in, as the example shows.

For n qubits, G gates, M terminal measurements and S shots, the fast path
costs O(G 2^n + 2^n + S(n + M)), compared with repeated preparation and
collapse. The cumulative table reuses the 16 × 2^n bytes of raw state storage;
no second state-sized allocation is made. As with `basis_zero`, max_bytes
excludes circuit/result storage and allocator overhead. Zero shots return
an empty list without preparing a state or checking its byte budget; negative
counts panic. An insufficient budget on either path panics.

CDF boundaries use the first cumulative mass strictly above the sample,
skipping zero-probability entries. Sampling scales by the measured total,
which must be within 1e-9 of one; it does not repair a non-normalized state.
Rounding may erase extremely small probability intervals, as in other finite-
precision samplers. A rounded endpoint selects the last positive-mass basis
state rather than a trailing zero. This optimization is for ideal state-vector
circuits; it does not accelerate density/noise trajectories or hardware jobs.

`shots_repeated` and `shots_terminal` in the same native benchmark suite
execute 256 shots of a 12-qubit circuit with 24 rotations and 12 terminal
measurements. Timings include preparation and result storage on each iteration.
One C run on Apple M4 Pro measured 40.40 ms repeated versus 0.084 ms terminal;
LLVM measured 129.58 ms versus 0.245 ms in a separate run.
This workload benefits from both shared preparation and avoided per-wire
collapse. Single-shot or dynamic workloads may not benefit; no automatic
performance threshold is claimed.
