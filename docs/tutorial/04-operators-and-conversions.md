# 4. Operators and conversions

```dx file=code/04_operators.dx
fn main() {
    // Integer division truncates toward zero; % keeps the dividend's sign.
    let a = -7
    let b = 2
    print(f"{a / b} {a % b} {7 / b} {7 % b}")

    // Bits.
    let m = 0b1100
    print(f"{m & 0b1010:04b} {m | 0b1010:04b} {m ^ 0b1010:04b} {~m} {1 << 4} {-16 >> 2}")

    // Comparison and logic give a bool.
    print(f"{3 < 5 && !(2 == 3)} {false || 1 >= 1}")

    // Floats never trap.
    let one = 1.0
    let zero = 0.0
    let nan = zero / zero
    print(f"{one / zero} {-one / zero} {nan == nan}")

    // Conversions are calls on the target type.
    let small: u8 = 200
    let big = 300
    let price = 2.9
    print(f"{small as int + 100} {u8.truncate(big)} {u8.saturate(big)} {u8.saturate(-5)}")
    print(f"{price as int} {big as f64 / 7.0:.3f} {true as int} {(a < b) as u64}")

    // Arithmetic that does not trap is asked for by name.
    let sum = u8.checked_add(small, 100)
    print(f"{u8.wrapping_add(small, 100)} {u8.saturating_add(small, 100)} {sum == None}")

    // Constants are exact until they land in a type.
    let k: u8 = 200 + 100 - 100
    let w: int = (1 << 70) >> 68
    print(f"{k} {w}")
}
```

```text output=code/04_operators.dx
-3 -1 3 1
1000 1110 0110 -13 16 -4
true true
inf -inf false
300 44 255 0
2 42.857 1 1
44 255 true
200 4
```

## The operators

From the tightest to the loosest, as in Go with `or` and the ranges
added at the bottom:

| Kind | Operators |
|---|---|
| postfix | `x.f` `t.0` `x[i]` `f(x)` `x?` |
| unary | `-x` `!x` `~x` `<-ch` `ref x` `weak h` |
| conversion | `x as T` |
| multiplicative | `*` `/` `%` `<<` `>>` `&` |
| additive | `+` `-` `\|` `^` |
| comparison | `==` `!=` `<` `<=` `>` `>=` |
| and | `&&` |
| or | `\|\|` |
| range | `..` `..=` |
| fallback | `or` |

Operators on one line bind equally and group from the left, and
operands are evaluated left to right. `&&` and `||` evaluate their
right side only when the left does not decide. There is no `++`, no
ternary `?:`, and an assignment, `+=` included, is a statement, not a
value.

Both operands of an arithmetic or a bitwise operator have the same
type, and so does the result. The count of a shift is the one
exception: it may be any integer type.

## Integers

- `/` truncates toward zero, and `%` is what is left over, with the
  sign of the left operand: `-7 / 2` is -3 and `-7 % 2` is -1.
- `&`, `|`, `^` and `~` work on the bits; `~` is the bitwise not and
  `!` the logical one.
- `<<` shifts left and drops the bits that fall off. `>>` keeps the
  sign of a signed number, so `-16 >> 2` is -4.
- Unary `-` on an unsigned number is an error.

A result that does not fit traps. The program stops with a message
rather than carrying on with a wrong number:

```dx file=code/04_overflow.dx
fn main() {
    let mut x: u8 = 250
    for _ in 0..10 {
        x += 1
    }
    print(f"{x}")
}
```

```text stderr=code/04_overflow.dx
panic: integer overflow in +
  at main.main
```

So do division by zero, `int.min / -1`, and a shift by a negative count
or by the width of the type or more. When wrapping is what you want,
say so: `u8.wrapping_add(a, b)`. `saturating_` clamps to the range,
and `checked_` returns an `Option` that is `None` where the others
would have had to change the answer. Each comes in `add`, `sub` and
`mul`.

## Floats

`f32` and `f64` follow IEEE 754 and never trap: dividing by zero gives
an infinity, `0.0 / 0.0` is NaN, and a NaN is not equal to anything,
itself included, which is how `nan != nan` tests for one. There is no
`%` on floats; `math.fmod` is the remainder. `math` has the rest:
`sqrt`, `floor`, `round`, `sin`, `pow`, and so on.

## Conversions

Nothing converts by itself, not even a `size` to an `int`:

```dx fails=code/04_convert.dx
fn main() {
    let count: size = 3
    let total: int = 10
    print(f"{total / count}")
}
```

```text error
code/04_convert.dx:4:20: mismatched types int and size; there are no implicit conversions, convert one side explicitly
1 error(s)
```

Two exceptions need no conversion, because nothing is converted in
them. A comparison takes any two integer types and compares the
numbers: `i < xs.len()` works for an `int` or an `offset` `i`, and is
true when `i` is negative. And `offset`, the signed partner of `size`,
indexes and slices as a `size` does (a negative one is out of range)
and moves one: `pos + delta` is a `size`, and traps if it would go
below zero.

A conversion names the type you want after `as`. It binds tighter than
arithmetic, so `xs.len() as int - 1` converts the length and then
subtracts, and looser than a sign, so `-n as u8` converts `-n`:

- `x as int` converts any number, and traps if the value does not fit.
  From a float it truncates toward zero, so `2.9 as int` is 2.
- `u8.truncate(x)` keeps the low bits of an integer, and
  `u8.saturate(x)` clamps to the range. Every integer type has both.
  They are calls, not conversions, because they change the value.
- `x as f64` turns an integer into a float, rounding if it must.
- `b as int` of a `bool` is 0 or 1. The way back is a comparison, `n != 0`.
- `r as u32` is a rune's code point and `n as rune` the rune of one.
- A named type converts to what it is declared over and back:
  `t as f64`, `x as Celsius`.

Text is not a conversion: `f"{n}"` makes a string of a number, and
`strings.parse_int(s)` reads one back, as an `Option`.

## Constants

An expression made only of literals is computed by the compiler,
exactly, and only its final value has to fit: `200 + 100 - 100` is a
`u8`, and `(1 << 70) >> 68` an `int`, though `1 << 70` alone fits in
neither. An integer constant divides as integers where an integer is
wanted and as a fraction where a float is. A package-level `let` of a
number is a named constant, compiled to the value itself wherever it is
used.

Next: [control flow](05-control-flow.md).
