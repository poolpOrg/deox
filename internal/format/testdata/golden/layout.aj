// Lines the author broke stay broken; bodies written on one line stay
// on one line; blank lines collapse to one.
import "io"

import "strings"

struct Sink { lines: List[string] }
struct Chunks { data: string, pos: size }
struct Unit { }
enum Dir { North, East(int), South, West }
interface Named { fn name() -> string }
interface Reader {
    type Item
    fn next(inout) -> Option[Item]
}

fn qsort(
    base: *c_void, n: size, width: size,
    cmp: extern "c" fn(*c_void, *c_void) -> c_int,
) -> int {
    return 0
}

fn short(a: int, b: int) -> int { return a + b }

fn check(a: int, b: int, c: int) -> bool {
    let ok = a == 1 &&
        b == 2 &&
        c == 3
    let total = a + b +
        c
    let t = report(
        a, b,
        c, ok,
    )
    let u = report(
        a,
        b,
    )
    xs.sort(fn(x, y) {
        return x < y
    })
    spawn fn() { work(a) }
    if ok { return true }
    else if t { return false }
    else {
        return u
    }
}

fn last() { }
