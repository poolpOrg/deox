# Quantum computing

Issue: [#1526](https://github.com/poolpOrg/deox/issues/1526).

The `quantum` package describes single-qubit operations in native deox,
using `math/complex.Complex[float]`. These are classical descriptions,
not handles to physical qubits. Ordinary copying of a gate is valid.

## Gates

A `Gate` stores four complex entries in row-major order in the basis
|0>, |1>. It acts on a column vector. `identity`, `x`, `y`, `z`, `h`,
`s` and `t` construct the standard gates; `rx`, `ry` and `rz` use angles
in radians and the convention exp(-i theta P / 2). The adjoint
conjugates and transposes; it is the inverse only for a unitary matrix.

Public fields permit arbitrary matrices. `is_unitary(tol)` validates
finite entries and orthonormal columns with an absolute tolerance on
squared column norms and the magnitude of their inner product. The
tolerance must be finite and in [0, 1). `apply_pair` performs raw matrix
multiplication, without validation or normalization.

Four scalar fields allow a gate to act on an amplitude pair without a
heap allocation. General matrices remain the responsibility of
`linalg/exact`; a fixed gate does not need its dynamic storage. The
package adds no compiler syntax, runtime builtin or foreign dependency.

## Implementation sequence

The roadmap separates mathematical foundations, gates, state-vector
simulation, circuit representation and algorithms, OpenQASM 3 and
hardware execution, compiler safety, and acceleration. These stages
must retain separate tests and reviewable contributions.

Simulation amplitudes are classical data and can be copied. Physical
qubit handles require a separate ownership design: declaring a struct
with numeric fields does not make it a noncopyable resource. Existing
resource inference and checked effects must be reused where they can
express the required rules. Neither a gate matrix nor a simulation
alone promises hardware availability or quantum no-cloning checks.

## State-vector simulation

`basis_zero(n, max_bytes)` initializes |0...0> for 1 to 30 qubits.
Qubit 0 is the least significant bit of the basis index. The explicit
budget bounds initial raw amplitude storage, 16 times 2 to the n bytes;
it excludes allocator overhead, other states and later copies. It is
not a guarantee that allocation will succeed or a process memory limit.

`State.apply` updates pairs of amplitudes in place. `controlled` applies
the gate only when a distinct control bit is one. Both validate indices
and reject matrices that fail `is_unitary(1e-12)` before mutating. They
never construct a full-system matrix. State values follow ordinary deox
copy-on-write semantics: modifying a shared copy can allocate a new
amplitude buffer. A gate application is linear in the number of
amplitudes, and storage is exponential in the qubit count.

`measure(target, sample)` measures in the computational basis, returns
true for outcome one, and collapses and normalizes the retained branch.
The caller supplies a uniform sample in [0, 1), for example with
`math/random.Rng.float()`. A fixed sample is useful for deterministic
tests but is not itself random sampling. The interval below the
normalized zero probability selects zero; the boundary selects one.
An impossible outcome is never selected. Measurement checks that total
probability is within 1e-9 of one, then divides the retained amplitudes
by the square root of that branch's weight. This tolerates small
floating-point drift, not arbitrary non-normalized input.

The simulator is eager and noiseless. General multi-qubit matrices,
hardware execution remains a separate roadmap contribution. Bell states, GHZ states and all
four teleportation measurement branches are covered by native tests.


## Circuit representation

`circuit(qubits, bits)` builds a classical value with 1..30 quantum wires
and 0..30 classical bits. The private instruction list is inspected with
`operations()`, a read-only view of `Operation` values. Builders validate
wire indices, distinct controls and gate unitarity before appending.
`multi_controlled` accepts any set of distinct control wires; an empty
set is unconditional. `swap` expands to three controlled X gates.
`append` uses the same wire and bit numbers and requires matching sizes.
Copies retain ordinary value semantics.

`measure(target, bit)` overwrites a classical bit. `reset(target)` measures
and prepares zero, discarding the result. `if_apply` uses one classical
bit as a condition, enabling measurement feed-forward such as teleportation.
Every execution clears classical bits initially. `run(state, rng)` returns
them packed in an integer, bit zero least significant. It consumes one RNG
sample per measurement or reset, even for certain outcomes, and none for
gates. This makes the random stream reproducible across repeated runs.

`shots(count, seed, max_bytes)` starts each shot in the zero state and
returns results in shot order using one seeded `math/random` stream.
Only explicit measurements are reported: there is no implicit final
measurement. The byte budget applies to initial state storage per shot,
not the circuit, result list, allocator overhead or copy-on-write buffers.
Zero shots return an empty list without allocating a state.

`is_unitary()` is false for measurement, reset and classical conditions.
`adjoint()` returns None for those circuits; otherwise it reverses the
instructions and conjugate-transposes each gate. `run_unitary(state)`
needs no RNG and rejects non-unitary circuits and mismatched state sizes
before mutating the state. Measurement and reset cannot be undone by an
adjoint. These rules describe simulated classical data, not physical
qubit ownership or hardware capability checks.


## Fourier transform, phase estimation and Grover

Register arguments are ordered lists of distinct physical wires. Entry
zero is the least significant bit of the register, regardless of physical
wire number. `qft(wires)` implements the positive-sign discrete Fourier
transform, including the final bit reversal. For a register of dimension
D it maps basis x to amplitudes exp(2 pi i x y / D)/sqrt(D).
`inverse_qft` is its adjoint. Tests compare every matrix column through
four qubits to that formula and check noncontiguous, reordered wires.

`phase(theta)` is diag(1, exp(i theta)). It differs from `rz(theta)` by
a global phase that becomes observable when the operation is controlled.
`with_control(wire)` returns a unitary circuit with one additional fresh
control, or None if the circuit is non-unitary or already uses the wire.

`phase_estimation(powers, estimates)` appends Hadamards, controlled powers,
and the inverse QFT. Supply power k as U raised to 2^k, on work wires
disjoint from the estimate register. All circuits must have equal quantum
and classical register sizes. Prepare the work eigenstate and zero the
estimate register first. The builder checks structural validity before
appending; it cannot establish that the powers have the claimed mathematical
relationship. Explicit powers permit efficient modular powers later without
repeating U exponentially. Measurement is left to the caller. Exact phases,
superposed eigenstates, arbitrary wire order and an off-grid geometric-sum
reference are tested. The convention follows the
[phase-estimation procedure](https://quantum.cloud.ibm.com/learning/en/courses/fundamentals-of-quantum-algorithms/phase-estimation-and-factoring/phase-estimation-procedure).

`mark_basis(wires, value)` constructs a phase oracle that negates one
register basis value and leaves all others unchanged; repeated marks cancel.
`grover(oracle, search, iterations)` prepares a uniform search register and
performs the requested number of oracle/diffusion steps. The diffusion is
exactly 2|s><s|-I, including its global sign, so controlling the resulting
circuit remains meaningful. Oracle workspace must be restored by each call.
Unitarity is checked, but proving that an arbitrary circuit is a phase
oracle is the caller's responsibility. The iteration count is explicit
because it depends on how many answers the oracle marks. Tests check all
four single-answer searches on two qubits and the analytic success
probability 121/128 after two iterations on eight items.


## Small-scale modular order finding and Shor

`multiply_mod(wires, a, N)` synthesizes the reversible permutation
x -> a*x modulo N for x<N, fixing all unused basis values. It requires
coprime a and N, 1<=a<N, 2<=N<=256 and at most eight work wires. Cycles
are decomposed into basis transpositions, then Gray paths of X and
multi-controlled X gates. There is no opaque simulator permutation and
no classical order substituted for quantum execution. The synthesis is
exponential, O(2^m*m^2) gates, rather than a scalable reversible arithmetic
network. Eight bits is an explicit construction bound, not a performance
claim. Larger arithmetic needs a separate polynomial-size implementation.

`order_circuit(a, N, precision)` prepares a work register in one, uses
classically repeated-squared constants for the controlled modular powers,
then performs inverse QFT and measures the low precision wires. It returns
a normal inspectable circuit. Work wires are above the estimate register;
the total must fit the simulator's 30-wire bound. Precision determines
resolution and state cost, not a guaranteed successful sample. The
construction follows the phase-estimation formulation of
[Shor's algorithm](https://quantum.cloud.ibm.com/learning/en/courses/fundamentals-of-quantum-algorithms/phase-estimation-and-factoring/shor-algorithm).

`recover_order` forms continued-fraction convergents of sample/2^precision
and accepts only a denominator verified by modular exponentiation, reducing
it to the minimal order. It returns None for zero and samples that reveal
only an unhelpful divisor of the order; callers retry rather than search
all possible orders. `factor_from_order` checks evenness and the modular
identity, then computes GCDs of the half-power plus/minus one with N. It
returns None for trivial outcomes. A returned proper factor need not be prime.

`shor_factor(n, attempts, seed, max_bytes)` is a bounded reference for
2..255, using twice the modulus bit width as precision. It checks primes,
even numbers and perfect powers classically. Each randomized attempt picks
a base; a lucky GCD can return immediately, otherwise an actual circuit is
simulated and its measurement is processed. None means prime or exhausted
attempts, not proof of primality. Zero attempts still allow deterministic
preprocessing. Repeating the seed repeats bases and measurement samples.
Before synthesizing a quantum attempt it checks the raw state budget;
preprocessing and lucky-GCD results do not need that storage. Circuit
storage is additional. This is not a practical factoring tool or a claim
of polynomial-time classical simulation.

Arithmetic truth tables are exhaustive for all coprime multipliers through
modulus 16. Order finding for 15 and 21 is compared amplitude-by-amplitude
to an independent modular-exponentiation table and direct Fourier sum.
Continued-fraction tests cover reduced phases for moduli through 32.
End-to-end factoring tests deliberately choose coprime bases, forcing the
quantum path rather than accepting only classical preprocessing successes.

## OpenQASM 3 export

`quantum/qasm.encode(circuit, max_bytes)` returns `Result[string, Error]`.
It exports the native circuit as OpenQASM 3.0 with one `q` register, an
optional `c` register, and `include "stdgates.inc"`. The byte limit is
inclusive; negative limits and insufficient space return an error.
There is no filesystem access, device submission or implicit measurement.

Every matrix is decomposed into the standard library's `u3` and an explicit
`gphase`. Both carry the same positive controls. In particular a controlled
global phase acts on the controls alone: dropping it changes interference.
The output uses 17 significant digits and checks reconstructed matrix
entries within 2e-12 absolute error. This is floating-point interchange,
not symbolic or bit-exact equivalence. The standard library's `u3` convention
differs from the built-in `U` by a global phase; see the
[OpenQASM 3.0 gate specification](https://openqasm.com/versions/3.0/language/gates.html).

Measurement assignments, resets and one-bit classical conditions preserve
instruction order, including conditions on initially zero classical bits.
Controls use `ctrl(k)` modifiers; all indices retain the native little-endian
meaning. A gate can produce two OpenQASM instructions. The exporter does
not lower controls to a hardware basis, route connectivity or guarantee that
a provider implements this subset.

The checked-in export fixture is parsed and evaluated independently with
`openqasm3[parser]==1.0.2` by `scripts/qasm_vectors.py`; native tests compare
the resulting complex amplitudes with the simulator, including controlled
rotations and global phases. Regenerate its state file by passing
`std/quantum/qasm/testdata/export.qasm` to that script.

## OpenQASM 3 import

`quantum/qasm.decode(source, max_bytes, max_operations)` returns a native
circuit or an error. Syntax errors carry a zero-based byte offset. The byte
limit includes comments and whitespace; the operation limit counts native
instructions after lowering (`swap` costs three). Negative limits fail;
zero operations permits declarations alone. Angle expressions have a fixed
nesting limit of 32. Register sizes retain the native 1..30 quantum and
0..30 classical bounds. Omit the classical declaration when no bits are needed.

This is an interchange profile, not a general OpenQASM compiler. It accepts:

- `OPENQASM 3` or `3.0`, optional `include "stdgates.inc"`, one named
  `qubit[n]` register followed by at most one `bit[m]` register;
- built-in `U` and `gphase`; with the standard include, `u3`, `x`, `y`,
  `z`, `h`, `s`, `sdg`, `t`, `tdg`, `rx`, `ry`, `rz`, `p`, `cx`, `cy`,
  `cz`, `ccx` and `swap`;
- positive `ctrl`/`ctrl(n)` and `inv` modifiers, except controlled swap;
- indexed operands, measurement assignments or arrow assignments, reset,
  and `if (c[i] == 0)` or `1` with a braced body of uncontrolled gates;
- finite decimal angles, `pi`, unary signs, arithmetic `+`, `-`, `*`, `/`,
  parentheses, and line/block comments.

The built-in `U` phase convention is preserved separately from `u3`.
Controlled `gphase` lowers to a phase gate on its final control. An
uncontrolled `gphase` lowers to a scalar matrix on wire zero, preserving
its effect on amplitudes. Classical bits start at zero on each execution.

No include is opened. Additional registers, physical addresses, custom
gates, negative controls, powers, loops, calibration, timing, barriers,
functions, implicit whole-register broadcasting and other unsupported
syntax return errors. Conditional quantum controls, conditional reset and
conditional measurement are also rejected because the native circuit IR
cannot represent them. There is no silent removal of unsupported effects.
Roundtrip tests compare complete matrices and seeded dynamic executions;
malformed-input tests cover bounds, invalid indices, truncated output and
all byte values at a statement boundary.


## Provider-neutral execution

`quantum/backend` defines a synchronous `Driver` interface with
`capabilities()` and a mutable `run(request)` method. `execute` accepts a
concrete adapter through an interface constraint. It checks capabilities,
encodes a private immutable request, invokes the adapter once, then checks
its returned histogram. `prepare` exposes the same request construction for
adapters with their own job API; `validate_request` checks a request against
another target's limits. No credentials, endpoints or remote job are created
by this package.

The `deox.openqasm3.v1` capability profile means the adapter implements the
exported subset: arbitrary `u3`, explicit `gphase`, positive controls up to
its limit on any wires, indexed measurements and initially zero classical
bits. It may transpile and route to meet that promise. Merely accepting some
OpenQASM 3 syntax does not meet it. Reset, operations after measurement,
classical feed-forward and explicit simulator seeds have separate flags.
Quantum/classical widths, shots, native input operations and source bytes
have explicit limits. Operation limits count the input circuit; matrix
export can double the number of QASM instructions. The wrapper does not
certify a physical device's basis, connectivity or noise properties.

Results are sparse positive integer counts. Each packed outcome uses
classical bit zero as its least significant bit; an adapter must translate
its provider's bitstrings and register ordering into this convention.
Duplicates, invalid outcomes, zero/negative counts, overflowing totals and
totals unequal to the requested shots fail validation. Entry order is
unspecified. There is no implicit final measurement: a circuit with zero
classical bits yields outcome zero for every shot. Mitigated probabilities
and partial-job results do not satisfy this count contract.

An adapter owns authentication, device selection, timeout, cancellation,
job persistence, provider-specific errors and any required transpilation.
The wrapper never retries: a failure does not authorize another paid job.
A provider adapter should bound response allocation while decoding its
transport; validating an already allocated histogram is not a network
response-size limit. Remote job APIs and live hardware adapters remain
provider-specific follow-up work.

The included `Simulator` parses the request's QASM with the bounded importer
and executes it using the native state-vector engine. It does not retain the
original circuit as a shortcut. Its explicit raw amplitude budget must fit
the configured maximum width (16 times 2 to that width); circuit, text,
allocator and sparse histogram storage are additional. Its absent seed is
zero; explicit seeds repeat ideal simulation results, not hardware results.

```dx file=code/quantum_backend.dx
import "quantum"
import "quantum/backend"

fn main() {
    let caps = backend.Capabilities{
        profile: backend.profile,
        max_qubits: 2, max_bits: 2, max_shots: 1000,
        max_operations: 100, max_source_bytes: 65536, max_controls: 1,
        reset: true, mid_measurement: true, feed_forward: true, seeded: true,
    }
    let mut device = backend.simulator(caps, 64) or panic("simulator limits")
    let mut circuit = quantum.circuit(2, 2)
    circuit.apply(quantum.h(), 0)
    circuit.controlled(quantum.x(), 0, 1)
    circuit.measure(0, 0)
    circuit.measure(1, 1)
    let counts = backend.execute(&device, circuit, 32, Some(93)) or panic("execution")
    let mut total = 0
    for entry in counts {
        assert(entry.outcome == 0 || entry.outcome == 3, "Bell correlation")
        total += entry.count
    }
    print(f"{total} Bell shots\n")
}
```

```text output=code/quantum_backend.dx
32 Bell shots
```
