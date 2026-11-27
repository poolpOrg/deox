// A match arm that is one assignment or one send, without braces.

struct Tally {
    hits: [3]int
    last: string
}

fn parse(s: string) -> Result[int, string] {
    if s.len() == 0 { return Err("empty") }
    return Ok(int(s.len()))
}

fn main() {
    mut n = 0
    mut bad = 0
    mut t = Tally{ hits: [0, 0, 0], last: "" }
    let out = chan int(4)
    for s in ["a", "", "ccc"][..] {
        match parse(s) {
            Ok(v)  => n += v
            Err(_) => bad += 1  // counted, not reported
        }
        match parse(s) {
            Ok(v)  => out <- v * 2
            Err(e) => t.last = e
        }
        match s.len() {
            0 => t.hits[0] += 1
            1 => t.hits[1] = t.hits[1] + 1
            _ => t.hits[2] <<= 1
        }
    }
    close(out)
    mut sent = 0
    while let Some(v) = <-out {
        sent += v
    }
    print(f"{n} {bad} {sent} {t.last} {t.hits[0]} {t.hits[1]} {t.hits[2]}")
}
