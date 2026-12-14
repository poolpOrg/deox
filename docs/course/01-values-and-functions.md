# 1. Values, functions and printing

A program is a set of functions, and `main` is the one that runs
first. A function takes values, computes a value from them and returns
it. This chapter writes small functions and calls them. The tutorial's
chapters [1](../tutorial/01-install-and-hello.md) and
[2](../tutorial/02-the-basics.md) tell the full story.

## A worked example

```dx file=code/01_hello_name.dx
/// greeting returns the line main prints for a name.
fn greeting(name: string) -> string => f"hello, {name}"

/// seconds_in returns how many seconds there are in so many hours.
fn seconds_in(hours: int) -> int => hours * 60 * 60

fn main() {
    let name = "Ada"
    println(greeting(name))
    let hours = 2
    println(f"{hours} hours is {seconds_in(hours)} seconds")
}
```

- `let name = "Ada"` binds a name to a value. A `let` is bound once;
  chapter 2 brings `let mut`, which can change.
- `fn greeting(name: string) -> string` says what the function takes
  (a `string` called `name`) and what it returns (a `string`). The
  compiler holds every call to that.
- `return` ends the function and hands back its value.
- `f"..."` is a string with values put in it: whatever is between the
  braces is computed and written in its place.
- `println` writes a line to the screen.

Built and run, it prints:

```text output=code/01_hello_name.dx
hello, Ada
2 hours is 7200 seconds
```

## Exercises

Each exercise is a directory of its own. It holds a file to finish,
where every function you write says `panic("todo")` for now, and a
file of tests, which is where the exercise is stated exactly. Run the
tests from the exercise's directory:

```text fragment
deox test .
```

On the website, the button under an exercise opens it in the
playground, where **Run the tests** does the same with nothing to
install.

Each test that passes is a point. At the start every test fails and
says which function is left to write. Edit the functions until every
line says `ok`. Do not change the tests: they are what grades you.

A function that returns a value is easier to test than one that
prints, which is why the exercises return strings and leave the
printing to `main`.

### Exercise 1: greet

Write `greet`, which returns `"hello, "` followed by the name it is
given.

```dx exercise=code/01_greet
/// greet returns the greeting for name: "hello, " followed by the name.
fn greet(name: string) -> string {
    panic("todo: greet")
}
```

The tests:

```dx file=code/01_greet/greet_test.dx
@test fn greets_a_name() => assert(greet("Ada") == "hello, Ada", greet("Ada"))

@test fn greets_the_world() => assert(greet("world") == "hello, world", greet("world"))

@test fn keeps_the_name_as_written() {
    assert(greet("grace HOPPER") == "hello, grace HOPPER", greet("grace HOPPER"))
}
```

### Exercise 2: clock

Write `split`, which takes a number of seconds and returns two values:
the whole minutes in it and the seconds left over. Then write `clock`,
which uses `split` to say how long that is: `clock(125)` is
`"2 min 5 s"`.

`/` between two `int` values divides and drops the remainder, and `%`
gives the remainder. A function returns two values as a pair,
`(a, b)`, and `let (m, s) = split(125)` takes the pair apart.

```dx exercise=code/01_clock
/// split returns the whole minutes in seconds, and the seconds left over.
fn split(seconds: int) -> (int, int) {
    panic("todo: split")
}

/// clock says how long seconds is in minutes and seconds: 125 is
/// "2 min 5 s".
fn clock(seconds: int) -> string {
    panic("todo: clock")
}
```

The tests:

```dx file=code/01_clock/clock_test.dx
@test fn splits_whole_minutes() {
    let (m, s) = split(120)
    assert(m == 2 && s == 0, f"split(120) is ({m}, {s})")
}

@test fn splits_with_seconds_left() {
    let (m, s) = split(125)
    assert(m == 2 && s == 5, f"split(125) is ({m}, {s})")
}

@test fn splits_less_than_a_minute() {
    let (m, s) = split(59)
    assert(m == 0 && s == 59, f"split(59) is ({m}, {s})")
}

@test fn says_minutes_and_seconds() {
    assert(clock(125) == "2 min 5 s", clock(125))
    assert(clock(3600) == "60 min 0 s", clock(3600))
}
```
