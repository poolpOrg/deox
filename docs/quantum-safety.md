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
