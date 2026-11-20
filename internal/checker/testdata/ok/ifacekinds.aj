interface Named {
    fn title() -> string
}

interface Counter {
    fn bump(inout)
    fn get() -> int
}

type Meters = int

fn (m: Meters) title() -> string { return f"{int(m)} m" }

struct Nothing { }

fn (n: Nothing) title() -> string { return "nothing" }

enum Shape {
    Dot
    Line(len: int, label: string)
}

fn (s: Shape) title() -> string {
    match s {
        Dot              => return "dot"
        Line(len, label) => return f"line {len} {label}"
    }
}

struct Wrap[T] {
    inner: T
    label: string
}

fn (w: Wrap[T]) title() -> string { return f"wrap {w.label}" }

struct Link {
    name: string
    next: Option[ref mut Link]
}

fn (l: Link) title() -> string { return f"link {l.name}" }

struct Shared {
    items: ref mut List[string]
    tag: string
}

fn (s: Shared) title() -> string { return f"shared {s.tag} {s.items.len()}" }

struct Tally {
    n: int
    tag: string
}

fn (t: inout Tally) bump() { t.n += 1 }
fn (t: Tally) get() -> int { return t.n }

struct BadInput {
    what: string
}

fn (e: BadInput) message() -> string { return f"bad input: {e.what}" }

fn show(x: Named) -> string { return x.title() }
fn keep(x: Named) -> Named { return x.copy() }
fn twice(x: inout Counter) {
    x.bump()
    x.bump()
}
fn count(x: Counter) -> int { return x.get() }
fn parse(s: string) -> Result[int, Error] {
    if s.len() == 0 { return Err(BadInput{ what: f"empty{s.len()}" }) }
    return Ok(int(s.len()))
}
fn inner(s: string) -> Result[int, BadInput] {
    if s.len() == 0 { return Err(BadInput{ what: f"inner{s.len()}" }) }
    return Ok(int(s.len()))
}
fn outer(s: string) -> Result[int, Error] {
    let n = inner(s)?
    return Ok(n + 1)
}
fn describe(e: Error) -> string { return e.message() }

fn main() {
    // A scalar, a struct of no size, an enum, a generic struct.
    let m: Meters = 12
    print(show(m))
    print(keep(m).title())
    let n = Nothing{}
    print(show(n))
    print(keep(n).title())
    let dot = Shape.Dot
    let line = Shape.Line(len: 3, label: f"l{1}")
    print(show(dot))
    print(show(line))
    print(keep(line).title())
    let w = Wrap[List[string]]{ inner: List[string](), label: f"w{1}" }
    print(show(w))
    print(keep(w).title())

    // Handles inside the value.
    let tail = ref mut Link{ name: f"tail{1}", next: None }
    let head = Link{ name: f"head{1}", next: Some(tail.copy()) }
    print(show(head))
    let kept = keep(head)
    print(kept.title())
    let boxed: Named = Link{ name: f"boxed{1}", next: Some(tail.copy()) }
    print(show(boxed))
    let items = ref mut List[string]()
    items.push(f"item{1}")
    let sh = Shared{ items: items.copy(), tag: f"s{1}" }
    print(show(sh))
    let sk = keep(sh)
    items.push(f"item{2}")
    print(sk.title())
    print(show(sh))

    // An interface value changed in place.
    var k: Counter = Tally{ n: 5, tag: f"t{1}" }
    twice(&k)
    print(f"{k.get()} {count(k)}")
    let t = Tally{ n: 1, tag: f"t{2}" }
    print(f"{count(t)} {t.n}")

    // Errors: boxed by a return, by ?, and lent.
    match parse("") {
        Ok(v)  => print(f"ok {v}")
        Err(e) => print(describe(e))
    }
    match outer("") {
        Ok(v)  => print(f"ok {v}")
        Err(e) => print(f"outer: {e.message()}")
    }
    match outer("abc") {
        Ok(v)  => print(f"ok {v}")
        Err(e) => print(describe(e))
    }
    let bad = BadInput{ what: f"lent{1}" }
    print(describe(bad))
    print(bad.what)
    print("end")
}
