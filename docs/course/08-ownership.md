# 8. Ownership: who may change what

When a function is given a list, may it change it? Does the caller
see the change? In deox the answer is written down, in the function
and at the call, and the compiler holds both to it. The tutorial's
chapter [7](../tutorial/07-ownership.md) tells the full story.

## A worked example

```dx file=code/08_scores.dx
/// best reads the list it is given. A parameter borrows: the function
/// looks, and the caller keeps its list.
fn best(scores: []int) -> int {
    let mut top = 0
    for s in scores {
        if s > top { top = s }
    }
    return top
}

/// add_bonus changes the caller's list, which mut says here and & says
/// at the call.
fn add_bonus(scores: mut List[int], bonus: int) {
    for i in 0..scores.len() { scores[i] += bonus }
}

fn main() {
    let mut scores = [12, 18, 9]
    println(f"the best of {scores} is {best(scores)}")

    add_bonus(&scores, 2)
    println(f"with a bonus: {scores}")

    // A value is copied where it is taken: before is a list of its own.
    let before = scores
    scores.push(20)
    println(f"{before.len()} scores before, {scores.len()} now")
}
```

- A parameter with no keyword borrows its argument: the function may
  read it and may not change it. `best(scores)` cannot alter `scores`,
  and nothing is copied to call it.
- A parameter marked `mut` may change the caller's value. The call
  says so too, with `&`: `add_bonus(&scores, 2)`. Reading the call is
  enough to know that `scores` may be different afterwards.
- Only a `let mut` can be passed with `&`.
- `let before = scores` gives `before` a list of its own. A number, a
  string, a list, a map and a struct of them are values: taking one
  takes a copy, and changing either leaves the other as it was.
- The same holds for a method: a receiver `r: Rect` reads, and
  `r: mut Rect` changes, as chapter 5 wrote them.

Built and run, it prints:

```text output=code/08_scores.dx
the best of [12, 18, 9] is 18
with a bonus: [14, 20, 11]
3 scores before, 4 now
```

## Exercises

### Exercise 1: double

Write `double_all`, which doubles every number of the list it is
given. It returns nothing: the caller's list is what changes.

```dx exercise=code/08_double
/// double_all doubles every number of the caller's list, in place.
fn double_all(xs: mut List[int]) => panic("todo: double_all")
```

The tests:

```dx file=code/08_double/double_test.dx
@test fn doubles_each_number() {
    let mut xs = [1, 2, 3]
    double_all(&xs)
    assert(xs == [2, 4, 6], f"{xs}")
}

@test fn doubles_again() {
    let mut xs = [5, -4]
    double_all(&xs)
    double_all(&xs)
    assert(xs == [20, -16], f"{xs}")
}

@test fn leaves_a_copy_made_before_alone() {
    let mut xs = [7, 8]
    let before = xs
    double_all(&xs)
    assert(before == [7, 8] && xs == [14, 16], f"before {before}, after {xs}")
}
```

### Exercise 2: swap

Write `swap`, which exchanges two of the caller's numbers, and
`in_order`, which uses it to leave the smaller one first. Inside
`in_order`, `a` and `b` are passed on with `&` as well.

```dx exercise=code/08_swap
/// swap exchanges the caller's two numbers.
fn swap(a: mut int, b: mut int) => panic("todo: swap")

/// in_order leaves the smaller of the caller's two numbers in a and
/// the larger in b.
fn in_order(a: mut int, b: mut int) => panic("todo: in_order")
```

The tests:

```dx file=code/08_swap/swap_test.dx
@test fn swaps_two_numbers() {
    let mut a = 1
    let mut b = 2
    swap(&a, &b)
    assert(a == 2 && b == 1, f"a is {a}, b is {b}")
}

@test fn puts_the_smaller_first() {
    let mut a = 9
    let mut b = 4
    in_order(&a, &b)
    assert(a == 4 && b == 9, f"a is {a}, b is {b}")
}

@test fn leaves_two_in_order_as_they_are() {
    let mut a = 3
    let mut b = 8
    in_order(&a, &b)
    assert(a == 3 && b == 8, f"a is {a}, b is {b}")
    swap(&a, &b)
    assert(a == 8 && b == 3, f"after a swap, a is {a}, b is {b}")
}
```

### Exercise 3: title

Write the same thing twice, in the two ways there are: `add_title`
changes the caller's name, and `titled` leaves it alone and returns a
new one. One of them can be written with the other.

```dx exercise=code/08_title
/// add_title puts a title and a space in front of the caller's name:
/// "Hopper" with the title "Dr" becomes "Dr Hopper".
fn add_title(name: mut string, title: string) => panic("todo: add_title")

/// titled returns the name with the title in front, and leaves the
/// caller's name as it is.
fn titled(name: string, title: string) -> string {
    panic("todo: titled")
}
```

The tests:

```dx file=code/08_title/title_test.dx
@test fn changes_the_name() {
    let mut name = "Hopper"
    add_title(&name, "Dr")
    assert(name == "Dr Hopper", name)
}

@test fn titles_stack_up() {
    let mut name = "Lovelace"
    add_title(&name, "Countess")
    add_title(&name, "the")
    assert(name == "the Countess Lovelace", name)
}

@test fn titled_returns_a_new_name() {
    let name = "Hopper"
    assert(titled(name, "Admiral") == "Admiral Hopper", titled(name, "Admiral"))
    assert(name == "Hopper", name)
}
```

### Exercise 4: bonus

Write `with_bonus`, which borrows a list and returns a new one, and
`drop_lowest`, which changes the caller's list and returns what it
took out. `scores.remove(i)` takes the value at position `i` out of a
list and returns it.

```dx exercise=code/08_bonus
/// with_bonus returns a new list, each score with the bonus added. The
/// caller's list stays as it is.
fn with_bonus(scores: List[int], bonus: int) -> List[int] {
    panic("todo: with_bonus")
}

/// drop_lowest takes the lowest score out of the caller's list, once,
/// and returns it. An empty list stays empty and gives None.
fn drop_lowest(scores: mut List[int]) -> int? {
    panic("todo: drop_lowest")
}
```

The tests:

```dx file=code/08_bonus/bonus_test.dx
@test fn adds_the_bonus_to_each() {
    assert(with_bonus([12, 18, 9], 2) == [14, 20, 11], f"{with_bonus([12, 18, 9], 2)}")
}

@test fn leaves_the_callers_list_alone() {
    let scores = [12, 18, 9]
    let better = with_bonus(scores, 5)
    assert(scores == [12, 18, 9] && better == [17, 23, 14], f"scores {scores}, better {better}")
}

@test fn takes_the_lowest_out() {
    let mut scores = [12, 18, 9, 15]
    assert(drop_lowest(&scores) == Some(9), "the lowest of 12, 18, 9 and 15")
    assert(scores == [12, 18, 15], f"{scores}")
}

@test fn takes_one_of_two_equal_lowest() {
    let mut scores = [7, 3, 3]
    assert(drop_lowest(&scores) == Some(3), "the lowest of 7, 3 and 3")
    assert(scores == [7, 3], f"{scores}")
}

@test fn an_empty_list_has_no_lowest() {
    let mut scores = [int][]
    assert(drop_lowest(&scores) == None, "the lowest of nothing")
    assert(scores.len() == 0, f"{scores}")
}
```
