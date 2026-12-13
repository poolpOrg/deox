# 6. Enums and match

An enum is a type whose values are one of a few named cases, and
nothing else: the colours of a traffic light, the days of the week.
`match` looks at a value and runs the code for its case, and the
compiler refuses a `match` that leaves a case out. The tutorial's
chapter [6](../tutorial/06-structs-enums-errors.md) tells the full
story.

## A worked example

```dx file=code/06_lights.dx
/// A traffic light is one of three colours, and nothing else.
enum Light {
    Red
    Amber
    Green
}

/// after returns the colour that follows.
fn after(l: Light) -> Light {
    return match l {
        Red   => Green
        Green => Amber
        Amber => Red
    }
}

/// A case can carry values: a shape is a circle with its radius, or a
/// rectangle with its sides.
enum Shape {
    Circle(radius: int)
    Rect(width: int, height: int)
}

/// describe says what a shape is, with the values its case carries.
fn describe(s: Shape) -> string {
    return match s {
        Circle(radius)      => f"a circle of radius {radius}"
        Rect(width, height) => f"a {width} by {height} rectangle"
    }
}

/// corners counts a shape's corners. The _ takes a value and leaves it.
fn corners(s: Shape) -> int {
    return match s {
        Circle(_)  => 0
        Rect(_, _) => 4
    }
}

fn main() {
    let mut light = Light.Red
    for _ in 0..4 {
        println(f"{light}")
        light = after(light)
    }
    for s in [Shape.Circle(radius: 2), Shape.Rect(width: 3, height: 5)] {
        println(f"{describe(s)} has {corners(s)} corners")
    }
}
```

- `enum Light { Red Amber Green }` declares the type and its three
  cases. `Light.Red` is a value of it.
- `match l { Red => Green ... }` gives a result for each case. Inside
  a `match` on a `Light`, the case is written by its name alone.
- A `match` is a value: `return match l { ... }` returns what the
  chosen case gives.
- A case may carry values, as `Circle(radius: int)` does. A value of
  it is made with them, `Shape.Circle(radius: 2)`, and a `match` gives
  them names to use: `Circle(radius) => ...`.
- `_` in a pattern takes a value without naming it. Alone, as a case,
  it takes every case not named above it.
- Add a case to an enum and every `match` on it stops compiling until
  it says what to do with the new case.

Built and run, it prints:

```text output=code/06_lights.dx
Red
Green
Amber
Red
a circle of radius 2 has 0 corners
a 3 by 5 rectangle has 4 corners
```

## Exercises

In these exercises the enum is given, and you write the functions.

### Exercise 1: coins

Write `value`, which says what a coin is worth in cents: a penny 1, a
nickel 5, a dime 10, a quarter 25. Then write `total`, which adds up a
purse of coins.

```dx exercise=code/06_coins
/// A coin of the United States.
enum Coin {
    Penny
    Nickel
    Dime
    Quarter
}

/// value returns what a coin is worth, in cents: 1, 5, 10 or 25.
fn value(c: Coin) -> int {
    panic("todo: value")
}

/// total adds up what the coins of a purse are worth.
fn total(purse: []Coin) -> int {
    panic("todo: total")
}
```

The tests:

```dx file=code/06_coins/coins_test.dx
@test fn each_coin_has_its_value() {
    assert(value(Coin.Penny) == 1, f"a penny: {value(Coin.Penny)}")
    assert(value(Coin.Nickel) == 5, f"a nickel: {value(Coin.Nickel)}")
    assert(value(Coin.Dime) == 10, f"a dime: {value(Coin.Dime)}")
    assert(value(Coin.Quarter) == 25, f"a quarter: {value(Coin.Quarter)}")
}

@test fn a_purse_adds_up() {
    let purse = [Coin.Quarter, Coin.Dime, Coin.Dime, Coin.Penny]
    assert(total(purse) == 46, f"{total(purse)}")
}

@test fn an_empty_purse_is_worth_nothing() => assert(total([Coin][]) == 0, f"{total([Coin][])}")
```

### Exercise 2: days

Write `is_weekend` and `tomorrow`. Two cases that give the same result
can share a line, `Saturday | Sunday => ...`, and `_` takes all the
cases that are left.

