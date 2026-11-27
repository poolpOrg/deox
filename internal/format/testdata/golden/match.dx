// The arrows of a match align. A pattern more than 24 columns longer
// than the shortest is set apart, with any others as long as itself.

fn area(s: Shape) -> f64 {
    return match s {
        Circle(r)  => 3.14159 * r * r
        Rect(w, h) => w * h
        Empty      => 0.0
    }
}

fn describe(e: Event, t: Timed, code: int) -> string {
    // One long pattern does not drag the others out.
    let a = match e {
        Key(k) => name(k)
        Click(Button.Left, x, y) | Click(Button.Middle, x, y) | Click(Button.Right, x, y) => at(x, y)
        Quit   => "quit"
        _      => "other"
    }
    // Two long patterns align with each other.
    let b = match t {
        Timed{ at: 0, seq: _, event: _ } => "at the start"
        Timed{ at, seq: _, event: Quit } => f"quit at {at}"
        _ => "later"
    }
    // Exactly 24 columns longer than `_` still aligns; 25 does not.
    let c = match e {
        Resize(width, height, 96) => "aligned"
        _                         => "with this"
    }
    let d = match e {
        Resize(width, height, 192) => "set apart"
        _ => "from this"
    }
    // An arm with a block body aligns like any other.
    match code {
        200 | 204 => ok()
        400..=499 => {
            log(code)
            client_error(code)
        }
        -1        => bad += 1
        _         => { }
    }
    // Written on one line, a match stays on one; broken, it takes one arm to a line.
    match code { 0 => zero(), _ => { many() } }
    match code {
        0 => zero()
        1 => one()
        _ => many()
    }
    return a + b + c + d
}
