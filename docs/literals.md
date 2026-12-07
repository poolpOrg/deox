# Literals for user types: a design sketch

Status: built. Steps 1 to 6 of "How it would be built" are done;
the *Done* paragraphs say what was built and how it is tested. It is
written to find out whether a literal can become a value of a library's
type, a decimal, a big integer, a rational, exactly and with its
errors found when the program is built, and what that asks of the
checker's constants first.

Issue: [#10](https://github.com/poolpOrg/deox/issues/10).

## Why

A program that keeps money in `decimal.Decimal` writes its prices as
text and handles an error that cannot happen:

```
let price = decimal.parse("19.99")?
let fee = decimal.from_parts(250, 2)?            // 2.50
let p = bigint.parse("57896044618658097711785492504343953926634992332820282019728792003956564819949")?
```

A mistake in that text, a fortieth digit or a stray comma, is found
when the line runs. A program that writes `decimal.from_f64(19.99)?`
instead goes through a double: `from_f64` gives back the shortest text
that reads as that double, which is 19.99 here and is not for a
literal of more than sixteen digits, and its documentation says that a
float is a lossy input. The literal `19.99` itself is refused:
`cannot use untyped float constant as decimal.Decimal in let`, now
with a hint to give the type a `from_literal` (step 2).

The people this serves:

- **Fintech**: prices, rates and limits written as numbers, in
  `decimal.Decimal`, with no float between the digits and the value.
- **Mathematicians**: `1/3` as a rational and `2**200` as an integer.
- **Cryptography**: field primes and curve orders as `bigint.Int`
  constants, such as `2**255 - 19`, checked by the compiler.

Other languages do one of three things:

- **Nothing**: Rust and Go call a parser at run time, and Rust's
  `rust_decimal` adds a procedural macro, `dec!(19.99)`, to move the
  parse to build time.
- **A protocol run at start-up**: Swift's `ExpressibleByFloatLiteral`
  hands the initialiser a `Double`, so a Foundation `Decimal` written
  as a float literal can be off in its last digits. Haskell's
  `fromRational` is handed the exact rational, but at run time, and a
  value that does not fit is a run-time error or nothing at all.
- **A suffix**: C++'s user-defined literals (`19.99_d`) can be
  `consteval`, and are the closest to this sketch, but a suffix is a
  second type annotation on every literal (below).

deox is placed to do better because its literals are already
untyped (SPEC §4.2): the context decides what a literal is, and the
context is a type the checker knows. What is missing is a way for a
library's type to be that context.

## What the checker did before step 1

This section is the checker as the sketch found it; step 1 changed it,
as its *Done* paragraph says, and the four lines below now give 4,
the error that 300 does not fit in `u8`, the same `u128` and the same
`float`.

An untyped constant is a kind, not a value. `types.Basic` has the
kinds `UntypedInt`, `UntypedFloat`, `UntypedRune` and `UntypedNil`
(internal/types/types.go), and `Representable` asks only whether a
kind can become a type. The value is looked at in one place:
`checkLiteralFits` (internal/checker/expr.go) reads one integer
literal, under parentheses and a minus sign, into a `big.Int` and
compares it with the range of the integer type it lands in. That is
where `let p: Port = 70000` is refused.

An expression of constants is not evaluated by the checker. It is
typed by its context and compiled as arithmetic of that type, which
traps as any arithmetic does:

```
let a: u8 = 200 + 100              // checks; panics at run time: integer overflow in +
let b: int = (1 << 70) >> 68       // checks; panics at run time: shift count out of range
let c: u128 = 1 << 70              // 1180591620717411303424, since u128 holds it
let d: float = 1 / 3                 // 0.333333: the operands became float
```

So `1 << 70` is a valid constant only where its type is wide enough.
The C backend folds package-level initialisers into static data
(`constExpr` in internal/cgen/static.go), in the target type and up to
64 bits, and leaves anything that might trap to the initialiser path.
A float literal is spelled in the C as written, and the C compiler
rounds it. The first step below makes §4.2's promise hold everywhere.

## The idea

1. **Every untyped constant has an exact value.** An integer constant
   is an integer of any size, a float constant a rational. Constant
   expressions are evaluated by the checker, exactly, and only the
   final value must fit the type it lands in.
2. **A type takes literals through one function on the type,**
   `fn T.from_literal(lit: K) -> Result[T, E]`, whose parameter type
   `K` says which constants it takes. The shapes are fixed, as an
   operator's are (§3.1).
3. **The conversion runs when the program is built,** by the
   evaluator of pure calls (docs/consteval.md). A literal it refuses is
   a compile error with the library's reason in it.
4. **The value is data.** What the evaluation produced is emitted as
   static data where its representation allows, and built from static
   data where it owns a buffer. No literal runs the library's code at
   run time.

## Exact constants

A constant expression is one whose leaves are literals: `200 + 100`,
`(1 << 70) >> 68`, `19.99 * 3`, `1/3`, `-0x8000_0000`. A name is not a
leaf: a package-level `let rate = 0.2` is a `float`, and a rate meant
for decimals is declared `let rate: decimal.Decimal = 0.2`.

The value is computed in the arithmetic of the **kind** the context
asks for, so that what a constant means today does not change:

- **integer**: integers of any size. `/` and `%` truncate, as on `int`;
  shifts are exact; a float literal in it is an error.
- **rational**: exact rationals. `/` is exact, `1/3` is one third; a
  shift needs an integer operand.

An integer type asks for the integer kind and a float type for the
rational kind, so `7 / 2` is 3 as an `int` and 3.5 as a `float`, as
now. A float constant is rounded once, at the end, to the nearest
value of its type. `0.1 + 0.2` as a `float` becomes the double nearest
0.3, not the sum of two rounded doubles, as in Go. That is a change a
program can see, and the test of step 1 shows it.

Constants are bounded, so that `1 << 100000000` cannot make the
checker allocate without end. As step 1 built it, an integer constant
of more than 512 bits is an error (the sketch proposed 65536; a 4096
bit modulus needs the bound raised), and a float constant whose
numerator or denominator passes 8192 bits is left to run time, where
float arithmetic does not trap. An integer division by zero in a
constant is an error where it is written; a float one is left to run
time, which gives an infinity.

The `**` operator is proposed separately, in docs/operators.md. On
constants it is exact: `2 ** 200` is an integer, `2 ** -1` a rational
in the rational kind and an error in the integer kind. Until it
exists, `1 << 200` says the same.

## The shapes

A new package, `std/literal`, holds the three types a `from_literal`
may take. They carry the value as decimal digits, the one form every
numeric library can already read:

```
pub struct Integer {
    pub neg: bool            // never set on zero
    pub digits: string       // the magnitude in decimal, no leading zero: "0" for zero
}

pub struct Decimal {
    pub neg: bool
    pub digits: string       // the coefficient
    pub scale: u32           // the value is digits / 10^scale
}

pub struct Rational {
    pub neg: bool
    pub num: string          // in lowest terms
    pub den: string          // at least 1
}
```

The parameter type decides the kind and which constants the type
takes; a narrower constant is given in the wider form:

- `literal.Integer`: the integer kind, and integer constants only.
- `literal.Decimal`: the rational kind, and the constants whose
  decimal expansion ends. An integer is one.
- `literal.Rational`: the rational kind, and any numeric constant.
- `string`: no arithmetic, and a string literal only, not an f-string.

A `literal.Decimal` written as one literal keeps its digits as
written: `1.50` is digits `150`, scale 2, which matters to a type that
keeps scales, as `decimal.Decimal` does. One computed by an expression
has the smallest scale that is exact. A constant with no ending
expansion, such as `1/3`, is not a `literal.Decimal`.

`from_literal` is a function on the type (§3.1, "Functions on a
type"), found by the checker among the type's functions
(`Named.AssocFunc`). Its name is reserved, as `drop` is: one of any
other shape is an error at its declaration, which names the four
shapes. It must be `pub` for literals outside its package. It returns
`Result[T, E]`, where `E` has `message() -> string`.

## Examples

`std/math/decimal` gains one function, written with what the package
has:

```dx fragment
/// A literal of a Decimal: `let p: Decimal = 19.99`. Overflow when it
/// has more than 38 digits or a scale above 38.
pub fn Decimal.from_literal(lit: literal.Decimal) -> Result[Decimal, Error] {
    let d = parse(f"{lit.digits}e-{lit.scale}")?      // 1999e-2: scale 2, as written
    return Ok(if lit.neg { d.neg() } else { d })
}
```

And then:

```dx fragment
let price: decimal.Decimal = 19.99                // coefficient 1999, scale 2: exact
let fee: decimal.Decimal = 2.50                   // scale 2, prints 2.50
let limit: decimal.Decimal = 1_000_000            // an integer is a decimal too
let total = price.mul(fee)?                       // no operator: add and mul return a Result
```

`std/math/bigint` takes integers:

```dx fragment
pub fn Int.from_literal(lit: literal.Integer) -> Result[Int, Error] {
    let x = parse(lit.digits)?
    return Ok(if lit.neg { x.neg() } else { x })
}

let p: bigint.Int = 2 ** 255 - 19                 // the prime of curve25519
let big: bigint.Int = 1 << 200                    // the same without docs/operators.md
let n = big * 3 + 1                               // the literals adapt; a.mul(b) as before
```

The last line is §3.3's rule carried one step further. Today `big * 3`
does not adapt the literal: a number beside a value, `v * k`, calls the
type's `scale` method (docs/operators.md), and `bigint.Int` has none,
so it is refused saying so. An operator of the type itself is tried by
`binary` (internal/checker/expr.go) only when both operands are typed
and identical. The literal takes the other operand's type first, then
the operator is the method call it was.

The standard library has no rational type. One, over `bigint.Int`,
would take `literal.Rational`, and `let x: Rational = 1/3` would be one
third, since the rational kind divides exactly. That is the reason for
the kinds: the same `1/3` is 0 as an `int`, the double nearest a third
as a `float`, and a third as a `Rational`.

A `string` shape lets a `url.Url` or a `regex.Regex` be written as a
literal, with a bad pattern found by `deox check`.

## When the conversion runs

At build time, always. A literal that does not fit must be a compile
error, so the library's function runs in the compiler, under the
evaluator of docs/consteval.md (introduced by docs/reflection.md,
"Constant evaluation"): pure, interpreted, with a step budget, the
same answer for every target, cached with the unit's hash. A
`from_literal` it cannot run, one that reaches I/O, `unsafe`, a
foreign call or a package-level `let mut`, is an error at its declaration,
which is checked once, where it is written.

The result is a value the evaluator holds. The backends emit it as
they emit any constant:

- **Plain values**, which a `decimal.Decimal` is (a bool, a `u128` and
  a `u32`), are static data, through the `constVal` tree that
  internal/cgen/static.go already lays out for structs, tuples, arrays
  and enums. The literal costs what an integer literal costs.
- **Strings** in the value are immortal literals, as string literals
  are today (`litObject`, `DX_IMMORTAL`).
- **Lists** in the value, a `bigint.Int`'s limbs, are owned buffers
  that the drop frees today. Once docs/consteval.md freezes a `List`
  as an immortal object (its step 5), they are static too. Until then
  they are built from a static copy: one allocation and a copy at each
  evaluation of the literal, with no parsing and no library call.

Both backends read the same tree: the LLVM backend already takes
package-level constants from the C generator (`scalarConst` in
internal/cgen/llvm.go), and does the same for these. Converting at
start-up or on first use is below, under the alternatives.

## Errors

A literal the library refuses gives the library's reason and the
checker's fix:

```
price.dx:4:30: 123456789012345678901234567890123456789.5 is not a decimal.Decimal: decimal: the result needs more than 38 digits; Decimal.from_literal converts the literal when the program is built, so change the literal, or parse the text at run time, where the error is a value
```

A constant of the wrong kind is refused before anything runs:

```
curve.dx:9:22: 1.5 is not an integer, and bigint.Int takes integer literals (its from_literal takes a literal.Integer); write an integer, or divide at run time
shop.dx:12:30: 1 / 3 has no exact decimal, and decimal.Decimal takes decimal literals (its from_literal takes a literal.Decimal); write the digits you mean, or divide at run time
```

Step 2 gives these two messages as shown. The second does not spell
out the division at run time, `decimal.one().div(decimal.from_int(3),
4, decimal.Rounding.HalfEven)?`, as the sketch first proposed.

A type with no `from_literal` keeps its message, with the fix added
(step 2): `cannot use untyped float constant as Money in let; give
Money a from_literal function (docs/literals.md), or convert with a
function of its package`. A constant that is too large for a built-in
type, `let a: u8 = 200 + 100`, is `the constant 300 does not fit in
u8, which holds 0 to 255; use u16, which holds it`, the message a lone
literal gets, at build time instead of a trap (step 1).

## The type system

- **Named types (§3.3).** `type Price = decimal.Decimal` has none of
  `Decimal`'s functions, but a literal adapts to a named type as it
  does today: it becomes a `Decimal` through `Decimal.from_literal`,
  and then a `Price`, which is a change of name and nothing else.
- **Generics (§3.1).** A function on a type is not a method, so no
  interface can ask for one, and a literal becomes a `T` only when
  `T: numeric`, as now. Generic code over library numbers takes the
  values it needs as arguments.
- **Operators.** A literal beside a value of the type takes the type,
  then the operator calls its method. `price * 3` on a `Decimal` was
  refused at first, for the reason §3.1 gives: its `mul` returns a
  `Result`. Since #471 its `mul` is `@trap`, and `price * 3` panics
  past 38 digits instead (docs/operators.md).
- **Comparisons** take the same rule: `n == 0` on a `bigint.Int` is
  `n.equals(<the literal>)`. Where nothing gives a type, an integer
  literal is an `int` and a float literal a `float`, as now.

## Why not suffixes

`19.99d`, `1n`, `3u8` and `5_km` say at the literal what the context
already says. In deox the context is always there: a declared
type, a parameter, a field, the other operand. A suffix is then a
second annotation that must agree with the first, and when a field
changes from `float` to `Decimal` every literal written for it changes
too, where an untyped literal follows the field.

A closed set of suffixes favours the built-in types, which need none;
an open set, as in C++, is a namespace of short names a reader must
look up to read a number. Neither Go nor Swift writes them, and
SYNTAX.md §1 rules out shorthands that diverge from those. The untyped
literal is the one flexibility of §4.2, and this sketch spends it on
library types instead of adding a second.

## Alternatives not taken

- **Digits stored, converted at start-up.** Each literal of a library
  type becomes a package-level value built before `main`. The error is
  then a panic at start-up, not a compile error, and every program
  pays for every literal in every package it links, used or not.
- **Digits stored, converted on first use.** A flag per literal, an
  atomic one with tasks, read at every use; the error is a panic.
- **A fixed list of library types the compiler knows.** The standard
  library's types get no powers a program's types cannot have.
- **One shape, `fn from_literal(lit: literal.Constant)`, the library
  deciding.** The checker could then not tell, without running
  anything, that `1.5` is no integer, and could not choose the
  arithmetic of `1/3` before the evaluation.

## How it would be built

Each step stands alone, with its own test:

1. **Exact constants in the checker.** An untyped operand carries its
   value, a `big.Int` or a `big.Rat`, and `binary`, `unary` and the
   conversions fold constants in the kind their context asks for;
   `recordType` checks the final value where `checkLiteralFits` now
   checks one literal; the backends emit the folded value, not the
   expression (`genExprHint` in internal/cgen/body.go, and
   internal/cgen/llvm.go). Touches internal/checker (expr.go,
   literals.go), internal/types, internal/cgen. Test: `TestExactConstants`, in which
   `let b: int = (1 << 70) >> 68` is 4 under both backends, `let a:
   u8 = 200 + 100` is a compile error, `1 << 100000000` is refused,
   `0.1 + 0.2` as a `float` is the double nearest 0.3, and `7 / 2` is
   3 as an `int` and 3.5 as a `float`.

   *Done.* Constant expressions are folded exactly in the checker
   (internal/checker/consts.go), in the kind their type asks for, and
   the backends emit the folded value (`Info.Consts`); SPEC §4.2 says
   the rule. Tested by `TestExactConstants` and ok/exactconst.dx.
2. **`std/literal` and the declaration of `from_literal`.** The four
   shapes, the reserved name, `pub` for use outside the package, and
   the kind each shape asks. Touches internal/checker (the
   declaration's check beside `drop`'s), std/literal. Test: each shape
   accepted; a fifth refused, its message naming the four; a constant
   of the wrong kind refused at the literal, before any evaluation.

   *Done.* `std/literal` holds `Integer`, `Decimal` and `Rational` as
   above, each with a `format()` that prints the constant as written.
   `checkFromLiteral` (internal/checker/literals.go) holds a
   `T.from_literal` to its shape where it is declared, naming the four
   shapes, and asks that `E` has a `message()`. Where a constant stands
   and a type with `from_literal` is wanted, `literalHint` reads the
   constant's kind against the shape before anything runs: a float for
   an `Integer`, a constant with no ending expansion for a `Decimal`
   (folded in the rational kind, so `1 / 3` is a third there), a string
   for a number or a number for a string, each refused with the message
   above; a `from_literal` that is not `pub` is refused from another
   package. A constant of the right kind is refused too, saying that
   the conversion at build time, step 3, is not built yet. A type with
   no `from_literal` keeps its message, with the hint to add one. Tested by err/literal.dx,
   `TestLiteralPub` over testdata/modules/litpub, and std/literal's
   tests.
3. **Conversion at build time.** A literal where a type with
   `from_literal` is wanted is evaluated by docs/consteval.md's
   evaluator; an `Err` is the compile error above; the value is
   recorded for the backends. A `from_literal` the evaluator cannot
   run is refused at its declaration. docs/consteval.md's evaluator
   exists since its step 1, but runs only on a package-level `let` and
   only as an optimization. This step waits for it to run at a literal,
   where a value it cannot compute is an error (consteval's step 2 asks
   the same for `const`); for strings and the compile-time heap
   (consteval's step 5), since every shape carries its digits as a
   `string` and `from_literal` parses them; and for 128-bit integers,
   a `decimal.Decimal`'s coefficient, where the evaluator stops at 64
   bits. Touches internal/checker (the places a literal adapts:
   `sameType`, `literalTakes`, `retypeLiteral`). Test: a Decimal of 38 digits
   accepted and of 39 refused with the library's message; the
   evaluator's step budget reached by a hostile `from_literal`.

   *Done.* Where a constant stands and a type with `from_literal` is
   wanted, a `let`, an argument, a field or a result, the checker puts
   the constant in its shape (`literalOf`, internal/checker/evallit.go)
   and records it in `Info.Literals`: a lone decimal literal with its
   digits as written, `1.50` as `150` at scale 2 and `1.5e3` as `1500`
   at scale 0, and an expression with the smallest exact scale, so
   `19.99 * 3` is `5997` at scale 2; a decimal with no ending expansion
   is refused there, with step 2's message. After a check with no
   error, before the `const`s, each is converted: the evaluator calls
   `from_literal` on the shape, on a budget of its own of 10^6 steps
   (`evalLiteralSteps`), and the value in the `Ok` is the literal's
   (`Literal.Value`). An `Err` is the error of "Errors" above, at the
   literal, with the error's `message()`, which the evaluator computes
   too. A `from_literal` that reaches what only the running program
   can do, or what the evaluator does not do, is refused once, at its
   declaration, with the chain of calls; one that traps or spends its
   budget is refused at the literal. The sketch asked for the first to
   be found where the function is written, before any literal; the
   evaluator infers no purity ahead, so it is found by the first
   literal that runs it, and reported at the declaration. A `const`
   whose computation reaches a converted literal reads its value. The
   evaluator gained `?` on a `Result` or an `Option`, with the error's
   lift into the function's own (`try`), which a `from_literal` that
   parses needs. A literal beside a value in an operator still does
   not adapt (step 5), and says so. The backends do not emit the value
   yet: a literal of `Info.Literals` is refused by both, pointing at
   step 4, so a program that holds one checks and does not build.

   Tests: `TestLiteralConversion` checks the shape each constant is
   handed in, an integer of 200 bits, negative decimals, a computed
   scale, a rational in lowest terms, a string; a `Decimal` of 38 digits
   accepted through `std/math/decimal`'s `parse`, with its coefficient,
   and one of 39 refused with `decimal`'s message; and a `const` that
   reads a literal inside the function it calls.
   `testdata/err/literaleval.dx` has a refusal by `Err`, one of a
   computed constant, a trap, a spent budget, and a `from_literal` that
   prints, refused once for two literals; `testdata/err/literal.dx`
   keeps step 2's errors.
4. **Values as data.** `constVal` holds 128-bit integers, which it
   refuses today (`constBinary` stops at 64 bits); plain values are
   static data, strings immortal, lists built from a static copy.
   Touches internal/cgen (static.go, llvm.go). Test: the generated C
   for a `Decimal` literal is an initialiser and calls nothing; a
   `bigint.Int` literal under the leak checker, in a loop.

   *Done.* Each literal of `Info.Literals` is a read-only object of
   the unit (`literalGlobal`, internal/cgen/static.go), laid out from
   its value by `constValue`, which now holds 128-bit integers, spelled
   in two words with `DX_U128_LIT` and `DX_I128_LIT` as a 128-bit
   literal is. A use reads the object in place where the type is
   trivial, which a `decimal.Decimal` is, and is a copy of it where the
   type owns something (`genLiteral`), so that a `bigint.Int`'s limbs
   are a list of the program's own, made from read-only items, and its
   strings are immortal. The LLVM backend reads the same object, which
   the C unit defines with external linkage, and copies it through the
   type's copy bridge. A package-level `let` of such a type is static
   data, as a `const` is. The sketch's step 4 waited for consteval's
   frozen lists; what it built is a copy per evaluation all the same,
   since a literal's list may be grown by its owner. For
   `bigint.parse` to run in the compiler, the evaluator gained slices:
   `x[lo..hi]` of an array, a list or a slice is a view of the same
   elements, and `len` reads one, so a list passed where a `[]u64` is
   wanted is read in place.

   Tests: `testLiteralData` in `TestStaticData` checks that a
   `Decimal`, a `bigint.Int`, a string-shaped literal and two
   package-level ones are initialisers of read-only data, the 128-bit
   coefficients in two words and the limbs over arrays of their own,
   and that `main` calls neither `from_literal` nor `parse`.
   `ok/literalvalues.dx` prints each, a bigint literal summed a hundred
   times in a loop and one passed to a function, under both backends
   (`TestPrograms`, `TestLLVMBackend`); `TestConstHeap` runs it under
   AddressSanitizer's leak checker.
5. **Literals beside values.** `big * 3`, `n == 0`: the literal takes
   the other operand's type before `userOperator` is tried. Touches
   internal/checker/expr.go. Test: `TestLiteralOperands`, over
   `bigint.Int`, and `price * 3` on a `Decimal` still refused with the
   message §3.1 gives.

   *Done.* `binary` gives a constant beside a value of a type with
   `from_literal` that type before anything else looks at the
   operator (`literalBeside`, internal/checker/literals.go): the
   constant is converted as in a `let`, of the wrong kind it is refused
   with step 2's message, and the operator is then one of two values
   of the type, the call of its method for arithmetic and its `equals`
   or `compare` for a comparison. A literal on the left, `2 * big`, is
   the receiver of the call; the checker reads a converted literal as
   its type when the call is checked again. A join of a literal with
   such a value, the branches of an `if`, takes the type the same way
   (`sameType`). A `mul` that returns a `Result` is refused as before,
   with §3.1's message, and a type with no `mul` as any type with no
   `*` is. `bigint.Int` has no `from_literal` until step 6, so the
   tests use a type over it.

   Tests: `TestLiteralOperands` checks that each literal operand of
   `ok/literaloperands.dx` is converted to its `Big`, and that each
   arithmetic operator is the call of `Big`'s method; the program
   prints `big * 3 + 1`, `2 * big`, comparisons with literals on either
   side and a sum in a loop, under both backends (`TestPrograms`,
   `TestLLVMBackend`). `err/literal.dx` refuses a fallible `mul` with a
   literal on either side, a `*` on a type that has none, and a
   constant of the wrong kind beside a value.
6. **The library.** `Decimal.from_literal` and `Int.from_literal` in
   std/math/decimal and std/math/bigint, their doc examples written
   with literals, and the tests' constants that are text today only
   because there was no literal. Test: the packages' tests, and the
   same value from a literal as from `parse` over their vectors.

   *Done.* `Decimal.from_literal` takes a `literal.Decimal` and reads
   it with `parse`, its digits and scale as written, so `1.50` keeps
   scale 2 and a literal of 39 digits is `Overflow`, a compile error at
   the literal; `Int.from_literal` takes a `literal.Integer` and reads
   its digits. Both packages' introductions write their examples with
   literals: `let price: decimal.Decimal = 19.99` and `price.mul(3)?`,
   whose argument is a literal too, and `let p: bigint.Int = (1 << 255)
   - 19` and `a * b + 1`. The tests' constants that are text are kept:
   they test `parse`.

   Tests: each package's `literals` test compares a table of literals
   with `parse` of the same text, value, scale and print, an integer of
   512 bits, the ends of 64 and 128 bits, a 38-digit decimal and the
   smallest step among them, and uses literals beside values in
   arithmetic and comparisons.

## Open questions

- **A bound for literals.** `fn sum[T: literal.Integer]` would let
  generic code write `0` for a library type. It needs a bound that is
  not an interface, as the markers are not; whether generic code over
  library numbers wants it is not yet known.
- **Scale of a computed decimal.** `19.99 * 3` gets the smallest exact
  scale, 2. Following `decimal`'s own rules, the scale of a product is
  the sum of its operands', would make `1.50 * 2` keep scale 2. Which
  a programmer expects is unclear.
- **The fix from the library.** An error type with a `hint()` could
  carry a fix more specific than the checker's.
- **Patterns.** `match n { 0 => ... }` on a `bigint.Int` would need
  the type's equality to be what a pattern tests.
