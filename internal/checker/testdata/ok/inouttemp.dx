// An inout method called on a value that is no place: the result of a
// call, of ?, of or. The value lives for the statement, the method
// changes it there, and it is dropped once, with the statement's
// other temporaries.
struct Counter { n: int, name: string }

fn (c: inout Counter) next() -> int {
    c.n += 1
    return c.n
}

fn (c: own Counter) drop() { print(f"drop {c.name} at {c.n}") }

struct Plain { n: int }

fn (p: inout Plain) twice() -> int {
    p.n *= 2
    return p.n
}

fn plain(name: string) -> Counter { return Counter{ n: 0, name: name.copy() } }

fn make(name: string, ok: bool) -> Result[Counter, string] {
    if !ok { return Err(f"no {name}") }
    return Ok(Counter{ n: 10, name: name.copy() })
}

fn opt(name: string) -> Option[Counter] { return Some(Counter{ n: 5, name: name.copy() }) }

fn seven() -> Plain { return Plain{ n: 7 } }

fn run(ok: bool) -> Result[int, string] {
    let a = plain("a").next()
    let b = make("b", true)?.next()
    let c = (opt("c") or plain("c2")).next()
    let d = seven().twice() + Plain{ n: 4 }.twice()
    print(f"{a} {b} {c} {d}")
    let e = make("e", true)?.next() + make("f", ok)?.next()
    return Ok(e)
}

fn main() {
    match run(true) {
        Ok(n)  => print(f"{n}")
        Err(e) => print(e)
    }
    match run(false) {
        Ok(n)  => print(f"{n}")
        Err(e) => print(e)
    }
}
