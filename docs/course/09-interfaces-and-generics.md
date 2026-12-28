# 9. Interfaces and generics

Two ways to write a function once and use it for many types. An
interface names the methods a type must have, and a function can ask
for any type that has them. A generic function has a type left open,
written in square brackets, and is compiled for each type it is used
with. The tutorial's chapter
[9](../tutorial/09-generics-and-interfaces.md) tells the full story.

## A worked example

```dx file=code/09_shapes.dx
/// Anything with an area and a name is a Shape. A type does not have to
/// say that it is one: it only needs the methods.
interface Shape {
    fn area() -> int
    fn name() -> string
}

struct Square {
    side: int
}

fn (s: Square) area() -> int => s.side * s.side
fn (s: Square) name() -> string => "square"

struct Rect {
    width: int
    height: int
}

fn (r: Rect) area() -> int => r.width * r.height
fn (r: Rect) name() -> string => "rectangle"

/// describe is written once, for every type that is a Shape.
fn describe[T: Shape](s: T) -> string => f"a {s.name()} of area {s.area()}"

/// position is written once, for a list of any type whose values can be
/// compared with ==. Its body's == asks that of T, and the compiler
/// reads it there: a function that is not pub writes no such bound.
fn position[T](xs: []T, wanted: T) -> int? {
    for i in 0..xs.len() {
        if xs[i] == wanted { return Some(i) }
    }
    return None
}

/// largest is pub, so it says what it asks of T in its brackets: an
/// order, for >, and a copy, for the value of its own it hands back.
pub fn largest[T: ordered + copyable](xs: []T) -> T? {
    if xs.len() == 0 { return None }
    let mut best = xs[0]
    for x in xs {
        if x > best { best = x }
    }
    return Some(best)
}

fn main() {
    println(describe(Square{ side: 3 }))
    println(describe(Rect{ width: 2, height: 5 }))
    println(f"9 is at {position([7, 8, 9], 9) or -1}, fig is at {position(["pear", "fig"], "fig") or -1}")
    println(f"the largest are {largest([3, 9, 4]) or 0} and {largest(["pear", "fig"]) or ""}")

    // An interface is a type too: a list of shapes of different types.
    let mut all = [Shape][]
    all.push(Square{ side: 2 })
    all.push(Rect{ width: 1, height: 6 })
    let mut total = 0
    for s in all { total += s.area() }
    println(f"{all.len()} shapes, of total area {total}")
}
```

- `interface Shape { ... }` lists methods. `Square` and `Rect` are
  shapes because they have those methods; neither says so.
- `fn describe[T: Shape](s: T)` has a type parameter, `T`, and a bound
  on it: `T` may be any type that is a `Shape`. Inside, the function
  may call the methods the bound promises and nothing else.
- `fn position[T]` writes no bound, yet asks for a type whose values
  can be compared with `==`: the compiler reads that from its body,
  the bound `equatable`, and a call with a type that has no `==` is
  refused at the call. `deox explain` lists what a body asks.
  `ordered` is the bound for `<` and `>`. Numbers and strings have
  both; a struct is `equatable` when its fields are.
- A call does not name the type: `position([7, 8, 9], 9)` is a call
  with `T` as `int`, which the compiler works out from the arguments.
- `largest` is `pub`, and a `pub` function states its bounds, as a
  promise to the packages that call it: `ordered` for `>`, and
  `copyable` because it hands back one of the list's values as a value
  of its own. A function that is not `pub` leaves them to its body,
  as `position` does. The exercises below return a position or a
  `bool`, and write no bound.
- `[Shape][]` is a list whose values are shapes of any type. Which
  `area` runs is decided for each value as the program runs.

Built and run, it prints:

```text output=code/09_shapes.dx
a square of area 9
a rectangle of area 10
9 is at 2, fig is at 1
the largest are 9 and pear
2 shapes, of total area 10
```

## Exercises

### Exercise 1: animals

The interface and two structs are given. Write the methods that make
a `Dog` and a `Cow` an `Animal`, and `speak`, which is written once
for both.

```dx exercise=code/09_animals
/// What the farm asks of an animal.
interface Animal {
    fn name() -> string
    fn sound() -> string
}

struct Dog {
    name: string
}

struct Cow {
    name: string
}

/// A dog is called by its name.
fn (d: Dog) name() -> string {
    panic("todo: name")
}

/// A dog says "woof".
fn (d: Dog) sound() -> string {
    panic("todo: sound")
}

/// A cow is called by its name.
fn (c: Cow) name() -> string {
    panic("todo: name")
}

/// A cow says "moo".
fn (c: Cow) sound() -> string {
    panic("todo: sound")
}

/// speak says what an animal says: "Rex says woof".
fn speak[T: Animal](a: T) -> string {
    panic("todo: speak")
}
```

The tests:

