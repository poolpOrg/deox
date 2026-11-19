// A block in value position that ends in an if with an else yields
// that if's value, like one that ends in a match.

fn name(n: int) -> string {
    return f"n{n}"
}

fn pick(o: Option[int], big: bool) -> string {
    let s = match o {
        Some(n) => {
            let m = n + 1
            if big { name(m) } else { "small" }
        }
        None    => "none"
    }
    return s
}

fn chain(o: Option[int]) -> int {
    return match o {
        Some(n) => {
            let m = n * 2
            if m > 10 {
                m
            } else if m > 4 {
                let half = m / 2
                if half > 3 { half } else { 3 }
            } else {
                0
            }
        }
        None    => -1
    }
}

fn through_if_let(o: Option[int]) -> int {
    let v = if let Some(n) = o {
        let m = n * 2
        if m > 10 { m } else { 0 }
    } else {
        -1
    }
    return v
}

fn owned(o: Option[string], loud: bool) -> string {
    return match o {
        Some(s) => {
            let t = s + "!"
            if loud { t + "!" } else { t }
        }
        None    => "-"
    }
}

// As a statement the same shape runs for its effects.
fn count(o: Option[int], evens: inout int, odds: inout int) {
    match o {
        Some(n) => {
            let m = n + 0
            if m % 2 == 0 { evens += 1 } else { odds += 1 }
        }
        None    => { }
    }
}

fn main() {
    print(f"{pick(Some(1), true)} {pick(Some(1), false)} {pick(None, true)}")
    print(f"{chain(Some(6))} {chain(Some(4))} {chain(Some(3))} {chain(Some(1))} {chain(None)}")
    print(f"{through_if_let(Some(6))} {through_if_let(Some(1))} {through_if_let(None)}")
    print(f"{owned(Some("a"), true)} {owned(Some("b"), false)} {owned(None, true)}")
    var evens = 0
    var odds = 0
    count(Some(2), &evens, &odds)
    count(Some(3), &evens, &odds)
    count(Some(5), &evens, &odds)
    count(None, &evens, &odds)
    print(f"{evens} {odds}")
}
