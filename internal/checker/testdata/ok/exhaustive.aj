// Matches that are exhaustive only once nested patterns are looked into.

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

let zero: int = 0

fn step(r: Result[Step, string]) -> string {
    return match r {
        Ok(Done)      => "done"
        Ok(Full)      => "full"
        Ok(NeedInput) => "need input"
        Err(e)        => f"error {e}"
    }
}

fn pair(a: Side, b: Mark) -> string {
    return match (a, b) {
        (A, X) => "ax"
        (A, Y) => "ay"
        (B, X) => "bx"
        (B, Y) => "by"
    }
}

fn cell(c: Cell) -> string {
    return match c {
        Cell{ on: true, side: A }  => "on a"
        Cell{ on: true, side: B }  => "on b"
        Cell{ on: false, side: _ } => "off"
    }
}

fn both(a: bool, b: Option[bool]) -> int {
    return match (a, b) {
        (true, Some(true))              => 1
        (true, Some(false))             => 2
        (false, Some(_)) | (true, None) => 3
        (false, None)                   => 4
    }
}

fn deep(o: Option[Result[(Side, bool), int]]) -> int {
    return match o {
        Some(Ok((A, true)))  => 1
        Some(Ok((A, false))) => 2
        Some(Ok((B, _)))     => 3
        Some(Err(0))         => 4
        Some(Err(_))         => 5
        None                 => 6
    }
}

// A constant in a pattern is compared, so the arms after it are reached.
fn constant(n: int, s: Side) -> string {
    return match (n, s) {
        (zero, A) => "zero a"
        (1, _)    => "one"
        (_, A)    => "a"
        (_, B)    => "b"
    }
}

fn main() {
    print(f"{step(Ok(Step.Done))} {step(Ok(Step.Full))} {step(Ok(Step.NeedInput))} {step(Err("x"))}")
    print(f"{pair(Side.A, Mark.X)} {pair(Side.A, Mark.Y)} {pair(Side.B, Mark.X)} {pair(Side.B, Mark.Y)}")
    print(f"{cell(Cell{ on: true, side: Side.A })} {cell(Cell{ on: true, side: Side.B })} {cell(Cell{ on: false, side: Side.A })}")
    print(f"{both(true, Some(true))} {both(true, Some(false))} {both(false, Some(true))} {both(true, None)} {both(false, None)}")
    print(f"{deep(Some(Ok((Side.A, true))))} {deep(Some(Ok((Side.A, false))))} {deep(Some(Ok((Side.B, true))))} {deep(Some(Err(0)))} {deep(Some(Err(7)))} {deep(None)}")
    print(f"{constant(0, Side.A)} {constant(1, Side.B)} {constant(5, Side.A)} {constant(0, Side.B)}")
}
