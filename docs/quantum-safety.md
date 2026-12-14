# Quantum ownership and effects

Issue: [#1526](https://github.com/poolpOrg/deox/issues/1526).

Quantum gate matrices, circuits and state-vector arrays are classical data.
The existing `quantum.Gate`, `Circuit` and `State` remain copyable. Copying
a simulation is a classical operation; it is not a way to clone a physical
unknown quantum state. Making every circuit or matrix a resource would
incorrectly prohibit ordinary algorithm construction and repeated shots.

## An owned register

`quantum/owned.Register` adds an opt-in, move-only owner of a simulated
register and a seeded sampling stream. Its private fields cannot be read
outside the package, and it has no state-vector extraction or clone method.
A destructor makes it a resource under the existing compiler rules; generated
field cleanup releases its storage. No new keyword, builtin or special-case
quantum ownership checker is needed.

Assignment, return, container insertion and terminal readout transfer the
resource. Its width may be borrowed repeatedly. Gates, partial measurement
and reset require an exclusive mutable borrow, so the checker rejects two
simultaneous mutable arguments naming the same register. The checker also
rejects use after transfer, use after terminal readout, copying through a
`copyable` generic bound, and access to the private state. These cases are
compiler regressions, not checks deferred until execution.

```dx file=code/quantum_owned.dx
import "quantum"
import "quantum/owned"

fn hand_over(r: owned.Register) -> owned.Register => r

fn main() {
    let prepared = owned.zero(2, 17, 64)
    let mut r = hand_over(prepared)
    r.apply(quantum.x(), 1)
    let bits = owned.readout(r)
    println(bits)
}
```

```text output=code/quantum_owned.dx
2
```

`zero(qubits, seed, max_bytes)` inherits the native simulator's width and
raw-amplitude budget checks. The budget excludes allocator overhead and
other objects. `readout(register)` consumes the entire owner, measuring
wires in ascending order into a little-endian integer. A subsequent use of
that register is a compile-time error. It returns classical data that can
be copied freely.

In contrast, `register.measure(target)` measures in place and retains
ownership. Measurement collapses a state; it does not physically deallocate
a qubit. Reset and subsequent operations are meaningful, so treating every
measurement as a mandatory lifetime end would reject valid dynamic circuits.
Each measurement or reset consumes one sample, including deterministic
outcomes. Separately prepared registers with the same seed repeat samples;
this reproducibility does not duplicate an existing owned register.

Ownership is affine: an unused register may be dropped, including through
container cleanup. There is no obligation to measure every allocated wire.
Unsafe foreign code is outside these guarantees. This package owns simulated
state, not physical qubits. The hardware-facing shot interface describes
whole circuit submissions, not live qubit leases; provider-specific physical
allocation, release and failure handling require a live-device API before
those lifetimes can be enforced. No such hardware availability is claimed.


## Unitary program capability

`quantum.Unitary` is a sealed, copyable gate-only description. Construct it
with `quantum.unitary(width)`, append gates, controls, swaps and Fourier
transforms, then compose it with another `Unitary`. It exposes no measurement,
reset or classical-condition builder. The compiler rejects those operations,
passing a general `Circuit` to its `append`, or passing one directly to an
owned register's `execute` method. An inverse returns another `Unitary`
directly; it cannot fail because the description contains a measurement.

`Circuit.as_unitary()` explicitly validates a general description and returns
an optional capability. It refuses every measurement, reset or classical
condition, including conditions that would be unreachable at runtime. It
removes unused classical-register declarations. Once admitted, every public
builder preserves the gate-only invariant. `Unitary.circuit(bits)` returns a
classical copy with the requested classical width for interchange or later
measurement; changing that copy
cannot mutate the original capability. Existing algorithms that produce a
`Circuit` can enter through the same checked conversion without a second
algorithm implementation.

`owned.Register.execute(program)` accepts only a `Unitary`, borrowing the
owner exclusively. Dynamic measurement and reset remain explicit methods on
the register. This is a type-enforced restriction on the operations stored
in a program, not a claim that every function accepting a `Unitary` is pure:
it may still perform unrelated I/O or act on another register. The existing
runtime effects and quantum reversibility are different properties.

Matrix unitarity, dynamic wire bounds, distinct controls and equal register
widths retain their existing runtime validation. The type does not prove a
symbolic matrix identity or a relation between algorithmic powers. Its
invariant is that only gates admitted by native unitarity validation can
occur, and no irreversible instruction is representable through its API.

## Checked runtime effects

The existing compiler effect system now checks the quantum computation
boundary across imports. Gate constructors, adjoints, matrix-pair application
and unitarity checks declare `@noalloc` and `@noblock`. Core state/circuit
operations, unitary programs and owned registers declare `@noblock` only:
preparation, storage growth, cleanup and state copy-on-write can allocate or
free memory, and invalid operands can panic. Nonblocking does not mean fast,
constant-time, allocation-free or suitable for a real-time deadline.

The supporting scalar complex operations expose matching conservative
contracts. Generic integer arithmetic can still overflow, so those operations
do not acquire a general `@nopanic` promise. Math's floating-point NaN and
infinity predicates expose `@realtime`. Seeded RNG initialization, stepping
and floating sampling are also `@realtime`: inspection of their existing
builtins shows fixed-size integer operations without OS access. Entropy from
the operating system remains unannotated and cannot be called from a
real-time function. No random algorithm or quantum arithmetic was replaced.

A caller can now promise nonblocking preparation, gates and terminal readout,
or allocation-free gate arithmetic, and have the compiler validate those
claims through every call. It rejects allocation-free register preparation
and program growth, and real-time OS entropy. Interface constraints retain
these promises: an owned register satisfies a gate-operation interface that
requires `@noblock`, using the existing interface effect checker.

The native effect sanitizer runs these declarations under C and LLVM. The
standard-library harness includes complex arithmetic, seeded RNG, quantum
and owned-register packages in its LLVM effect coverage as well as C.
These are runtime resource effects; a unitary program's reversibility is
separately guaranteed by its restricted representation. Neither property
claims physical device access, error correction or formal proof of a quantum
algorithm.
