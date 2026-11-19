// What a guard and `name @ pattern` refuse.
enum Msg {
    Text(body: string)
    Num(n: int)
}

fn take(s: own string) -> bool {
    return s.len() > 0
}

fn uncovered(n: int, m: Msg) -> int {
    let a = match n {                               // ERROR "an arm with a guard covers nothing, since its guard may be false; end with a wildcard arm"
        x if x > 0 => 1
        x if x <= 0 => 2
    }
    let b = match m {                               // ERROR "Num(_) not covered; an arm with a guard covers nothing"
        Text(_)       => 1
        Num(k) if k > 0 => 2
    }
    return a + b
}

fn unreachable(n: int) -> int {
    return match n {
        _          => 0
        x if x > 0 => 1                             // ERROR "this arm is never reached"
    }
}

fn guard_hides_nothing(m: Msg) -> int {
    // A guarded arm does not make the plain one below it unreachable.
    return match m {
        Num(k) if k > 0 => 1
        Num(_)          => 2
        Text(_)         => 3
    }
}

fn moves(m: own Msg, other: own string) -> int {
    return match own m {
        Text(s) if take(s) => 1                     // ERROR "cannot pass s by own in a guard: the arm owns s only once its guard holds"
        Text(_) if take(other) => 2                 // ERROR "a guard cannot move other"
        Text(s) if s => 3                           // ERROR "a guard must be bool, not string"
        _ => 4
    }
}

fn positive(n: int) -> Result[bool, string] {
    return Ok(n > 0)
}

fn leaves(m: Msg) -> Result[int, string] {
    match m {
        Num(k) if positive(k)? => return Ok(1)      // ERROR "? cannot be written in a guard: a guard only says whether its arm is taken"
        Num(k) if positive(k) or return Ok(0) => return Ok(2) // ERROR "return cannot be written in a guard"
        _ => return Ok(3)
    }
}

fn at(m: own Msg, t: (int, int)) -> int {
    let whole @ (a, b) = t                          // ERROR "whole @ pattern belongs where a pattern may fail to match"
    match own m {
        all @ Text(s) => return int(s.len())        // ERROR "all takes the whole value, so the pattern after @ cannot take a part of it as well"
        _ => {}
    }
    return a + b + whole.0
}

fn main() {
    discard uncovered(1, Msg.Num(1))
    discard unreachable(1)
    discard guard_hides_nothing(Msg.Num(1))
    discard moves(Msg.Num(1), "x")
    discard at(Msg.Num(1), (1, 2))
}
