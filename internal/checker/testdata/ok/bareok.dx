// A bare Ok is Ok(()): returned, as an or fallback, stored and passed.
enum E {
    Bad
}

fn step(n: int) -> Result[(), E] {
    if n < 0 { return Err(Bad) }
    return Ok
}

fn steps() -> Result[(), E] {
    step(1)?
    let r: Result[(), E] = Ok
    discard r
    mut list = List[Result[(), E]]()
    list.push(Ok)
    let x = step(2) or return Ok
    discard x
    return Ok
}

fn main() {
    discard steps()
    discard boxed()
}

fn boxed() -> Result[(), Error] {
    return Ok
}
