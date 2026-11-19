// wrap on a Result whose error is already the boxed Error.
enum E {
    Bad
}

fn (e: E) message() -> string { return "bad" }

fn inner(fail: bool) -> Result[int, E] {
    if fail { return Err(E.Bad) }
    return Ok(1)
}

fn middle(fail: bool) -> Result[int, Error] {
    let v = inner(fail).wrap("middle")?
    return Ok(v + 1)
}

fn outer(fail: bool) -> Result[int, Error] {
    let v = middle(fail).wrap("outer")?
    return Ok(v + 1)
}

fn main() {
    for fail in [false, true] {
        match outer(fail).wrap("main") {
            Ok(v)  => print(f"ok {v}")
            Err(e) => print(f"error: {e}")
        }
    }
}
