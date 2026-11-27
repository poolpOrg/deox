fn number() -> int {
    return 1
}

fn text() -> string {
    return "s"
}

fn risky() -> Result[int, string] {
    return Ok(1)
}

// The if that ends an arm's block is the arm's value, so its branches
// agree on a type, as two arms do.
fn disagree(o: Option[int], c: bool) {
    match o {
        Some(_) => {
            if c { number() } else { text() }       // ERROR "branches have different types int and string"
        }
        None    => { }
    }
}

// A Result is not dropped because another branch yields nothing.
fn dropped(o: Option[int], c: bool) {
    match o {
        Some(_) => {
            if c { risky() } else { risky() }       // ERROR "this Result is unused"
        }
        None    => { }
    }
    match o {
        Some(_) => risky()                          // ERROR "this Result is unused"
        None    => { }
    }
    let n = if c { risky() } else { risky() }
    discard n
}
