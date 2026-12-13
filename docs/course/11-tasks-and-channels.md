# 11. Tasks and channels

A program can do several things at once. A task is a function that
runs alongside the others, and a channel carries values from one task
to another. In deox a task belongs to a scope, a block that does not
end before its tasks have. The tutorial's chapter
[11](../tutorial/11-tasks.md) tells the full story.

## A worked example

```dx file=code/11_kitchen.dx
import "task"

/// cook takes orders from a channel until it is closed, and sends each
/// dish on another.
fn cook(number: int, orders: chan string, dishes: chan string) {
    for order in orders { dishes <- f"{order}, by cook {number}" }
}

fn main() -> ()! {
    let orders = chan string(4)
    let dishes = chan string(4)
    let mut served = 0
    // The tasks of a scope end before its block does.
    with s = task.scope() {
        for number in 1..=2 {
            s.start(fn() {
                cook(number, orders, dishes)
                return Ok
            })
        }
        for order in ["soup", "bread", "stew", "cake"] { orders <- order }
        close(orders)
        s.wait()?
    }
    close(dishes)
    for dish in dishes {
        if dish.len() > 0 { served += 1 }
    }
    println(f"{served} dishes served by two cooks")
    return Ok
}
```

- `chan string(4)` makes a channel of strings that holds up to four
  before a sender has to wait. `chan string()` holds none: a send
  waits for a receive.
- `orders <- order` sends a value. `<-orders` receives one: it gives
  `Some(value)`, or `None` once the channel is closed and empty.
- `for order in orders` receives until the channel is closed.
  `close(orders)` is how the sender says that no more will come;
  without it the loop would wait for ever.
- `with s = task.scope() { ... }` opens a scope, and `s.start(fn() {
  ... })` starts a task in it. The task's function ends with `return
  Ok`: a task can fail, and so it returns a result.
- `s.wait()?` waits for the tasks and passes on the first error one
  of them returned. When the block ends, every task of it has.
- `main` uses `?`, so it returns a result too: `-> ()!` is a result
  with nothing in it, and `return Ok` ends it.
- The two cooks take orders from the same channel. Which cook gets
  which order changes from run to run; that every order is cooked
  once does not.

Built and run, it prints:

```text output=code/11_kitchen.dx
4 dishes served by two cooks
```

## Exercises

The tests of these exercises return `()!` as `main` does above, so
that they can use `?`.

### Exercise 1: relay

Write the two ends of a channel. `send_all` sends the numbers of a
list and closes the channel; `collect` receives until the channel is
closed and returns what it got.

```dx exercise=code/11_relay
/// send_all sends each number of xs on out, in order, and then closes
/// out to say that no more will come.
fn send_all(xs: []int, out: chan int) => panic("todo: send_all")

/// collect receives from a channel until it is closed, and returns
/// what it received, in order.
fn collect(from: chan int) -> List[int] {
    panic("todo: collect")
}
```

The tests:

```dx file=code/11_relay/relay_test.dx
import "task"

@test fn what_is_sent_is_collected() -> ()! {
    let ch = chan int()
    let mut got = [int][]
    with s = task.scope() {
        s.start(fn() {
            send_all([3, 1, 2], ch)
            return Ok
        })
        got = collect(ch)
        s.wait()?
    }
    assert(got == [3, 1, 2], f"{got}")
    return Ok
}

@test fn nothing_sent_is_nothing_collected() -> ()! {
    let ch = chan int()
    let mut got = [9]
    with s = task.scope() {
        s.start(fn() {
            send_all([int][], ch)
            return Ok
        })
        got = collect(ch)
        s.wait()?
    }
    assert(got.len() == 0, f"{got}")
    return Ok
}

@test fn collect_reads_what_a_buffer_holds() {
    let ch = chan int(3)
    ch <- 7
    ch <- 8
    close(ch)
    assert(collect(ch) == [7, 8], "collect of a closed channel that held 7 and 8")
}

@test fn send_all_closes_the_channel() {
    let ch = chan int(2)
    send_all([5, 6], ch)
    assert((<-ch) == Some(5) && (<-ch) == Some(6), "the two numbers sent")
    assert((<-ch) == None, "a third receive, which a closed channel answers with None")
}
```

### Exercise 2: squares

Write `squares` with a task: the task sends the square of each number
on a channel and closes it, while `squares` itself collects them. The
order is the order they were sent in.

```dx exercise=code/11_squares
import "task"

