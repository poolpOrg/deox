# Secret types: a design sketch

Status: built. All eleven steps of "How it would be built" are done
(the type and its rules, value barriers, `subtle`'s secret forms, the
wipe, `@ct_test`, the constant-time packages over secrets, secrets in
foreign declarations, secrets in vectors and in the CPU's
instructions, and the stack scrubbed), and their *Done* paragraphs say what was built and how
it is tested. What is left is under "Open questions". It is
written to find out whether the checker can hold code that handles
keys to the rules constant-time code is written by today, so that a
branch on a secret is a compile error rather than a finding in an
audit.

Issue: [#16](https://github.com/poolpOrg/deox/issues/16).

## Why

The standard library's cryptography is written in deox, and most
of it promises to take the same time whatever its secrets hold:
`chacha20`, `poly1305`, the bitsliced `aes`, `curve25519` under
`x25519` and `ed25519` (SPEC §8.2). The promise is kept by
discipline. Every operation on a secret is spelled as a wrapping one,
because "the operators trap, and a trap is a branch on the operands"
(§4.3); the ladder swaps by a mask (`fe_cswap`); the signing
multiplication reads every entry of a table row and keeps one with a
mask (`lookup`); the last reduction of Poly1305 picks its result with
`u64.wrapping_sub(g2 >> 63, 1)` rather than a comparison.

Nothing checks the discipline. `std/crypto/subtle` says so in as many
words, of its forms for strings and plain numbers: "Those functions
are written without a branch or an index that depends on a secret,
and the code the compiler makes of them today has none either, but
nothing in the language holds a compiler to that." One `if` in the
wrong place, or one `==` on two tags, passes every test vector and
leaks the key.

Three readers want more: the author of a cryptographic package, who
wants the checker to find what review finds today; the reviewer, who
wants the places where a secret becomes public to be few and
greppable, as `unsafe` is (§2.7); and the user of the package, who
wants the promise in the package's doc to mean something.

Other languages answer by library or by tool. Rust's `subtle` crate
wraps values in `Choice` and `CtOption` types, but the operators of
the wrapped integers stay ordinary, and nothing stops a `u8` being
taken back out. Jasmin and FaCT are languages built for constant-time
code, with type systems that track secrecy, and they are not
general-purpose. Valgrind-based checkers (ctgrind, TIMECOP) mark
secret memory as uninitialised and report the branches that read it,
on the paths a test runs. dudect measures time and compares
statistically. C has nothing in the language at all.

deox is placed to do better because it already has the pieces: a
checker that knows every operator and every trap it inserts, named
types with the representation of what they wrap (§3.3), a wipe that
no optimiser may drop (`dx_rt_wipe`, behind `subtle.wipe`), and both
backends under its control, so that what is checked in the source can
be kept in the machine code.

## The idea

`Secret[T]`, for `T` an integer type, is a value whose bits must not
reach the timing of the program, nor its output, except through an
explicit `declassify`. It has `T`'s representation, as a named type
has. Arrays and structs of secrets are ordinary arrays and structs:
`[32]Secret[u8]`, `struct Fe { v: [5]Secret[u64] }`.

```
// Exchanges f and g when swap is all ones, by a mask.
fn fe_cswap(f: mut Fe, g: mut Fe, swap: Secret[u64]) {
    for i in 0..5 as int {
        let t = swap & (f.v[i] ^ g.v[i])
        f.v[i] = f.v[i] ^ t
        g.v[i] = g.v[i] ^ t
    }
}
```

The rules, in one place:

- **Bitwise operators** `& | ^ ~` on secrets give secrets.
- **The wrapping forms** of §4.3, `u64.wrapping_add(a, b)` and its
  kin, take secrets and give secrets. They are straight-line code. So
  are `u64.add_carry(a, b, c)` and `u64.sub_borrow(a, b, c)`, whose
  result and carry are a pair of secrets when an operand is one.
- **The trapping operators** `+ - *` on a secret are errors: the
  overflow check is a branch on the operands. The error carries the
  wrapping form as its fix.
- **Shifts** by a public amount give secrets: the check of the amount
  (§4.3) is a branch on public data. A shift by a secret amount is an
  error.
- **Division and remainder** with a secret on either side are errors:
  the hardware divides in time that depends on the operands on most
  processors, which is how KyberSlash leaked keys.
- **Comparisons** of secrets give masks, not bools: `a == b` and
  `a < b` on `Secret[u64]` are a `Secret[u64]`, all ones when true and
  zero when false, computed by arithmetic. A mask is what `&`, `|` and
  `subtle.choose_secret` take.
- **Branching** on a secret is an error: `if`, `while`, `match`, the
  bound of a `for`, `&&`, `||`, `?`, `or`. A mask is not a `bool`, so
  most of these are refused already by their types; the checker says
  why.
- **Indexing** by a secret is an error: which entry is read shows in
  the cache. Indexing an array of secrets by a public index is fine,
  and its bounds check is on the public index.
- **Comparison of arrays** of secrets with `==`, which stops at the
  first difference, is an error; `subtle.equal_secrets` gives a mask.
- **Conversions** keep secrecy. Widening (`s as u128`) and
  `T.truncate(s)` of a secret give secrets; the narrowing conversion
  that traps is an error. A secret is never given where a public value
  is wanted: `let x: u64 = s` is an error.
- **Formatting** a secret is an error: it does not satisfy
  `formattable`, nor `equatable`, `ordered`, `hashable` or `numeric`.
  It satisfies `trivial`, `copyable` and `shareable`.
- **A public value becomes secret** where a secret is wanted, with no
  conversion written: an operand, an argument, a field. Going up loses
  nothing; going down is `declassify`.
- **`declassify(s)`** gives the `T` inside. It is a function of the
  prelude, so `grep -n declassify` lists every place a package lets a
  secret be seen, as `grep -n unsafe` lists its unsafe code.

A function can be written against these rules without a secret in
sight of a branch, and the checker refuses every other kind.

## Worked example: the last step of Poly1305

Today's code in `std/crypto/poly1305` already has the shape. With
`h0`, `h1`, `h2` and `pad` secret, it is unchanged but for the types:

```
// h is below 2^130 and may still be 2^130 - 5 or more.
let mut g0 = u64.wrapping_add(h0, 5)
c = g0 >> 44
g0 = g0 & mask44
let mut g1 = u64.wrapping_add(h1, c)
c = g1 >> 44
g1 = g1 & mask44
let mut g2 = u64.wrapping_sub(u64.wrapping_add(h2, c), 1 << 42)
// All ones when g is not negative, zero when it is.
let keep_g = u64.wrapping_sub(g2 >> 63, 1)
h0 = subtle.choose_secret(keep_g, g0, h0)
h1 = subtle.choose_secret(keep_g, g1, h1)
h2 = subtle.choose_secret(keep_g, g2, h2)
```

`mask44` is a public package-level `u64`, taken as secret where it
meets one. The tag that `sum` returns is the one value that leaves:
it is written out through `declassify`, once, at the end, since a tag
is public by definition. `verify` compares the computed tag with the
given one by `subtle.equal_secrets`, and declassifies the one mask that says
whether they matched.

`chacha20` changes less still. Its `rounds` are wrapping additions,
XORs and rotations by constants, which take secrets as they are; the
`Cipher`'s state, `st: [16]u32`, becomes `[16]Secret[u32]`, and the
one declassify is where the keystream is XORed into the data and the
result leaves as ciphertext.

Written the obvious way, the Poly1305 step is refused, with the
checker's messages:

```
poly1305.dx:241:8: if takes a bool, and g2 >> 63 == 0 is a Secret[u64]: a branch on a secret shows in the time taken. Keep both results and pick one with subtle.choose_secret(m, a, b), where m is the comparison itself; or declassify(g2 >> 63 == 0) != 0, where the outcome is public
poly1305.dx:198:23: h0 + t0 traps on overflow, and the trap is a branch on secrets; write u64.wrapping_add(h0, t0)
poly1305.dx:276:15: want == tag compares secrets and stops at the first difference, which shows in the time taken; write subtle.equal_secrets(a, b), a mask, and declassify it where the answer is meant to be known
curve25519.dx:776:31: base_table[i] is indexed by a secret, and which entry is read shows in the cache; read every entry and keep one with a mask, as subtle.lookup(table, width, i, &out) does
```

## Ownership, and the wipe

A secret is trivially copyable, and stays so: `Fe` values are copied
freely in `curve25519`, and making them owners with destructors would
change every line. Wiping is therefore not a destructor (§2.8). It is
a store the backends emit where storage that holds a secret ends:

- **A local array or struct** that holds a secret is overwritten with
  zeros at the end of its scope, by every path out of it. A scalar
  local is not: it lives in a register, or in a slot that the next
  frame reuses, and wiping it would force it into memory. The stack
  it leaves is scrubbed where the function returns (step 11).
- **A `List[Secret[T]]`** is wiped when it is dropped, its whole
  capacity, and when it grows: `dx_list_grow` gets a variant that
  wipes the buffer it leaves, which is the gap `subtle.wipe_list`
  warns of today.
- **A channel slot** that held a secret is wiped when the value is
  received. A secret is shareable, like the integer it is, and crosses
  tasks by copy (§6.3).
- **A `Mutex`'s or a `Frozen`'s cell** (`task.cell`'s is a `Mutex`'s)
  and **a closure's environment**, a task's among them, that hold a
  secret are wiped before they are freed, as a box is: a trivial value,
  a struct with a `@secret` field or an array of secrets, has no drop
  to wipe it, and went back to the allocator as it was until #1618's
  fix. `TestSecretCellsWiped` (internal/cgen/secretcells_test.go)
  drops each runtime box that can hold one and finds none of the key
  anywhere once the holder has returned.
- **A copy of a lent value** that holds a secret, the local a
  `let x = l.get(i)` or a pattern binds and the copies the compiler
  makes on the way, is overwritten with zeros at the end of its scope,
  as a local that holds a secret is (step 4).
- **A moved value** that holds a secret in its own bytes (a resource
  with a `@secret` field, a value that cannot be copied) leaves nothing
  where it was: the move wipes the place it left, a local, a parameter
  or a field of one, and the temporary it went through, at once
  (step 12). What the C compiler copies on its own is the scrub's.
- **A package-level `let`** that holds a secret is never wiped. It
  lives in static storage for the whole run of the program, and no
  scope of it ends before the process does, so key material does not
  belong in one: a type that holds a secret does not stop it, and the
  checker does not refuse it (#1795). std has four, `sha3.hash`,
  `hash224`, `hash384` and `hash512`: fresh hashers passed as a hash
  value to `hmac`, `hkdf` and `pbkdf2`, whose state is secret-typed for
  when it absorbs a key. Callers copy them and never change them, so
  the static holds the zero starting state and nothing else. One test,
  `mldsa_test.dx`'s `no_rnd`, is FIPS 204's all-zero randomness for
  deterministic signing. examples, bench, tools and the documentation
  have none. A kernel body, on `gpu.cpu()` too, that reads such a `let`
  is refused at check time (#1636, the user's decision of 2026-12-14).

The store is `dx_rt_wipe` (`deox.c`: `explicit_bzero` where the C
library has it, else `memset` through a volatile pointer; in the
freestanding runtime a loop of volatile stores), which both backends
already call for `subtle.wipe`. A panic ends the process (§7.6), so
the wipes are not registered on the pad stack; the cleanup that a
panic runs does not need them, and a function that holds only
secrets keeps the frame it had. On a page a panic ends the program but
not its memory: linear memory stays in the page's JavaScript heap
until the page goes, so what a panic did not wipe is still there for
the page's scripts to read. On the C backend a recursion too deep
wipes nothing at all (#1431, docs/chapters/web.md). The page's memory
is the page's: the threat model leaves out a reader of this memory
(docs/threat-model.md, out of scope), and the wipe only narrows what
one finds.
A panic's cleanup wipes no secret local, on any backend. Nor does it
wipe a heap-held secret whose drop it never reaches: when the drop of
one of a value's fields panics, the fields after it are not dropped,
and so not wiped (SPEC §11.14, #2080). A run of each, hosted and
freestanding (none/amd64), found at the abort the heap secret of a
value whose own drop body panicked wiped, that of a field after a
panicking one still in memory, and the inline copies in the frame
still in memory in both cases.
A gap, as of 31 December 2026 (#2447): an interrupt-time panic, the
interrupt stack's overrun or a `runtime.Context` of another layout
switched to in `runtime/switch`'s interrupt, ends the program without
unwinding the context the interrupt stopped (docs/freestanding.md, "A
panic in the interrupt"). None of that context's drops run, so a
heap-held secret a drop would have wiped is not. The stacks are zeroed
before the host is told: every context's, the interrupt stack's below
its pointer, and the program's own where the host says it never returns
into it, as the board hosts do; so the frames' secret locals and the
registers the entry saved go (`TestSwitchPanicWipe`). What stays is
above the stack pointer of the stack the panic runs on: the panicking
handler's own frames and what the interrupt's entry saved there, on
the interrupt stack, or on main's stack for an interrupt taken there
with no `switch.run`. The boot kernels register no stack, and theirs
are left as they were.

**A panic on a page.** A recursion too deep ends a page as
`panic: stack overflow` and status 134 on both backends. On the LLVM
backend the program's own check catches it, and a panic's cleanup
runs: drops, `onexit`, guards released, and the secrets a drop or an
`onexit` wipes; a secret local is not wiped by a panic on any backend.
On the C backend the browser's call stack runs out first, since clang
keeps such frames in WebAssembly's locals and not on the stack the
check reads (a RangeError in Chromium and Safari, an InternalError in
Firefox, which the host takes alike; only Chromium's and node's are
tested here). The host then ends the page with the same panic, but
nothing of the program ran after the engine threw its frames away: no
drop, no `onexit`, no guard released and no secret wiped, as where a
native program dies of a signal (#1431).

A `string` cannot hold a secret: it is immutable and may be shared,
so it cannot be wiped, as `std/crypto/subtle` says of `wipe`.
`subtle.wipe_string` and `subtle.wipe_list` zero a buffer only where
the value is its one holder, and return false, writing nothing, where
a copy, a piece or a literal shares it: a caller sees the secret
stayed instead of believing it gone. Keys still arrive as
strings at the packages' boundaries, and are read into secrets there;
what the string held stays in memory, as it does today.

## What the compilers may do

The checker proves the source has no branch on a secret. The C
compiler and LLVM are free to put one back, and sometimes do: a
mask-and-select is a pattern that an optimiser recognises as a
`select`, and a `select` may become a branch where the target's cost
model prefers one. LLVM's x86 pass that converts `cmov` back into
branches does exactly this, and in 2024 clang was shown to compile
the reference ML-KEM's mask-based decoding into a secret-dependent
branch at some optimisation levels.

No flag prevents it. Release builds are `-O2` in both backends
(`cmd/deox/main.go`), fast builds `-O0` (`target.FastLevel`), and the
flags every target adds (`target.MathFlags`: `-ffp-contract=off` and
the `-fno-builtin-` of the inexact math functions) say nothing of
if-conversion. The design therefore relies on value barriers:

- In the C backend, a mask made by a comparison and the mask given to
  `subtle.choose_secret` pass through `dx_ct_barrier_u64` and its kin in
  `deox_core.h`, `__asm__("" : "+r"(x))`: an assembly statement that
  produces `x` from `x`, which the compiler cannot see through, so it
  cannot know the mask is all ones or zero and has nothing to turn
  into a branch. It costs no instruction.
- In the LLVM backend, the same barrier is an inline assembly call in
  the IR, `call i64 asm "", "=r,0"(i64 %x)`.
- A comparison of secrets is emitted as arithmetic, never as C's `==`
  or IR's `icmp`, which an optimiser may fold into a branch: `a == b`
  is the `eq_u64` of `subtle` today, `((x | -x) >> 63) ^ 1` on
  `x = a ^ b`, then negated to a mask.
- The accumulator of `subtle.equal_secrets`, `diff | (a[i] ^ b[i])`, passes
  through a barrier each round, so that no compiler can prove the
  loop may stop once it is non-zero.

What is left is what no compiler controls. The promise is made for
amd64 and arm64, whose multiplications take constant time on the
processors in common use; a 128-bit multiply on wasm32 is a call of a
compiler helper, and a WebAssembly engine promises nothing about time,
so the wasi target keeps the checker's rules and makes no promise
about the machine.

## Testing the machine code

Two tests hold the backends to the checker, and neither proves
anything alone.

**A test of the code made.** `TestSecretNoBranch` compiles functions
over secrets at `-O2` with gcc and clang, and through the LLVM
backend, for amd64 and arm64, reads the assembly of each, and fails on
a conditional branch or a conditional move or select. The sketch had
it disassemble objects with `objdump` and look for loads at secret
addresses; as built (step 2) it reads `-S` output, which needs no
disassembler, and a select is what a compiler makes of a mask it has
seen through.

**A statistical test of time.** `@ct_test(N)` before a function with
one `string` parameter, which returns nothing or a `Result` as a
`@test` does (SPEC §8.5), makes it a timing test, in the manner of
dudect:

```
@ct_test(32)
fn sum_time(key: string) -> Result[(), poly1305.Error] {
    let _ = poly1305.sum(key, "a message of public bytes")?
    return Ok
}
```

`deox test -ct DIR` runs each in a process of its own, as benchmarks
run, built at the release level (`optLevel` in internal/testrun, as
for `-bench`). The runner makes inputs of N bytes in three classes:
zeros; a fixed pattern, the same N bytes for every call and every run,
from xorshift64* seeded with `0x9E3779B97F4A7C15` (`DX_CT_FIXED_SEED`
in deox.c), so that a reading can be reproduced; and bytes fresh from
an xorshift seeded by the system. Each call's class is drawn at
random, a third of the calls each. The runner times each call with the
cycle counter (`rdtsc` on amd64, `cntvct_el0` on arm64), drops each
time above the 90th percentile of the first ten thousand (about the
slowest tenth, the classes together), and compares zeros with the
random bytes, and the fixed pattern with the random bytes, each by
Welch's t-test. A test fails when either |t| exceeds 10, which dudect
takes as a leak, and the report names the class that separated: `zeros
against random`, `fixed against random`, or both. It passes when a
time budget, `-cttime=D`, runs out with both below that. Each class
gets a third of the calls where each of two once got half, so at the
same budget a given difference between zeros and random bytes reads
about 0.82 (√(2/3)) of the |t| it read with two classes; a reading
that is to match one taken with two classes takes 1.5 times the
budget. With `DEOX_CT_STATS=1` in its environment, the runner also
prints, under each test's line, each class's calls kept and the mean
and standard deviation of its times, in the cycle counter's ticks and
in nanoseconds (the counter's rate taken over the run by the monotonic
clock), and how far the mean of zeros and of the fixed pattern is from
the random bytes', in ticks and in percent to four places, since the
effects worth sizing can be thousandths of a percent: the size of an
effect, beside its |t|. Each difference comes with the half-width of
its 95% interval, 1.96 times Welch's standard error of the two means.
That interval is nominal: it takes the calls of a run as independent,
and they are not, since a run's times drift with the processor's
frequency, its caches and its temperature, so it is narrower than the
spread of the difference from one run to the next. The interval to
trust comes from repeating the run in separate processes and comparing
their differences. The cut-off is one for all the classes, so where
one class is faster it loses less of its slow tail than the others do,
and the means printed are of what each kept: for a difference that
shifts a class's times as a whole, in ticks that understates it,
toward a smaller size and toward a pass (where the faster class also
has a heavier slow tail, it can go either way); and any other quantity
measured beside the ticks and moving with them is biased by it, toward
making the class that is faster in ticks look slower in that quantity
(core cycles, for one, which follow the ticks call by call). Each
class's line says the fraction of its times the cut dropped. That
fraction is about a tenth only while the times hold steady: the
cut-off is set once, from the first ten thousand calls, so a run whose
calls drift slower afterwards drops more, about a quarter of every
class in 2026-12-21's five 30-second runs of curve448's
scalar_reduce57 under gcc. And the cut can change what a difference
says: in the same runs, curve25519's x25519 over the point under LLVM,
with about a tenth cut, had a difference that excluded zero with the
cut and not without it. Neither reading is simply the right one:
without the cut the times keep the interrupts and migrations the cut
is there to drop, and the means are far noisier; with it they lose a
share of the slow tail that drift and an uneven cut decide. So a
fraction cut far from a tenth says the run drifted, and its difference
is better read again in shorter runs or repeated runs than trusted; a
fraction that differs between classes says the cut itself moved their
means apart, by the mechanism above, and the difference is not the
code's alone. With `DEOX_CT_FULL=1` as well, a test runs for the whole
of `-cttime` instead of stopping once a |t| passes 10, so that
repeated runs measure for the same time; a |t| over 10 at the end
still fails it. The means are of the calls kept below the cut-off, and
each time includes the reading of the counter, so the percent is of
the measured call, a little smaller than the function's own. The
counter runs at a constant rate, not the core's clock (`rdtsc`'s
invariant counter on amd64, the generic timer on arm64), so its ticks
are the same unit from call to call, and the nanoseconds are the
figure to compare between machines. A pass is evidence on this
machine, not a proof, and a noisy machine fails tests that would pass
on a quiet one, which is why `-ct` is asked for and not run by
default. Without it, `deox test` calls each `@ct_test` function once
per class as a plain test, as a `@fuzz` function runs over its corpus.

**Rerunning a high pass.** A real difference grows with the square
root of the calls, and noise does not (#1896). With `-ctrerun`, a test
that passes with a |t| of 3 or more, for zeros or for the fixed
pattern, is timed again in a process of its own for six times the
budget (a minute at the default), and a line under it reads each class
that reached 3, both when both did, by the square-root rule: g is the
rerun's signed t over √6 times the first's, 1 for a difference that
held. A rerun past 10 in either class fails the test, whatever its
sign, as `-cttime` at that length would, and so does a rerun that
times out or gives no figure, with what it printed on its standard
error under the test. Below 10 the line is a report and changes no
verdict: **grew** when g is at least a half and the rerun's |t| at
least 7; **did not grow** when g is under a half, a sign that flipped
with |t| under 7 included; **unclear** when g is a half or more with
|t| under 7; when the sign flipped and the rerun's |t| is 7 or more, a
difference past every null on record but the other way, which the
rule says nothing of (#2220); or when the fractions the cut took are
unknown, more than 0.01 apart
between the classes in either run, or more than 0.01 apart for a class
between the two runs. The cut-off is set once per process from its
first calls, so a rerun's can land elsewhere and take every class
alike, as window 29's chain went from 0.3% of its calls cut to a
quarter; that moves the means, not the code. Each run of the mode
prints its fractions for that (they are said under the test only with
`DEOX_CT_STATS=1`), and a tree run, `DIR/...`, keeps each rerun's line
under its test's even where the package passed. The thresholds are
from the record of one machine, an AMD Ryzen AI Max+ 395 under Linux,
and are not general constants: 3 is where #1892's `bounded` test read
3.7 at ten seconds before it grew; six times is the ten seconds
against sixty that the record compares; half the growth, not all of
it, because the first run was chosen for being high, and #1892's grew
by 0.69 to 0.78 of √6; and 7 is above the largest null of window 22
(2026-12-20, on #1896), where both classes were the same value and
three builds read 2.8, 3.4 and 6.2 at sixty seconds. A **grew** is one
more draw, not an interval across processes, and a reason to read the
test again in separate runs beside its controls; it does not tell the
function from the test's preparation of its input. No CI job runs
`-ct`, so the mode costs CI nothing; by hand it adds a minute for each
test that crosses 3.

With `DEOX_CT_CYCLES=1`, the runner also reads, around each call, the
core's cycles and the instructions it retired, from two perf events
the test opens for its own thread and reads from user space (`rdpmc`),
and prints the t of zeros and of the fixed pattern against random
bytes in each, under the test's line (#1944). It is a diagnostic: the
ticks stay the verdict, since what an attacker measures is wall time,
and a difference in wall time with the cycles equal is still a time
that depends on the value. Each counter says what it can see, not why:
they count the cycles and instructions of user mode only, the kernel's
time left out, and a cycle whatever its length. So ticks that differ
with the cycles equal show that the code took the same core cycles in
user mode, and the difference lies in something the counters do not
see; the ticks are still the verdict. Ticks and cycles that differ put
it in the cycles the core spent; and instructions that differ are a
different path, which the runner names ("instructions differ, a
different path"), a finding to be read even when the test passes.
Equal instructions do not make the paths the same, since two paths can
retire the same count. The t of the cycles and the t of the ticks are
over different kept calls, each cut on its own percentile, so their
sizes are not to be compared call for call. Cycles are cut on their
own 90th percentile of the first ten thousand calls, never on the
ticks', and instructions are not cut. The cycles' fraction cut is read
by the same rule as the ticks', for each quantity on its own: on
2026-12-21 the cycles' cut dropped 29.6% of one test's calls where the
ticks' dropped 0.3% (a synthetic multiply chain, under gcc), and the
ticks' 0.3% is itself far from a tenth, the other way, so by the same
rule that reading drifted too: a reading of either quantity whose
fraction cut is far from a tenth is to be read again, not trusted,
whatever the other's says. The reads are outside the ticks' fenced
reads, the same work for every class, but they change what the
processor holds around each call, so a tick reading taken with the
mode on is not to be pooled with one taken without it. The mode is
Linux on x86-64 only; elsewhere, where the kernel refuses the events
(a stricter `perf_event_paranoid`, a seccomp profile, a virtual
machine without counters), where it does not let user space read them,
or where another user shares the counters at the start or the end of
the run or a read finds no counter, or where `DEOX_CT_CYCLES` is set
to anything but `1`, the test's line is followed by `cycles:
unavailable:` and the reason, and the run goes on with the ticks
alone; the runner never asks for a setting to be changed. On a CPU
with two kinds of core, an event can belong to one kind's counters; a
test whose thread moves to the other kind then loses it and says so;
pinning the test to one kind of core (`taskset`) avoids that.
`DEOX_CT_STATS=1` adds each class's cycles and instructions as it does
the ticks.

No CI job runs the counting path: GitHub's hosted runner refuses the
events ("Permission denied"), and this repository's own runners are
Docker containers whose default seccomp filter denies
`perf_event_open` ("Operation not permitted", whatever the host's
`perf_event_paranoid`; a probe of the self-hosted shard, 2026-12-21).
So it is run by hand, on a host where the process may open the
events; there `DEOX_CT_CYCLES_REQUIRED=1` makes `cycles: unavailable`
a failure of TestCtCycles rather than a line it logs. The last such
run is window 30 (2026-12-21, C with gcc, ten seconds a test, nine
tests): the mode read every test, the instructions were equal across
the classes everywhere, and the two tests that failed on the ticks
had equal cycles, with a fraction cut under 5% that calls for them to
be read again before either is a finding.

What the zeros class has shown, as a dated record (2026-12-21, one
machine, an AMD Ryzen AI Max+ 395 under Linux; the window files are
the source, #1896, #2002). On the curve tests, single runs in windows
26 to 28 failed against all zeros, with |t| near the stopping bound of
10 and all zeros 0.002% to 0.007% of a call faster in ticks; in
windows 27 and 28, where they were read, core cycles and instructions
read equal (|t| under 3). Repeated in window 29, five runs of 30 s
each, the curve tests showed no stable difference: curve448's
`scalar_reduce57` under gcc -0.0038% uncut, its 95% interval across
the runs taking in zero, with 25% of calls cut; curve25519's `x25519`
over the point under LLVM -0.0021% uncut, taking in zero, though
-0.0065% with the cut, so that the two readings disagree. A multiply
chain with no cryptography (`synthetic_evolving_chain`), in the same
window and five runs each, did show a stable difference: all zeros
faster by 0.0170% in ticks under gcc (95% interval -0.0269% to
-0.0072%, 10% cut) and 0.0134% under LLVM (-0.0243% to -0.0025%, 1%
cut), with core cycles equal within 0.0004% and instructions equal
uncut (|t| under 2 in each run); its fixed non-zero control showed
none uncut. In #2002 (window 32), at 1983ae88f, pkey's
`has_zero`, a branch-free fold of `((x | -x) >> 63) & 1` over 64 bytes
with no multiply, failed in one 60 s run of 605 million calls: all
zeros faster by 0.0282% ±0.0018% in ticks, the fixed pattern by
0.0017% ±0.0018%, with core cycles (161.1 a call) and instructions
(359.0) equal to 0.0002% and 0.0000%. That is one run, so there is no
interval across runs, and its ticks' fraction cut is 0.0% in every
class (the cycles' 10.1%), far from a tenth, so by the rule above it
is to be read again, as window 30's failures are; the cut is even
across the classes, so it biases none of them. The same test, run on
the early-exit `has_zero` it replaces, fails at once: all zeros 43%
and the fixed pattern 30% faster, in 9,715 calls. Window 30's two
failures are not counted here; they are to be read again, as said
above. So, on this machine, all-zero data was faster in wall time with
the same user-mode cycles and instructions in a multiply chain and in
a fold with no multiply, and not stably in the curve tests themselves;
the counters do not see the kernel's time or a cycle's length. The
mechanism is not identified. Two candidates, both untested: the core's
clock or power varying with the data, against which stands that the
classes are interleaved call by call, about 20 ns a call, so it would
need a cycle's length to differ between neighbouring calls, which no
mechanism known to us does; and what memory and the caches do with
all-zero data. Three null controls were written to separate the
function's code from the harness's zero input: a constant input, a
plain OR fold, and the same arithmetic on a byte that is never zero.

They were run on 2026-12-28, with `has_zero` (#2002), in windows 33
and 34 on the same machine, 60 s a test, on the C backend under gcc
and on LLVM (the window files are the source). What was measured: on
C, `has_zero` failed again, all zeros faster in ticks by 0.0299% (|t|
31.7, window 33) and 0.0266% ±0.0018% (|t| 28.7, window 34, the fixed
pattern's |t| 0.4), with core cycles (about 162 a call) and
instructions (359.0 a call) equal. In window 34 the zeros were faster
by 0.0270% (t -28.8) in ticks over the 99.1% of calls the cycles' cut
kept, so the difference is in ordinary calls, not the slow tail; and
core cycles over every call, none cut, were equal (+0.0003%, t +0.59).
The three controls passed on C in both windows (|t| at most 3.4), and
all four tests passed on LLVM (`has_zero`'s |t| 1.0 and 0.1, its uncut
cycles equal). The controls do not run `has_zero`'s instructions with
other operands: on C the fold and the never-zero byte compile to other
code (640 and 827 instructions a call, against 359), so the constant
input rules out the harness (the same loop on non-zero data, 350.8)
and the fold a plain byte loop, not every form of zeros in this exact
code. The compiled code, read after window 33: gcc vectorises the fold
with SSE2, widening each byte to a 64-bit lane (`psubq`, `por`,
`pand`, `psrlq` by 63); LLVM compiles it to a `pcmpeqb` against zero;
neither has a branch or an address that depends on a byte. What is
inferred, not measured: that the ticks move because the closing fenced
`rdtsc` lands at a different point against the retirement of gcc's
SIMD loop on zero lanes, a shift of a fraction of a cycle (about 0.016
ticks a call) inside a call whose total core cycles do not change,
since the cycle counter's reads enclose the ticks' and saw no
difference. What is not excluded: a power or clock effect that depends
on the data and is below a call's resolution, which the user-mode
cycle counter does not reflect; so that nothing outside the call can
observe the difference holds only if the inference does.

The test is left as it is, with its ticks verdict, by the user's
decision of 2026-12-28: a hand `deox test -ct std/crypto/pkey` on a
build with the C backend under gcc prints FAIL for
`has_zero_takes_the_same_time`, and that FAIL is this record's, read
and accepted, not a new finding. It is left so because each way to
pass it would hide something later: a verdict on cycles hides the
power and clock effects the ticks are there to catch, an allowance
hides a regression smaller than itself, and a build that does not
vectorise stops timing the code gcc ships. The early-exit form it
replaces differed by about 43% (all zeros) and fails at once. A
failure of this test on LLVM, or one on C well beyond this record's
0.03%, is a finding.

A failure against zeros alone is a failure: the code's time depends on
an operand being zero, which is a time that depends on the value, and
a secret can be zero. The fixed pattern beside zeros (#1896) says
which of the two kinds of leak a failure is, a time that depends on
the value in general or on a zero in particular, so that the report
points at where to look; it does not make either one acceptable. A
test whose fixed class was designed around zeros, as those built on
`ct.forged` (a forgery whose zeros make the tag right but for its last
byte), gets from the fixed pattern an input like a random one, and its
fixed against random has no contrast to find: for such a test only
zeros against random says anything, and the other is as strong as the
test's design.

What a test does to its input before the code it times runs inside the
timed region too, on the same zeros, and the test's own work there can
read as a leak of the function it times. In #1892 a test of mldsa's
`bounded` that reduced its input with `% 9` and `% 15` before the call
read up to 7.1 under LLVM in 60 s; the form that replaced it, with
masks, shifts and an addition and no `%`, read 6.2 and 3.0 in two 60 s
runs, still on zeros; and the `%` form with a fixed class that was not
zeros read 3.1 (each byte XORed with 0x55) and 0.9 (mixed bytes), in
single runs. A per-value measurement of `bounded`'s cycles then found
no dependence on the value at its resolution, on any build (#1892), so
what drives the zeros readings of both forms is not identified.
Separately, a chain of 64-bit multiplications and additions with
carry, with no cryptography in it, ran about one tick (0.35 ns, 0.015%
of a call) faster on all zeros than on random bytes, in five separate
processes on each backend, with the core cycles equal; on a fixed
non-zero input the difference was about a twelfth of that, excluding
zero only on gcc with the slow tail cut, −0.06 ticks [−0.10, −0.02]
(window 29, 2026-12-21, in
[a comment on #1896](https://github.com/poolpOrg/deox/issues/1896#issuecomment-7903977756)).
So a test prepares its input in one of two ways, and neither is shown
to be enough alone:

- **Without arithmetic beyond masks.** It converts its input to a
  `Secret` first, so that no compiler can branch on the preparation or
  set the zeros apart, then brings it into the function's range with
  masks and shifts, and at most an addition of masked parts: no
  multiplication, division or remainder, which avoids what window 29
  points at. It was tried on `bounded`'s test,
  `(x & 7) + (x >> 3 & 1)` for 0 to 8, and it did not remove the zeros
  reading there: 6.2 and 3.0 at 60 s under LLVM, against 7.1 for the
  `%` form. Window 29's chain took 3,648 steps of a multiplication and
  two additions a call, so it does not show whether one addition is
  safe either. The masks keep the function's whole input range: a
  variant whose input covered only 0 to 7 could not clear `bounded`,
  and its reading was retracted on #1892.
- **From a fixed pattern that is not zeros.** The test XORs its input
  with a non-zero constant before the arithmetic, as #1896's controls
  did with 0x5a in every byte, so that the preparation never runs on
  zeros. This is what brought #1892's readings down, in single runs,
  and what window 29's controls used. Such a test no longer gives the
  function zeros, and its zeros class is a second fixed pattern; zeros
  then need a test of their own whose preparation is masks and shifts,
  or none, read beside its controls.

The runner's fixed pattern (#1922) is such a control for every timing
test. Zeros separating from random with the fixed pattern quiet, in a
test whose preparation does arithmetic, points first at the test's own
preparation; it is still a failure until a reading with the
preparation made one of these two ways, beside its non-zero control,
says otherwise.

**What a pass at the default duration establishes.** A test that
passes `-ct` at the default ten seconds read |t| under 10 in one run,
on one machine, against zeros and against the fixed pattern. That
bounds the difference the run could have seen, and no more. Welch's t
grows with the square root of the calls, so the smallest difference
that a ten-second run fails is ten times the run's standard error,
which follows from the spread of the times and the calls a second.
From the per-run statistics on record, scaled to three classes and ten
seconds by that rule (cut ticks, nominal), it is about 0.022% of a
call for pkey's `has_zero` (20 ns a call, 10 million calls a second,
window 34), 0.012% to 0.017% for mldsa's `bounded` test in #2196's
form (170 to 210 ns, window 35), 0.042% (LLVM) and, under gcc, 0.039%
or 0.003% for window 29's multiply chain (2.1 µs), as the cut-off sat
at 9,000 ticks or at 6,240 (0.025% over the five runs blended), and
0.056% for curve25519's `x25519` over the point under LLVM (18 µs,
window 29). Each difference on record sits near or below its floor:
`has_zero`'s 0.027% on C would read about 12 at ten seconds, just over
the bound; the chain's 0.011% about 2.9 under gcc at the usual cut and
2.5 under LLVM, a pass, though about 34 under gcc in the runs whose
cut-off had moved; `bounded`'s 0.003% of window 35 about 2. So a pass
at ten seconds says nothing about a difference below one to six
hundredths of a percent of a call, a fraction of one tick for a
function of tens of nanoseconds, and #1892's `bounded` test, which
read 3.7 at ten seconds and 6.3 to 7.1 at sixty, is the case in point;
a longer run, or the same run repeated, is what reaches such a
difference.

Three things qualify it:

- **A run's |t| is not reproducible to better than a few times.** The
  standard error the runner prints takes the calls as independent.
  Over five separate 30-second processes of the same binary, the
  difference's spread across runs was 0.4 to 4.0 times that nominal
  error with the cut (windows 29 and 35), and 0.7 to 1.7 times without
  it. The widest is window 29's chain under gcc, whose runs read |t|
  5.7, 8.5, 9.3, 44.1 and 45.5: the cut dropped 0.2% to 0.3% of the
  calls in three runs and a quarter in the other two, where the
  cut-off itself had moved, from about 9,000 ticks to 6,240, just
  above the mean of about 6,231, and the times' spread fell from about
  215 ticks to 15. Without the cut the same five runs read |t| 0.7 to
  3.1, so 44.1 and 45.5 are readings of the cut that the uncut times
  do not back, not a measured effect. One reading at the default
  duration is therefore one draw, and two runs of the mask form of
  `bounded`'s test read 6.2 and 3.0 at sixty seconds (window 20). A
  null, where both classes were the same value and no difference was
  possible, read 2.8 under LLVM, 3.4 under C with clang and 6.2 under
  C with gcc at sixty seconds (window 22, 2026-12-20, on #1896), where
  an ideal t, read once, is above 4 about once in 15,000 runs: on this
  machine a reading of 3 to 7 at that length is within what a null
  does, and the floor differs by build.
- **For a short function the cut does not cut.** A call of tens to
  hundreds of nanoseconds is tens to hundreds of ticks, and many calls
  tie at the cut-off: `has_zero`'s ticks lost 0.1% and 0.0% of each
  class in windows 33 and 34, and window 35's tests 0.1% to 1.2%,
  against the tenth the cut is designed for. By the rule above, such a
  reading is to be read again before it is a finding either way; it is
  the normal case for the smallest functions, not an accident of a
  run.
- **The difference is a fraction of a tick.** `has_zero`'s 0.027% is
  about 0.016 ticks a call, far below the counter's resolution, so it
  shows only in means over hundreds of millions of calls. The runner
  sees it because it averages; what an attacker can do with a
  difference of that size is not measured or estimated here.

What was never measured: how often a test with no difference fails at
the default duration on a quiet machine, or how often one with a given
difference passes (the record has single runs, window 22's nulls at
sixty seconds and five-process windows, not a distribution of
ten-second verdicts); any machine but the one the record names (an AMD
Ryzen AI Max+ 395 under Linux); a `-ct` run in CI, which no job makes;
and how the floor moves with load, since the windows on record were
taken behind a gate on a quiet machine. The figures above come from
the window files (#1892, #1896, #2002 and #2195's window 35), not from
a run of the default duration.

**What a timing test keeps.** At the release level a C compiler deletes
what a function computes and nothing reads, and a timing test whose
result nothing reads would time what is left and pass: mldsa's
`bounded` test once kept only a barrier's sliver of `bounded` (#1896).
So in a `@ct_test` function, and in no other, both backends give the
value of each `discard`, and every local where its scope ends, before
the scope's wipes and drops, to an empty assembly statement the
compiler must assume reads them (`DX_CT_KEEP`; LLVM's `asm sideeffect`
with a memory clobber). It emits no instruction, so it costs the same
for every input. Its one effect on the measured code: a local whose
address it takes stays in memory, so library code inlined into the test
reads and writes it through the stack where a real caller might keep it
in a register, the same extra loads and stores for both classes.
`TestCtKeep` holds the sink to the timing tests alone, every other
function and every program's build the same text with it and without
it; `TestCtBodies` holds every std timing test to having it, and to
reaching the function docs/threat-model.md says it times, which is a
tripwire and not a measure of how much survives. A reading taken before
#1896 timed a body without the sink, which may hold less than the test
is named for; #1896's table says, test by test, how much the sink added.

## The wide kernels on the real CPU

`TestCtValgrind` runs on Valgrind's emulated CPU, which has AES-NI,
PCLMULQDQ and AVX2 but not AVX-512, VAES or VPCLMULQDQ. So the widest
kernels of AES-GCM (`ctr512`, `ghash512`, `seal512`), Poly1305 (`poly8`)
and ChaCha20 (`blocks16`) are held only by `@ct_test` and by review
(#561). Three ways to reach them were weighed. The figures below are
from one machine with all three instruction sets (Zen 5, clang 23),
with the prototype kept beside the issue rather than in the tree.

**A taint pass over the generated code.** Read the LLVM IR that the
LLVM backend emits, and the IR that clang makes of the C backend's
output (`-S -emit-llvm` at `-O2`). Follow secrets from where they enter
through every instruction, and refuse a `br`, a `switch` or an address
computed from one.

- *It catches* every path, whatever the tests feed in, and needs no
  particular CPU: a runner without AVX-512 still checks the 512-bit
  kernels.
- *It misses* what instruction selection does after the IR. LLVM's
  conversion of `cmov` back into branches comes after it, and
  `TestSecretNoBranch` stays the check of that. It also misses gcc's
  output, which has no IR.
- *It costs* a reader of textual IR and a points-to analysis. The
  kernels take public types (`Simd[u8, 64]`, `u64`, `[5]u64`), because
  `Secret` stops at their parameters, and their keys cross the heap (the
  `Keys` of `aesgcm_hw` in a `sync.Frozen`, a `mut string`). So secrecy has to be seeded at
  the callers and followed through memory across functions. A pass
  that is imprecise there refuses public lengths stored beside secrets,
  and one that is precise is a large piece of work. In CI it costs a
  compile, seconds, on any runner.

**A trace on the real CPU.** Run the tests under a tracer and compare
the branches and addresses of two runs that differ only in their
secrets, as Microwalk does with Pin.

- *Intel PT* needs an Intel CPU and access to its trace unit, which
  GitHub's runners (virtual machines) do not give. It is out.
- *Pin* and *DynamoRIO* instrument the binary and decode AVX-512. They
  catch what the tests run, in machine code, after every compiler pass.
  They are tools to download (Pin is Intel's and closed, DynamoRIO is
  BSD), they slow the tests by one or two orders of magnitude, and
  comparing traces needs inputs whose public parts are identical.
  Intel's SDE, built on Pin, emulates AVX-512 on a CPU without it.

**MemorySanitizer, as ctgrind on the real CPU.** This is the third way,
which the issue does not name. `ct.poison` and `ct.unpoison` become
`__msan_poison` and `__msan_unpoison` in a build with
`-fsanitize=memory`. The tests that `TestCtValgrind` runs then report
a branch or an address that depends on a secret, at full speed, on
whatever instructions the CPU has. Checked here:

- *Propagation through the intrinsics.* A secret's shadow passes
  through `vaesenc`, `vaesenclast` and `vaesdec` at 128, 256 and 512
  bits, `vpclmulqdq` at all three widths, `vpshufb`, `vpermq`, the
  masked adds, `vpmadd52luq`, `vpmuludq`, shifts, rotates and
  reductions. Two intrinsics are checked strictly instead: a secret
  operand is reported, and the result is then treated as public.
  - `aeskeygenassist`, which `aesgcm_hw`'s key expansion uses, gave
    1,242 false reports in `aesgcm` alone. A wrapper that copies the
    operand's shadow onto the result silences them.
  - `vpternlog` is the other, but only as an intrinsic. deox emits none,
    and the one an `-O2` build gets comes from instruction selection,
    after MemorySanitizer has run.
- *The value barrier.* `dx_ct_barrier_u64`'s empty `__asm__` is checked
  strictly too, which gave 24 false reports in `poly1305`. Keeping the
  shadow across it (save, unpoison, the barrier, copy the shadow back)
  silences them.
- *Flags.* clang's default since 16, `-fsanitize-memory-param-retval`,
  reports a poisoned argument at the call. It has to be off, so that a
  report is made where a secret is branched on or used as an address,
  as in Memcheck. With `-fsanitize-recover=memory` and
  `halt_on_error=0`, every report is printed.
- *What it found.* `std/internal/ct`'s fixtures were reported (the
  branch and the index), and its quiet tests were not. With the two
  wrappers, the 18 packages with `memcheck_` tests ran with no report.
  The runtime's threads, tasks and C library calls gave none either,
  although `docs/assurance.md` turned MemorySanitizer down because it
  expects an instrumented libc: the interceptors were enough here.
- *A planted leak.* A store whose index is a byte of the message, put
  in `ctr512` in the wide kernel's loop, was reported in `ctr512` on
  this machine. With `DEOX_CPU=-avx512` it was not, because the kernel
  then does not run.
- *A false negative, and its cause.* The same plant indexed by a
  round-key byte was reported at `-O0` and missed at `-O2`. At `-O2`,
  clang merges `expand`'s two 32-bit loads of each round key's words
  into one vector load and puts a `freeze` on it, and MemorySanitizer
  takes a frozen value to be defined: the round keys came out of
  `expand` public. MemorySanitizer runs at the end of the optimisation
  passes, after the merge; `-mllvm -sanitizer-early-opt-ep` runs it at
  their start, before the merge, and with it the plant is reported and
  the 18 packages still report nothing.
- *Cost.* clang with its MemorySanitizer runtime, from the
  distribution's packages. The 18 packages took 82 s against 38 s for
  a plain `-O` run; most of both is compiling. It covers the C backend
  as clang compiles it. Instrumenting the LLVM backend's IR the same
  way was not tried.

**What all three share.** The tests have to reach the kernels. The
256- and 512-bit kernels take 256 bytes at a time, and `aes`'s
`memcheck_modes` stops at 64 bytes, so it never calls `ctr512` (that
plant needed a 300-byte test). A dynamic check also covers the 512-bit
kernels only on a CPU that has AVX-512, VAES and VPCLMULQDQ. Whether
GitHub's `ubuntu-24.04` runners do is not known here, and step 2's
first job is to print it.

**The choice.** MemorySanitizer is proposed for step 2. It reuses
`TestCtValgrind`'s marks and tests, runs at native speed on the real
instructions, needs no tool beyond clang, and caught the planted leak
in a 512-bit kernel. The work, in order:

1. Print the runner's CPU flags.
2. Map `poison` and `unpoison` to MemorySanitizer in a sanitized build.
3. Add the `aeskeygenassist` and barrier wrappers, each in that build
   only.
4. Explain the `-O2` loss of the key's taint.
5. Write `memcheck_` tests long enough for the wide kernels.
6. Add a planted leak in a wide kernel, which must be reported.

*Done* (step 2 of #561), all six:

- CI's fast job prints the runner's CPU and which of the wide kernels'
  instructions it has, beside the C compiler's version.
- Built with `-DDX_CT_MSAN` under `-fsanitize=memory`,
  `dx_rt_ct_poison` and `dx_rt_ct_unpoison` are `__msan_poison` and
  `__msan_unpoison`, and the generated marks are compiled in as they
  are under `DX_CT_VALGRIND`.
- In any build under MemorySanitizer, the barrier passes the shadow
  around its assembly statement (`dx_ct_barrier_u64` in `deox_core.h`),
  and `cpu.aeskeygenassist` is `DX_AESKEYGEN`, whose result is as
  secret as its operand. Elsewhere both are what they were.
- The loss at `-O2` is the `freeze` above, and the build runs
  MemorySanitizer early.
- `aes`'s `memcheck_modes` goes to 256 and 300 bytes, which reach the
  CTR kernels. `aesgcm`'s `memcheck_seal_and_open` already went to 300.
- `TestCtMsan` (internal/testrun) runs `std/internal/ct`'s fixtures,
  where the two leaks must be reported and the quiet tests must not,
  and every package's `memcheck_` tests, which must report nothing.
  On a CPU with AVX-512 and VAES, it also runs `aes`'s `memcheck_modes`
  over a copy of std whose `ctr512` stores at an address made from a
  round-key byte, which must be reported. Without the early pass, it is
  not. The test runs when `DEOX_CT_MSAN` is set.

**In CI** (step 3 of #561). The `ct-msan` job of ci.yml (scripts/test.sh,
`job_ct_msan`) runs `TestCtMsan` with clang 18, beside `TestCtValgrind`,
on every push to main (a push that changes only prose runs no job of
ci.yml) and on the pull requests that touch what it checks (its path
filter, ci.yml's `changes`), twice: as the CPU is, and under
`DEOX_CPU=-avx512`, which takes the 512-bit kernels away, so that a CPU
with AVX-512, VAES and VPCLMULQDQ checks both widths. On a CPU with
those features it runs `TestAesGcmFrames` too, whose subtests run both
(the frames test also runs in the fast job on every run, whatever the
CPU), and it says which widths it checked in one line of its log,
"AES-GCM widths checked:".

- On a push to main, the job runs on the local runners, whose CPUs
  have those features: both widths are checked, and a runner without
  them fails the job.
- On a pull request it runs on GitHub's hosted `ubuntu-24.04` runners,
  whose CPU is whichever host the job lands on: the 256-bit width is
  checked on a CPU with VAES, which every hosted runner sampled on
  2026-12-14 had, and the 512-bit width when the runner has AVX-512, as
  eleven of twelve sampled had (Xeon 6975P-C, Xeon Platinum 8573C, EPYC
  9V45 and 9V74; the twelfth an EPYC 7763, with VAES and no AVX-512).
  Without the features, the job warns, and checks the width that CPU
  runs.

What each width is:

- The 512-bit kernels: `ctr512`, `seal512`, `ghash512` and `ctrle512`,
  `blocks16` and `poly8`. The self-check that must fire is the leak
  planted in `ctr512` (`TestCtMsan/planted`).
- The 256-bit kernels: `ctr256`, `ctrle256` and `ghash256` of
  `aesgcm_hw`, ChaCha20's `blocks8` and Poly1305's `poly4`. The
  self-check is the leak planted in `ctr256` by a round key
  (`TestCtMsan/planted256`).
- The `memcheck_` tests reach both: `chacha20`'s goes to 600 and 1100
  bytes, and `poly1305`'s and `chacha20poly1305`'s to 1100, which reach
  the 16-block kernels on a machine with AVX-512 too. Valgrind runs none
  of the VAES ones.

As code, without the sanitizer, both widths run on every change that
touches the kernels and on every push to main: the `cpu-masks` job
(scripts/test.sh, `job_cpu_masks`) runs on the local runners and takes
AVX-512 away, then VAES and VPCLMULQDQ, then every feature, over the
packages with kernels. Both are checked too by `@ct_test`, by review,
and by `TestCtMsan` on a machine with AVX-512, VAES and VPCLMULQDQ, with
clang and its MemorySanitizer runtime, from the repository's root:

```
DEOX_CT_MSAN=1 go test ./internal/testrun -run 'TestCtMsan$' -count=1 -v
DEOX_CPU=-avx512 DEOX_CT_MSAN=1 go test ./internal/testrun -run 'TestCtMsan$' -count=1 -v
```

where `TestCtMsan/planted` must pass, not skip, in the first, and
`TestCtMsan/planted256` in the second: each plant is reported, so its
width's kernels ran under the instrument.

## Generics, tasks and foreign code

- **Generics.** `Secret[T]` satisfies `trivial`, `copyable` and
  `shareable`, so it fills a `List`, a `chan` or an `Option`. It
  satisfies no bound that gives an operator, so generic code cannot
  branch on one, and code that must work on both secret and public
  integers is written for secrets and declassified at the end. That is
  `curve25519`'s case: `fe_mul` serves the ladder and the variable-time
  verification alike. The verification's final comparison declassifies
  one mask.
- **Tasks.** A secret crosses by copy, and the slot it crossed in is
  wiped (above). Nothing about secrets constrains the scheduler.
- **Foreign code.** A secret never crosses to C unmarked (SPEC §4.6,
  #1793, the user's decision of 2026-12-20). C's side of a crossing,
  the parameters and result of an `extern "c"` function written in C,
  of an `@export` function and of a C function type, and the variadic
  part of a C call, takes no `Secret[T]`: the program writes
  `declassify(k)` where a secret goes to C and `c_get() as Secret[u64]`
  where a value from C becomes one, and `deox fix` writes both. An
  exported value holds no secret. Arrays, `@c` structs, slices and
  pointers of secrets are still being decided (#1793's open question):
  an `extern "c"` declaration may take `*Secret[u8]` until then, and
  the C behind it is trusted to keep the rules, as its signature is
  trusted (§9). `ffi.as_void` of a pointer to secrets is an error: it
  would make the secret readable as plain bytes.
- **Unsafe code.** A raw read through `*Secret[T]` gives a secret.
  `unsafe` changes what is memory-safe, not what is secret.

## What the residue tests cover

The residue tests in internal/cgen compile a small program, let a
value that holds a key flow one way, and read the process's memory
(/proc/self/mem) for the key's words. "Returned" is what is left
anywhere, live frames, the stack below them and the heap, once the
function that held the value has returned and its scrub has run;
"live" is what is left in the frames still running once the value's
last holder is gone, held at -O2 where it is held. Each runs both
backends at -O0 and -O2. The table is the map of which test holds which
flow, by the value's shape: a scalar `Secret[T]`; a trivial aggregate
(an array of secrets, a struct of `@secret` words with nothing to
drop); a value with something to drop; an Option or a Result of one.
"logged" is a stage whose count is logged and not yet held; "none" is
a flow no test measures. The map is of these flow tests; beside it, two
tests hold one package's code whole: TestAesGcmFrames (internal/testrun)
scans the 64 KiB below an AES-GCM seal or forged open for its keys, H's
powers and the plaintext, under every CPU mask, on both backends in
fast and release builds, and TestAesGcmHeap (internal/cgen) looks for
the plaintext in freed heap blocks. Found on 2026-12-30 (#2395): its
LLVM rows did not cover the calls they scanned (the test's helper
inlined a 64 KiB array) until #2395's first PR kept that array out of
line, and since its second each row searches the cipher's own bytes too.

| flow | scalar | trivial aggregate | with a drop | Option / Result |
|---|---|---|---|---|
| bound by let | StackScrub (dead stack) | ResultSlot let: returned, live | MoveLeavesNothing drop: returned, live | ResultSlot or, iflet: returned, live |
| assigned over an old value | none | ResultSlot assign, alias: returned, live | Flows assign_drop: returned, live | DropWipesInPlace field, payload: the place |
| moved | none | (a copy) | MoveLeavesNothing, eight moves: returned, live, source | MoveLeavesNothing option: returned, live, source |
| lent, a borrow bound by let | none | LentLets keys, array: returned, live | LentLets list, map, frozen, handle, loop: returned, live | LentLets if let, match: returned, live |
| returned | none | ResultSlot, eleven shapes: returned, live | MoveLeavesNothing return: returned, live | ResultSlot or, try, iflet: returned, live |
| returned through a fn value, a closure, an interface method | none | ResultSlot value, closure, mutexget, iface: returned, live | Flows cipher_closure_ret, cipher_value: returned, live | none |
| a user enum's payload | none | Flows enum: live | none | none |
| passed to a function | Flows scalar_fn: logged | ByValue arr_fn, words_fn: logged | MoveLeavesNothing function: returned, live | Flows option_fn: live |
| passed to a builtin | none | ByValue arr_push, words_push: live | MoveLeavesNothing list, BoxMoves push, frozen, mutex, swap: returned, live | Flows option_push: live |
| a closure's argument | none | Flows closure_arg: live at -O2 | MoveInExpressions, a closure's body: source | none |
| captured by a closure | Flows scalar_closure: logged | CellsWiped closure, ClosureScrubbed value: returned | Flows cipher_closure, cipher_param: live | none |
| captured by a task | none | CellsWiped task, ClosureScrubbed task, taskmix: returned | Flows cipher_task: live | none |
| sent on a channel | Flows scalar_chan: logged | CellsWiped chan: returned | MoveLeavesNothing channel, BoxMoves chan: returned, live | Flows option_chan: live |
| received | Flows scalar_chan: logged | Flows recv: live | MoveLeavesNothing channel: returned, live | Flows option_chan: live |
| received in a select | none | Flows select, select_timeout: live | Flows cipher_select: live | none |
| iterated | none | LentLets keys: returned, live; BoxMoves slice: returned; live under C | LentLets for: returned, live | none |
| matched, destructured | none | LentLets array: returned, live | LentLets match, destructure: returned, live | ResultSlot iflet: returned, live |
| `?`, `or` | | | MoveLeavesNothing or's fallback: returned, live | ResultSlot try, or: returned, live |
| an interface method | none | Flows iface: live | Flows cipher_iface: live at -O2 | none |
| a generic at the type | none | Flows generic: live | GenericWipes: the wipe log | none |
| a List, a Map | none | CellsWiped list: returned; CollectionWipes: the wipe log | MoveLeavesNothing list, LentLets map: returned, live | none |
| a tuple | none | ResultSlot tuple: returned, live | Flows tuple_drop: returned, live | none |
| an array element | none | BoxMoves index: returned; live under C | none | none |
| a struct field | none | Flows field: returned, live | MoveLeavesNothing struct: returned, live | DropWipesInPlace field: the place |
| a channel dropped unread | none | Flows chan_drop: returned, the freed heap | Flows chan_drop_cipher: returned | none |
| a Frozen, a Mutex | none | CellsWiped frozen, mutex: returned | BoxMoves frozen, mutex, swap: returned, live | none |
| a package-level let | never wiped, by rule (Ownership, #1795) | never wiped | never wiped | never wiped |
| `@export`, `extern` | ForeignBoundary scalar: logged | ForeignBoundary by value, by pointer, export, array, slice, export_array, export_slice: returned, live; returned through an `@export` or a callback: export_ret, callback_ret; returned by an `extern`: extern_ret (#1811) | (not representable in C) | |
| a gpu kernel's argument | refused at check time (#1636) | refused | refused | refused |
| made, called for or read in a gpu kernel's code | refused at check time (#1636) | refused | refused | refused |

The closure entry wrapper wipes its own by-value secret argument after
the body returns (#1837), separately from the body's parameter. On
AArch64 that copy can occupy the caller's argument area, above the
callee's scrub. `Flows` holds borrowed, void-returning and owned closure
arguments and named functions used as function values clean at both
optimization levels, with the void case also
checking that the body runs exactly once. Argument-order temporaries
are wiped as they already are for interface calls.

Callback thunks scrub when an argument or result holds a secret (#1838).
A thunk can make a by-value argument copy above the body's scrubbing
entry; its own marked inner call puts that copy under the thunk's scrub.
`ForeignBoundary` checks both an exported function and a C callback
through a function pointer. The C caller still owns its own copies;
these checks wipe the caller's named values and leave the generated
argument copies to the generated cleanup.

"Flows" is TestSecretFlows, which measures the flows the others left
out and logs both counts, and holds the live count where the cell
says live (#1725); "ByValue" TestSecretByValue; "ClosureScrubbed"
TestSecretClosureScrubbed. What they found on 2026-12-14, once main
had #1713, #1716, #1722 and #1723: nothing is left anywhere once the
holder has returned, in any flow above, under gcc or clang as cc. Live
at the end of the function at -O2, a value received from a channel or
in a select left whole copies until #1738, a closure's capture of a
value with something to drop until #1743, a result through a function
value, a closure or an interface method until #1744, and an interface
method's argument (C) or its result's slot passed on as one (LLVM)
until #1762, and under C an Option passed to a function (gcc 16), a
closure's argument and a generic (clang 23) until #1725's fourth group;
all are held now. The cells measured on 2026-12-15 (#1796) leave
nothing once returned; three left the whole key live under C until
#1796: a struct literal's temporary of a trivial aggregate of secrets
(field), a tuple let pattern's copy of a value with a drop
(tuple_drop), and the result of a named function's by-value wrapper,
which gcc inlined through a fn value (cipher_value, at -O2); held now.
Still logged: the scalar flows, under one rule: a
Secret of a number is not wiped copy by copy; its frame is, by the
scrub, once the function returns, which every one of these tests
holds. Three rows leave a word by that rule, each located on
2026-12-14, under gcc 16 and clang 23 as cc:

- **Flows scalar_chan**, at -O2 on both backends: the last scalar the
  stage received, in its own frame or a register it saved.
- **Flows scalar_fn**, under LLVM at -O0: the stage's own local `s`, a
  `Secret[u64]`, the last iteration's, at 0x38(%rsp) of the stage.
- **ResultSlot index**, under C at -O0: a scalar temporary of the
  stage's own check, the value declassify returned (rbp-0x440 of the
  stage's body); with the xor declassified instead, the element's copy,
  which C at -O0 still makes. TestSecretResultSlot holds every other
  stage at every level on both backends.

One stage is left out of the live-frames assertion, as its test's
comment says, without its output logging it: TestSecretBoxMoves' index
and slice under LLVM (return slots, #1624). TestSecretLentLets holds
every stage under both backends since #1742.
TestSecretMoveInExpressions checks the place a value was moved from
and that it arrived whole, not the frames after. A task that parks
while it holds a secret keeps its scrub mark across parks and workers
(TestScrubMarkFollowsTask, cmd/deox, #1723), though no test counts the
words it leaves. A package-level let is never wiped, by rule (#1795),
so no test measures it; nor does one measure a gpu kernel's frames.

## Alternatives not taken

- **Operators that wrap on secrets.** `+` on a `Secret[u64]` could
  mean wrapping addition, and the code would be shorter. It would
  make one operator mean two things, depending on a type that may be
  far away, against §4.3's rule that the explicit forms are named.
- **A library type with methods** (Rust's `subtle`). It cannot refuse
  `if declassify(x) == y` in callers, nor a branch on a value read out
  of it, nor keep the compiler from undoing its selects.
- **Taint tracking on every value**, inferred rather than declared.
  It finds more and explains less: an error deep in a call chain about
  a value nobody marked. The type says where secrecy starts.
- **A constant-time mode for a whole function**, with its own
  compiler pipeline at `-O0`. Slower everywhere, and still not a
  promise: `-O0` code is branch-free only by habit.
- **Valgrind-style checking alone.** It sees the paths a test takes,
  on one build. Kept in spirit by `TestSecretNoBranch`, which checks
  the code made, and by `@ct_test`, which checks the time.

## How it would be built

Each step stands alone, with its own test:

1. **The type and its rules.** `types.Secret` in internal/types,
   resolved from `Secret[T]` in the checker; the rules above in a new
   `internal/checker/secret.go`; `declassify` in std/prelude; masks
   for comparisons as inline functions of `deox_core.h`, emitted by
   internal/cgen in both backends. Test: `TestSecrets` in
   internal/checker, one case for each rule, allowed and refused, with
   the messages; `TestSecretOps` in internal/cgen/cgen_test.go runs
   every comparison and wrapping form on secrets under both backends
   and compares with the public results.

   *Done.* `Secret[T]` is `pub type Secret[T] = T` in std/prelude, so
   both backends give it `T`'s layout with nothing added, and
   `types.SecretElem` recognises it; `declassify` is a prelude builtin
   whose body returns its argument. The rules are in
   internal/checker/secret.go, called from the places in `expr.go` and
   `stmt.go` that check operators, conversions, the wrapping forms,
   conditions, guards, patterns, range bounds, indices, compound
   assignments and f-strings, and from `assignable`, which takes a
   public `T` where a `Secret[T]` is wanted. `types.IsEquatable`,
   `IsHashable` and `IsOrdered` are false for a secret, and the checker
   holds the `numeric` and `formattable` markers from it. A comparison
   of secrets is a mask in the operands' type: the C backend calls
   `dx_ct_eq_u64`, `dx_ct_lt_u64` and their 128-bit forms in
   `deox_core.h` on keys widened to 64 or 128 bits (a signed operand
   sign-extended with its top bit flipped, so that one unsigned
   comparison orders both) and negates the bit; the LLVM backend emits
   the same arithmetic in IR, with no `icmp`. `TestSecrets` holds one
   case for each rule, each refusal with its whole message;
   `TestSecretOps` runs every comparison, beside a secret and beside a
   public value on either side, every wrapping form, the bitwise
   operators, shifts, widening, truncation and a compound assignment,
   on every integer type over pairs of edge values, under both
   backends, against the public results. Two choices the sketch left
   open were settled on the safe side: every division of a secret is
   refused, by a constant power of two too (its message says the shift
   and the mask to write), and `s as U` of a `Secret[U]` is refused as
   `declassify` spelled otherwise, though a wider `s as T` is a secret
   (conversions were written `U(s)` then, and are `x as T` since).
   The messages named the mask `(m & a) | (~m & b)` until step 3 gave
   them `subtle.choose_secret` to name.
2. **Value barriers.** `dx_ct_barrier_*` in `deox_core.h`, the inline
   assembly in the LLVM backend (`internal/cgen/llvm*.go`), at every
   mask made and taken. Test: `TestSecretNoBranch` in
   internal/cgen/cgen_test.go, over gcc and clang at `-O2` and the LLVM
   backend, amd64 natively and arm64 under clang's cross target; a
   function that selects by mask is free of conditional branches, and
   the same function built without barriers is the control that shows
   the test can fail.

   *Done.* `dx_ct_barrier_u64` in `deox_core.h` is `__asm__("" :
   "+r"(x))`, and `dx_ct_barrier_u128` passes each half through it; the
   LLVM backend's `ctBarrier` emits `call i64 asm "", "=r,0"`, and an
   i128 as two halves. Every mask a comparison of secrets makes passes
   one, in both backends, after `0 - bit` and before the mask is
   narrowed to the operands' type. The mask a select takes is step 3's,
   since `subtle.choose_secret` is where a mask is taken. A barrier is no
   instruction, and none is emitted under `__wasm__`, where no promise
   is made; `DX_CT_NO_BARRIER` takes the C ones out. `TestSecretNoBranch`
   (internal/cgen/secret_test.go, beside `TestSecretOps`) compiles
   functions that select by a mask, over every width and signedness,
   with expensive arms, with loaded arms, a sixteen-entry lookup that
   reads every entry, and a swap, none with a loop, at `-O2`: by gcc
   for the machine's architecture, and by clang for amd64 and arm64,
   through the C backend, and by clang for both through the LLVM
   backend. The C is that of `-target none/ARCH`, which needs no C
   library's headers, so arm64 is built on any machine with clang. The
   test reads the assembly, `-S`, rather than an object, so it needs no
   disassembler, and fails on a conditional branch (`j`cc, `b.`cc,
   `cbz`, `tbz` and their kin) and on a conditional move or select
   (`cmov`cc, `csel`, `csinc`, `csinv`, `csneg`): what a compiler makes
   of a mask it has seen through. A set from the flags (`set`cc,
   `cset`) is no branch and is allowed. The control builds the same
   code without the barriers (`-DDX_CT_NO_BARRIER`, and the IR with the
   barriers replaced by the value), and fails when it finds nothing to
   refuse. Without barriers, gcc makes the swap five `cmov`s; clang
   makes every select a `cmp` and a `cmov` on amd64, or a `csel` on
   arm64, and the lookup sixteen `jne`, a branch on the secret index for
   each entry; through the LLVM backend clang makes `cmov`s and
   `csel`s too.
3. **`subtle`'s secret forms.** `select`, `equal` over arrays of
   secrets giving a mask, and `lookup`, in std/crypto/subtle; the
   existing functions unchanged. Test:
   std/crypto/subtle/subtle_test.dx.

   *Done.* Two names changed from the sketch's, and one form grew.
   `select` is a keyword, the channel select, so the form is
   `choose_secret(m, a, b)`, of the family of `choose` and `choose_u64`
   the package already had; and `equal` is taken by the string form,
   which stays as it was, so the mask is `equal_secrets(a, b)`, over two
   slices of `Secret[T]`, a mask of `T`, of different lengths zero at
   once. `lookup(table, width, i, out)` reads rows: the table is rows
   of `width` secrets, `i` a `Secret[size]`, every row is read and kept
   or dropped by a mask into `out`, which holds zeros when `i` is past
   the end; a row of fifteen limbs is curve25519's precomputed point,
   width one a single entry. The three are generic over `T` and written
   in deox, over two builtins both backends open-code at each call,
   as they do `volatile` and `atomic`: `barrier(x)`, the value barrier
   of step 2 on a secret of any width, and `mask_of[T](m)`, a mask of
   `Secret[size]` carried to `Secret[T]` through a barrier, narrowed or,
   to 128 bits, sign-extended, without which generic code could not
   turn the comparison of an `int` index into a mask of the elements'
   width. `choose_secret` passes the mask it takes through a barrier,
   and `equal_secrets` its accumulator each round, so that nothing can
   prove the loop may stop. The leaf analysis counts an open-coded
   barrier as no call. Generic code over secrets needed two changes to
   step 1's checker: an untyped constant passed where a `Secret[T]` is
   wanted binds nothing, and takes the type the other arguments give;
   and in generic code a constant beside a `Secret[T]` of a type
   parameter is one every integer type holds, 0 to 127. The checker's
   messages now name `subtle.choose_secret`, `subtle.equal_secrets` and
   `subtle.lookup`. Tests: subtle_test.dx, under both backends, holds
   the barrier to the identity at each width, `mask_of` from all ones
   and zero to every width and sign, `choose_secret` by whole and by
   mixed masks, `equal_secrets` against a change of each bit of each
   element and against a shorter slice, and `lookup` for every row of a
   table, past its end and of width one; `TestSecretNoBranch` holds a
   select by a mask made by arithmetic through `subtle.barrier`, which
   the comparisons' barriers do not cover, to no branch either.
4. **The wipe.** Locals that hold secret aggregates wiped at scope end
   in both backends; the wiping list growth in `deox_core.c`; channel
   slots. Test: internal/cgen/cgen_test.go reads the C and the IR for
   the wipe on every exit of a scope, `return`, `?` and `break`
   included; internal/cgen/core_test.go checks the grown list's old
   buffer is zero before it is freed, through a test allocator.

   *Done.* The wipe is a cleanup of the scope, as a drop is, so that
   every path out of a scope that drops what it owns wipes what it
   holds: the end of the block, `return`, `?`, `break` and
   `continue`. It is registered in the scope alone and not with the
   panic handler, so a function that holds only secrets keeps the
   frame it had (no pad, no handler). It is made for a `let` whose
   type holds a secret, is not one, and has nothing to drop
   (`wipesLocal`): an array, a struct or a tuple of numbers. The C
   backend writes `dx_rt_wipe(&x, sizeof x)` (`addWipe` in body.go),
   the LLVM backend a call of `@dx_rt_wipe` on the variable's slot,
   before the slot is reused (`llVar.wipe`); a returned local is
   copied out before the wipe, as a returned value always was before
   the drops. A `List` whose elements hold secrets grows by
   `dx_list_grow_wipe` in deox_core.c, which copies to a new buffer
   and wipes the old one, its whole capacity, before freeing it, in
   place of `realloc`, which would leave it to the allocator as it
   was; `push` in both backends, `extend` and `map` use it
   (`listGrowFn`), and the list's drop wipes its capacity before the
   free, as does `extend` the buffer of the list it empties.
   `dx_rt_wipe` became a hook of the core, which both runtimes
   define. A channel of secrets is made through `dx_chan_wiping`,
   which marks it: each slot is wiped once its value is taken, and
   the buffer when the channel is freed, in both of the runtime's
   channels (deox.c and deox_tasks.c). Not wiped: a scalar secret, a parameter,
   the pieces of a destructuring `let`, a string, and an aggregate
   that also owns something to drop, whose drop would read the zeros,
   unless the local is a copy of a borrowed value, which nothing drops
   (below).
   Tests: `TestSecretWipe` (internal/cgen/secret_test.go, beside the
   other tests of secrets rather than in cgen_test.go) reads the C and
   the IR of functions left by the end of a block, a return and an
   early one, a `?`, a `break`, a `continue` and the end of a round,
   and of a local declared without a value, for one wipe on each exit
   of each scope, and none for a scalar secret, a parameter or a
   public array; it finds the wiping growth and drop of a `List` and
   the wiping channel in the code, and runs the program under both
   backends against the values it should print, a returned local
   among them. `TestListGrowWipes` in core_test.go grows a list of
   1000 elements over the core alone, with an allocator behind its
   hooks that counts the bytes still set in each buffer it frees:
   seven buffers, none with a byte set, and every element kept.

   *A copy of what is lent (#1623).* A `let`, a pattern or a `for`
   bound to what a container lends (`l.get(i)`, `m.get(k)`, a
   `Frozen`'s `get()`) took a copy of a value that holds a secret, a
   resource with a `@secret` field, a trivial struct with one or an
   array of secrets, and since the binding borrows, nothing dropped or
   wiped it, nor the copies the compiler made on the way: they stayed
   in the frame until the holder returned and the scrub ran. Each such
   copy the generator makes (`wipesLentCopy`) is now wiped: in C a
   `let`'s local, a pattern's bindings, a `for`'s variable, the copy a
   `match` or an `if let` takes of its subject and a destructuring
   `let` of its value, at the end of the scope, after the bindings
   that read it; a borrowed `or`'s `Option` and result, and the copy
   made to lend a value that is not a place, at the end of the
   statement. Under LLVM, a `let`'s copy, the `Option` a `List`'s or a
   `Map`'s `get` builds of what it lends, and a borrowed `or`'s
   result, at the end of the scope. In C, a `Frozen`'s `get` through
   a handle reads the value where it lies, as a direct one does
   (#1618). `TestSecretLentLets` (internal/cgen/secretlet_test.go)
   binds such a value ten ways, beside a control that only moves it,
   and a trivial struct and an array of secrets by `let`, `if let`,
   `for`, `match` and a `Frozen`'s get, on both backends at `-O0` and
   `-O2`: it arrives whole, nothing is left once the holder returns,
   and at `-O2` nothing is left in the live frames once the binding's
   scope has ended, but for the trivial values under C, which `push`
   took by value: the C compiler's copy of that argument is #1624's.

   *The price.* The wipe is paid each time the binding's scope ends,
   on every iteration of a loop, and it keeps the copy the compiler
   could otherwise leave out. A 488-byte `Cipher` (480 bytes of key)
   bound by `let x = l.get(i % 4) or panic(...)` in a loop that reads
   only `x.id` cost 10.9 instructions an iteration under C (gcc 16, `-O2`,
   which dropped the copy) and now costs 206.0; under LLVM it cost
   117.0 and now costs 206.0. Since #1776 that `let`, of `l.get(i)`
   with a fallback that never comes back, over a `List` a variable of
   the function holds, binds the element where it lies when the checker
   keeps it a borrow: no `Option`, no copy and nothing to wipe, and the
   loop costs 10.0 on both backends at `-O2`. A `let` of a trivial
   aggregate read from such a place does the same since #1775. In the
   standard library the wipes fall
   on the C backend's copies of trivial secret values lent to a call
   (a field element of curve25519 or curve448 passed from an
   expression, AES's round keys read through the cipher's handle,
   chacha20poly1305's state), in crypto packages alone; the LLVM
   backend lends most of those in place, and the operations below
   cost it the same as before. Measured on
   2026-12-14 (C backend, `deox build -release`, instructions an
   operation): X25519, Ed25519, X448, ML-KEM, ML-DSA,
   chacha20poly1305, AES-GCM and AES in CTR cost under 1 per cent
   more, but AES paid two wiped 240-byte copies of its round keys at
   each call of its decryption: one block decrypted cost 611
   instructions then 672 (+10 per cent), CBC decryption 3.4 to 4.0 per
   cent more at 64 to 1408 bytes, and one block encrypted 622 then 653
   (+5 per cent). #1690 removed those copies and their wipes: the
   kernels are given the round keys' address in the cipher's
   `sync.Frozen` box, where they lie. On main at b426b5540 (2026-12-14,
   `encrypt_block` and `decrypt_block`, `DEOX_WORKERS=1`, the median of
   5, setup subtracted) one block costs 615 instructions to encrypt and
   558 to decrypt on the C backend at `-O`, and 549 and 529 under LLVM
   at `-O`. The figures before came from #1651's harness, a different
   program, so the two sets are not compared cell for cell.

5. **`@ct_test`.** The attribute in `attrKinds`, its collection in
   `Info` beside `Benches`, the runner in internal/testrun with
   `--list-ct` and `--ct NAME` in the test binary, and the cycle
   counter and t-test in the runtime's test harness. Test:
   internal/testrun/testrun_test.go, with a fixture where a comparison
   by `subtle.equal_secrets` passes and an early-exit loop fails, at the
   release level.

   *Done.* `@ct_test(N)` is in `attrKinds`, and the checker collects
   each into `Info.CtTests` with its N, an integer literal from 1 to
   2^20, refusing one whose length, signature or other test attribute
   is wrong (`TestCtTestFunctions`). The C backend writes the test
   binary's main for both backends: a `dx_ct_call_I` for each, which
   calls the function and says what an error it returns holds; the
   timing tests in `--list` with the tests, where `--run NAME` calls
   one on N zero bytes and on N random ones (`dx_ct_plain`); and
   `--list-ct` and `--ct NAME SECONDS`, which times one
   (`dx_ct_time`). Both are in deox.c, the hosted runtime, since the
   harness needs `malloc`, `printf` and the system's random source;
   the targets without it list no timing tests. The cycle counter is
   `lfence; rdtsc` on amd64, `isb; mrs cntvct_el0` on arm64, the
   monotonic clock elsewhere. Each round makes up to a thousand inputs
   (at most 4 MiB of them), its classes from an xorshift seeded by the
   system, before it times the first: written as the sketch had it,
   each input made just before its call, a loop that only summed its
   input showed |t| above 10 on an M-series Mac, the zeros and the
   random bytes leaving the cache in different states; made ahead of
   the round, |t| stays near 1. The slowest tenth of the first ten
   thousand times sets the cut-off, as one of dudect's percentiles;
   the classes' means and variances are kept by Welford's method, and
   Welch's t is looked at after each round. The runner in
   internal/testrun builds at `-O2` under `CT` as under `Bench`, runs
   each in a process of its own for `CTTime` (10s when zero) plus the
   test timeout, and counts it passed or failed, printing |t| and the
   calls kept; `deox test -ct -cttime=D` sets them. Test: `TestCtTest`
   over testdata/timing, under both backends: as tests, both functions
   pass; timed for two seconds, `subtle.equal_secrets` over 256 bytes
   passes with |t| near 1, and a loop that stops at the first nonzero
   byte fails with |t| near 500 in the first round. Since #1896 the
   runner has a third class, a fixed pattern beside the zeros, and
   reports the |t| of each against random bytes; `TestCtTest` adds a
   walk taken only on the fixed pattern, which fails naming it, and a
   fold that does the same work on every input, which passes with both
   under the bound, and a walk taken only on zeros fails naming zeros.
6. **`poly1305` migrated: the proving step.** Its limbs, key halves
   and buffer become secrets, `sum` declassifies the tag and `verify`
   one mask; the public API is unchanged. Test: its vectors and those
   of `chacha20poly1305` pass; `@ct_test`s of `sum` and `verify` pass
   under `-ct` in both backends; its benchmark is measured against the
   current figure (bench/RESULTS.md); `TestSecrets` holds a copy of
   the package with the final selection written as an `if`, refused.

   *Done.* The `Mac`'s limbs `r` and `h` and the key's second half
   `pad` are `Secret[u64]`, the block being filled `[16]Secret[u8]`;
   `word` gives a key's or a block's eight bytes as a secret, and
   `absorb` and the last reduction are as they were but for their
   types: the checker took them unchanged, every operation in them
   already wrapping. The selection by `keep_g` is
   `subtle.choose_secret`, through its barrier, where it was written
   `(h & ~m) | (g & m)`. The tag comes out of a private `tag`, two
   secret words; `sum` declassifies them once, as one `u128`, and
   `verify` reads the given tag into two secret words and declassifies
   the one mask `subtle.equal_secrets` gives, in place of `hmac.equal`
   on two strings. A tag of the wrong length is refused first, its
   length being public. Two `declassify` calls in all, which the
   package's doc counts. The API is unchanged. Tests: the vectors and
   the other tests of `poly1305` and `chacha20poly1305` pass under
   both backends; `sum_takes_the_same_time` and
   `verify_takes_the_same_time`, `@ct_test(32)` over the key, pass
   under `-ct` for ten seconds in both, |t| between 1 and 3.5 over
   1.3 to 1.5 million calls; `TestSecretsPoly1305` (beside
   `TestSecrets`) checks the package clean and refuses a copy whose
   selection is an `if g2 >> 63 == 0`, with the one message, which
   names `subtle.choose_secret`. The benchmarks show no cost
   (bench/RESULTS.md), as they should: a secret has its integer's
   layout and a barrier is no instruction.
7. **The rest of the constant-time packages**: `chacha20`, the
   bitsliced `aes`, `curve25519` with `x25519` and `ed25519`'s
   signing. Test: their vectors, a `@ct_test` for each promise their
   docs make, and the count of `declassify` calls in each package
   written in its doc comment, where review starts.

   *Done.* `aes` holds its bitsliced state, key
   schedule and round keys as `Secret[u64]` and `Secret[u32]`: the
   circuit took the types unchanged; the CTR counter, public, is read
   as two big-endian words rather than through the secret byte swap;
   and the check of CBC padding is made over the padding's bytes as
   secrets, since over the public string LLVM was free to branch, and
   did: |t| reached 12 before. Five `declassify` calls. `curve25519`'s
   field elements and scalars are limbs of `Secret[u64]`; the ladder,
   `base_mul` and the scalar arithmetic took the types unchanged, and
   the variable-time verification (`decode`, `slide`, `equal`,
   `is_small_order`) declassifies where it decides, seven calls in
   all, as "Generics" above has it. Its masks now pass barriers:
   `eq_u64` is the language's comparison of secrets, and `fe_select`,
   `fe_cswap`, `sc_sub` and `lookup` take their masks through
   `subtle.barrier`. The reason was found by `@ct_test`: `lookup`'s
   mask, made by arithmetic, let LLVM see through it, and `base_mul`
   showed |t| up to 36. The build-time tables (docs/consteval.md)
   declassify the constants they make, three calls in tables.dx.
   `x25519` declassifies the key it returns and the outcome of the
   check for a point of low order, now `subtle.equal_secrets`;
   `ed25519` the S of a signature. Its seed and nonce prefix are
   hashed by `sha512`, over strings, and stay plain bytes.

   Two changes to the language came with it. A public array `[N]T` is
   taken where a `[N]Secret[T]` is wanted, as a copy (`assignable`;
   not a slice, not `mut`), and the C backend gives both the same C
   type, so that keys and digests in arrays reach the packages without
   a loop at each call. The build-time evaluator takes a secret as its
   integer, its comparisons as masks, and `declassify` and
   `subtle.barrier` as the identity, so that `curve25519`'s tables,
   computed by its arithmetic, stay constants.

   Tests: the vectors of each package and of `aesgcm`, `quic` and
   `x509`'s users of them pass under both backends; the `@ct_test`s,
   one for each promise (`aes`: the key schedule, a block by its key
   and by its data, CTR, CBC decryption; `curve25519`: the ladder by
   scalar and by point, `x25519_base`, `base_mul` with `encode` and
   `bytes`, `scalar_mul_add`; `x25519`: `public_key`, `shared` by
   secret and by peer; `ed25519`: the public key and `sign` by seed
   and by message) pass under `-ct` in both. Three tests had to be
   made to time what is promised and not an outcome the package says
   is public: CBC decryption of a random ciphertext has right padding
   once in 256, and is timed on valid ciphertexts; `shared` with a
   peer key of zeros is refused, and the fixed class is u = 9; and
   `base_mul`'s fixed class is a scalar of 0x5a bytes, since the zero
   scalar, every digit zero, still showed |t| near 10 under LLVM on an
   M4 after the barriers, with no branch on a secret in the code made.
   `TestSecrets` holds the array rule, `TestSecretArrays` runs it
   under both backends, and `TestEvalSecrets` the evaluation.

   `chacha20` came last, in a change of its own: it had gained a path
   of four blocks at once in `Simd[u32, 4]` (docs/simd.md) while this
   step was made, and a secret is of an integer type, so its state
   cannot reach the lanes as a secret. Its state, keystream and
   scalar rounds are `Secret[u32]`, as the sketch had it; `blocks4`
   takes the state as secrets and lets each word into its vector
   through a `declassify`, and the vector rounds are constant time by
   discipline, as the whole package was before. Five `declassify`
   calls: that one, three where the scalar keystream leaves as
   ciphertext, and `hchacha20`'s subkey. Tests: its vectors, those of
   `chacha20poly1305` and `quic`, under both backends; two
   `@ct_test`s, by key and by data, over lengths that take the vector
   path and the scalar one, pass under `-ct` in both. The
   instructions of 64 KiB and of one block are as they were (200
   times 64 KiB and 20000 single blocks: 175.4 million before, 173.2
   after, under the C backend).
8. **Foreign declarations.** `*Secret[T]` in `extern "c"`
   signatures, `ffi.as_void` of one refused. Test: `TestSecrets`.

   *Done.* A pointer to secrets in a foreign signature was already
   taken: the types of §9 are checked as any, and a raw read through
   `*Secret[T]` already gave a secret. What was missing is the one way
   out without a `declassify`: `ffi.as_void(p)` of a pointer to what
   holds secrets is now refused (`secretVoid`, called where a call is
   recorded), whose message says to declare the C parameter as a
   pointer to secrets or to declassify into a public buffer; a cast
   `p as *u8` and a `*u8` parameter were refused already, the latter
   now with a message about secrets rather than "cannot pass". Tests:
   `TestSecrets` holds a foreign function that fills, takes and returns
   secrets through pointers, a raw read through one, `as_void` of a
   pointer to secrets, to a struct of them and to public bytes, and a
   pointer to secrets where C wants a `*u8`; `TestSecretForeign`
   (internal/cgen/secret_test.go) has `getentropy`, declared to take a
   `*mut Secret[u8]`, fill an array of secrets under both backends.
9. **Secrets in vectors.** `Simd[Secret[T], N]` and
   `Mask[Secret[T], N]`, with the lane-wise forms of the rules above
   and nothing else; `chacha20`'s four-block rounds over them, with no
   `declassify` where its state enters the lanes. Test:
   `TestSecretLanes`, one case for each operation, allowed and
   refused; a program over secret lanes under both backends;
   `chacha20`'s vectors and `@ct_test`s.

   *Done.* Of the three shapes the open
   question named, the first was taken: a lane may be a `Secret` of an
   integer lane type, so the scalar rules carry over lane by lane and
   `chacha20`'s vector rounds stay the scalar text with a wider type.
   A `Secret` of a vector would have needed the same table behind an
   unwrap, and a separate vector type a second type in both backends.
   `checkSimdShape` takes a secret lane; `types.SimdShape` looks
   through it, so the backends see the lanes a secret wraps, and
   `ensureType` compiles `Simd[Secret[u32], 4]` as the C type of
   `Simd[u32, 4]`, as it does an array of secrets, so a public vector
   let in and `declassify(v)` out cost nothing. `secretLanesCall`
   (internal/checker/simd.go) holds the prelude's vector methods to
   `secretLaneOps`, the straight-line ones: `splat`, `load`, `store`,
   the bitwise operators, shifts by a public count, the wrapping
   forms, `truncate`, `reverse` and `choose`, with `shuffle` and
   `from_bits`, which the checker types itself; every other method
   is refused with the reason it is refused on a scalar and the fix.
   `==` on secret lanes gives a bool and is refused, the lane
   comparisons are refused until they are built with care for the
   choose that follows them, and a conversion lane by lane, which
   checks each lane, is refused with `truncate` as its fix. A public `Simd[T, N]`
   is taken where secret lanes are wanted, as `[N]T` is where
   `[N]Secret[T]` is, and `declassify(v)` is checked by
   `declassifyLanes` as a conversion of the bits. Secret lanes are not
   `equatable`, `hashable` or `formattable`, and `HoldsSecret` sees
   them, so a local or a field that holds them is wiped (step 10 later
   left a lone vector of them unwiped, as a scalar is). Generic code
   was the one way around the table: `fn f[T, N: int](v: Simd[T, N])`
   called with secret lanes could reduce them, so an operation outside
   the table on a `Simd[T, N]` whose `T` has no bound that a secret
   fails (`numeric`, `equatable`, `ordered`, `hashable`) is refused
   where the generic code is written. `chacha20`'s `blocks4` and
   `quarter4` (in std/crypto/internal/chacha since #535's step 2, which
   kept this form) run in `Simd[Secret[u32], 4]` and the state enters
   with no `declassify`; the keystream of four blocks now leaves as
   ciphertext through one, as the keystream of one block does, so the
   package still has five, all where keystream becomes ciphertext and
   `hchacha20`'s subkey. Its two `@ct_test`s pass under `-ct` in both
   backends (|t| at most 1.0). The instructions of 200 times 64 KiB
   and 20000 single blocks are 1.1 per cent more under the C backend
   (206.4 million before, 208.7 after) and 1.3 under LLVM (196.3,
   199.0): the wipe of the rounds' state and of the keystream of four
   blocks, 768 bytes a call, that the rounds left on the stack before.
   Tests: `TestSecretLanes` (internal/checker/secretlanes_test.go), 13
   allowed cases and 21 refused, each with its one message;
   internal/checker/testdata/ok/simdsecret.dx, a quarter round on
   secret lanes with every allowed operation, run by
   `TestSimdLowerings` in both forms of the C backend under every C
   compiler present and by `TestLLVMBackend`.

   What the open question left of vectors, settled for #463: the lane
   comparisons stay refused. A comparison of secret lanes would give a
   `Mask[Secret[T], N]` whose one safe use is `choose`, and no package
   needs one: `chacha20`, `aes` and `sha3` only add, rotate, shift and
   combine bits. They are built, with `choose` as the only way to use
   their mask, when a package asks. Until then the refusal says they
   are not built yet and names this step's heading.
10. **Secrets in the CPU's instructions.** `@ct` on the intrinsics of
   std/internal/cpu whose instruction runs in constant time, each
   marked by hand: such an intrinsic takes secret lanes where its
   signature has lanes, and gives secret lanes when one of its
   operands has them. `aes`'s round keys in secret lanes, with no
   `declassify` where they enter them, and wiped. Test: `TestSecrets`
   cases for a marked and an unmarked intrinsic; `aes`'s and
   `aesgcm`'s vectors and `@ct_test`s, with and without the
   instructions (`DEOX_CPU`).

   *Done.* `@ct` is an attribute of the standard library alone, as
   `@builtin` is: `checkCtAttr` (internal/checker/ctinstr.go) refuses
   it anywhere but on a `@builtin @cpu` function of std/internal/cpu
   and records the intrinsic in `Info.CtInstr`. Thirteen are marked
   on amd64 (`aesenc`, `aesenclast`, `aesdec`, `aesdeclast`, `aesimc`,
   `aeskeygenassist`, the 256- and 512-bit AES rounds, and the three
   widths of `clmul`) and five on arm64 (`aese`, `aesd`, `aesmc`,
   `aesimc`, `clmul64`), by Intel's DOIT list and Arm's DIT; the SHA
   instructions are not. `ctInstrCall` checks a call of a marked
   intrinsic that has an operand of secret lanes against its
   signature with secret lanes in every vector parameter and the
   result, so the result is secret; with public operands the call is
   any call, and an unmarked intrinsic refuses secret lanes as any
   public parameter does. A public vector beside secret lanes under
   `& | ^` is now taken as secret, as a public number is beside a
   secret, the call made on the secret side and the public operand
   evaluated first when it is written first. `aes`'s `Keys` holds
   `Simd[Secret[u8], 16]`, built from the key schedule's words with no
   `declassify`, and the blocks the instructions work on are secret
   lanes; a block leaves as a string through `push16`, which
   declassifies as `push_word` does a word, and CTR's last bytes
   through one more, so the package counts seven `declassify` calls
   where it counted six, each where a result leaves. The round keys
   live in a box, and a box that holds secrets is now overwritten
   before it is freed, in the drop both backends share; a lone vector
   of secret lanes is not wiped at the end of its scope, as a scalar
   secret is not, since wiping the round key of a loop of AES rounds
   forced it into memory and the blocks with it (11.5 per cent more
   instructions in CTR and CBC, all of it from that wipe). Against
   step 9, 200 times CTR, CBC encryption and decryption of 64 KiB and
   20000 keys made and blocks encrypted take 0.26 per cent more
   instructions under the C backend with the instructions (739.9
   million, 741.8 after) and 0.15 per cent fewer under LLVM (702.3,
   701.2); the bitsliced path is unchanged. Tests: `TestCtInstr`
   (internal/checker/ctinstr_test.go), a marked intrinsic with secret
   and with public operands, its secret result refused where public
   lanes are wanted, an unmarked one refusing secret lanes and `@ct`
   on a function of its own, checked as a package of a copy of std;
   `TestSecretLanes` gains a public vector beside secret lanes;
   `TestSecretWipe` a box of secrets, wiped before it is freed, and a
   lone vector, not wiped. `aes`, `aesgcm` and `aesgcmsiv` pass under
   both backends with and without the instructions (`DEOX_CPU=-aes`),
   `aes`'s six `@ct_test`s pass under `-ct` in both (|t| at most
   2.6), and on arm64 the block, CTR, CBC, AES-GCM and AES-GCM-SIV
   outputs of keys of 16, 24 and 32 bytes agree with the portable code
   under qemu on `max`, `cortex-a57` and `cortex-a53`.

   The SHA instructions the open question left were settled by #545
   for SHA-3: `eor3`, `rax1`, `xar` and `bcax` are on Arm's list of
   data-independent-time instructions (DDI0601 2026-09, register DIT,
   field DIT), are marked `@ct`, and `sha3`'s arm64 Keccak holds its
   state in `Simd[Secret[u64], 2]` with no `declassify`. The SHA-1,
   SHA-256 and SHA-512 instructions are on the same list but stay
   unmarked: `sha1`, `sha256` and `sha512` hold their state as public
   words, not as secrets, so no caller would pass them secret lanes.
   Marking them comes with moving those packages' state to secrets.

11. **The stack scrubbed.** A function that held a secret in a local
   clears its frame on return, in both backends, tested by reading
   the stack after a call in a test-only build.

   A closure is scrubbed as a function is (#1699): one that holds a
   secret, captured, as a parameter or as its result, has a body that
   marks and an entry, what its value points at, that scrubs, so a
   callback through a function value, a sort's comparator or a task's
   body leaves nothing when it returns to code that holds none. Until
   #1699, on 2026-12-14, the scrub covered declared functions only.
   Called under a function that holds a secret, whose entry has not
   returned, a closure's entry calls the body without a scrub of its
   own (`DX_SCRUB_HELD`): the body marks, and the outer entry's scrub
   reaches its frames. What the closure spilled then waits for the
   outer entry's return, not the closure's own, as a holder's callees'
   does: a closure called in a loop that holds a connection's key is
   scrubbed when that loop's function returns, once a connection, not
   at each call. The test is the mark, set by an entry and only
   by one, near the stack the closure runs on; it is the running
   task's (below), 0 when a task, a thread or a context starts, and
   cleared when a panic unwinds, so that a cleanup, or a freestanding
   host that goes on, finds no entry the panic left set. A host that goes
   on calls `dx_panic_scrub` where control comes back
   (docs/freestanding.md): the functions a panic left never returned, so
   their scrub and the wipe of their secret locals never ran. Measured
   on 2026-12-14 (#1792), a holder that panicked with a 32-word key in
   its frame left all 32 words below a host that went on without it, on
   both backends, with cleanups or without; with it, none.
   `TestSecretClosureScrubbed` holds both cases to leaving none: a
   holder that calls the closure 64 frames down, and a holder that
   starts a task whose body calls it.
   Until #1723, on 2026-12-14 (#1659), a task that parked inside a
   function that holds a secret, at a channel receive, a sleep or any
   wait, in the function or below it, lost that function's scrub mark,
   one slot per thread, whether or not the task moved to another
   worker; at its return the function zeroed only 16 KiB below itself,
   or less. In a test of 32 rounds the mark was lost in 1 on one
   worker, under C and LLVM alike, and in 17 under C and 25 under LLVM
   on four workers. Since #1723 the mark follows the task (below) and
   none is lost.

   *Done* (internal/cgen/scrub.go, `deox_core.h`). A function holds a
   secret when its receiver, a parameter, its result, a local or any
   value it computes has a type that holds one. Each such function is
   a body, `NAME_sb` in C and `@ll_NAME` in IR, behind an entry under
   its name. A function that holds secrets calls another's `NAME_sb`;
   every other caller, a function value, an interface's table and a
   drop call the entry. So a chain of them is scrubbed once, where a
   caller that holds none enters it, and the bodies still inline into
   each other. Where a function is also behind a `@nopanic` chain's
   entry or the sanitizer's, `NAME_sb` is that entry; where the LLVM
   backend made it IR, `NAME_sb` is a C thunk without the scrub, and
   the IR of a caller that holds secrets reaches a C one's `NAME_sb`
   through its bridge.

   Each body's prologue lowers a thread-local mark, `dx_scrub_low`, to
   its stack pointer. The C backend reads it with
   `__builtin_stack_address` where the compiler has it (gcc from 14,
   the clangs after 20), and else from the register by a move in
   inline assembly: x86-64, i386, aarch64, arm and Thumb, riscv32 and
   riscv64, and WebAssembly's `__stack_pointer`, the shadow stack in
   linear memory (`DX_SP()` in deox_core.h). The IR reads it with
   `llvm.stacksave`. Only an architecture none of these names falls
   back to the frame's address, the top of the frame: there a body
   whose frame is larger than the slack below leaves the frames under
   it unscrubbed. The register's read was added when clang 20, on CI,
   was found to take that fallback on every target, leaving the
   callees of a wide frame on the stack (#1464); `TestStackScrubWideFrame`
   holds both paths, the register's forced by `DX_NO_STACK_ADDRESS`.
   A body whose stack, with every call under it, is
   bounded within 512 bytes by an estimate from the source (an
   unchecked leaf or what a `@nopanic` function reaches; parameters,
   result and locals once and 8 bytes an expression) has no mark: a
   field multiplication inlines a dozen such helpers, and a mark in
   each cost curve25519 a quarter of its time. The estimate is taken at
   `-O2`, and the real frames are held to it by `TestScrubLeanFrames`
   (#1453): it compiles std's public-key and AEAD packages with
   `-fstack-usage` and walks the chain of real frames under each body
   left unmarked, which with the red zone under it must lie inside the
   1 KiB slack, twice over at `-O2` (a release build) and once at
   `-O0` (`-fast` and `-g` builds), whose frames run past the estimate.
   It does so for both backends on the host, the C one with either
   read of the stack pointer, for the IR on aarch64, and for the C of
   riscv32 and the Cortex-M33, freestanding. The longest chains, on
   x86-64 with gcc 16 and clang 23: under 100 bytes at `-O2`; at
   `-O0`, 656 bytes in C (curve448's `fe_one`, 240 bytes left under
   the slack with the red zone) and 560 in the IR (336 left), and 368
   on riscv32 (656 left). `-O0` is the build with the least room; a
   body whose chain grows past the slack fails the test, which names
   it, and is to be marked. A build under a sanitizer is outside the
   scrub: AddressSanitizer's runtime, gcc's and clang's alike, keeps
   the frames of instrumented functions on a fake stack of its own by
   default (`detect_stack_use_after_return`), which no scrub reaches,
   marked or not; UndefinedBehaviorSanitizer's frames grow little (a
   chain of 448 bytes at `-O0`, measured once, not by the test). The
   entry sets the mark
   to its own stack pointer, calls the body below a pad of 512 bytes,
   through a pointer the compiler cannot follow so that the body is
   not inlined into it, lets the pad go, zeroes the registers a call
   may clobber (an empty function under `zero_call_used_regs("all")`),
   and zeroes the stack from below its own frame down to 1 KiB under
   the deepest mark (`dx_scrub_leave`). The registers come first
   because the dynamic linker, binding the C library's wipe on its
   first call, saves them all below the area wiped: the test found the
   one secret left there.

   **The mark follows the task**, so a function that parked scrubs
   its full depth at its return. The scheduler switches the mark with
   the running task, so a task that parks inside a body keeps its own
   wherever it resumes and whatever ran meanwhile (#1699).
   `TestScrubMarkFollowsTask` holds it: the mark is read before such a
   park and after it, on one worker and on four, under ThreadSanitizer
   too. A residue scan cannot show it reliably, because a finished
   task's stack may have its pages given back before the scan reads
   them.
   - **Before:** the mark was the thread's, and such a task could find
     another's, its scrub zeroing only the 16 KiB below itself instead
     of down to where it had been (#1659).
   - **A finished task's stack** so holds nothing of a secret that a
     function of the task handled: each one scrubs at its return, a
     parked one included, and no scrub is needed at the task's end.
   - **The 16 KiB fallback** still applies to a mark outside the stack
     the entry runs on, which only a foreign thread calling in leaves
     now.
   The mark compares two addresses, which are public, and may compile
   to a branch or a select; `TestSecretNoBranch` compiles its
   functions without it.

   Tests: `TestStackScrub` (internal/cgen/scrub_test.go) builds a
   function that keeps 48 secrets live at once, more than either
   architecture has registers, each computed from the one before
   through a second function, under both backends; the test's C puts
   in a probe that scans the 16 KiB below its caller's frame for any
   of them after the call. None is found; with the scrub taken out of
   the entries, the control, 41 are under the C backend and 34 under
   LLVM. The tests now run on Linux and macOS, and require the
   unscrubbed control to find the planted secrets on each build.
   The whole-process probes use `/proc/self/mem` on Linux and Mach VM
   on macOS, distinguishing the current task's pooled stack from its
   worker's pthread stack. They snapshot shallow dead frames before
   calling the operating system, and abort on a scanner setup error:
   an error code must never count as a successful planted control.
   It also holds that `derive` calls `chain`'s `NAME_sb` and
   `main` derive's entry. `TestSecretWipe`, `TestSecretHasher` and
   `TestSecretNoBranch` read the bodies. The constant-time packages'
   `@ct_test`s pass under `-ct` in both backends.

   The price, in instructions, against main, amd64: 600,000 calls of
   `chacha20poly1305.seal`, `poly1305.sum` and `aes.ctr` on 64 bytes
   and 2,000 of `x25519.agree` and `ed25519.sign`, from a `main` that
   holds no secret, so that every call is scrubbed (about 5 KiB each):
   4.3 per cent more under the C backend, 5.6 under LLVM. The same
   calls from a `main` that holds a cipher, scrubbed once: 0.9 and 2.3.
   2,000 `x25519.agree` and `ed25519` signatures by a `Signer`: 2.1
   and 3.5, the marks. 50 times `chacha20.xor` and `aes` CTR over
   1 MiB: 1.4 and 1.1 per cent fewer.

   What the open question left of the stack, settled for #463, as two
   rules kept rather than two things to build:

   - *The reach.* A function that holds no secret, called from one
     that does, is not marked, and is reached by the scrub only within
     the 1 KiB of slack under the deepest mark. Marking every function
     a secret one calls would put the mark in the C library and in
     every generic helper, where the price is paid by code that never
     sees a secret. What such a function keeps beyond the slack is the
     registers it saved, and docs/threat-model.md lists it as a known
     gap.
   - *The holder's lifetime.* The scrub runs at the return of a
     function that holds a secret to one that holds none. A function
     that holds a cipher by value is such a holder itself: what the
     cipher's own methods leave in its frame and theirs waits for its
     return, not one by one, and a loop that holds one keeps it for as
     long as it runs (docs/threat-model.md). AES-GCM's main kernels
     (`seal512`, `open512`, `seal256`, `open256`) are zeroed after each
     call either way, as the dispatch that calls them holds no secret
     (#1520). The tail kernel, `tail512`, which runs once a message on
     its last 1 to 511 bytes, is called by a dispatch that holds one:
     it marks, and its frame is zeroed with its caller's, after each
     call when the caller holds no cipher, and when that caller returns
     when it holds one. Held in a `sync.Frozen`, as QUIC holds it, each
     call is scrubbed whole.
     A closure that holds a secret is a holder too (#1699): until it,
     on 2026-12-14, a closure got no scrub of its own, and one that
     captured 60 secret words, called through a function value from
     code that holds none, left 2 of them in dead stack at `-O0`; run as
     a task's body it left 1 to 2 on the task's stack at `-O0`, and one
     shape 10 at `-O2` under gcc 16, all in the closure's own frames.
     `TestSecretClosureScrubbed` holds the three shapes to leaving none,
     on both backends at `-O0` and `-O2`, and with clang 23 as the C
     compiler.
     Until #1723 a task that parked inside such a function lost its
     scrub mark and was scrubbed only 16 KiB deep at its return
     (#1659, above); since #1723 the mark follows the task.
   - *The dynamic linker.* A program bound lazily goes through the
     dynamic linker's resolver on its first call into each function of
     the C library, and the resolver saves the vector registers in a
     frame of its own, some kilobytes under the caller: a secret's
     words were found there, 4 to 24 KB down, past the scrub's reach
     (#1510). Every executable deox links on an ELF system binds every
     symbol at start-up (`-z now`, target.LDFlags): `deox build` and
     `deox run`, `-hardening=off` too, the test, bench and fuzz
     binaries of `deox test`, and the REPL's host (`TestBindNow`,
     `TestHardenedELF`, `TestHostBindsNow`).
   - *AES-GCM's open and the heap (#1387).* A stack scrub reaches no
     freed block, so a plaintext the caller did not get must never lie
     in one. `open` and `open_to` reserve `out`'s room for the whole
     plaintext before the first block is decrypted: no append
     reallocates it with plaintext in it, and a forged open gives
     nothing back to the heap that holds any. The portable path, which
     decrypts only once the tag is right, decrypted into a string of
     its own and appended it to `out`, and that string went back to
     the heap unwiped, a copy of the plaintext the caller got; it is
     zeroed where it lies once it is appended. So are the two halves
     `ctr32` joins when the count wraps in a message, which only a
     nonce that is not 12 bytes makes happen, and the strings that held
     the tag's mask, E(K, J0), in the seal's and the open's string
     code, which a CPU without carry-less multiplication runs: with the
     tag it gives GHASH's output, from which H follows. Each wipe
     asserts that it reached the buffer's one holder. With the CPU's
     carry-less multiplication the mask is never a string: the
     four-block kernel `gcm128` keeps it in a vector local, which the
     scrub zeroes with that kernel's frame where the chain returns to
     code that holds no secret, since #1761 marks it (`Held`, below). The wipes run on the string code only, yet #1647
     cost the instruction path: measured on 2026-12-14 in instructions
     an operation (`deox build -O`, AES-128, `DEOX_WORKERS=1`, the C
     backend, the 512-bit kernels, a caller that holds the cipher), a
     seal of 1400 bytes 34 more (1.1 per cent) and an open 5, at #1647
     against the commit before it (bisected on #1520). No wipe runs
     there. All 34 are in `seal_into`'s entry, before its first call:
     the strings #1647 added to the function enlarged the frame it
     zeroes on the way in (48 bytes more), which the C compiler now
     zeroes in a three-turn loop with more moves around it, 117
     instructions where there were 83, on every path.
     `TestAesGcmHeap`
     (internal/cgen) holds the open's side, on both backends and every
     dispatch path, a nonce that wraps included, through a shim that
     interposes the C library's allocator.
   - *AES-GCM below a call (#1520).* `seal512`, `open512` and the
     256-bit kernels lie deeper under their callers than the slack, so
     they hold a byte of secret storage (`Held`): they mark the stack,
     and the scrub reaches their frames. Every build of both backends,
     on amd64 and on macOS arm64, leaves no key material, no plaintext
     and none of the cipher's own bytes below a call, on every kernel,
     under gcc and, since #1752 (below), under clang as cc. The LLVM
     backend's did not until #2395's fix (found 2026-12-30): a seal or
     a forged open left a copy of the whole cipher, on amd64 50 or 51
     of its sixteen-byte pieces with the hardware kernels (the AES key
     schedule, the secret h fields and H's powers) and 49 with
     `DEOX_CPU=none` (the schedule and the h fields), and on macOS
     arm64 pieces of H's powers (CI run 52821526163), as the bridge
     from LLVM-built code into the C entry of `Cipher.seal` and
     `Cipher.open_to` copied the cipher by value above the entry's
     scrub. In a build with the LLVM backend the C functions now take
     a large borrowed parameter by address, as the C backend's do, and
     `TestBridgeCopies` (internal/cgen) holds the bridges of std's
     crypto packages and `net/quic` to no copy of a secret from a
     caller that does not scrub. No plaintext was found. Until #2395
     the test's LLVM rows did not cover the call they scanned, and the
     keys it searched for were not the portable schedule's. Linux
     arm64's rows, logged and not held until then, read clean with a
     covering read in main's run of f9793ff61 (CI run 52843558830) and
     are held there since.
     The C backend's fast build on the 512-bit kernels was the
     exception, from the tail kernel, which read the schedule and the
     powers through their box and so made no mark, until reading a
     `@secret` field through a handle or a `sync.Frozen`'s `get()`
     counted as holding a secret (#608 step 12, part 9;
     docs/threat-model.md, `TestAesGcmFrames`). That made the tail
     kernel's dispatch, which takes the boxes and reads no field, call
     it through its scrubbing entry, a scrub at each call, which cost
     AES-GCM on the 512-bit kernels 9 to 19 per cent more instructions
     at 511 to 1400 bytes on both backends (12 to 49 per cent in
     cycles at 511), from 2026-12-14 until the dispatch held a secret
     again (`Held`): its scrub is now its caller's, and the cost is
     back to within 0.7 per cent of before the boxes from a caller
     that holds the cipher, 3 to 4 per cent at 511 bytes from one that
     holds none, whose scrub now reaches the tail kernel's frame
     (#1520).

     *Kernels that take key material in public lane types (#1752).*
     A kernel that takes the round keys, H's powers or Poly1305's
     powers of r as `Simd` values, or as arrays of plain words, holds
     no secret by type, so it makes no mark, and its frame was covered
     only where it lay within the slack under its caller's mark. Under
     clang as cc, the C backend's fast build gives them large frames
     (`gcm128` 14.7 KB, `ctr512` 10.3, `ghash512` 11.3 by
     `-fstack-usage`, against 3.0 and 4.0 for the first two under gcc
     16), and
     `TestAesGcmFrames` found on 2026-12-14, with clang 23.1 as cc
     where it had been measured with gcc, a piece of the round keys,
     four of the powers and four or five of the plaintext about 11 KB
     down after a seal or an open of 64 or 255 bytes, on every path
     with the AES instructions, in the fast build that `deox test` and
     `deox run` make; clang's release builds, the LLVM backend and
     gcc's builds left none. That was so before #1690 as well. CI
     runs `TestAesGcmFrames` with gcc and clang. Each such kernel
     now holds a byte of secret storage (`Held`) and marks its own
     depth: AES-GCM's `gcm128`, `ctr256`, `ctr512`, `ghash256` and
     `ghash512`; AES-GCM-SIV's CTR kernels (`ctrle128`, `ctrle256`,
     `ctrle512`, and arm64's `ctrle_ce`); Poly1305's `poly4`, `poly8`,
     `poly16` and `sum8`; and POLYVAL's `blocks256`, `blocks512` and
     `powers_wide`. `TestAesGcmFrames` now passes under clang 23 and
     gcc 16, on both backends, fast and release, on every path, its
     LLVM rows covering the call since #2395 (above).
     `TestCryptoFrames` adds scans through the other keyed packages
     (#1760), extended by #1823 to the operations listed in
     [Cryptographic frame probes](crypto-frames.md). These are scans
     through selected operations, not a separate probe of every
     compression function or arithmetic kernel.

     Their price, in instructions an operation (`deox build -O`,
     AES-128, `DEOX_WORKERS=1`, `perf stat` over 2,000 operations),
     against the build before them, on every path and both backends:
     AES-GCM from a caller that holds the cipher 4 to 6 instructions
     more, 0.40 to 0.72 per cent at 64 bytes and 0.31 or less from 255;
     from one that holds none, its scrub now reaching those frames,
     1.38 to 1.82 per cent at 64 bytes, 0.63 to 0.93 at 255 and 0.63
     or less from 511. ChaCha20-Poly1305's seal under 0.25 per cent but 0.65
     at 16 KiB on the C backend, Poly1305 under 0.6 and AES-GCM-SIV's
     seal 0.79 to 1.45 per cent from 511 bytes on the paths with the
     CPU's instructions, each called whole, its
     scrub now reaching those frames.

     What the marks cost, in cycles a call (`seal_to` and `open_to`,
     AES-128, `deox build -O`, from a caller that holds the cipher by
     `ref`), against the release build before them (#1554's parent),
     median of five runs on a quiet machine (1-minute load under 2,
     no other build or test; AMD Ryzen AI MAX+ 395, gcc 16.2):

     | | 64 | 511 | 1400 | 16 KiB |
     |---|---:|---:|---:|---:|
     | 512-bit kernels, C, seal / open | 0 / 0 | −18% / −16% | +16% / +8% | +6% / +2% |
     | 512-bit kernels, LLVM, seal / open | 0 / 0 | −13% / −13% | +11% / +1% | +3% / +2% |
     | 256-bit kernels, C, seal / open | 0 / 0 | +22% / +20% | +16% / +15% | +2% / +1% |
     | 256-bit kernels, LLVM, seal / open | 0 / 0 | +7% / +5% | +4% / +1% | +2% / +1% |

     The same build timed against #1554 itself and against the
     branch it landed on puts the whole difference in #1554. Where the
     caller holds the cipher itself, the 256-bit kernels under C cost
     +13 to +16% at 511 bytes and +5 to +11% at 1400: the scrub runs
     there too, where the kernel's dispatch, which holds no secret,
     calls it.

     The 512-bit kernels gain at 511 bytes: a message with no whole
     turn of 512 bytes no longer enters them, and `seal512` and
     `open512` read H's powers through the reference, at constant
     indices, rather than copying 1 KB of them. The 256-bit ones,
     which a CPU with VAES and no AVX-512 runs, now take the keys and
     the powers by reference too, and pay the scrub of their frames.
     Their difference is a cost per call, some 160 to 180 cycles under
     C, not per byte; under C it is past the 10 per cent these kernels
     are allowed. It is the scrub's: each call zeroes the kernel's whole
     frame, 2,944 bytes under C where it was 2,208 before #1554, the
     736 more being the round keys and the powers, which moved from the
     caller's arguments into the kernel.

     The frames are now smaller (#1520). The kernels read H's powers
     through the reference where they use them, read the round keys
     each group uses once a call, and append each 256-byte group as it
     is made rather than four at once: 1,856 bytes under C and 984
     under LLVM. In cycles a call, against the build before #1554, on
     a quiet machine on 2026-12-14:

     | | 511 | 1400 | 16 KiB |
     |---|---:|---:|---:|
     | 256-bit kernels, C, by-`ref` caller, seal / open | +16% / +11.5% | +12% / +7% | +0.5% / +2% |
     | 256-bit kernels, C, caller that holds the cipher, seal / open | +8% / +4% | +5% / −1% | 0 / +1% |
     | 256-bit kernels, LLVM, by-`ref` caller, seal / open | −4% / −5% | −6% / −5% | −6% / −6% |

     Under LLVM and at 16 KiB the cost is gone. Under C it is still
     past the 10 per cent at 511 bytes for a caller that holds the
     cipher by `ref`, as QUIC does: open's +11.5 per cent is a real
     difference; seal's figures lie within the noise of these cells,
     where two builds of the same code differ by up to 8 per cent. What
     is left is the scrub of a 1.9 KB frame and of the 1 KiB of slack
     under it, at each call.
   - *The price.* The scrub runs where a function that holds no
     secret calls one that does, so a program pays it per call at that
     boundary and nowhere inside. A loop that encrypts small messages
     pays it once if the function holding the loop holds the key or
     the cipher, as the 0.9 per cent above against 4.3 shows; AES-GCM's
     marked kernels pay the scrub of their own frames at each call
     either way, as AES-GCM below a call (#1520, above) measures. There is no attribute
     to turn the scrub off. A closure that holds a secret pays it at
     each call through its value (#1699): measured on 2026-12-14 in
     instructions an operation (`deox build -O`, the median of three),
     a call of one through a function value costs 291 before and 532
     after on the C backend, 885 and 1122 under LLVM, and a sort of 16
     values with such a comparator 6123 and 11479 on C, 4402 and 4462
     under LLVM; the cryptography, which calls none in its loops, moves
     by less than 0.3 per cent. Switching the mark with the task (#1723)
     costs 0.44 per cent of the instructions of `bench/tasks` on one
     worker. Called under a holder, a closure skips its own scrub
     (`DX_SCRUB_HELD`): measured on 2026-12-14 the same way, in a
     program of its own, a call through a function value from a holder
     costs 257 instructions before and 52 after on the C backend, 257
     and 55 under LLVM, and a sort of 16 values with such a comparator
     23735 and 5545 on C, 23211 and 5956 under LLVM; from code that
     holds none, the test adds 2 to 4 a call and up to 1.5 per cent a
     sort. Argon2id of 1 MiB, whose lanes lock their pieces through
     closures, moves by less than 0.003 per cent on one lane or four.

12. **A move leaves nothing behind (#1509).** A value that holds a
    secret in its own bytes and is moved, not copied, a resource with
    a `@secret` field such as a cipher, left its bytes where it was:
    a move is a copy whose source is no longer read, and nothing wiped
    it. Measured over seven kinds of move (into a function, into
    `drop`, into a struct, through an `Option`, through a channel, by
    a return, into and out of a `List`), each left one to five full
    copies in the holder's frame until the holder returned and the
    scrub ran (step 11), so for as long as a connection's loop that
    holds a cipher runs.

    *Done* (`moveWiped` in internal/cgen/body.go and llvm.go). Where a
    value of such a type (`types.StoresSecret`, not trivial) is moved
    out of a place the function keeps, a local, a parameter or a field
    of one, the backends copy it into a temporary and wipe the place
    at once (`dx_ct_wipe`; a volatile memset in IR), and wipe the
    temporary where the statement ends, once the value has gone where
    it was moved. A `match` on a moved value binds its payloads where
    they lie and copies nothing. In IR, a temporary a payload is moved
    out of (an `or` on a call's `Option`) and the slot a channel send
    copies from are wiped as well.

    What is promised, held by `TestSecretMoveLeavesNothing`, for a
    move inside an expression (both sides of an `or`, the arms of an
    `if` or a `match`, a closure's body, a `?` operand, nested) by
    `TestSecretMoveInExpressions`, and for a move into a `sync.Frozen`,
    a `sync.Mutex` (its `swap` too) or through a channel by
    `TestSecretBoxMoves`, on both backends. A `Frozen`'s `get` reads
    the value where it lies in the box, and the builtins that box a
    value wipe the parameter they moved it from (#1618):
    - Right after each move, none of the key's bytes is left where the
      value was, at `-O0` and `-O2`, and the value arrives whole.
    - Once the holder has returned, none is left anywhere: what a
      compiler copied on its own is the scrub's (step 11).
    - Under LLVM at `-O2`, once the last owner is dropped, none is left
      in the live frames of the stack: the temporaries are the IR's,
      and wiped.
    - On the C backend at `-O2`, the same holds of the moves tested: an owned
      parameter whose type holds a secret is passed by address
      (below, step 1), and the temporary a compound literal
      (`Some(c)`, a struct literal), a channel receive or a call's
      result is built in is wiped where the statement ends once its
      value has moved on (step 2, `ownedTemp` and `resultTemp` in
      body.go). `TestSecretMoveLeavesNothing` and `TestSecretBoxMoves`
      hold their eight moves and every box to it under C at `-O2`, on
      CI's gcc 13 and its clang leg, and here with gcc 16 and clang 23;
      `TestSecretFlows` holds a value received from a channel or picked
      by `select` to it on both backends at `-O0` and `-O2` since #1738
      (#1725), whose Option, slot and binding were left before, and a
      value with something to drop captured by a closure or a task
      since #1743, whose source slot the capture now wipes as a move
      does, an owned parameter's among them. A plain struct of secrets
      passed through an interface method, as its argument and as its
      result, is held to it on both backends since #1762, at `-O2`
      and, since the scan counts the live frames from its caller's
      (#1769, #1780), at `-O0` too; a cipher at `-O2`: the copy an
      argument
      is pinned in for the call (`pinNow`), the by-value wrapper's
      borrowed parameter and the method table's entry's own copy of
      it are wiped once the call has returned, and under LLVM the slot
      a call through a method table or a function value returns its
      result in is wiped where the statement ends, as a direct call's
      is (`resultVal`). On 2026-12-14 that left 118 of a 60-word key's
      words in the holder's live frames on the C backend and 59 under
      LLVM.
    - The single copies under one C compiler at `-O2`, 59 words each,
      found on 2026-12-14, are gone since #1725's fourth group: an
      `Option` passed by value under gcc 16, the temporary `Some(...)`
      was built in, now wiped where the statement ends when its payload
      is a secret aggregate over 32 bytes; and a closure's argument and
      a generic at a secret type under clang 23, the caller's copy of a
      by-value parameter, now wiped where the closure or the function
      with that owned parameter ends. A borrowed parameter taken by
      value, where a function takes no parameter by address (the LLVM
      backend's C, a kernel's CPU clones), is not: a wipe per call cost
      ML-KEM's and ML-DSA's lane kernels 1.2 to 1.9 per cent under
      LLVM. A field element is returned and passed as before. A cipher
      through an interface method under clang went with #1762.
    - A builtin whose body the generator writes from a template
      (`List.push`, `Map.insert`, `sync.frozen`, `sync.mutex`, a
      `Mutex`'s `swap`, `drop`) takes such an owned value by address
      as well since step 3 (`byPtr`, `builtinBody` in conv.go): it
      reads it from the caller's temporary, which the caller wipes
      once the call has returned, so no argument's area is left for a
      C compiler to keep. The builtin no longer wipes its parameter
      itself; `TestSecretOwnABI` holds each to agreeing with its
      callers on both backends, under AddressSanitizer and UBSan when
      the run is. Measured on 2026-12-14 in instructions an operation
      (`deox build -O`, the median of three): `List.push` of such a
      value 14.5 per cent cheaper on the C backend, `sync.frozen` 17.6,
      a `Mutex`'s `swap` 16.5, one wipe fewer each; X25519, X448,
      Ed25519, ML-KEM-768, ML-DSA-65, ChaCha20-Poly1305 and AES-GCM's
      seal within 0.03 per cent of before, AES-GCM's key setup 0.3 per
      cent more; the LLVM backend, whose bridged C keeps the by-value
      form, unchanged. An aggregate that holds a secret and has nothing
      to drop, an array of secrets or a struct of `@secret` words, goes
      by address as well (#1698, `builtinOwnByPtr`): passed by value to
      `List.push` it left 59 of its 59 countable words in the caller's
      live frames at `-O2` under gcc 13.3 and 16.2 and clang 18.1 and
      23.1, and 57 at `-O0` under both clangs, which `TestSecretByValue`
      now holds to none.
      Its price, measured the same way on 2026-12-14: a push of a
      480-byte one 30 instructions more on the C backend, the wipe of
      the caller's temporary, and the cryptography within 0.12 per
      cent, ML-DSA-65's key setup, which pushes its secret
      polynomials, 0.05 per cent more.
    - Outside the temporaries, a secret-holding value returned by
      value goes through return slots: on both backends there are none left for a direct call,
      the result being written into a slot the caller owns and wipes
      (below), and for a call through a function value, a method table
      or a closure the by-value wrapper's, which the caller takes
      into a temporary of the statement's, wiped where it ends
      (#1624). Under the
      C backend a tuple `let` of a call's result, `let (x, y) =
      pair(b)`, copies the tuple into a temporary and then its parts
      into the bindings. Found on 2026-12-14 to leave, of the 240
      words two such values hold, 236 at `-O0` under gcc 16.2 and
      clang 23.1 and, at `-O2`, 234 under gcc and 118 under clang,
      both are now wiped where the scope ends, as a `let`'s variable
      is, and `TestSecretResultSlot` finds none at either level under
      either compiler. That costs X448's agreement 0.90 per cent
      more instructions on the C backend (`deox build -O`), the
      curve's ladder doing such a `let` at each step, and X25519 and
      Ed25519 0.02 per cent at most.
      At `-O0` every C compiler keeps copies of its own. All of these
      are the scrub's, when the holder returns.
    - The heap holds none: a channel's slot is wiped on receive, a
      `List`'s buffer at its drop (step 4).

    *The price.* A move of such a value costs a copy and two wipes of
    its size where it cost a copy, and where LLVM had made the move
    without a copy, passing the value where it lay, the copy comes
    back: a 480-byte value moved into a function and back costs 44
    more cycles on the C backend and 120 more under LLVM (#1515). No
    form keeps that elision safely when this code is generated: whether
    LLVM forwards the source is decided later, and a wipe the optimiser
    may drop where it forwards is one it may drop where it does not.

    *Passed by address (#1509, step 1).* On the C backend, an owned
    parameter whose type holds a secret in a value that is not trivial
    is now passed by its address, as a large borrowed one is: the
    caller moves the value into a temporary of its own, passes that
    temporary's address and wipes it once the call has returned; the
    callee reads and drops the value where it lies. One predicate
    decides it (`byPtr` in internal/cgen/conv.go) for every call the
    generator emits: a direct call, a receiver, the drop helper's call
    of a drop method, and the by-value wrapper that method tables,
    function values and closures call, which wipes its own parameters
    after the call. A generic function is decided per instance, at the
    type it is instantiated at. `TestSecretOwnABI` holds every kind of
    call to agreeing with its callee, on both backends and under
    AddressSanitizer.

    *Its price* is negative on the C backend: the by-value argument's
    copy is gone. Measured on 2026-12-14 (C backend, `deox build
    -release`, gcc 16.2, AMD Ryzen AI MAX+ 395, one CPU, median of 5
    runs), cycles an operation before and after: a 480-byte value moved
    into a function and back, 177 then 163 (-8.2 per cent);
    chacha20poly1305's seal of 64, 1400 and 16384 bytes, 1844 then 1824,
    5476 then 5405 and 16088 then 16029; its open, 2098 then 2044, 6264
    then 6210 and 26142 then 26012 (-0.4 to -2.6 per cent). AES-GCM, which
    moves no such value, is unchanged (317, 319). The LLVM backend's
    code is unchanged. The figures and their spread are on #1509.

    *Step 2's price*, the wipes of the temporaries a literal or a
    call's result is built in, measured on 2026-12-14 against the
    build before it (`deox build -release`, instructions an
    operation): on the C backend chacha20poly1305's seal and open 1.6
    to 1.7 per cent more at 64 bytes and 0.5 to 0.6 at 511 and 1400,
    HMAC-SHA256 1.3, HKDF-SHA256 1.6, HPKE's open 0.2; PBKDF2, ML-KEM,
    AES and AES-GCM the same. Under LLVM, whose temporaries were wiped
    already, only what the C helpers it links do: HMAC 0.8 and HKDF
    1.1 per cent more.

    *Returned through the caller's slot (#1624).* On the C backend, a
    function whose result holds a secret and is an aggregate (an
    array, a struct, a tuple, an enum with such a payload, an `Option`
    or a `Result` of one; not a `Secret[T]` of a number or its lanes,
    which come back in registers) writes its result into a slot of its
    caller's, whose address it takes first (`r_out`), and returns
    nothing. Returned by value, the C compiler built it in a return
    temporary of the callee and copied it into a slot of the caller's
    that nothing wiped, which stayed in the holder's live frame until
    it returned. Now the caller owns the one slot: for `let v = f(..)`
    it is `v`, wiped where `v`'s scope ends; for `return f(..)` it is
    the caller's own `r_out`, passed on; the scrubbing entry passes it
    through. For anything else (an assignment, an argument, an index,
    a receiver, an operand) it is a temporary of the statement's,
    wiped where the statement ends, after whatever its value went to
    has taken it. An assignment whose place is also an argument,
    `v = fe_mul(v, w)`, goes through that temporary too, so the slot
    never points at what the callee reads. One predicate decides it
    (`resultByPtr` in internal/cgen/conv.go), and the by-value wrapper
    that method tables, function values and closures call returns the
    result by value from a slot of its own: what reaches a function
    without seeing the call is past the C boundary. The caller of such
    a wrapper, of a builtin or of a C function takes the result into a
    named temporary of the statement's (`T rv = call;`), wiped where
    the statement ends; the C compiler builds the result in it, the
    temporary being the call's return slot, and keeps no copy of its
    own. That last is the C compiler's choice, not the language's: it
    is held by `TestSecretResultSlot` under the compilers it runs
    with (gcc 16 and clang 23 here, CI's gcc and clang), not by
    construction, and a compiler that kept a copy would leave it to
    the scrub. The C boundary, `@export` and `extern "c"`, and the
    LLVM backend are as before. The slot is the backend's, not the
    language's: effects,
    declared or inferred, and the signature `deox doc` prints are
    unchanged (`TestSecretResultEffects`, `TestSecretResultSignature`).
    `TestSecretResultSlot` takes such a result each of those ways, on
    both backends at `-O0` and `-O2`: it arrives whole, nothing is left
    once the holder returns, and under C at `-O2` nothing is left in
    the live frames once its holder is gone, where main left 59 of the
    60 words for a `let`, an assignment, an assignment whose place is
    an argument, a call returned by its caller and an `or`; so it is
    for a result taken through a function value, a closure, a
    `Mutex`'s `get` and an interface method. At `-O0` it may log a word in a stage that is
    no result's: the last a stage's check read, in the index
    stage's declassified local under C and, under LLVM, in a dead
    frame's slot that the scan's frames cover and do not write.
    `TestSecretResultABI`
    holds every kind of call to agreeing with its callee, under
    AddressSanitizer and UBSan when the run is.

    The LLVM backend returns every aggregate through an out pointer of
    its own, `%ret.out`, which the caller passes; the slot it pointed
    at, a fresh one for each call, was not wiped for a value with
    nothing to drop, a struct with a `@secret` field or an array of
    secrets, and stayed in the holder's live frames until the scrub
    (59 of the 60 words after an assignment, a nested argument, a
    receiver or an `or`, 119 after the assignment whose place is an
    argument, done twice). Now the slot is wiped where the statement
    ends (`resultVal` in llvm2.go), by a volatile memset
    (`slotWipe`): a `let` adopts it as its variable, which is wiped
    where its scope ends; `return f(..)` passes its own `%ret.out` on
    (`resultSlot`); and where what the statement binds reads the slot
    in place, an `if let`'s payload or a tuple `let`'s parts, the slot
    is the scope's and wiped where it ends (`keepResult`), since a
    wipe at the statement's end gave the parts zeros. `%ret.out` is
    `noalias` by the rule above. `TestSecretResultSlot` holds both
    backends at `-O2` to clean live frames, an `if let` and a `?`
    among its shapes, and a tuple `let`.

    *Its price*, measured on 2026-12-14 against the build before it
    (`deox build -O`, instructions an operation, `perf stat` over 40
    operations): X25519 the same, Ed25519's sign 1.78 per cent more and
    its verify 0.82 per cent less, X448 1.04 per cent less, ML-KEM-768's
    decapsulation 0.11 per cent less, ML-DSA-65's deterministic sign
    0.45 and its verify 0.38 per cent less. Where
    the price is paid is the temporaries of the field operations
    `curve25519` nests, `fe_mul(fe_add(a, b), c)`, which are inlined:
    the wipe needs the value in memory, where it lived in registers.
    Two alternatives were measured. Leaving the temporaries of
    `@inline` callees to the scrub, wiped when the enclosing marked
    body returns rather than at the statement's end, costs Ed25519's
    sign 0.27 per cent and makes its verify 3.20 per cent cheaper.
    Wiping them where the enclosing scope ends, as a `let`'s variable
    is (the nested calls rewritten as lets), costs as much as the
    statement's end (sign 1.71 per cent): what costs is the value
    living in memory, not when the wipe runs. The rule kept is the
    one with no exception: every temporary is wiped at its
    statement's end (`slotTempWiped` in body.go is where the first
    alternative would go). The figures are on #1624.

    *Its price under LLVM*, measured the same way against the build
    before it: X25519 the same, Ed25519's sign 3.61 per cent more and
    its verify 1.55, X448 1.03, ML-KEM-768's decapsulation 0.09; ML-DSA-65
    the same. Here too the price is the slot living in memory where,
    the callee inlined, LLVM kept it in registers. The wipe is a
    volatile memset, which LLVM keeps whole; with the barrier the other
    wipes use (`moveWipe`: the memset, then an empty assembly statement
    that takes the pointer and clobbers memory), the same rule cost
    Ed25519's sign 4.91 per cent, its verify 4.75 and X448 9.97, since
    every value in memory was stored and reloaded around each wipe.
    Leaving the slots of `@inline` callees to the scrub costs, with the
    volatile memset, sign 2.16 per cent and verify 0.20 per cent less,
    and does nothing for X448, whose field operations LLVM inlines
    without the attribute. The same rule as C is kept, on both
    backends.

    *The price of the indirect calls' temporaries*, measured the same
    way on 2026-12-14 against the build before it: on the C backend
    X25519, Ed25519, X448, ML-KEM-768 and ML-DSA-65 within 0.01 per
    cent; under LLVM X25519, Ed25519 and X448 the same, ML-KEM-768's
    decapsulation 0.14 per cent more and ML-DSA-65's sign 0.23 and
    its verify 0.18.

    The C boundary keeps the C ABI. An `@export` function's C symbol and
    an `extern "c"` function take their parameters by value, and what
    holds a secret crosses so as any trivial value does: a `Secret` of a
    number, an array of secrets and a `@c` struct with a `@secret`
    field, each way, a parameter and a result; a resource cannot cross.
    A builtin and the LLVM backend's C bridges take theirs by value as
    well, and the LLVM backend's own functions are as before (step 12's
    price).

    Since #1793's rule (2026-12-20), a `Secret` of a number no longer
    crosses: C's side is public and the program writes `declassify` at
    the crossing; what follows is the rule for the aggregates, slices
    and pointers that still cross while #1793's open question is
    decided, which an `unsafe` foreign call or an `@export` declaration
    admits.
    `Secret[T]` retains the C representation of `T`. A borrowed
    `[]Secret[T]` or `*Secret[T]` preserves its element type on the deox
    side, but does not transfer ownership or make C wipe the payload.
    C must keep its own copies and timing safe. A secret cannot be
    passed to a public scalar parameter without `declassify`, nor may
    its pointer be erased with `ffi.as_void`. Exported globals retain
    their storage lifetime: exporting one does not give it per-call
    cleanup. These checker rules are separate from the C archive
    header generator, which refuses slices, tuples and plain structs
    it cannot spell (SPEC §9).

    `TestSecretForeignSignatures` holds that policy, and
    `TestSecretForeignBoundary` also exercises fixed secret arrays and
    borrowed slices in both directions. Each C fixture wipes the
    storage it owns; the borrowed buffer is wiped by its owner. Scalar
    initialization runs in a separate frame, as in the struct probes:
    scalar temporaries are scrubbed with their frame, not individually
    at lexical scope exit. The probes check recognized words, not all
    possible copies, registers or foreign allocations.

    *Corrected on 2026-12-14 (#1793).* This said that only a `@c`
    struct could hold a secret there and that only the scrub reached
    what a secret passed by value left. Measured that day with a 60-word
    `@c` struct of secrets, the generated code's own copies were left
    on the deox side of the call: an extern call's carrier, the struct
    in which its arguments travel to the system stack, held 59 to 118
    of the key's words in the live frames at `-O2` under C, and 1 to
    106 in the dead stack once the holder had returned, where the
    scrub did not reach; and an `@export`'s wrapper, on its C caller's
    stack, with the entry its body is reached through, left 59 to 177
    for good, under gcc 16 and clang 23 on both backends. Each is now
    wiped once the call has returned: an extern helper's carrier and
    its by-value parameters, an `@export`'s or a C callback's wrapper's,
    and a scrubbing entry's parameter that a large aggregate of secrets
    arrives in by value. `TestSecretForeignBoundary` holds each way to
    leaving none in the live frames at the stage's end and none
    anywhere once it has returned (the dead stack at `-O2`, where C at
    `-O0` leaves one word of its own). A call that carries no secret
    is unchanged; one that does pays the wipes: an extern call with a
    480-byte struct of secrets 227 to 287 instructions under C, 242 to
    304 under LLVM, and an `@export` called with one 453 to 534 and 470
    to 575 (`DEOX_WORKERS=1`, `-O2`). What the C side copies, its
    callee's parameter and its caller's argument area, is the C
    compiler's and the C code's; and a `Secret` of a number is left to
    the scrub, as everywhere.

    *A secret returned to C (#1811).* Measured on 2026-12-15, a secret
    returned by value through an `@export` or a C callback left three
    copies of the same 60-word key (177 of the 59 words, counted
    thrice), in the dead stack the call ran on under both backends at
    `-O0` and under C at `-O2`, and under LLVM at `-O2` two there and
    one on another of the program's stacks: nothing scrubbed them, since the
    outermost deox frame there, the thunk C called in through, held no
    secret. That thunk is now a scrubbing entry where the result holds
    a secret, around a function of its own that marks the stack and
    makes the call, so the body's frames and its result's copies are
    under the scrub; a callback whose result holds none is as before.
    What is left is the C ABI's: the wrapper holds the value it returns
    in its frame until it returns, under its C caller's, and that last
    copy, with what C copies itself, is the C caller's to wipe. Located
    by address: all 59 words lie 520 to 1000 bytes under the C caller's
    stack pointer, inside the wrapper's 1008-byte frame, under both
    backends at `-O0` and `-O2`.
    `TestSecretForeignBoundary`'s `export_ret` and `callback_ret` hold
    the deox side to leaving none, at every level, with a C caller that
    zeroes the KiB under its frame.

    The other way, a secret an `extern "c"` returns to deox left 59 to
    221 words (#1811): the call helper's result, inlined into the
    caller's frame, and live there at `-O2` under C; and the C
    compiler's temporary for the result in the thunk the call runs on,
    on the system stack. The helper now has a form that writes the
    result where the caller says, `NAME_call_to`, which the statement's
    wiped temporary and the LLVM backend's bridge call; and the thunk
    is a scrubbing entry as above. `extern_ret` holds it to leaving
    none. What the C function builds of the value in its own frame is
    C's; the scrub's slack zeroes it in the test, as it may, and
    nothing promises that. A variadic `extern "c"`, whose call is built
    per call site (`genVariadicCall`), reads a secret result out into
    the statement's wiped temporary the same way, through a thunk that
    scrubs (`TestSecretForeignVariadicResult`, the C backend); the LLVM
    backend's variadic call takes a number for its result and refuses a
    struct, as it did. A thunk that scrubs on the system stack puts the
    running task's mark back as it found it, so that a holder's own
    scrub still reads its depth (`TestScrubMarkKeptByForeignCall`, on
    four workers).

    In std such moves are a cipher's construction, once per key;
    poly1305's `Mac`, which chacha20poly1305 moved several times a
    message, is taken by `mut` instead.

## Open questions

- **Division by a public constant.** `s % 16` on a secret is a mask
  and `s / 16` a shift; both compilers lower division by other
  constants to multiplications at `-O2`, and not at `-O0`. Allowing
  division by a constant power of two only is the safe first answer.
- **Secret lengths.** A length is public everywhere here, as `subtle`
  takes it to be. Padding oracles and compression leaks are about
  lengths; they are out of scope.
- **Code generic over secrecy.** A function written once for secret
  and public integers, compiled branch-free for the first and freely
  for the second, would spare `curve25519`'s verification its
  declassify. It needs a bound that says "public or secret", and is
  not needed for the first package.
- **Effects.** A function over secrets is a natural `@nopanic` and
  `@noalloc` function (docs/effects.md); whether `Secret` should imply
  anything about effects, or only sit well beside them, is open.

The additional package probes for #1823, their measured operations and
the limits of a clean result are listed in [Cryptographic frame probes](crypto-frames.md).
