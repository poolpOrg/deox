# 9. Generics and interfaces

```dx file=code/09_generics.dx
interface Scored {
    fn score() -> int
    fn name() -> string
}

struct Player : Scored {
    nick: string
    points: int
}

fn (p: Player) score() -> int => p.points
fn (p: Player) name() -> string => p.nick

struct Team {
    members: List[Player]
}

// Team never claims Scored. It has the methods, so it satisfies it.
fn (t: Team) score() -> int {
    let mut total = 0
    for m in t.members { total += m.points }
    return total
}

fn (t: Team) name() -> string => f"team of {t.members.len()}"

// Generic over any Scored type; compiled once per type it is used with.
// Keeping one of the elements copies it, which asks copyable of T: the
// compiler reads that from the body, so only the interface is written.
fn best[T: Scored](xs: []T) -> Option[T] {
    let mut top: Option[T] = None
    for x in xs {
        let better = match top {
            Some(t) => x.score() > t.score()
            None    => true
        }
        if better { top = Some(x) }
    }
    return top
}

// A generic type: a stack of anything.
struct Stack[T] {
    items: List[T]
}

fn (s: mut Stack[T]) push(x: T) => s.items.push(x)
fn (s: mut Stack[T]) pop() -> Option[T] => s.items.pop()

// Comparing a T with > asks ordered, and keeping one asks copyable:
// both read from the body.
fn largest[T](xs: []T) -> Option[T] {
    if xs.len() == 0 { return None }
    let mut m = xs[0]
    for x in xs {
        if x > m { m = x }
    }
    return Some(m)
}

fn main() {
    let players = [Player{ nick: "ada", points: 31 }, Player{ nick: "grace", points: 47 }]
    if let Some(p) = best(players) { println(f"best player: {p.name()}") }

    println(f"{largest([3, 9, 4]) or 0} {largest(["pear", "apple"]) or ""}")

    let mut s = Stack[string]{ items: [] }
    s.push("first")
    s.push("second")
    println(s.pop() or "empty")

    // An interface is also a type: different types behind it, dispatch at run time.
    let mut all = [Scored][]
    all.push(Player{ nick: "edsger", points: 12 })
    all.push(Team{ members: [] })
    for x in all { println(f"{x.name()}: {x.score()}") }
}
```

```text output=code/09_generics.dx
best player: grace
9 pear
second
edsger: 12
team of 0: 0
```

## Interfaces

An `interface` is a set of methods. A type satisfies it by having them:
`Team` never mentions `Scored` and still is one, as in Go. A struct may
also claim an interface, `struct Player : Scored`, and then the compiler
checks the claim where the struct is declared rather than at its first
use.

## Generic functions and types

Type parameters go in square brackets: `fn best[T: Scored](...)`,
`struct Stack[T]`, `List[int]`. The bound after the colon is what the
function may do with a `T`. A generic function is compiled once for
each type it is used with, so there is no run-time cost, and the type
arguments are inferred at the call: `best(players)`.

In a `pub` function, a bare `T` can only be moved, and anything more is
asked for in the bound. A private function leaves the built-in bounds
below unwritten: the compiler reads them from its body, and one
written there is an error whose fix removes it. An interface bound,
`T: Scored`, is written either way. `deox explain` lists what each
body asks.

```dx fails=code/09_bound.dx
pub fn is_sorted[T](xs: []T) -> bool {
    for i in 1..xs.len() {
        if xs[i - 1] > xs[i] { return false }
    }
    return true
}

fn main() => println(f"{is_sorted([3, 9, 4])}")
```

```text error
code/09_bound.dx:3:22: cannot order values of type T with >; bound it: [T: ordered]
1 error(s)
```

The built-in bounds are `copyable`, `equatable`, `ordered`, `hashable`,
`numeric`, `shareable` (may cross to another task) and `trivial` (plain
bits). Bounds join with `+`: `[T: Scored + copyable]`. A `Map` key is
`hashable + equatable`.

The compiler works out which of these a struct or an enum has from its
fields. There is nothing to derive or implement by hand.

## An interface as a type

`List[Scored]` holds values of different types behind the interface,
and the method is found at run time. This is a Go interface value or a
Rust `Box<dyn Trait>`. Use a generic function when the type is known at
the call, and an interface value when a collection has to mix types.

## Closures

A function value has a type such as `fn(int) -> bool`. A named function
can be passed wherever one is wanted: `names.sort(by_length)`. A closure
captures the variables it uses; whether it borrows or takes them follows
from how it is used. One passed to a call that returns before the
closure could escape borrows. One that is stored or spawned as a task
moves what it captures, which chapter 11 comes back to.

Next: [handles](10-handles.md).
