# 10. Tests: writing your own

Until now the tests were given. A programmer writes them: a test is
how you say what a function should do, precisely enough for a machine
to check it, today and after every change. This chapter is about
choosing what to test. The tutorial's chapter
[12](../tutorial/12-modules-and-tools.md) tells the full story.

## A worked example

A package is a directory. Here it holds one function:

```dx file=code/10_shipping/shipping.dx
/// cost returns what a parcel costs to send, in cents: 500 up to one
/// kilogram, and 200 more for each kilogram begun after the first.
fn cost(grams: int) -> int {
    if grams <= 1000 { return 500 }
    let extra = (grams - 1000 + 999) / 1000
    return 500 + 200 * extra
}
```

and its tests, in a file whose name ends in `_test.dx`:

```dx file=code/10_shipping/shipping_test.dx
@test fn a_light_parcel_costs_the_base_price() => assert(cost(250) == 500, f"{cost(250)}")

// The edge of a rule is where a mistake hides: test on it, and just past it.
@test fn one_kilogram_is_still_the_base_price() => assert(cost(1000) == 500, f"{cost(1000)}")

@test fn a_gram_more_begins_a_second_kilogram() => assert(cost(1001) == 700, f"{cost(1001)}")

@test fn each_kilogram_begun_adds_200() {
    assert(cost(2000) == 700, f"{cost(2000)}")
    assert(cost(2001) == 900, f"{cost(2001)}")
    assert(cost(5500) == 1500, f"{cost(5500)}")
}
```

- A test is a function marked `@test`. It takes nothing, and it
  passes unless it stops the program.
- `assert(condition, message)` stops the program with the message when
  the condition does not hold. The message is where to put what the
  function really returned.
- A test's name says what it checks. When it fails, the name is the
  first thing you read.
- The rule changes at 1000 grams, so the tests are at 1000 and at
  1001. A mistake in a rule is most often at its edge: `<` written for
  `<=`, a count that is one short.
- `deox test .` runs every test of the package, each in a process of
  its own, and prints a line for each:

```text test=code/10_shipping
ok   a_light_parcel_costs_the_base_price (1ms)
ok   one_kilogram_is_still_the_base_price (1ms)
ok   a_gram_more_begins_a_second_kilogram (1ms)
ok   each_kilogram_begun_adds_200 (1ms)
ok: 4 passed
```

## Exercises

In these exercises you write the tests, and the exercise's tests
grade yours. You write a function that is handed another function and
says whether it works: `checks_abs(abs)` calls `abs` with the numbers
you choose and compares what it returns with what it should. It
returns `true` when every comparison holds.

The grader hands your checker a function that is right, which it must
accept, and several that are wrong, each in a different way, which it
must refuse. A checker that tries one number will accept most of the
wrong ones.

### Exercise 1: abs

Write `checks_abs`. Think of the kinds of number there are for this
function: above zero, below zero, zero itself, small and large.

```dx exercise=code/10_abs
/// checks_abs tests a function that should return the absolute value of
/// a number: the number itself when it is zero or more, and the number
/// without its minus sign otherwise. It returns true when the function
/// passes every test you gave it, and false when it fails one.
fn checks_abs(abs: fn(int) -> int) -> bool {
    panic("todo: checks_abs")
}
```

The tests:

```dx file=code/10_abs/abs_test.dx
// The right function, and four that are wrong, each in its own way.
fn right(n: int) -> int => if n < 0 { -n } else { n }
fn unchanged(n: int) -> int => n
fn negated(n: int) -> int => -n
fn one_for_zero(n: int) -> int => if n == 0 { 1 } else { right(n) }
fn wrong_past_a_hundred(n: int) -> int => if n > 100 || n < -100 { n } else { right(n) }

@test fn accepts_the_right_one() => assert(checks_abs(right), "the right function was refused")

@test fn catches_one_that_changes_nothing() => assert(!checks_abs(unchanged), "abs(n) = n was accepted")

@test fn catches_one_that_always_negates() => assert(!checks_abs(negated), "abs(n) = -n was accepted")

@test fn catches_one_that_is_wrong_for_zero() {
    assert(!checks_abs(one_for_zero), "abs(0) = 1 was accepted")
}

@test fn catches_one_that_is_wrong_for_large_numbers() {
    assert(!checks_abs(wrong_past_a_hundred), "abs(-500) = -500 was accepted")
}
```

### Exercise 2: larger

Write `checks_larger`. The function under test takes two numbers, so
the order you give them in is part of each test.

```dx exercise=code/10_larger
/// checks_larger tests a function that should return the larger of two
/// numbers, and either one when they are equal. It returns true when
/// the function passes every test you gave it, and false when it fails
/// one.
fn checks_larger(larger: fn(int, int) -> int) -> bool {
    panic("todo: checks_larger")
}
```

