# 5. Structs and methods

A struct puts values that belong together under one name: the width
and the height of a rectangle, the owner and the balance of an
account. A method is a function that belongs to a type and is called
on a value of it. The tutorial's chapter
[6](../tutorial/06-structs-enums-errors.md) tells the full story.

## A worked example

```dx file=code/05_rectangle.dx
/// A rectangle, by its width and its height.
struct Rect {
    width: int
    height: int
}

/// area is a method: it reads the rectangle it is called on.
fn (r: Rect) area() -> int => r.width * r.height

/// is_square says whether the sides are the same.
fn (r: Rect) is_square() -> bool => r.width == r.height

/// grow changes the rectangle it is called on, which mut allows.
fn (r: mut Rect) grow(by: int) {
    r.width += by
    r.height += by
}

fn main() {
    let mut room = Rect{ width: 4, height: 3 }
    println(f"{room} has area {room.area()}")
    room.grow(1)
    println(f"grown by 1: {room.width} by {room.height}, area {room.area()}")
    let tile = Rect{ width: 2, height: 2 }
    println(f"a square tile: {tile.is_square()}, a square room: {room.is_square()}")
}
```

- `struct Rect { ... }` declares a type with two fields, each with
  its name and its type.
- `Rect{ width: 4, height: 3 }` makes a value of it. Every field is
  given, by name.
- `room.width` reads a field, and `room.width = 5` changes it when
  `room` was bound with `let mut`.
- `fn (r: Rect) area() -> int` is a method of `Rect`: the value it is
  called on comes first, in parentheses of its own, and the call is
  written `room.area()`.
- A method whose receiver is `r: mut Rect` may change the value it is
  called on. `room.grow(1)` needs `room` to be a `let mut`.
- `{room}` in a string writes a struct with its fields, which is
  enough to see what a test compared. Two structs are equal, `==`,
  when their fields are.
- `println` writes a line. From here on the course writes it where
  the earlier chapters wrote `print`.

Built and run, it prints:

```text output=code/05_rectangle.dx
Rect{width: 4, height: 3} has area 12
grown by 1: 5 by 4, area 20
a square tile: true, a square room: false
```

## Exercises

In these exercises the struct is given, and you write its methods.

### Exercise 1: point

Write two methods of `Point`. `moved` returns a new point, so many
steps to the right and so many up; it does not change the one it is
called on. `distance` counts the steps between two points along the
lines of the grid: from (0, 0) to (3, 4) is 7. A distance is never
below zero, whichever point is further.

```dx exercise=code/05_point
/// A point on a grid.
struct Point {
    x: int
    y: int
}

/// moved returns the point dx to the right of p and dy above it.
fn (p: Point) moved(dx: int, dy: int) -> Point {
    panic("todo: moved")
}

/// distance counts the steps from p to q along the grid's lines: the
/// steps across plus the steps up or down.
fn (p: Point) distance(q: Point) -> int {
    panic("todo: distance")
}
```

The tests:

```dx file=code/05_point/point_test.dx
@test fn moves_right_and_up() {
    let p = Point{ x: 1, y: 2 }
    assert(p.moved(3, 4) == Point{ x: 4, y: 6 }, f"{p.moved(3, 4)}")
}

@test fn moves_left_and_down() {
    let p = Point{ x: 1, y: 2 }
    assert(p.moved(-2, -5) == Point{ x: -1, y: -3 }, f"{p.moved(-2, -5)}")
}

@test fn counts_the_steps() {
    let home = Point{ x: 0, y: 0 }
    assert(home.distance(Point{ x: 3, y: 4 }) == 7, f"{home.distance(Point{ x: 3, y: 4 })}")
}

@test fn a_distance_is_never_below_zero() {
    let p = Point{ x: 5, y: 1 }
    assert(p.distance(Point{ x: 2, y: 6 }) == 8, f"{p.distance(Point{ x: 2, y: 6 })}")
    assert(p.distance(p) == 0, f"{p.distance(p)}")
}
```

### Exercise 2: counter

Write the two methods of a counter. Both change the counter they are
called on, so their receiver is `mut`. `reset` also returns the count
it had.

```dx exercise=code/05_counter
/// A counter, as a doorman holds: it counts up, and can be set back.
struct Counter {
    count: int
}

/// click adds one to the count.
fn (c: mut Counter) click() => panic("todo: click")

/// reset sets the count back to zero, and returns what it was.
fn (c: mut Counter) reset() -> int {
    panic("todo: reset")
}
```

The tests:

