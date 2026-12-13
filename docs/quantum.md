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
