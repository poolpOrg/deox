# 7. Errors

Reading a number from what a person typed can fail, and so can
opening a file or dividing by a count that turned out to be zero. In
deox a function that can fail says so in its result: it returns either
the answer or an error, and the caller cannot take one for the other.
The tutorial's chapter [6](../tutorial/06-structs-enums-errors.md)
tells the full story.

## A worked example

```dx file=code/07_ages.dx
import "strings"

/// What reading an age can fail with.
enum AgeError {
    NotANumber(text: string)
    OutOfRange(age: int)
}

/// message says what went wrong, for a person to read.
fn (e: AgeError) message() -> string {
    return match e {
        NotANumber(text) => f"{text} is not a number"
        OutOfRange(age)  => f"{age} is not an age"
    }
}

/// age reads an age from text: Ok with the number, or Err with the reason.
fn age(text: string) -> Result[int, AgeError] {
    let n = strings.parse_int(text) or return Err(NotANumber(text: text))
    if n < 0 || n > 150 { return Err(OutOfRange(age: n)) }
    return Ok(n)
}

/// next_birthday needs an age first. The ? hands age's error back to the
/// caller, and goes on with the number when there is one.
fn next_birthday(text: string) -> Result[int, AgeError] {
    let now = age(text)?
    return Ok(now + 1)
}

fn main() {
    for text in ["41", "forty", "410"] {
        match next_birthday(text) {
            Ok(n)  => println(f"{text}: turning {n}")
            Err(e) => println(f"{text}: {e.message()}")
        }
    }
    // or gives a value to go on with when there is an error.
    println(f"with a default: {age("unknown") or 18}")
}
```

- `Result[int, AgeError]` is the type of an answer that may be an
  error: `Ok(n)` with the number, or `Err(e)` with what went wrong.
  It is an enum with two cases, and a `match` on it names both.
- The error is an enum of the program's own: one case for each way to
  fail, carrying what a message needs.
- `strings.parse_int(text)` returns an `int?`: `Some(n)`, or `None`
  when the text is not a number. Chapter 4 met `int?` with `largest`.
- `or` takes the value when there is one, and otherwise does what
  follows it: a default, `or 18`, or a way out, `or return Err(...)`.
- `?` after a call takes the answer out of an `Ok` and goes on. On an
  `Err` it returns that error from the function it is in, at once. On
  an `int?` it does the same with `None`.
- A result cannot be left unlooked at: a call whose `Result` is not
  used does not compile.

Built and run, it prints:

```text output=code/07_ages.dx
41: turning 42
forty: forty is not a number
410: 410 is not an age
with a default: 18
```

## Exercises

In these exercises the error's enum is given. A test compares a result
with the one it expects: `divide(7, 0) == Err(MathError.DivideByZero)`.

### Exercise 1: divide

Write `divide`, which refuses to divide by zero, and `percent`, which
uses it: let `?` pass the error on.

```dx exercise=code/07_divide
/// What a division can fail with.
enum MathError {
    DivideByZero
}

/// divide returns a divided by b, and an error when b is zero.
fn divide(a: int, b: int) -> Result[int, MathError] {
    panic("todo: divide")
}

/// percent returns how many hundredths of whole part is: percent(1, 4)
/// is 25. It fails as divide does, when whole is zero.
fn percent(part: int, whole: int) -> Result[int, MathError] {
    panic("todo: percent")
}
```

The tests:

```dx file=code/07_divide/divide_test.dx
@test fn divides() => assert(divide(12, 4) == Ok(3), "divide(12, 4)")

@test fn drops_the_remainder() => assert(divide(7, 2) == Ok(3), "divide(7, 2)")

@test fn refuses_to_divide_by_zero() {
    assert(divide(7, 0) == Err(MathError.DivideByZero), "divide(7, 0)")
}

@test fn a_quarter_is_25_percent() => assert(percent(1, 4) == Ok(25), "percent(1, 4)")

@test fn a_percentage_of_nothing_is_an_error() {
    assert(percent(3, 0) == Err(MathError.DivideByZero), "percent(3, 0)")
}
```

### Exercise 2: port

A port is a number from 1 to 65535 that a network program listens on.
Write `port`, which reads one from text and says which of two things
went wrong when it cannot. Then write `port_or`, which gives a
fallback in place of any error.

