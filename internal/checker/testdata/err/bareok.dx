// A bare Ok is Ok(()), and only a Result[(), E] succeeds with it.
enum E {
    Bad
}

fn count() -> Result[int, E] {
    return Ok                                    // ERROR "a bare Ok is Ok(()), and Result[int, E] succeeds with a int: write Ok(x)"
}

fn main() {
    discard count()
}
