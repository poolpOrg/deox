// A block closure that returns no value is a fn() -> () where a generic
// call infers the result: T is unit, and nothing else.

fn twice[T](f: fn() -> T) -> T {
    discard f()
    return f()
}

fn main() {
    var n = 0
    twice(fn() { n += 1 })
    let r: int = twice(fn() { n += 1 })  // ERROR "closure must return a int on every path"
    let s = twice(fn() {
        if n > 0 { return 1 }
        n += 1
    })  // ERROR "closure must return a int on every path"
    print(f"{n} {r} {s}")
}