```dx file=code/05_counter/counter_test.dx
@test fn a_click_counts_one() {
    let mut c = Counter{ count: 0 }
    c.click()
    assert(c.count == 1, f"{c.count}")
}

@test fn clicks_add_up() {
    let mut c = Counter{ count: 40 }
    c.click()
    c.click()
    assert(c.count == 42, f"{c.count}")
}

@test fn reset_gives_the_count_back() {
    let mut c = Counter{ count: 7 }
    assert(c.reset() == 7, "reset() of a counter at 7")
}

@test fn reset_starts_again_from_zero() {
    let mut c = Counter{ count: 7 }
    discard c.reset()
    c.click()
    assert(c.count == 1, f"{c.count}")
}
```

### Exercise 3: account

Write three methods of `Account`. `withdraw` refuses to take more than
the account holds: it returns `false` and leaves the balance alone.
`summary` writes the balance in whole units and cents; `{n:02}` in a
string writes a number with at least two digits, `05` for 5.

```dx exercise=code/05_account
/// A bank account: whose it is, and what is in it, in cents.
struct Account {
    owner: string
    cents: int
}

/// deposit puts cents into the account.
fn (a: mut Account) deposit(cents: int) => panic("todo: deposit")

/// withdraw takes cents out and says true, or, when the account holds
/// less than that, takes nothing and says false.
fn (a: mut Account) withdraw(cents: int) -> bool {
    panic("todo: withdraw")
}

/// summary says whose account it is and what it holds: "Ada: 12.05".
fn (a: Account) summary() -> string {
    panic("todo: summary")
}
```

The tests:

```dx file=code/05_account/account_test.dx
@test fn a_deposit_adds() {
    let mut a = Account{ owner: "Ada", cents: 1000 }
    a.deposit(250)
    assert(a.cents == 1250, f"{a.cents}")
}

@test fn a_withdrawal_takes() {
    let mut a = Account{ owner: "Ada", cents: 1000 }
    assert(a.withdraw(400), "withdraw(400) from 1000 said false")
    assert(a.cents == 600, f"{a.cents}")
}

@test fn the_whole_balance_can_go() {
    let mut a = Account{ owner: "Ada", cents: 1000 }
    assert(a.withdraw(1000), "withdraw(1000) from 1000 said false")
    assert(a.cents == 0, f"{a.cents}")
}

@test fn too_much_takes_nothing() {
    let mut a = Account{ owner: "Ada", cents: 1000 }
    assert(!a.withdraw(1001), "withdraw(1001) from 1000 said true")
    assert(a.cents == 1000, f"{a.cents}")
}

@test fn the_summary_has_two_digits_of_cents() {
    assert(Account{ owner: "Ada", cents: 1205 }.summary() == "Ada: 12.05", Account{ owner: "Ada", cents: 1205 }.summary())
    assert(Account{ owner: "Bob", cents: 70 }.summary() == "Bob: 0.70", Account{ owner: "Bob", cents: 70 }.summary())
}
```

### Exercise 4: time

Write two methods of `Time`. `later` returns a new time; the minutes
it adds may carry into the hours, and the hours start again after
23.

```dx exercise=code/05_time
/// A time of day, on a 24-hour clock.
struct Time {
    hour: int
    minute: int
}

/// format writes the time with two digits each: "09:05".
fn (t: Time) format() -> string {
    panic("todo: format")
}

/// later returns the time so many minutes after t. After 23:59 comes
/// 00:00.
fn (t: Time) later(minutes: int) -> Time {
    panic("todo: later")
}
```

The tests:

```dx file=code/05_time/time_test.dx
@test fn writes_two_digits_each() {
    assert(Time{ hour: 9, minute: 5 }.format() == "09:05", Time{ hour: 9, minute: 5 }.format())
    assert(Time{ hour: 23, minute: 40 }.format() == "23:40", Time{ hour: 23, minute: 40 }.format())
}

@test fn later_in_the_same_hour() {
    let t = Time{ hour: 9, minute: 5 }
    assert(t.later(20) == Time{ hour: 9, minute: 25 }, f"{t.later(20)}")
}

@test fn later_in_another_hour() {
    let t = Time{ hour: 9, minute: 50 }
    assert(t.later(75) == Time{ hour: 11, minute: 5 }, f"{t.later(75)}")
}

@test fn later_past_midnight() {
    let t = Time{ hour: 23, minute: 30 }
    assert(t.later(45) == Time{ hour: 0, minute: 15 }, f"{t.later(45)}")
}
```
