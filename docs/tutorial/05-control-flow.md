# 5. Control flow

```dx file=code/05_control.dx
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

fn report() {
    onexit println("3. deferred: runs as report returns")
    println("1. first")
    {
        onexit println("2. deferred: runs as the inner block ends")
    }
}

fn main() {
    // if and else, as a statement and as a value.
    let t = 31
    if t > 30 {
        println("hot")
    } else if t < 10 {
        println("cold")
    } else {
        println("mild")
    }
    let sign = if t < 0 { "-" } else { "+" }

    // for over a range: 0..5 stops before 5, 1..=5 includes it.
    let mut total = 0
    for i in 0..5 { total += i * i }
    let mut fact = 1
    for i in 1..=5 { fact *= i }
    println(f"{sign} {total} {fact}")

    // for over a collection.
    for v in [-4, 0, 2, 50, 1000] { println(f"{v} is {classify(v)}") }
    let mut stock = [string, int]{}
    stock["pear"] = 3
    stock["fig"] = 0
    let mut out = 0
    for (_, count) in stock {
        if count == 0 { out += 1 }
    }
    println(f"{out} out of stock")

    // while, loop, break and continue.
    let mut x = 27
    let mut steps = 0
    while x != 1 {
        x = if x % 2 == 0 { x / 2 } else { 3 * x + 1 }
        steps += 1
    }
    let mut odd = 0
    for i in 0..10 {
        if i % 2 == 0 { continue }
        odd += i
    }
    let mut countdown = 3
    loop {
        if countdown == 0 { break }
        countdown -= 1
    }
    println(f"27 reaches 1 in {steps} steps; odd sum {odd}; countdown {countdown}")

    // A label lets break and continue reach an outer loop.
    let mut found = (0, 0)
    search:
    for i in 2..10 {
        for j in 2..10 {
            if i * j == 42 {
                found = (i, j)
                break search
            }
        }
    }
    println(f"{found.0} * {found.1} = 42")

    // if let and while let take an Option apart.
    let mut stack = [int][]
    for v in [1, 2, 3] { stack.push(v) }
    if let Some(top) = stack.last() { println(f"top is {top}") }
    let mut popped = 0
    while let Some(v) = stack.pop() { popped += v }
    println(f"popped {popped}, {stack.len()} left")

    report()
}
```

```text output=code/05_control.dx
hot
+ 30 120
-4 is negative
0 is zero
2 is small
50 is medium
1000 is large
1 out of stock
27 reaches 1 in 111 steps; odd sum 25; countdown 0
6 * 7 = 42
top is 3
popped 6, 0 left
1. first
2. deferred: runs as the inner block ends
3. deferred: runs as report returns
```

## if

`if`, `while` and `for` take no parentheses around the condition, and
their body is a block in braces. The condition is a `bool`. An `else`
may follow, and `else if` chains.

A body that is one statement may be written after `=>` instead, as a
function's may (chapter 2): `if n < 0 => return "neg"`,
`for x in xs => total += x`, `while n > 0 => n -= 1`, and
`if c => a() else => b()`. What follows `=>` is an expression, an
assignment, a send, or another `if` or loop,
`for x in xs => for y in ys => f(x, y)`; a `let` or anything longer
takes the braces. `deox fmt` keeps whichever form you wrote.

Used where a value is wanted, `if` is an expression and must have an
`else`: `let sign = if t < 0 { "-" } else { "+" }`. Each branch yields
the value of its last expression. A function's block is not such a
place, so `return` is always written in one.

## for

`for` walks something:

- `0..5` counts 0 to 4 and `1..=5` 1 to 5. A range whose end is below
  its start runs no rounds. The variable has the type of the bounds, so
  `for i in 0..xs.len()` gives an `int`.
- An array, a slice or a `List` gives each element, borrowed.
- A `Map` gives `(key, value)` pairs and a `Set` its members, in no
  fixed order; `_` skips what is not needed.
- A channel gives each value received until it is closed (chapter 11).
- Anything with a `next()` method that returns an `Option` gives what
  `next` returns, until `None` (chapter 8).

The loop variable is new in each round and cannot be assigned. While
the loop runs, what it walks is read-only (chapter 7 says why).

## while and loop

`while cond { }` runs as long as the condition holds, and `loop { }`
until a `break`. `break` leaves the innermost loop and `continue` starts
its next round. A loop is not a value, and `break` carries none.

A label names a loop, on the line above it, so that `break` and
`continue` can reach past the inner one: `break search` above leaves
both loops at once.

## match

`match` compares a value with patterns, top to bottom, and runs the arm
of the first that fits:

- `1 | 2 | 3` is any of them, `4..=99` a range, and `_` anything;
- a name matches anything and binds the value to it;
- `x if x < 0` adds a guard: the arm is taken when the pattern matches
  and the condition holds, and the arms below are tried when it does
  not.

A `match` must cover every value, which the compiler checks. An arm
with a guard covers nothing, since its guard may be false, so a match
on a number ends with `_` or a name. Like `if`, a `match` is a value
where one is wanted. Chapter 6 uses it to take enums apart, which is
what it is mostly for.

## if let and while let

`if let Some(top) = stack.last() { }` runs the block when the pattern
matches, with `top` bound; an `else` may follow. `while let` goes round
for as long as it matches, which makes `while let Some(v) =
stack.pop()` drain a list.

## onexit and onerror

`onexit` runs a statement when the block it is written in ends, however
it ends: falling off the end, `return`, `break`, `?`, or a panic. Two
in one block run in the reverse of the order they were written, which
is the order to undo things in. The statement is run as written at
that moment, so it sees the values of its variables then, not when the
`onexit` was reached. `onerror` runs only when the block ends through
an error (chapter 6).

```dx fragment
let f = os.open(path)?
onexit f.close()
```

Next: [structs, enums, match and errors](06-structs-enums-errors.md).