```dx exercise=code/07_port
import "strings"

/// What reading a port number can fail with.
enum PortError {
    NotANumber(text: string)
    OutOfRange(port: int)
}

/// port reads a port number from text: a whole number from 1 to 65535.
fn port(text: string) -> Result[int, PortError] {
    panic("todo: port")
}

/// port_or reads a port number from text, and returns fallback when
/// text does not hold one.
fn port_or(text: string, fallback: int) -> int {
    panic("todo: port_or")
}
```

The tests:

```dx file=code/07_port/port_test.dx
@test fn reads_a_port() => assert(port("8080") == Ok(8080), "port(\"8080\")")

@test fn takes_the_first_and_the_last() {
    assert(port("1") == Ok(1), "port(\"1\")")
    assert(port("65535") == Ok(65535), "port(\"65535\")")
}

@test fn a_word_is_not_a_number() {
    assert(port("http") == Err(PortError.NotANumber(text: "http")), "port(\"http\")")
}

@test fn a_number_too_large_or_too_small_is_out_of_range() {
    assert(port("70000") == Err(PortError.OutOfRange(port: 70000)), "port(\"70000\")")
    assert(port("0") == Err(PortError.OutOfRange(port: 0)), "port(\"0\")")
}

@test fn the_fallback_stands_in_for_an_error() {
    assert(port_or("8080", 80) == 8080, f"{port_or("8080", 80)}")
    assert(port_or("http", 80) == 80, f"{port_or("http", 80)}")
    assert(port_or("70000", 80) == 80, f"{port_or("70000", 80)}")
}
```

### Exercise 3: sum

Write `number`, which reads a whole number from a text, and `sum`,
which adds up a list of texts. The first text that is not a number
ends the sum with its error: `?` in the loop does that.

```dx exercise=code/07_sum
import "strings"

/// What adding up a list of texts can fail with: the text that is not a
/// number.
enum SumError {
    NotANumber(text: string)
}

/// number reads a whole number from text.
fn number(text: string) -> Result[int, SumError] {
    panic("todo: number")
}

/// sum adds up the numbers the texts hold, and stops with an error at
/// the first text that does not hold one.
fn sum(texts: []string) -> Result[int, SumError] {
    panic("todo: sum")
}
```

The tests:

```dx file=code/07_sum/sum_test.dx
@test fn reads_a_number() => assert(number("42") == Ok(42), "number(\"42\")")

@test fn refuses_a_word() {
    assert(number("many") == Err(SumError.NotANumber(text: "many")), "number(\"many\")")
}

@test fn adds_them_up() => assert(sum(["1", "20", "300"]) == Ok(321), "sum of 1, 20 and 300")

@test fn nothing_adds_up_to_zero() => assert(sum([string][]) == Ok(0), "sum of nothing")

@test fn stops_at_the_first_that_is_not_a_number() {
    assert(sum(["1", "two", "3", "four"]) == Err(SumError.NotANumber(text: "two")), "sum of 1, two, 3 and four")
}
```

### Exercise 4: find

An answer that may be absent is not an error: it is an `int?` or a
`string?`. Write `position`, which finds a name in a list, and
`after`, which uses it to return the name that follows.

```dx exercise=code/07_find
/// position returns where wanted is in names, counting from 0, and None
/// when it is not there.
fn position(names: []string, wanted: string) -> int? {
    panic("todo: position")
}

/// after returns the name that follows wanted in names, and None when
/// wanted is not there or is the last.
fn after(names: []string, wanted: string) -> string? {
    panic("todo: after")
}
```

The tests:

```dx file=code/07_find/find_test.dx
@test fn finds_where_a_name_is() {
    assert(position(["ada", "grace", "edsger"], "grace") == Some(1), "position of grace")
    assert(position(["ada", "grace", "edsger"], "ada") == Some(0), "position of ada")
}

@test fn a_name_not_there_has_no_position() {
    assert(position(["ada", "grace"], "alan") == None, "position of alan")
}

@test fn finds_the_name_after() {
    assert(after(["ada", "grace", "edsger"], "grace") == Some("edsger"), "after grace")
}

@test fn nothing_follows_the_last() => assert(after(["ada", "grace"], "grace") == None, "after the last")

@test fn nothing_follows_a_name_not_there() {
    assert(after(["ada", "grace"], "alan") == None, "after alan")
}
```
