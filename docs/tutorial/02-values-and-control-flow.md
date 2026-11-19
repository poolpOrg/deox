# 2. Values, types and control flow

One program shows most of it:

```aj file=code/02_values.aj
fn classify(n: int) -> string {
    if n == 0 {
        return "zero"
    }
    return match n {
        x if x < 0 => "negative"
        1 | 2 | 3  => "small"
        4..=99     => "medium"
        _          => "large"
    }
}

fn main() {
    let limit = 5  // immutable, inferred int
    var total = 0  // mutable
    for i in 0..limit {
        total += i * i
    }
    print(f"sum of squares below {limit}: {total}")

    let ratio = 2.0 / 3.0  // f64
    let small: u8 = 200
    let wide = int(small) + 100  // a conversion is a call
    let wrapped = u8.wrapping_add(small, 100)
    print(f"{ratio:.3f} {wide} {wrapped} {255:08b} {0xff_ff}")

    let pair = (3, "three")  // a tuple
    let (n, word) = pair
    print(f"{n} is spelled {word}")

    var x = 27
    var steps = 0
    while x != 1 {
        x = if x % 2 == 0 { x / 2 } else { 3 * x + 1 }
        steps += 1
    }
    print(f"27 reaches 1 in {steps} steps")

    for v in [-4, 0, 2, 50, 1000] {
        print(f"{v} is {classify(v)}")
    }

    var countdown = 3
    loop {
        if countdown == 0 { break }
        countdown -= 1
    }
}
```

```text output=code/02_values.aj
sum of squares below 5: 30
0.667 300 44 11111111 65535
3 is spelled three
27 reaches 1 in 111 steps
-4 is negative
0 is zero
2 is small
50 is medium
1000 is large
```

## Bindings

`let` binds a name once. `var` binds one that may be assigned again.
The type is inferred from the value, or written after a colon:
`let small: u8 = 200`. Types always follow names, in parameters too:
`fn classify(n: int) -> string`.

## Numbers

`int` is 64 bits and signed. `size` is the unsigned type of lengths and
indices, and `offset` its signed twin. The sized types are `i8` to
`i128`, `u8` to `u128`, `f32` and `f64`. A literal takes its type from
where it is used; `0xff`, `0o755`, `0b1010` and `1_000_000` are all
integers.

Nothing converts by itself. Mixing two integer types is an error:

```aj fails=code/02_convert.aj
fn main() {
    let count: size = 3
    let total: int = 10
    print(f"{total / count}")
}
```

```text error
code/02_convert.aj:4:20: mismatched types int and size; there are no implicit conversions, convert one side explicitly
1 error(s)
```

A conversion is a call on the type. `int(count)` converts and panics if
the value does not fit. `u8.truncate(x)` keeps the low bits and
`u8.saturate(x)` clamps.

Arithmetic that overflows is not silent either. This program compiles:

```aj file=code/02_overflow.aj
fn main() {
    var x: u8 = 250
    for _ in 0..10 {
        x += 1
    }
    print(f"{x}")
}
```

and stops when `x` passes 255:

```text stderr=code/02_overflow.aj
panic: integer overflow in +
  at main.main
```

When wrapping is what you want, ask for it:
`u8.wrapping_add(small, 100)` above gave 44. There are `wrapping_`,
`saturating_` and `checked_` forms of `add`, `sub` and `mul`.

## Control flow

`if`, `while` and `for` take no parentheses and always take braces.
`loop` repeats until a `break`. `for i in 0..n` counts from 0 to `n - 1`;
`0..=n` includes `n`. `for x in xs` walks a collection.

`if` and `match` are expressions when they are used as values:
`x = if x % 2 == 0 { x / 2 } else { 3 * x + 1 }`. There is no ternary
operator, and no `++`.

`match` compares a value against patterns, top to bottom. `1 | 2 | 3`
is an alternative, `4..=99` a range, `_` anything, and a name binds the
value. An arm may add a condition after its pattern, `x if x < 0`: the
arm is taken when the pattern matches and the condition holds, and the
arms below are tried when it does not. A `match` must cover every case,
and an arm with a condition covers none, so on a number it ends with
`_` or a name.

A function body is not a value position: `return` is always written.

## Strings and tuples, briefly

A string literal is `"..."`. `f"..."` interpolates any expression in
braces and takes a format after a colon: `{ratio:.3f}`, `{255:08b}`.
`{{` is a literal brace.

A tuple groups values without naming them. `let (n, word) = pair`
takes one apart, and `pair.0` is its first element.

Next: [structs, enums, match and errors](03-structs-enums-errors.md).