The tests:

```dx file=code/10_larger/larger_test.dx
fn right(a: int, b: int) -> int => if a > b { a } else { b }
fn the_first(a: int, b: int) -> int => a
fn the_second(a: int, b: int) -> int => b
fn the_smaller(a: int, b: int) -> int => if a < b { a } else { b }
fn zero_when_equal(a: int, b: int) -> int => if a == b { 0 } else { right(a, b) }
fn wrong_below_zero(a: int, b: int) -> int {
    return if a < 0 && b < 0 { the_smaller(a, b) } else { right(a, b) }
}

@test fn accepts_the_right_one() => assert(checks_larger(right), "the right function was refused")

@test fn catches_one_that_returns_its_first() {
    assert(!checks_larger(the_first), "larger(a, b) = a was accepted")
}

@test fn catches_one_that_returns_its_second() {
    assert(!checks_larger(the_second), "larger(a, b) = b was accepted")
}

@test fn catches_one_that_returns_the_smaller() {
    assert(!checks_larger(the_smaller), "the smaller was accepted")
}

@test fn catches_one_that_is_wrong_for_equal_numbers() {
    assert(!checks_larger(zero_when_equal), "larger(4, 4) = 0 was accepted")
}

@test fn catches_one_that_is_wrong_below_zero() {
    assert(!checks_larger(wrong_below_zero), "larger(-2, -9) = -9 was accepted")
}
```

### Exercise 3: leap

Write `checks_leap`. The rule has three parts, and each part has
years that tell a right function from one that forgot it: 2024, 1900
and 2000 are not chosen at random.

```dx exercise=code/10_leap
/// checks_leap tests a function that should say whether a year is a
/// leap year: a year that 4 divides, but not one that 100 divides,
/// unless 400 divides it too. It returns true when the function passes
/// every test you gave it, and false when it fails one.
fn checks_leap(leap: fn(int) -> bool) -> bool {
    panic("todo: checks_leap")
}
```

The tests:

```dx file=code/10_leap/leap_test.dx
fn right(year: int) -> bool => year % 4 == 0 && (year % 100 != 0 || year % 400 == 0)
fn every_four_years(year: int) -> bool => year % 4 == 0
fn never_a_century(year: int) -> bool => year % 4 == 0 && year % 100 != 0
fn never(year: int) -> bool => false
fn always(year: int) -> bool => true
fn the_year_after(year: int) -> bool => right(year - 1)

@test fn accepts_the_right_one() => assert(checks_leap(right), "the right function was refused")

@test fn catches_every_four_years() {
    assert(!checks_leap(every_four_years), "1900 as a leap year was accepted")
}

@test fn catches_never_a_century() {
    assert(!checks_leap(never_a_century), "2000 as no leap year was accepted")
}

@test fn catches_never_and_always() {
    assert(!checks_leap(never), "no leap years at all was accepted")
    assert(!checks_leap(always), "every year a leap year was accepted")
}

@test fn catches_one_that_is_a_year_late() {
    assert(!checks_leap(the_year_after), "2025 as a leap year was accepted")
}
```

### Exercise 4: reverse

Write `checks_reverse`. Some strings are poor tests here: one that
reads the same both ways cannot tell a function that reverses from one
that does nothing.

```dx exercise=code/10_reverse
/// checks_reverse tests a function that should return a string written
/// backwards: "abc" gives "cba". It returns true when the function
/// passes every test you gave it, and false when it fails one.
fn checks_reverse(reverse: fn(string) -> string) -> bool {
    panic("todo: checks_reverse")
}
```

The tests:

```dx file=code/10_reverse/reverse_test.dx
import "strings"

fn right(s: string) -> string => strings.reverse(s)
fn unchanged(s: string) -> string => f"{s}"
fn nothing(s: string) -> string => ""
fn without_the_last(s: string) -> string {
    return if s.len() == 0 { "" } else { strings.reverse(s[..s.len() - 1]) }
}
fn two_swapped(s: string) -> string {
    if s.len() < 2 { return s }
    return strings.reverse(s[..2]) + s[2..]
}

@test fn accepts_the_right_one() => assert(checks_reverse(right), "the right function was refused")

// A word that reads the same both ways cannot catch this one.
@test fn catches_one_that_changes_nothing() {
    assert(!checks_reverse(unchanged), "reverse(s) = s was accepted")
}

@test fn catches_one_that_returns_nothing() {
    assert(!checks_reverse(nothing), "reverse(s) = \"\" was accepted")
}

@test fn catches_one_that_loses_a_letter() {
    assert(!checks_reverse(without_the_last), "a reverse that drops the last letter was accepted")
}

@test fn catches_one_that_swaps_only_two() {
    assert(!checks_reverse(two_swapped), "a reverse of the first two letters alone was accepted")
}
```