```dx file=code/09_animals/animals_test.dx
@test fn a_dog_has_its_name_and_its_sound() {
    let d = Dog{ name: "Rex" }
    assert(d.name() == "Rex" && d.sound() == "woof", f"{d.name()}, {d.sound()}")
}

@test fn a_cow_has_its_name_and_its_sound() {
    let c = Cow{ name: "Daisy" }
    assert(c.name() == "Daisy" && c.sound() == "moo", f"{c.name()}, {c.sound()}")
}

@test fn a_dog_speaks() => assert(speak(Dog{ name: "Rex" }) == "Rex says woof", speak(Dog{ name: "Rex" }))

@test fn a_cow_speaks() {
    assert(speak(Cow{ name: "Daisy" }) == "Daisy says moo", speak(Cow{ name: "Daisy" }))
}
```

### Exercise 2: position

Chapter 7 found a name in a list of names. Write `position` once for
a list of any type that has `==`, and `last_position`, which returns
the last place instead of the first.

```dx exercise=code/09_position
/// position returns where wanted first is in xs, counting from 0, and
/// None when it is not there.
fn position[T](xs: []T, wanted: T) -> int? {
    panic("todo: position")
}

/// last_position returns where wanted last is in xs, and None when it
/// is not there.
fn last_position[T](xs: []T, wanted: T) -> int? {
    panic("todo: last_position")
}
```

The tests:

```dx file=code/09_position/position_test.dx
@test fn finds_a_number() => assert(position([7, 8, 9, 8], 8) == Some(1), "position of 8 in 7, 8, 9, 8")

@test fn finds_the_last_of_a_number() {
    assert(last_position([7, 8, 9, 8], 8) == Some(3), "last position of 8 in 7, 8, 9, 8")
}

@test fn the_same_functions_take_strings() {
    assert(position(["pear", "fig", "pear"], "pear") == Some(0), "position of pear")
    assert(last_position(["pear", "fig", "pear"], "pear") == Some(2), "last position of pear")
}

@test fn one_that_is_there_once_is_first_and_last() {
    assert(position([true, false], false) == Some(1), "position of false")
    assert(last_position([true, false], false) == Some(1), "last position of false")
}

@test fn what_is_not_there_has_no_position() {
    assert(position([1, 2, 3], 9) == None, "position of 9 in 1, 2, 3")
    assert(last_position([string][], "x") == None, "last position in nothing")
}
```

### Exercise 3: count

Write `count`, which says how many values of a list are equal to one
given, and `all_same`, which says whether the values of a list are all
equal. One can be written with the other.

```dx exercise=code/09_count
/// count returns how many values of xs are equal to wanted.
fn count[T](xs: []T, wanted: T) -> int {
    panic("todo: count")
}

/// all_same says whether every value of xs is equal to the others. An
/// empty list has no two that differ.
fn all_same[T](xs: []T) -> bool {
    panic("todo: all_same")
}
```

The tests:

```dx file=code/09_count/count_test.dx
@test fn counts_numbers() => assert(count([3, 1, 3, 2, 3], 3) == 3, f"{count([3, 1, 3, 2, 3], 3)}")

@test fn counts_strings() {
    assert(count(["tea", "milk", "tea"], "tea") == 2, f"{count(["tea", "milk", "tea"], "tea")}")
}

@test fn counts_none() => assert(count([1, 2, 3], 9) == 0, f"{count([1, 2, 3], 9)}")

@test fn sees_that_all_are_the_same() {
    assert(all_same([4, 4, 4]), "all_same([4, 4, 4])")
    assert(all_same(["a"]), "all_same of one value")
    assert(all_same([int][]), "all_same of nothing")
}

@test fn sees_one_that_differs() {
    assert(!all_same([4, 4, 5]), "all_same([4, 4, 5])")
    assert(!all_same(["yes", "no"]), "all_same of yes and no")
}
```

### Exercise 4: order

Write two functions for a list of any type that has an order.
`largest_at` returns the place of the largest value, and `in_order`
says whether the list is sorted. For strings, the order is the
dictionary's.

```dx exercise=code/09_order
/// largest_at returns where the largest value of xs is, the first of
/// them when several are as large, and None when xs is empty.
fn largest_at[T](xs: []T) -> int? {
    panic("todo: largest_at")
}

/// in_order says whether each value of xs is at least the one before.
fn in_order[T](xs: []T) -> bool {
    panic("todo: in_order")
}
```

The tests:

```dx file=code/09_order/order_test.dx
@test fn finds_the_largest_number() => assert(largest_at([3, 9, 4]) == Some(1), "largest_at([3, 9, 4])")

@test fn the_first_of_equals_wins() => assert(largest_at([5, 2, 5]) == Some(0), "largest_at([5, 2, 5])")

@test fn the_largest_word_is_the_last_in_a_dictionary() {
    assert(largest_at(["fig", "apple", "pear"]) == Some(2), "largest_at of fig, apple and pear")
}

@test fn nothing_is_the_largest_of_nothing() {
    assert(largest_at([int][]) == None, "largest_at of nothing")
}

@test fn sees_a_list_in_order() {
    assert(in_order([1, 2, 2, 5]), "in_order([1, 2, 2, 5])")
    assert(in_order(["ant", "bee", "cat"]), "in_order of ant, bee and cat")
    assert(in_order([int][]), "in_order of nothing")
}

@test fn sees_a_list_out_of_order() {
    assert(!in_order([1, 3, 2]), "in_order([1, 3, 2])")
    assert(!in_order(["bee", "ant"]), "in_order of bee and ant")
}
```
