// Only a borrowed slice parameter takes an array or a List; a slice
// that is stored, returned or sent to a task is written out.
fn total(xs: []int) -> int {
    var t = 0
    for x in xs { t += x }
    return t
}

fn bytes(xs: []u8) -> int {
    return int(xs.len())
}

fn count[T](xs: []T, like: T) -> size {
    return xs.len()
}

fn grow(xs: []int, into: inout List[int]) {
    for x in xs { into.push(x) }
}

fn whole(a: List[int]) -> borrow []int {
    return a                                        // ERROR "cannot use a value of type List[int] as []int in return; only an argument to a borrowed parameter becomes a slice by itself: write x[..]"
}

fn main() {
    let a: [3]int = [1, 2, 3]
    var l = List[int]()
    l.push(4)
    let s: []int = a                                // ERROR "cannot use a value of type [3]int as []int in let"
    let t: []int = l.copy()                         // ERROR "cannot use a value of type List[int] as []int in let"
    let n = total(a) + total(l)
    let m = bytes(a)                                // ERROR "cannot use a value of type [3]int as []u8 in argument xs of bytes"
    let o = bytes([1, 300])                         // ERROR "the constant 300 does not fit in u8"
    let p = total("abc")                            // ERROR "cannot use a value of type string as []int in argument xs of total"
    let q = count(a, "x")                           // ERROR "cannot use a value of type string as int for parameter like of count" // ERROR "cannot use a value of type string as int in argument like of count"
    grow(l, &l)                                     // ERROR "l is borrowed mutably and used again in the same call"
    spawn total(a)                                  // ERROR "spawn passes a to total by borrow, but the task may outlive it"
    spawn total(a[..])                              // ERROR "spawn passes value to total by borrow, but the task may outlive it"
    print(f"{n} {m} {o} {p} {q} {s.len()} {t.len()}")
}
