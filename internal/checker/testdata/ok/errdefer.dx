// errdefer runs only when its block exits through an error: a ? that
// propagates, or a return of an Err. Not on Ok, not on a plain exit,
// not on a panic.
enum E {
    Bad(msg: string)
}

fn step(n: int) -> Result[int, E] {
    if n < 0 { return Err(E.Bad(msg: "negative")) }
    return Ok(n)
}

fn work(n: int, how: int) -> Result[int, E] {
    defer print(f"defer {how}")
    errdefer print(f"errdefer {how}")
    {
        defer print("inner defer")
        errdefer print("inner errdefer")
        if how == 1 { return Err(E.Bad(msg: "explicit")) }
    }
    if how == 2 { return step(-1) }
    if how == 3 { return step(n) }
    let v = step(if how == 4 { -1 } else { n })?
    return Ok(v + 1)
}

fn find(x: int) -> Option[int] {
    errdefer print("find failed")
    defer print("find done")
    let v = (if x < 0 { None } else { Some(x) })?
    return Some(v * 2)
}

fn boom() {
    defer print("boom defer")
    errdefer print("boom errdefer")
    panic("boom")
}

fn main() {
    for how in 0..5 {
        match work(how, how) {
            Ok(v)  => print(f"ok {v}")
            Err(e) => match e { Bad(msg) => print(f"err {msg}") }
        }
    }
    print(f"{find(3) or -1} {find(-3) or -1}")
    boom()
}
