# Spec audit against C, Rust and Go

Date: 2026-11-28. SPEC.md and SYNTAX.md were read against ISO C
(C11/C17, C23 where it matters), The Rust Reference and The Go
Programming Language Specification, topic by topic. Each place where a
second implementer could not have built a compatible compiler from
the documents alone was checked against the compiler: in the source,
and by compiling a small program. What came out of it is in SPEC §11
("Semantics reference"), in SYNTAX §2, §4, §8 and §14, and in this
page, which keeps what the spec should not: the bugs found on the way
and the decisions taken that want a second look.

Covered well already, and left alone: ownership, moves and borrows
(§2), evaluation order and the drops of temporaries (§2.9), named
types (§3.3), defaults and variadics (§3.4), enum ordinals (§3.2),
the overflow, division and conversion traps (§4.3, §4.4), libm
accuracy and FMA contraction, `select` fairness, the scheduler and
stacks, modules and dependencies, build conditions, attributes,
`with`, labels, guards, `match own` and `match mut`.

## What was missing

| Topic | C | Rust | Go | Now in |
|---|---|---|---|---|
| Every type, its size, default value and markers | §6.2.5, §6.7.9 | Types, Type layout | Types, The zero value, Size and alignment | SPEC §11.1, §11.2 |
| Default values, `T()` and `[N]T{}` | §6.7.9 p10 | — | The zero value | SPEC §11.2 |
| Declarations without a value, definite assignment | §6.7.9 | — | Variable declarations | SPEC §11.3 |
| Scope levels, same-scope redeclaration, imports per package | §6.2.1 | Names, Scopes | Declarations and scope | SPEC §11.4 |
| Type identity, the closed list of implicit coercions | §6.2.7, §6.5.16.1 | Type coercions | Type identity, Assignability | SPEC §11.5 |
| Which types compare, order and hash | §6.5.8, §6.5.9 | Comparison traits | Comparison operators | SPEC §11.6 |
| Recursive types | §6.7.2.1 p3 | Recursive types | — | SPEC §11.7 |
| Method call, receiver adjustment, interface matching | — | Method call expressions | Method sets | SPEC §11.8 |
| Visibility of methods behind an interface | — | Visibility and privacy | Exported identifiers | SPEC §11.8 |
| Signatures of `equals`, `compare`, `hash` | — | Operator traits | — | SPEC §11.9 |
| Integer `/`, `%`, shifts, unary minus on unsigned | §6.5.5, §6.5.7 | Arithmetic operators | Arithmetic operators | SPEC §11.10 |
| Float semantics: NaN, signed zero, no `%` | Annex F | — | Floating-point operators | SPEC §11.10 |
| Conversion table: rounding and bounds | §6.3.1.4, §6.3.1.5 | Type cast expressions | Conversions | SPEC §11.11 |
| Constant expressions: what is one, rune constants | §6.6 | Constant evaluation | Constant expressions | SPEC §11.12 |
| Ranges and what `for` accepts, `..=` at `T.max` | §6.8.5 | Range expressions, Iterator loops | For statements | SPEC §11.13 |
| Drop order of locals, fields, elements; `defer` timing | §6.2.4 | Destructors | Defer statements | SPEC §11.14 |
| Program start, exit statuses, other tasks at exit | §5.1.2.2 | `main` | Program execution | SPEC §11.15 |
| The list of runtime panics | Annex J | Panic | Run-time panics | SPEC §11.16 |
| Initialisation order inside a package | §6.2.4 p3 | Statics | Package initialization | SPEC §11.17 |
| Memory model between tasks | §5.1.2.4 | — | The Go memory model | SPEC §11.18 |
| Unsafe operations and undefined behaviour | §6.5.6, Annex J | Behaviour considered undefined | Package unsafe | SPEC §11.19 |
| FFI-safe types, layout of the rest | §6.7.2.1 | Type layout, `repr(C)` | Size and alignment | SPEC §11.20 |
| Implementation limits | §5.2.4.1 | — | Implementation restrictions | SPEC §11.21 |
| Statements absent by design (`goto`, fallthrough, type switch, `loop` as a value) | §6.8.6 | Loop expressions | Goto, Switch | SPEC §11.22 |
| Source encoding, BOM, identifiers, comments, newline rule | §5.1.1.2, §6.4.2 | Lexical structure | Source code representation, Semicolons | SYNTAX §2 |
| Literal grammar and the escape table | §6.4.4 | Literals | Integer, rune, string literals | SYNTAX §2 |
| Precedence of `<-`, `ref`, `shared`, `?` against unary | §6.5 | Expression precedence | Operator precedence | SYNTAX §14 |
| Pattern grammar and its rules | — | Patterns | — | SYNTAX §8 |
| `never`, `bytes` in the type list | — | Never type | — | SYNTAX §4 |
| Default formatting of `{x}` | §7.21.6.1 | `Display` | `fmt` | SYNTAX §19 |

