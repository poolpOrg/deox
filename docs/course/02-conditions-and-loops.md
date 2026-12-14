# 2. Conditions and loops

A program decides and repeats. `if` runs a block when a condition
holds, `for` runs one for each value of a range or a list, and `while`
runs one for as long as a condition holds. The tutorial's chapter
[5](../tutorial/05-control-flow.md) tells the full story.

## A worked example

```dx file=code/02_weather.dx
/// describe says how a temperature in degrees Celsius feels.
fn describe(celsius: int) -> string {
    if celsius < 0 {
        return "freezing"
    } else if celsius < 15 {
        return "cold"
    } else if celsius < 25 {
        return "mild"
    }
    return "hot"
}

/// total adds the whole numbers from 1 to n.
fn total(n: int) -> int {
    let mut sum = 0
    for i in 1..=n { sum += i }
    return sum
}

/// halvings counts how many times n is halved before it reaches 1.
fn halvings(n: int) -> int {
    let mut left = n
    let mut count = 0
    while left > 1 {
        left = left / 2
        count += 1
    }
    return count
}

fn main() {
    for t in [-5, 10, 20, 30] { println(f"{t} degrees is {describe(t)}") }
    println(f"1 to 100 add up to {total(100)}")
    println(f"1000 is halved {halvings(1000)} times")
}
```

- `if celsius < 0 { ... } else if ... { ... }` tries each condition
  in turn and runs the first block whose condition holds. The
  condition has no parentheses around it. A body of one statement may
  go after `=>` in place of the braces, `if n < 0 => return 0`; this
  course writes the braces.
- A condition is a `bool`, `true` or `false`. `<`, `<=`, `==`, `!=`,
  `>=` and `>` compare; `&&` is and, `||` is or, `!` is not.
- `let mut sum = 0` binds a name that can change. A plain `let` cannot:
  the compiler refuses an assignment to it.
- `for i in 1..=n` runs its block with `i` at 1, 2 and so on up to
  `n`. `1..n` stops one short, before `n`.
- `sum += i` adds `i` to `sum`. `-=`, `*=` and `/=` do the same with
  their operation.
- `while left > 1` runs its block again and again until the condition
  no longer holds.
- `for t in [-5, 10, 20, 30]` runs its block once for each value of a
  list, which chapter 4 comes back to.

Built and run, it prints:

```text output=code/02_weather.dx
-5 degrees is freezing
10 degrees is cold
20 degrees is mild
30 degrees is hot
1 to 100 add up to 5050
1000 is halved 9 times
```

## Exercises

### Exercise 1: sign

Write `sign`, which says whether a number is `"negative"`, `"zero"`
or `"positive"`.

```dx exercise=code/02_sign
/// sign says whether n is "negative", "zero" or "positive".
fn sign(n: int) -> string {
    panic("todo: sign")
}
```

The tests:

```dx file=code/02_sign/sign_test.dx
@test fn below_zero_is_negative() => assert(sign(-7) == "negative", sign(-7))

@test fn zero_is_zero() => assert(sign(0) == "zero", sign(0))

@test fn above_zero_is_positive() => assert(sign(12) == "positive", sign(12))
```

### Exercise 2: fizzbuzz

Write `fizzbuzz`. For a multiple of 3 it returns `"fizz"`, for a
multiple of 5 `"buzz"`, for a multiple of both `"fizzbuzz"`, and for
any other number the number itself, as a string: `f"{n}"`.

`n % 3` is what is left when `n` is divided by 3, so `n % 3 == 0`
holds for a multiple of 3. Mind the order of the conditions: 15 is a
multiple of 3, too.

```dx exercise=code/02_fizzbuzz
/// fizzbuzz returns "fizz" for a multiple of 3, "buzz" for a multiple of
/// 5, "fizzbuzz" for a multiple of both, and the number itself otherwise.
fn fizzbuzz(n: int) -> string {
    panic("todo: fizzbuzz")
}
```

The tests:

```dx file=code/02_fizzbuzz/fizzbuzz_test.dx
@test fn a_multiple_of_three_is_fizz() {
    assert(fizzbuzz(3) == "fizz", fizzbuzz(3))
    assert(fizzbuzz(9) == "fizz", fizzbuzz(9))
}

@test fn a_multiple_of_five_is_buzz() {
    assert(fizzbuzz(5) == "buzz", fizzbuzz(5))
    assert(fizzbuzz(20) == "buzz", fizzbuzz(20))
}

@test fn a_multiple_of_both_is_fizzbuzz() {
    assert(fizzbuzz(15) == "fizzbuzz", fizzbuzz(15))
    assert(fizzbuzz(60) == "fizzbuzz", fizzbuzz(60))
}

@test fn any_other_number_is_itself() {
    assert(fizzbuzz(1) == "1", fizzbuzz(1))
    assert(fizzbuzz(22) == "22", fizzbuzz(22))
}
```

### Exercise 3: multiples

Write `sum_of_multiples`, which adds every number from 1 up to a
limit, the limit left out, that is a multiple of 3 or of 5. Below 10
those are 3, 5, 6 and 9, which add up to 23.

```dx exercise=code/02_multiples
/// sum_of_multiples adds the numbers from 1 up to, and not including,
/// limit that are multiples of 3 or of 5.
fn sum_of_multiples(limit: int) -> int {
    panic("todo: sum_of_multiples")
}
```

The tests:

```dx file=code/02_multiples/multiples_test.dx
@test fn below_ten_is_23() => assert(sum_of_multiples(10) == 23, f"{sum_of_multiples(10)}")

@test fn the_limit_is_left_out() => assert(sum_of_multiples(16) == 60, f"{sum_of_multiples(16)}")

@test fn a_multiple_of_both_counts_once() {
    assert(sum_of_multiples(31) == 225, f"{sum_of_multiples(31)}")
}

@test fn nothing_below_three() => assert(sum_of_multiples(3) == 0, f"{sum_of_multiples(3)}")
```

### Exercise 4: collatz

Take a number. If it is even, halve it; if it is odd, multiply it by 3
and add 1. Do it again with the result, and again, until you reach 1.
From 6 the numbers are 3, 10, 5, 16, 8, 4, 2 and 1: eight steps.
Nobody has proved that every number gets to 1, and nobody has found
one that does not.

Write `steps`, which counts the steps from a number down to 1.

```dx exercise=code/02_collatz
/// steps counts the steps from n down to 1, where a step halves an even
/// number and turns an odd number n into 3 * n + 1.
fn steps(n: int) -> int {
    panic("todo: steps")
}
```

The tests:

```dx file=code/02_collatz/collatz_test.dx
@test fn one_is_there_already() => assert(steps(1) == 0, f"{steps(1)}")

@test fn a_power_of_two_only_halves() => assert(steps(16) == 4, f"{steps(16)}")

@test fn six_takes_eight_steps() => assert(steps(6) == 8, f"{steps(6)}")

@test fn twenty_seven_takes_a_while() => assert(steps(27) == 111, f"{steps(27)}")
```
