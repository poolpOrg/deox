enum Step {
    Done
    Full
    NeedInput
}

enum Side {
    A
    B
}

enum Mark {
    X
    Y
}

struct Cell {
    on: bool
    side: Side
}

let yes: bool = true

fn nested(r: Result[Step, string]) -> int {
    return match r {                                // ERROR "Ok(Full) not covered; add an arm for it"
        Ok(Done)      => 1
        Ok(NeedInput) => 2
        Err(_)        => 3
    }
}

fn pair(a: Side, b: Mark) -> int {
    return match (a, b) {                           // ERROR "(A, Y) not covered"
        (A, X) => 1
        (B, X) => 2
        (B, Y) => 3
    }
}

fn several(a: Side, b: Mark) -> int {
    return match (a, b) {                           // ERROR "(A, Y), (B, X) not covered; add an arm for each"
        (A, X) => 1
        (B, Y) => 3
    }
}

fn fields(c: Cell) -> int {
    return match c {                                // ERROR "Cell{ on: false, side: B } not covered"
        Cell{ on: true, side: _ }  => 1
        Cell{ on: false, side: A } => 2
    }
}

fn payload(o: Option[int]) -> int {
    return match o {                                // ERROR "Some(_) not covered"
        Some(0) => 1
        Some(1) => 2
        None    => 3
    }
}

fn open(n: int, s: string) -> int {
    let a = match n {                               // ERROR "match is not exhaustive; add a wildcard arm"
        0     => 1
        1..=9 => 2
    }
    let b = match s {                               // ERROR "match is not exhaustive; add a wildcard arm"
        "a" => 1
    }
    return a + b
}

// A constant is compared, and its value is not looked at.
fn constant(b: bool) -> int {
    return match b {                                // ERROR "true not covered"
        yes   => 1
        false => 2
    }
}

fn empty(s: Side) {
    match s {                                       // ERROR "A, B not covered"
    }
}

fn unreachable(r: Result[Step, string], a: Side, n: int) -> int {
    let x = match r {
        Ok(_)    => 1
        Ok(Done) => 2                               // ERROR "this arm is never reached"
        Err(_)   => 3
    }
    let y = match a {
        A => 1
        B => 2
        _ => 3                                      // ERROR "this arm is never reached"
    }
    let z = match n {
        0     => 1
        other => other
        0     => 2                                  // ERROR "this arm is never reached"
        _     => 3                                  // ERROR "this arm is never reached"
    }
    let w = match (a, n) {
        (A, _) | (B, _) => 1
        (_, 3)          => 2                        // ERROR "this arm is never reached"
    }
    return x + y + z + w
}
