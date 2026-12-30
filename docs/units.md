# Units of measure: a design sketch

Status: built. Steps 1 to 6 of "How it would be built" are done; the
*Done* paragraphs say what was built and how it is tested. It is
written to find out whether dimensions can be checked at compile time
on deox's numbers, metres apart from seconds and euros apart from
dollars, at no cost at run time and at a bounded cost to the checker.

Issue: [#11](https://github.com/poolpOrg/deox/issues/11).

## Why

A program that wants its numbers kept apart declares named types over
them (SPEC §3.3):

```
type Meters = float
type Seconds = float

let d: Meters = 3.0
let t: Seconds = 2.0
let bad = d + t                    // refused: mismatched types Meters and Seconds
let area = d * d                   // a Meters
let v = d / t                      // refused, though a speed is what was meant
```

That keeps a distance from a time, and stops there. A product of two
`Meters` is a `Meters`; a quotient of a `Meters` and a `Seconds` is
refused, or is converted to `float` and loses what it was. The standard
library has the same shape: `time.Duration` is a named `int`, so
`30 * time.second` is a `Duration` and so is `time.second *
time.second`. Named types say what a number is, not how numbers
combine.

The people this serves:

- **Physics and simulation**: forces, energies and rates whose
  formulas are checked as they are on paper.
- **Games**: degrees against radians, a velocity per second against a
  displacement per frame.
- **Embedded**: a sensor's raw counts, millivolts and kelvins, which
  are all a `u16` or an `f32` in a register.
- **Fintech**: an amount in euro cents is not one in dollar cents, and
  no sum of the two means anything.

F# has units of measure: `float<m/s>`, checked by the compiler, erased
in the binary, inferred through generic code. Rust (`uom`) and C++
(Boost.Units, mp-units) build them in a library out of type-level
integers, which works but compiles slowly and reports a mistake as a
page of template arguments. Python's `pint` checks them at run time,
on every operation. Go has nothing.

deox is placed to do it F#'s way, for three reasons already in
the language: a named type has the layout of what it is declared
over, in both backends, so a type that is a number with something
attached costs nothing (§3.3); literals are untyped and adapt to what
is wanted (§4.2); and generics are checked once, where they are
written (§3.1), which a unit parameter needs.

## The idea

1. **A unit is declared**, `unit m`, and is a name in its package.
2. **A number type may carry one**: `float[m/s]`, `f32[K]`, `i64[eur_cent]`,
   written after any built-in numeric type.
3. **A unit is a vector of integer exponents** over the units the
   program declares. `m/s**2` is `{m: 1, s: -2}`. Every rule below is
   arithmetic on such vectors.
4. **Units are erased** before code generation. `float[m/s]` is a `float`
   to both backends, to C and to a debugger's layout.

## Declaring units

`unit` opens a package-level declaration and is a contextual keyword,
as `type` and `struct` are (SYNTAX.md §2), so `unit` stays a name
everywhere else. There are three forms:

```
pub unit m                          // a base unit: a dimension of its own
pub unit s
pub unit kg
pub unit N = kg * m / s**2          // an alias: another name for that vector
pub unit km = 1000 * m              // a scaled unit: its own symbol, 1000 m
pub unit rad                        // a base unit: an angle is told from a ratio
pub unit deg = (math.pi / 180.0) * rad
```

A unit expression is names of units, `*`, `/`, `**` with an integer
literal, the literal `1`, and parentheses. The power is spelled as
docs/operators.md proposes for values, so `s**2` means one thing
everywhere; `^` is xor (SYNTAX.md §14) and is not used. The factor of
a scaled unit is a constant: literals, and package-level `let`s of
numbers whose initialisers are constants, joined by arithmetic. Such a
`let` is what the C backend already treats as a constant (`scalarConst`
in internal/cgen/static.go).

An alias is the same unit under another name: `float[N]` and
`float[kg*m/s**2]` are one type. A scaled unit is a symbol of its own:
`float[km]` and `float[m]` are two types, related by a factor that one
conversion reads, below.

In a type, the brackets after a numeric type hold a unit expression,
and nothing else can stand there, since a built-in number takes no
type arguments. In an expression, `float[m].rescale(x)` parses as
`List[int].with_capacity(8)` does, and `x as float[m]` as any `as` does.

Units are exported with `pub` and named across packages as types are,
`float[si.m / si.s]`. A standard package, `std/units/si`, declares the
seven base units of the SI, the common derived ones (`N`, `J`, `W`,
`Pa`, `Hz`, `V`) and a few scales (`km`, `g`, `ms`, `min`, `h`).

## Arithmetic

The operators of the built-in numbers keep their meaning and gain a
rule on units:

- `a + b`, `a - b`, `a % b`, `==`, `<` and the rest: both operands
  have the same unit, and the result of `+ - %` has it too.
- `a * b` adds the vectors, `a / b` subtracts them. A result whose
  vector is empty is a plain number: `float[m] / float[m]` is a `float`.
- `-a` keeps the unit. A shift keeps the left operand's unit and takes
  a count with none.
- `x ** n`, once docs/operators.md is in, multiplies the vector by `n`,
  which must then be a constant integer. With a count that is not a
  constant, `x` has no unit.
- Overflow traps, NaN propagates, nothing else changes (§4.3). The
  non-trapping forms are named on the type as before, with the unit in
  it: `i64[eur_cent].checked_add(a, b)`.

```dx fragment
import si "units/si"

fn speed(d: float[si.m], t: float[si.s]) -> float[si.m / si.s] {
    return d / t
}

fn kinetic(mass: float[si.kg], v: float[si.m / si.s]) -> float[si.J] {
    return 0.5 * mass * v * v              // kg*m**2/s**2, which J is
}
```

The second rule departs from §3.1, where an operator's operands have
one type so that a reader need not know a library's meaning to read
`a * b`. Here the meaning is the language's, the same for every unit,
and no user type gets a mixed operator from it.

## Literals

A literal adapts, as for a named type (§3.3), and where it stands
decides what it becomes:

- Beside `+`, `-`, `%` or a comparison, and wherever a type is wanted
  (a `let` with a type, an argument, a field, a `return`), it takes
  the unit wanted: `d < 3.0` compares with three metres, `let g:
  float[m/s**2] = 9.81`.
- Beside `*` or `/` it has no unit: it is a scale, and `2.0 * v` is
  `v`'s unit.

A unit's name, in an expression, is the untyped constant one of that
unit, so a value can be written as a product: `9.81 * m / s**2` is an
untyped float constant with a unit, and takes `f32` or `f64` from its
context. Until docs/operators.md's `**` is built, a power in an
expression is written out, `9.81 * m / s / s`; in a type, `s**2` is
read already. `x * m`, for an `x: float`, attaches the unit to a value;
the multiplication by one is not compiled.

That `d + 1.0` means one metre is the price of §4.2's rule; F#
refuses it and makes every literal carry its unit. Here the unit is on
the same line, and the literal adapts as `port + 1` already does.

## Conversions

`x as T` is the conversion of §4.4 and does not change a unit into
another:

- `x as float[m]` with `x: float` attaches the unit; `d as float` with
  `d: float[m]` strips it. Both are explicit and both cost nothing.
- `n as float[m]` with `n: i32[m]` converts the number and keeps the unit.
- `t as float[m]` with `t: float[s]` is refused.

A change of scale multiplies, and says so in its name, as `truncate`
and `saturate` do (§4.4):

```dx fragment
let trip: float[km] = 12.5
let metres = float[m].rescale(trip)            // 12500.0
let heading: float[deg] = 90.0
let turn = math.sin(float[rad].rescale(heading) as float)    // sin takes float, and reads radians
```

`rescale` is allowed between two units whose vectors are equal once
every scaled unit is replaced by its definition, and multiplies by the
ratio of their factors: from `km/h` to `m/s` that is 1000/3600. The
factor is a constant computed by the checker, exact where it is
rational once docs/literals.md's exact constants are in, and rounded
once. On an integer type the factor must be an integer and the
multiplication traps on overflow: `i64[eur_cent].rescale(e)` of an
`i64[EUR]` multiplies by 100, and the way back is refused, since it
would drop the remainder.

`math.sin` and the rest keep taking a `float`, and a `float[deg]` is
refused until it is rescaled to radians and stripped: the mistake games
make, caught where it is made. The error names that conversion before
the cast, since `heading as float` alone is a number of degrees (#833).

## Money

```
pub unit EUR
pub unit USD
pub unit eur_cent = EUR / 100
pub unit usd_cent = USD / 100

fn total(items: []i64[eur_cent]) -> i64[eur_cent] {
    let mut sum: i64[eur_cent] = 0
    for x in items { sum += x }
    return sum
}

let fee: i64[usd_cent] = 250
let cart = total([1999, 450])                // the literals take the unit
let wrong = cart + fee                       // refused: eur_cent and usd_cent
let in_cents = i64[eur_cent].rescale(5 * EUR) // 500
```

An exchange rate is a value of its own unit, `float[USD/EUR]`, and
`rate * amount` is in dollars. A rate held in floats is for a quote,
not a ledger; units on `decimal.Decimal` are below, under the type
system.

## Generic code

A **unit parameter** is a compile-time parameter, as an integer
constant parameter is (§3.1), bounded by `unit`:

```dx fragment
fn mean[U: unit](xs: []float[U]) -> float[U] {
    let mut sum: float[U] = 0.0
    for x in xs { sum += x }
    return sum / xs.len() as float               // float[U] / float is float[U]
}

struct Vec3[U: unit] {
    x: float[U]
    y: float[U]
    z: float[U]
}

fn (a: Vec3[U]) dot(b: Vec3[U]) -> float[U**2] {
    return a.x * b.x + a.y * b.y + a.z * b.z
}
```

- The body is checked once, with `U` a symbol of its own: `sum + x` is
  `float[U] + float[U]`, and `sum + 1.0 * si.m` is refused, for any `U`.
- `U` is inferred from the arguments. An argument whose unit is `U`
  times known units, or `U**k`, determines it; anything else asks for
  it to be written, `mean[si.m](xs)`. That is matching, not solving,
  and no inference crosses statements (§3.1).
- Units are erased, so a function generic only in units is compiled
  once, whatever units it is called with: the instance key
  (`instKey` in internal/cgen/gen.go) leaves unit arguments out.
- `math.sqrt` becomes `fn sqrt[U: unit](x: float[U**2]) -> float[U]`. An
  `float` is `U = 1`, so every call written today means what it did. An
  odd exponent has no square root and is refused.

A number with a unit is **not** `numeric`. Today a named number is:
`pub fn mean[T: numeric](xs: []T) -> T` accepts a list of `Meters`. But
`pub fn square[T: numeric](x: T) -> T { return x * x }` would then claim
that a square metre is a metre, and the body, checked once, cannot
know. Generic code over dimensions uses a unit parameter, which is
what lets the checker see the product.

## The type system

- **Named types (§3.3).** `type Speed = float[m/s]` is a distinct type
  with methods of its own, as `Port` is over `u16`. `+`, `-`, `%` and
  the comparisons keep `Speed`; `*` and `/` give the computed unit,
  unnamed, since the unit has changed, and `x as Speed` names it again.
  A plain `type Meters = float` keeps working, and means what it means.
- **User types.** Units are on built-in numbers only: a user type's
  `mul` has one type (§3.1), and cannot combine two. A user type
  carries a unit as a parameter, `struct Money[U: unit] { amount:
  decimal.Decimal }`, and `Money[EUR]` and `Money[USD]` are then two
  types with one `add`. With empty structs as markers this works
  today, `Money[EUR] + Money[USD]` refused; units add scales.

## Formatting

`{d}` prints the number, as without a unit, so adding units to a
program does not change its output. `units.name(d)` is the unit as a
constant string in one form, positive exponents before `/`, in
declaration order: `kg*m/s**2`. It is resolved at the call, so code
generic in `U` cannot use it in the first version: its one instance
has no `U`.

## Calling C

A unit is not part of C's representation. `float[m]` is a `double` to
C, and `@c struct Reading { temp: f32[K], ticks: u32[ms] }` has the
layout of the same struct without units.

An `extern "c"` declaration may give its parameters units, and that
is how a binding states what a C function expects:

```dx fragment
extern "c" fn set_throttle(v: f64[m/s]) -> ffi.c_int
```

A value with a unit passed to a C parameter that has none is refused,
as a `Meters` is today (`cannot use a value of type Meters as float in
argument x of fabs`), and the fix is `x as float`. A header imported as a
package (SYNTAX.md §12) has none; a binding that wants them wraps it.

## Errors

Each refusal says which units differ and how, and the edit:

```
orbit.dx:14:17: cannot add float[m] and float[s]: the units differ by m/s; + needs one unit on both sides
orbit.dx:20:12: cannot add float[m] and float[km]: 1 km is 1000 m; rescale one side, float[m].rescale(x)
orbit.dx:31:12: kinetic returns float[J] and this is float[kg*m/s]: the units differ by m/s; multiply by a velocity, or change the result type
orbit.dx:40:21: math.sqrt of float[m**3] has no unit that fits float[U**2]: the exponent of m is odd; pass a quantity whose exponents are, or strip the unit with x as float
orbit.dx:52:15: cannot infer U in zero: no argument has it and nothing here wants a unit; write it, zero[m](...)
```

The difference of the two vectors, "differ by m/s", is what finds
the bug: it is what a missing multiplication by a time looks like.
Steps 1 to 3 give it for the operators, `as`, `rescale` and unit
parameters; a `return` or a `let` of another dimension is still the
general `cannot use a value of type float[kg*m/s] as float[kg*m**2/s**2]
in return`, without it.

## What it costs the checker

- A unit symbol is an index into the program's declarations. A unit is
  a short list of (symbol, exponent) pairs, sorted, with exponents in
  an `int8`; most have one to four entries. Every rule is a merge of
  two such lists.
- Two numbers with units are identical when the base types and the
  lists are: `types.Identical` compares one more field.
- Inference matches and never solves: a unit parameter is found from
  one argument or asked for. Only `rescale` reads a scale's factor.

## Alternatives not taken

- **Named types alone**, as today: no products, scales or generics.
- **Units as types built in a library**, as in Rust and C++: it needs
  type-level integers and computation, which §3.1 keeps out on
  purpose ("well short of type-level programming"), and its errors
  are reported at instantiations.
- **Units at run time**, as `pint` does: a cost on every value and
  every operation, and every mistake found by the run that makes it.
- **Implicit scaling**, `km + m` converted silently: a multiplication,
  and its rounding, that the source does not show.
- **Affine units**, Celsius against kelvin: a temperature is not a
  scale of another, and F# leaves them out as well. A conversion with
  an offset is a function.

## How it would be built

Each step stands alone, with its own test:

1. **`unit` declarations, numbers with units, and the arithmetic.**
   Base units and aliases; `float[m/s]` in types; `+ - * /`, comparisons
   and shifts; literals that adapt; conversions that attach and strip;
   erasure in both backends (`cType` and `mangle` in
   internal/cgen/gen.go see the base type). Touches internal/parser,
   internal/ast, internal/format, internal/types (a unit vector on the
   number), internal/checker (a new units.go; `binary`, `sameType`,
   `conversion` in expr.go), internal/cgen. Test: `TestUnits`, the
   refusals and their messages; and a program built with and without
   its units, under both backends, whose generated code is the same.

   *Done.* `unit` is a contextual word that opens a declaration
   (`ast.UnitDecl`), a base unit or an alias of a unit expression
   (names, `*`, `/`, `**` with an integer, `1`, parentheses), and the
   bracket after a built-in number's name holds a unit expression
   (`ast.NamedType.Unit`), in a type, after `as`, and, as
   `float[m].checked_add(a, b)`, in an expression, where the name is a
   fixed-width number's or a float's, since `size` and `offset`, types
   then, may be a list a program indexes. A unit is a
   `types.UnitSym` of its package's scope, resolved to a
   `types.UnitVec` of exponents over base units
   (internal/types/units.go); a number with a unit is a `types.Basic`
   with `Unit` set, a type of its own to `types.Identical` and the
   kind it is to everything that reads kinds, which is how both
   backends erase it. In internal/checker/units.go: `+`, `-`, `%` and
   the comparisons go through `sameType`, which names the difference
   of two units; `*` and `/` combine them (`unitBinary`), a constant
   beside them taking the number's type with no unit; a unit's name in
   an expression is the untyped constant one of that unit, folded as
   1, and `x * m` is recorded in `Info.Erased` so that the backends
   compile `x` alone; `x as T` attaches or strips a unit and refuses one
   unit for another; a number with a unit does not satisfy the
   `numeric` marker; a shift count may carry none. A scaled unit was
   refused at the parser until step 2. The tree-sitter grammar reads
   `unit` declarations and `float[m/s]`. Tested by `TestUnits` in
   internal/cgen, which generates the C and the IR of a program with
   units and of the same program without them and holds them equal
   byte for byte; by ok/units.dx under both backends in `TestPrograms`
   and `TestLLVMBackend`; and by err/units.dx for the refusals.
2. **Scaled units and `rescale`.** Test: km to m, km/h to m/s, deg to
   rad, EUR to eur_cent on `i64` with overflow trapping, the reverse
   refused on integers; the factor exact under docs/literals.md's
   first step.

   *Done.* A unit declaration's expression may hold a factor, number
   literals (`ast.UnitNum`) and the names of package-level `let`s of
   constant numbers, which `letConst` in internal/checker/units.go
   folds exactly, following other such lets across packages, so that
   `unit deg = (math.pi / 180.0) * rad` reads std/math's `pi`. A factor
   other than one makes a scaled unit: a `types.UnitSym` with `Factor`,
   a `big.Rat` with the scales of the units it names folded in, and
   `Def`, its vector over units that are not scaled; its own vector is
   itself, so `float[km]` and `float[m]` are two types.
   `types.UnitVec.Expand` replaces the scaled units of a vector by
   their definitions. A factor that is not positive, not constant, or
   written anywhere but a unit's declaration (`float[1000 * m]`) is
   refused. `T.rescale(x)` is a conversion named on the type
   (`Checker.rescale`): the two units expand to one vector, the ratio
   of their factors is computed exactly and rounded once to `T`, and
   the call is recorded in `Info.Erased` as `x` times that factor, a
   multiplication the checker builds with its value in `Info.Consts`,
   which both backends compile as any other and which, on an integer,
   traps on overflow; a ratio below one on an integer is refused. The
   refusals between two scales of one dimension, a sum, a comparison,
   an assignment or `as`, say how they relate, `1 km is 1000 m`, and
   name the rescale. Tested by ok/rescale.dx under both backends in
   `TestPrograms` and `TestLLVMBackend` (km to m, km/h to m/s, deg to
   rad, mm to m on an `f32`, EUR to eur_cent on an `i64`, and the
   overflow trap with the argument `overflow`), and by err/rescale.dx
   for the refusals. The tree-sitter grammar reads a factor since
   #113.
3. **Unit parameters and `math.sqrt`.** `[U: unit]`, inference by
   matching, one instance per function whatever its units; `sqrt` in
   std/math/math.dx generic in `U`. Test: `mean` over metres and
   seconds compiled once; `sqrt` of `m**2`; an odd exponent refused;
   a `U` that cannot be inferred asked for.

   *Done.* A type parameter bounded by the word `unit` is a unit
   parameter: `types.TypeParam.Unit` is a `types.UnitSym` with
   `Param` set, declared in the function's scope as a unit, so that
   `float[U]` and `float[U**2]` are numbers whose vectors hold it and the
   body is checked once with `U` a dimension of its own. A call binds
   it to a `types.UnitArg`: `types.MatchUnit`, from `types.Unify`,
   divides the known units of a parameter's type out of the
   argument's and divides each exponent left by `U`'s, refusing one
   that is not a multiple (`unitArgHint` in
   internal/checker/units.go names it, `the exponent of m is odd`); a
   result wanted binds it as well; a constant with no unit binds
   nothing, and a `U` only such constants were passed for is bound to
   no unit, so `math.sqrt(2.0)` is unchanged; a `U` nothing binds is
   asked for, `cannot infer U in zero: ... write it, zero[m](...)`,
   and is written as a unit expression in brackets, `mean[m / s](vs)`
   (`Checker.unitArg`). `types.Subst` replaces a bound `U` in a
   number's vector. In internal/cgen the bindings of unit parameters
   are dropped before an instance is keyed or named (`eraseUnits`), a
   function generic only in units is plain to both backends
   (`generic`), and a type's key leaves units out (`types.KeyString`),
   so `[]float[m]` and `[]float[U]` are one C type. `math.sqrt` in
   std/math/math.dx is `fn sqrt[U: unit](x: float[U**2]) -> float[U]`. A
   type generic in units is refused until step 4. `deox doc` prints
   a number's unit as written, so sqrt's page shows `float[U**2]`. Tested by
   `TestUnitParams` in internal/cgen, which generates the C and the IR
   of a program calling `mean` over metres and seconds and `math.sqrt`
   of an area and of a `float`, and of the same program with plain
   functions, and holds them equal byte for byte with one definition
   of `mean`; by ok/unitparams.dx under both backends in
   `TestPrograms` and `TestLLVMBackend`; and by err/unitparams.dx for
   the refusals: `U` plus a known unit in a body, two units for one
   `U`, the odd exponent of `math.sqrt` and a cube root of a square,
   a `U` no argument says, a type given for a unit, and a struct
   generic in units.
4. **Types generic in units.** `Vec3[m/s]`, methods with `U**2`.
   Test: the vector type of a simulation; `Vec3[m]` and `Vec3[s]`
   refused together.

   *Done.* A struct, an enum or a named type may have unit
   parameters, `struct Vec3[U: unit]`: `declareType` makes each a unit
   parameter before any use of the type is resolved, and its fields,
   `x: float[U]`, are numbers whose vectors hold it. A unit argument is
   held as a `types.UnitArg`, in an instance's `Args` as in a call's
   bindings, and a type's own parameters passed on, the `Vec3[U]` of
   its methods, are one too (`types.ParamArg`); `types.Subst`,
   `types.Unify` (by `MatchUnit`) and `types.Identical` read it, so
   `Vec3[m]` and `Vec3[s]` are two types and a call infers `U` from a
   `Vec3[m]` as from a `float[m]`. A type's argument is written as a
   unit expression, `Vec3[m / s]`, which the parser reads as one
   (`ast.UnitArgType`) when it holds `*` or `/`, and which the checker
   reads as a unit wherever the parameter is one (`unitTypeArg` in
   internal/checker/units.go), in a type and, as `Vec3[m]{...}` or
   `Vec3[m].zero()`, in an expression; a type given for a unit is
   refused, as is a unit given for a type. A receiver `Vec3[U]` binds
   `U` as a unit in the method, so the body is checked once, and a
   method returns `float[U**2]` or `Vec3[U / s]`. The checker's instances
   are keyed with their units, unit parameters told apart by identity,
   while `types.KeyString` leaves units out, so `Vec3[m]` and
   `Vec3[s]` are one C type, spelled as `Vec3` (`mangle`), and a method
   of a type generic only in units is plain to both backends
   (`generic` in internal/cgen/gen.go). Tested by `TestUnitTypes` in
   internal/cgen, which generates the C and the IR of a program using
   `Vec3[m]` and `Vec3[s]` and of the same program with a `Vec3`
   without units, and holds them equal byte for byte with one
   definition of the struct; by ok/unittypes.dx under both backends in
   `TestPrograms` and `TestLLVMBackend` (a step of a simulation, a dot
   product in `m**2`, a norm through `math.sqrt`, a velocity from
   `per`, a function on the type, a body generic in `U` summing
   vectors, and a type generic in a type and a unit); and by
   err/unittypes.dx for the refusals: `Vec3[m]` and `Vec3[s]` passed
   or assigned together, `Vec3[float]` in a type and in an expression,
   a unit given for a type, `U` plus a known unit in a method, and
   `U**2` returned as `U`.
5. **C and debuggers.** Units on `extern "c"` parameters and `@c`
   fields; the type's name with its unit in the debug information
   (internal/cgen/debuginfo.go). Test: a C function called with a unit
   and refused without one; gdb printing `float[m/s]` for a local.

   *Done.* Units on an `extern "c"` declaration's parameters and
   result and on an `@c` struct's fields are checked as anywhere else
   and erased as anywhere else, so the struct has C's layout and the
   call passes the number. A number with a unit used where the same
   number without one is wanted, or the reverse, is refused with the
   cast that fixes it (`unitOnlyHint` in internal/checker/units.go),
   `strip the unit with d as float`. For a scaled unit, `deg` or `km`,
   the edit names the rescale to the unit it is a scale of first
   (`scaledStripHint`), and the cast as what keeps the number in the
   scale it has. In a debug build `cType` spells a
   number with a unit as a typedef of the number, `typedef dx_f64
   dxu_f64_m_per_s;` (`unitTypedef` in internal/cgen/debuginfo.go),
   which the unit's description names `float[m/s]` with the kind `unit`,
   and the LLVM backend's debug information is the same typedef over
   the number; the scripts of internal/debugger print the number and
   then its unit, `speed = 2.5 meter/second`. A build without `-g`
   spells the number `dx_f64`, so the code with and without units is
   still the same. Tested by ok/unitc.dx under both backends in
   `TestPrograms` and `TestLLVMBackend` (libm's `hypot` declared over
   `float[m]`, `fabs` passed `b as float`, `cabsf` taking an `@c` struct of
   `f32[m]` fields by value), by err/unitc.dx for the two refusals and
   their edits, by `TestUnitDebug` in internal/cgen (the typedef, the
   field of an `@c` struct declared with it, its description, the IR's
   typedef, and nothing of it without `-g`), and by a local `speed` in
   cmd/deox/testdata/dbgtypes.dx, which `TestGDBValues`,
   `TestGDBLLVMValues`, `TestLLDBValues` and `TestLLDBLLVM` see as
   `speed = 2.5 meter/second`.
6. **`std/units/si`, `units.name`, and a program.** The SI units, the
   constant string, `deox doc` printing units as written; a physics
   example in examples/ written with them. Test: the example's
   selftest under both backends, and its compile time against the same
   program without units.

   *Done.* std/units/si declares the seven base units, a radian, the
   derived units with names, scales from `g` to `h` and `deg`, and
   `g0`, `c` and `G` with their units, all `pub unit`; its tests check
   that derived units are their definitions, that scales are rescaled,
   and the constants. std/units has `units.name`, a `@builtin` the
   checker folds where it is called (`unitName` in
   internal/checker/units.go) to the unit's text as `UnitVec.String`
   writes it, compiled as that string (`Info.Erased`) without
   evaluating its argument; it refuses a number with no unit, a value
   that is not a number, and a `float[U]`, whose function has one
   instance for every unit. `deox doc` lists a package's units,
   `pub unit N = kg * m / s**2`, in its text and HTML (`Package.Units`
   in internal/doc). examples/orbit.dx integrates the ISS's orbit for
   one period and a throw at 45 degrees with a `Vec2[U: unit]`, a
   method generic in a second unit, `mul[V: unit](k: float[V]) ->
   Vec2[U * V]`, rescales and `units.name`. Tested by its selftest under
   both backends in `TestPrograms` and `TestLLVMBackend`; by
   internal/cgen/testdata/orbit_plain.dx, the same program without
   units, which prints the same; by `TestUnitsCompileTime`, which holds
   the example's compile time to that of its twin, about 110 ms against
   106 ms here; and by err/unitname.dx for the refusals. In a value,
   `**` is a power of the number, so an exponent is written
   `s * s` there and `s**2` in a type.

## Open questions

- **`time.Duration`.** As a named type over `int[ns]` it would refuse
  `time.second * time.second` and keep `30 * time.second`.
- **Fractional exponents.** A noise density is in V/√Hz, which integer
  exponents cannot write. Exponents in halves would cover it, at the
  price of a `sqrt` that no longer refuses odd ones.
- **Short names.** `m`, `s` and `g` are also names of locals, which
  hide a unit as any inner name hides an outer one. Whether units are
  written `si.m` by convention is unclear.
- **Units on `decimal.Decimal`.** `Money[U]` covers currencies. A
  library number with products of units would need operators of more
  than one type, which §3.1 refuses.
- **Names of computed units.** `Speed * 2.0` is an unnamed `float[m/s]`;
  keeping the name when the factor has no unit may be what people
  expect.
