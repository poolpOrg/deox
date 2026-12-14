# Quantum simulation performance

The state-vector simulator applies a gate directly to amplitude pairs. Its
private kernel visits half the basis indices by inserting a zero target bit,
then evaluates the two matrix rows in `Simd[f64, 2]`. Controls filter pairs
before arithmetic. A single mutable slice borrow detaches shared storage
once; the public State and owned-register APIs retain their existing semantics.

This uses deox's portable vectors on both backends, including their scalar
fallback. There are no intrinsics, unchecked pointers, fused multiply-adds or
reassociated sums. Each lane follows the original complex arithmetic order.
Measurement and normalization still use the existing scalar implementation.

## Reproducing the CPU measurements

Run `deox test -bench std/quantum` and
`deox test -backend llvm -bench std/quantum` with a freshly built compiler,
or set `DEOX_STD` to the checkout's `std` directory. The native benchmark
runner calibrates repetitions and reports nanoseconds per operation.
`scalar_low` and `scalar_high` retain the old scalar traversal and
`Gate.apply_pair`; `vector_low` and `vector_high` use the new kernel.
All use 16 qubits (1 MiB of amplitudes), repeatedly apply an X rotation,
and check an observable amplitude. Low/high mean target 0/15. Preparation
is once per timed batch; neither loop includes public gate validation.

One development run on macOS arm64, default test optimization, measured:

| Backend | Scalar low/high | SIMD low/high |
| --- | --- | --- |
| C | 110 / 111 microseconds | 45 / 45 microseconds |
| LLVM | 433 / 442 microseconds | 151 / 148 microseconds |

These are host-specific kernel measurements, not end-to-end circuit or
hardware speedup guarantees. Re-run on the deployment machine. Shared-copy
detachment, validation, measurement, controlled-gate sparsity, target stride,
cache size and compiler optimization can change the result. No timing
threshold is a correctness test.

The native regression compares every amplitude exactly against the scalar
oracle across 1..7 qubits, every target and every valid control mask, using
complex rotations and multiple gates. Existing circuit, algorithm,
measurement and ownership tests exercise the public execution paths.