/// squares returns the square of each number of xs, in order. A task
/// computes them and sends them on a channel, and squares collects.
fn squares(xs: []int) -> List[int]! {
    panic("todo: squares")
}
```

The tests:

```dx file=code/11_squares/squares_test.dx
@test fn squares_each_number() -> ()! {
    assert(squares([1, 2, 3, 4])? == [1, 4, 9, 16], "squares([1, 2, 3, 4])")
    return Ok
}

@test fn keeps_the_order() -> ()! {
    assert(squares([5, -3, 0])? == [25, 9, 0], "squares([5, -3, 0])")
    return Ok
}

@test fn squares_many() -> ()! {
    let mut xs = [int][]
    for i in 0..1000 { xs.push(i) }
    let got = squares(xs)?
    assert(got.len() == 1000 && got[999] == 998001, f"{got.len()} squares, the last {got[got.len() - 1]}")
    return Ok
}
```

### Exercise 3: total

Write `sum`, and then `total`, which gives each list of numbers to a
task of its own. Each task sends one number, its sum, and `total` adds
the sums up. The channel is made with room for one value per task, so
that no task waits to send.

```dx exercise=code/11_total
import "task"

/// sum adds up the numbers of a list.
fn sum(xs: []int) -> int {
    panic("todo: sum")
}

/// total adds up the numbers of every list of parts, each list summed
/// by a task of its own, which sends its sum on a channel.
fn total(parts: []List[int]) -> int! {
    panic("todo: total")
}
```

The tests:

```dx file=code/11_total/total_test.dx
@test fn sums_a_list() => assert(sum([1, 2, 3, 4]) == 10, f"{sum([1, 2, 3, 4])}")

@test fn totals_the_parts() -> ()! {
    let parts = [[1, 2, 3], [10, 20], [100]]
    assert(total(parts)? == 136, f"{total(parts)?}")
    return Ok
}

@test fn an_empty_part_adds_nothing() -> ()! {
    let parts = [[5], [int][], [6]]
    assert(total(parts)? == 11, f"{total(parts)?}")
    return Ok
}

@test fn totals_many_parts() -> ()! {
    let mut parts = [List[int]][]
    for i in 0..50 { parts.push([i, i, i]) }
    assert(total(parts)? == 3675, f"{total(parts)?}")
    return Ok
}
```

### Exercise 4: pipeline

A pipeline is tasks in a row, each receiving from the one before and
sending to the next. Write its two stages, `count` and `keep_even`,
then `even_numbers`, which starts both in a scope and collects what
comes out of the end. Each stage closes its own output when its input
is done.

```dx exercise=code/11_pipeline
import "task"

/// count sends the numbers from 1 to limit on out, then closes it.
fn count(limit: int, out: chan int) => panic("todo: count")

/// keep_even passes on the even numbers it receives, then closes out.
fn keep_even(from: chan int, out: chan int) => panic("todo: keep_even")

/// even_numbers returns the even numbers from 1 to limit, in order.
/// One task counts, a second keeps the even ones, and even_numbers
/// collects what comes out of the second.
fn even_numbers(limit: int) -> List[int]! {
    panic("todo: even_numbers")
}
```

The tests:

```dx file=code/11_pipeline/pipeline_test.dx
import "task"

@test fn count_sends_and_closes() {
    let ch = chan int(3)
    count(3, ch)
    assert((<-ch) == Some(1) && (<-ch) == Some(2) && (<-ch) == Some(3), "1, 2 and 3")
    assert((<-ch) == None, "a closed channel after them")
}

@test fn keep_even_passes_the_even_ones_and_closes() {
    let from = chan int(4)
    let out = chan int(4)
    for n in [4, 7, 10, 11] { from <- n }
    close(from)
    keep_even(from, out)
    assert((<-out) == Some(4) && (<-out) == Some(10), "4 and 10")
    assert((<-out) == None, "a closed channel after them")
}

@test fn the_pipeline_gives_the_even_numbers() -> ()! {
    assert(even_numbers(10)? == [2, 4, 6, 8, 10], f"{even_numbers(10)?}")
    return Ok
}

@test fn a_pipeline_of_nothing_gives_nothing() -> ()! {
    assert(even_numbers(1)?.len() == 0, f"{even_numbers(1)?}")
    return Ok
}
```