```dx exercise=code/06_days
/// A day of the week.
enum Day {
    Monday
    Tuesday
    Wednesday
    Thursday
    Friday
    Saturday
    Sunday
}

/// is_weekend says whether d is a Saturday or a Sunday.
fn is_weekend(d: Day) -> bool {
    panic("todo: is_weekend")
}

/// tomorrow returns the day after d.
fn tomorrow(d: Day) -> Day {
    panic("todo: tomorrow")
}
```

The tests:

```dx file=code/06_days/days_test.dx
@test fn saturday_and_sunday_are_the_weekend() {
    assert(is_weekend(Day.Saturday), "Saturday")
    assert(is_weekend(Day.Sunday), "Sunday")
}

@test fn the_other_days_are_not() {
    for d in [Day.Monday, Day.Tuesday, Day.Wednesday, Day.Thursday, Day.Friday] {
        assert(!is_weekend(d), f"{d}")
    }
}

@test fn tomorrow_is_the_next_day() {
    assert(tomorrow(Day.Monday) == Day.Tuesday, f"{tomorrow(Day.Monday)}")
    assert(tomorrow(Day.Friday) == Day.Saturday, f"{tomorrow(Day.Friday)}")
}

@test fn after_sunday_comes_monday() {
    assert(tomorrow(Day.Sunday) == Day.Monday, f"{tomorrow(Day.Sunday)}")
}
```

### Exercise 3: shapes

Each case of `Shape` carries the lengths that make it. Write `sides`,
which counts a shape's sides, and `perimeter`, which adds up their
lengths.

```dx exercise=code/06_shapes
/// A flat shape, with the lengths that make it.
enum Shape {
    Square(side: int)
    Rect(width: int, height: int)
    Triangle(a: int, b: int, c: int)
}

/// sides counts the sides of a shape.
fn sides(s: Shape) -> int {
    panic("todo: sides")
}

/// perimeter returns the length of the line around a shape.
fn perimeter(s: Shape) -> int {
    panic("todo: perimeter")
}
```

The tests:

```dx file=code/06_shapes/shapes_test.dx
@test fn counts_the_sides() {
    assert(sides(Shape.Square(side: 2)) == 4, "a square")
    assert(sides(Shape.Rect(width: 2, height: 3)) == 4, "a rectangle")
    assert(sides(Shape.Triangle(a: 3, b: 4, c: 5)) == 3, "a triangle")
}

@test fn goes_round_a_square() {
    assert(perimeter(Shape.Square(side: 5)) == 20, f"{perimeter(Shape.Square(side: 5))}")
}

@test fn goes_round_a_rectangle() {
    assert(perimeter(Shape.Rect(width: 2, height: 7)) == 18, f"{perimeter(Shape.Rect(width: 2, height: 7))}")
}

@test fn goes_round_a_triangle() {
    assert(perimeter(Shape.Triangle(a: 3, b: 4, c: 5)) == 12, f"{perimeter(Shape.Triangle(a: 3, b: 4, c: 5))}")
}
```

### Exercise 4: robot

A robot stands on a line, at a position that is a whole number, and
is told to move. Write `apply`, which says where it is after one move,
and `run`, which starts at position 0 and applies a list of moves in
order.

```dx exercise=code/06_robot
/// What a robot on a line can be told: go so many steps forward or
/// back, or go home, which is position 0.
enum Move {
    Forward(steps: int)
    Back(steps: int)
    Home
}

/// apply returns where a robot at position is after one move.
fn apply(position: int, m: Move) -> int {
    panic("todo: apply")
}

/// run returns where a robot that starts at home is after all the moves,
/// in order.
fn run(moves: []Move) -> int {
    panic("todo: run")
}
```

The tests:

```dx file=code/06_robot/robot_test.dx
@test fn forward_adds_steps() {
    assert(apply(3, Move.Forward(steps: 4)) == 7, f"{apply(3, Move.Forward(steps: 4))}")
}

@test fn back_takes_steps_away() {
    assert(apply(3, Move.Back(steps: 5)) == -2, f"{apply(3, Move.Back(steps: 5))}")
}

@test fn home_is_zero() => assert(apply(12, Move.Home) == 0, f"{apply(12, Move.Home)}")

@test fn runs_the_moves_in_order() {
    let moves = [Move.Forward(steps: 5), Move.Back(steps: 2), Move.Forward(steps: 1)]
    assert(run(moves) == 4, f"{run(moves)}")
}

@test fn home_forgets_what_came_before() {
    let moves = [Move.Forward(steps: 9), Move.Home, Move.Back(steps: 3)]
    assert(run(moves) == -3, f"{run(moves)}")
}
```
