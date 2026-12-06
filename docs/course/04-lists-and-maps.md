# 4. Lists and maps

A program seldom has one value: it has a basket of items, a class of
students, a count for each word. A list keeps values in order, and a
map finds a value by its key. The tutorial's chapter
[8](../tutorial/08-collections.md) tells the full story.

## A worked example

```dx file=code/04_basket.dx
/// total adds up the prices of a list, in cents.
fn total(prices: []int) -> int {
    let mut sum = 0
    for p in prices { sum += p }
    return sum
}

fn main() {
    // A list grows: push adds at the end.
    let mut basket = [string][]
    basket.push("pear")
    basket.push("fig")
    basket.push("pear")
    println(f"{basket.len()} items, the first is a {basket[0]}")

    // A map finds a value by its key.
    let mut price = [string, int]{}
    price["pear"] = 40
    price["fig"] = 65

    let mut prices = [int][]
    for item in basket { prices.push(price.get(item) or 0) }
    println(f"to pay: {total(prices)} cents")

    // get answers with a value or with nothing, and or gives the default.
    println(f"a plum costs {price.get("plum") or 0} cents here")
}
```

- `[string][]` is an empty list of strings, and `[3, 9, 4]` is a list
  of three numbers. `List[string]` is how the type is written in a
  function's result.
- `basket.push(x)` adds a value at the end, `basket.len()` is how many
  there are, and `basket[0]` is the first. An index past the end stops
  the program.
- `for item in basket` runs its block once for each value, in order.
- A parameter written `prices: []int` takes any run of numbers, a
  whole list or a part of one, to read.
- `[string, int]{}` is an empty map from strings to numbers.
  `price["pear"] = 40` puts a value under a key, and replaces the one
  that was there.
- `price.get("plum")` answers with the value, or with nothing when the
  key is not there. `or 0` says what to take when there is nothing.
  `price.contains(key)` says whether a key is there.

Built and run, it prints:

```text output=code/04_basket.dx
3 items, the first is a pear
to pay: 145 cents
a plum costs 0 cents here
```

## Exercises

### Exercise 1: largest

Write `largest`, which returns the largest number of a list. An empty
list has no largest number, so the result is an `int?`: `Some(9)` when
there is an answer and `None` when there is not.

```dx exercise=code/04_largest
/// largest returns the largest number of xs, and None when xs is empty.
fn largest(xs: []int) -> int? {
    panic("todo: largest")
}
```

The tests:

```dx file=code/04_largest/largest_test.dx
@test fn finds_the_largest() => assert(largest([3, 9, 4]) == Some(9), "largest([3, 9, 4])")

@test fn the_largest_can_be_first_or_last() {
    assert(largest([8, 2, 5]) == Some(8), "largest([8, 2, 5])")
    assert(largest([1, 2, 30]) == Some(30), "largest([1, 2, 30])")
}

@test fn works_below_zero() => assert(largest([-7, -3, -9]) == Some(-3), "largest([-7, -3, -9])")

@test fn an_empty_list_has_none() => assert(largest([int][]) == None, "largest of an empty list")
```

### Exercise 2: evens

Write `evens`, which returns a new list with the even numbers of the
one it is given, in the same order.

```dx exercise=code/04_evens
/// evens returns the even numbers of xs, in the order they are in.
fn evens(xs: []int) -> List[int] {
    panic("todo: evens")
}
```

The tests:

```dx file=code/04_evens/evens_test.dx
@test fn keeps_the_even_numbers() {
    assert(evens([1, 2, 3, 4, 5, 6]) == [2, 4, 6], "evens([1, 2, 3, 4, 5, 6])")
}

@test fn keeps_their_order() => assert(evens([8, 3, 2, 10]) == [8, 2, 10], "evens([8, 3, 2, 10])")

@test fn zero_is_even() => assert(evens([0, 1]) == [0], "evens([0, 1])")

@test fn none_of_odd_numbers() => assert(evens([1, 3, 5]).len() == 0, "evens([1, 3, 5])")
```

### Exercise 3: tally

Write `tally`, which counts how many times each word is in a list. The
result is a map from each word to its count, a `Map[string, int]`.

The first time a word is met it is not in the map yet: `contains`
says so. `count[w] += 1` adds one to a count that is there.

```dx exercise=code/04_tally
/// tally counts how many times each word is in words.
fn tally(words: []string) -> Map[string, int] {
    panic("todo: tally")
}
```

The tests:

```dx file=code/04_tally/tally_test.dx
@test fn counts_each_word() {
    let t = tally(["tea", "milk", "tea", "tea"])
    assert((t.get("tea") or 0) == 3, f"tea: {t.get("tea") or 0}")
    assert((t.get("milk") or 0) == 1, f"milk: {t.get("milk") or 0}")
}

@test fn has_one_key_a_word() {
    let t = tally(["a", "b", "a", "c", "b", "a"])
    assert(t.len() == 3, f"{t.len()} keys")
}

@test fn a_word_not_there_is_not_a_key() {
    let t = tally(["tea"])
    assert(!t.contains("coffee"), "coffee is a key")
    assert(t.contains("tea"), "tea is not a key")
}
```

### Exercise 4: unique

Write `unique`, which returns a list without its repeats: each number
once, in the place where it first was. `out.contains(x)` says whether
a list already holds a value.

```dx exercise=code/04_unique
/// unique returns the numbers of xs without the repeats: each number
/// once, where it first is.
fn unique(xs: []int) -> List[int] {
    panic("todo: unique")
}
```

The tests:

```dx file=code/04_unique/unique_test.dx
@test fn drops_the_repeats() => assert(unique([3, 1, 3, 2, 1]) == [3, 1, 2], "unique([3, 1, 3, 2, 1])")

@test fn keeps_a_list_without_repeats() => assert(unique([5, 6, 7]) == [5, 6, 7], "unique([5, 6, 7])")

@test fn one_of_many_the_same() => assert(unique([4, 4, 4, 4]) == [4], "unique([4, 4, 4, 4])")

@test fn nothing_of_nothing() => assert(unique([int][]).len() == 0, "unique of an empty list")
```
