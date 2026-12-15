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

## Explicit GPU execution

`quantum/device.simulate_f32(dev, program, max_bytes)` executes a
`quantum.Unitary` from the zero basis state and returns two-lane f32
amplitudes `[real, imaginary]`. Choose `gpu.open_flushing()` for a device
that flushes subnormals, `gpu.open()` for the stricter device contract, or
`gpu.cpu()` to exercise the same kernel on the processor. Errors propagate;
there is no implicit fallback or automatic size threshold. Core `quantum`
does not import this package and does not link Vulkan.

The implementation uses only native deox and existing checked kernels.
One invocation writes its own output amplitude and reads both partner
amplitudes from a separate buffer. Two buffers alternate across gates;
`Device.later()` batches dispatches with the runtime's existing barriers.
Only the final read transfers results to the host and waits. The byte budget
bounds these two buffers, 16 bytes per basis state; it excludes host staging,
returned amplitudes, driver metadata and the device's retained buffer pool.

This path explicitly rounds gates and amplitudes to f32. It is not a
replacement for the f64 simulator when phase accuracy matters. Long circuits
can accumulate norm/phase error; results are not silently renormalized.
Only gate-only programs are accepted. Measurement, reset, noise and device
shot execution remain separate APIs. The tests compare the same program
with the f64 simulator within 2e-5, including complex gates, all target
positions, controls, QFT, inverse circuits and both ping-pong buffer parities.
Both `gpu.cpu()` and a real Vulkan device run those tests; Vulkan failures
are test failures when the loader is available.

Run `deox run -O bench/quantum/device.dx` (also with `-backend=llvm`) for
transfer-inclusive timings of 2n gates on n qubits. Trial 0 is cold, trials
1..3 reuse the device and pipelines. A C release run on Apple M4 Pro with
MoltenVK measured these warm medians:

| Qubits | GPU f32 | CPU f64 |
| --- | --- | --- |
| 12 | 0.505 ms | 0.071 ms |
| 16 | 1.535 ms | 1.542 ms |
| 20 | 14.297 ms | 29.995 ms |

Precision differs, and this workload is not a universal crossover estimate.
For the first 12-qubit run, pipeline/device-buffer setup raised GPU time to
6.321 ms. Test on the intended device, circuit depth, precision and compiler.
On macOS the Vulkan loader and MoltenVK must be installed; if they are in
Homebrew's prefix, set `LIBRARY_PATH=/opt/homebrew/lib` and, when needed,
`VK_ICD_FILENAMES=/opt/homebrew/opt/molten-vk/etc/vulkan/icd.d/MoltenVK_icd.json`.
Linux CI uses its existing Vulkan loader and Mesa driver infrastructure.

## Mixed states and noise

`quantum.Density` is a bounded native density-matrix simulator for small
systems. It represents statistical mixtures and entangled subsystems without
sampling trajectories. `density_zero` prepares the zero basis projector;
`density_from_state` forms the outer product of a pure state. Entries are
private; `entry`, `trace`, `purity` and `qubits` inspect them.

Unitary and multi-controlled evolution computes `U rho U†` directly on
row/column pairs, reusing gate validation and complex arithmetic. `dephase`
interpolates toward projective dephasing, removing off-diagonal coherence
between a target's zero/one subspaces at probability 1. `damp` uses the
amplitude-damping channel: probability 1 resets a wire while preserving the
other wires' reduced state. These are different channels, not interchangeable
Pauli error rates. Probabilities must be finite and in [0,1].

`reduced(target)` traces out all other wires into a one-qubit matrix.
`measure(target, sample)` projects and normalizes with the same explicit
uniform [0,1) sample convention as State. Trace and purity are diagnostics;
they do not silently repair rounding drift. The representation exposes no
arbitrary entry mutation or unvalidated channel API.

```dx file=code/quantum_density.dx
import "quantum"

fn main() {
    let mut bell = quantum.density_zero(2, 256)
    bell.apply(quantum.h(), 0)
    bell.multi_controlled(quantum.x(), [0], 1)
    println(bell.reduced(0).purity())
    bell.damp(0, 1.0)
    println(bell.reduced(0).purity())
    println(bell.reduced(1).purity())
}
```

```text output=code/quantum_density.dx
0.5
1
0.5
```

The raw matrix requires `16 * 4^n` bytes, enforced before allocation, with
1..15 qubits accepted. Fifteen qubits require 16 GiB: the width limit is an
arithmetic limit, not a practical recommendation. Copies use ordinary
classical copy-on-write semantics and their later allocations are outside
the preparation budget. This scalar reference implementation is not GPU
accelerated and does not provide arbitrary Kraus channels, tensor networks,
stabilizer simulation, trajectories or error correction.

Tests compare pure evolution with every entry of a State outer product,
including complex controlled gates, and independently check analytic noise
channels, Bell-state reductions, reset and conditioned measurement. Invalid
widths, budgets, indices, gates, samples and probabilities are checked on both
compiler backends. Mixed states are classical simulator values; this API
makes no physical-qubit ownership claim.