Contradictions between the documents and the compiler, now fixed in
the text:

- SPEC §4 said its type names were placeholders; SYNTAX has settled them.
- SPEC §2.5 and §7.1 wrote `Option<T>` and `Result<T, E>`.
- SPEC §5.1 promised a free `bytes(s)` conversion; the conversion is
  `strings.to_bytes(s)` and `strings.from_bytes(b)`.
- SPEC §7.1 to §7.5 promised a cause method, declared conversions
  between error types and a downcast through the chain. `Error` has
  `message()` alone and `?` lifts or boxes; the rest is marked not
  built. (Built since: `x as? T` in #1360, and `e.cause()` and
  `errors.find[T]` in #1375, on 2026-12-08.)
- SPEC §7.7 called `defer` Go's: Go evaluates the operands at the
  `defer`, deox at the exit.
- SPEC §8 sent shared state to `sync/atomic`; the package is `sync`,
  with `sync.atomic(v)`.
- SPEC §2.6 and §4.3 said every overflow traps; a left shift drops the
  bits it shifts out, in C, Rust and Go as here, and now says so.

## Bugs found on the way

Each one is a program that compiles and should not, or that does
not do what the spec says. The first six break memory safety in safe
code.

1. **Reading a global before it is initialised.** A forward reference
   written in the initialiser is refused, but one through a function
   is not: `let a: string = get_b()`, where `get_b` reads a `let b`
   declared below, reads a zeroed string and segfaults; on a `ref`
   it is a segfault too, on a `List` an empty list. (SPEC §11.17)
2. **Zeroed composites are not valid values.** `T()` and `[N]T{}` emit
   `{ 0 }`. For `struct P { s: string }`, `(int, string)()` and
   `[2]string{}` the elements segfault on use. A zeroed `Option` is
   `Some(0)`, because `Some` is variant 0: `[2]Option[int]{}[0] == None`
   is false. (SPEC §11.2) Fixed by #1136: both backends write a
   string and an `Option` with a tag member by member, at any depth.
3. **Use after free through `defer`.** The deferred statement is
   checked where it is written and nothing stops a later move:
   `let s = ...; defer println(s); take(s)` compiles, and the defer reads
   the string `take` dropped. (SPEC §11.14)
4. **Frames larger than the stack margin.** The prologue tests the
   frame address against the limit plus `DX_STACK_MARGIN` (64 KiB) and
   probes nothing, so a 9 MB local array in `main`, or 1 MB in a task,
   is a segfault, not the stack-overflow panic §6.1 promises. Fixed by
   #2396 (#2358): a function whose frame is over half the margin is
   split, its wrapper checking the whole frame before it exists
   (`TestStackWrap`'s 9 MiB main case and its 256 to 512 KiB task cases).
5. **Recursive types by value.** `struct N { v: int, next: Option[N] }`
   passes the checker and fails in the C compiler; `isTrivial` calls
   such a type trivially copyable. (SPEC §11.7)
6. **Package-level `mut` is a C data race.** It is a plain C global,
   so a spin loop `while !flag {}` on one set by another task is
   hoisted and never ends. §8 says such a race is "wrong and never
   unsafe"; for C it is undefined behaviour. (SPEC §11.18)
7. **`..=` up to `T.max` never ends.** `for i in 250..=hi` with
   `hi: u8 = 255` loops forever; with a signed maximum it is C signed
   overflow. (SPEC §11.13)
8. **A range in a variable crashes code generation.** `let r = 0..3;
   for i in r {}` passes the checker and panics in `cgen/body.go`
   (interface conversion). (SPEC §11.13)
9. **Constants not folded outside numeric contexts.** In a `bool`
   context nothing folds: `let b = 1 << 70 > 0` panics "shift count
   out of range" at run time and `10 / 0 == 1` "division by zero",
   where §4.2 makes both compile-time matters. (SPEC §11.12)
10. **Bad literals reach the C compiler.** `0x` and `089` pass the
    checker; `0755` is octal 493, a C rule deox never documented.
    (SYNTAX §2)
11. **Runes out of range.** `'\u{D800}'` and `'\u{110000}'` silently
    become U+FFFD, and `n as rune` and `let r: rune = 0x110000` accept
    any number, although a rune holds a Unicode scalar value. (SPEC
    §11.11, SYNTAX §2)
12. **An unexported method satisfies a foreign interface.** A private
    `secret()` of `lib.Pt` is called through an interface declared in
    another package. (SPEC §11.8)
13. **`compare` and `equals` are only checked to exist.** `fn (a: P)
    compare(b: P) -> string` passes the checker and fails in the C
    compiler. (SPEC §11.9)
14. **Float to integer bounds are asymmetric.** `255.9 as u8` is 255 but
    `-0.9 as u8` traps, `-128.9 as i8` traps: the check is made before the
    truncation it is about. (SPEC §11.11)
15. ~~**A deadlocked `main` hangs.**~~ Fixed: the native runtime
    reports it as wasm and the simulator do, when nothing outside the
    tasks could wake one (SPEC §11.16).
16. **Closing a closed channel is silent.** Go panics; deox should
    too, since only the sending side closes. (SPEC §11.16)
17. **Polymorphic recursion hangs the compiler.** `fn f[T](x: own T, n:
    int) { f((x, 1), n - 1) }` instantiates without end. (SPEC §11.21)
18. **The error for reading an unassigned `mut`** is "x was moved at
    line N", which sends the reader looking for a move. (SPEC §11.3)
19. **`main -> Result[(), E]` with a concrete `E`** is accepted although
    the checker's message says only `Result[(), Error]` is, and prints
    `error` with nothing after it even when `E` has `message()`.
    (SPEC §11.15)
20. **`@c` structs and `extern "c"` signatures accept any type**:
    `string`, `Option[int]`, `List[int]`. (SPEC §11.20)
21. **A closure bound by `let` writes to its own copy.** `let f = fn()
    { n += 1 }; f(); f()` leaves `n` at 0 with no word from the
    compiler. (SPEC §11.5)
22. **`-fno-strict-aliasing` is not passed**, while `ffi.as_ptr` casts
    between pointer types. (SPEC §11.19)
23. **`?` lifts into the first matching variant** when two variants
    carry the callee's error type, where it should say it cannot
    choose. (SPEC §7.2)
24. **`Set[[2]int]()` does not parse** ("expected '{', found ]"): a
    type argument that starts with `[` is not taken as a type in an
    expression; `let mut s: Set[[2]int] = Set()` is the way round it.
25. **An empty range pattern, `5..3`, is accepted** and never matches;
    `'\xff'` as a rune is U+FFFD rather than an error. (SYNTAX §2, §8)
26. **Default values under the LLVM backend.** `string()` crashes when
    it is dropped, and `Option[int]()` is not `None` (`== None` is
    false), where the C backend gets both right. Found by
    `TestBackendsAgreeOnExamples` on the first draft of tutorial
    chapter 3. (SPEC §11.2)

## Decisions taken in the text, for review

Where the compiler's behaviour was sound it was written down as the
rule. Where it was not, or where two behaviours were defensible, the
spec now states one, marked "Implementation status: not yet" when the
compiler disagrees. These are the ones to look at:

- **Initialisation inside a package** (§11.17): files in name order,
  then declaration order, as built; a read of a global not yet
  initialised, through any chain of calls, is a compile error. The
  alternative is Go's dependency order, which makes a file's name
  irrelevant at the price of an order no one wrote.
- **`defer` reads at exit** (§11.14): kept, since a deferred statement
  is code that runs at the exit and borrows what it names; a variable
  a pending defer names cannot be moved, which closes bug 3.
- **Left shifts drop bits** (§11.10), as in C, Rust and Go; the count
  traps when negative or at least the width.
- **`f64` to `f32` rounds**, overflowing to an infinity (§11.11):
  floats never trap. The integer bound check of float conversions is
  on the truncated value, so `-0.9 as u8` is 0.
- **A range is not a value** (§11.13): it is written in a `for`, a
  slice expression and a pattern, and `let r = 0..3` is refused. The
  alternative is a `Range[T]` type with methods, which nothing in the
  library needs yet.
- **Package-level `mut`** (§11.18) is read and written with relaxed
  atomic operations, word by word, which keeps "wrong but never
  unsafe" true. The alternative is to drop the claim.
- **Default float formatting** (SYNTAX §19) is the shortest text that
  reads back as the same value, as Go and Rust print. Today it is `%g`,
  six significant digits: `{1.0/3.0}` is `0.333333`.
- **Closing a closed channel panics** (§11.16), as in Go.
