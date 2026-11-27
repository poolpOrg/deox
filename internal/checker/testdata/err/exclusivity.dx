// SPEC §2.9: a borrow freezes the variable it derives from.
fn takes(s: own string) -> size { return s.len() }
fn grow(buf: inout strbuf, extra: string) { buf.push(extra) }

fn main() {
    mut s = "hello"
    let b = s[..1]
    s = "world"                                     // ERROR "cannot assign to s while b borrows"
    let n = takes(s)                                // ERROR "cannot move s while b borrows"
    print(b)

    mut xs = List[string]()
    xs.push("a")
    let first = xs.get(0)
    xs.push("b")                                    // ERROR "cannot call push on xs while first borrows"
    match first {
        Some(x) => print(x)
        None    => print("none")
    }

    mut items = List[string]()
    items.push("q")
    for item in items {
        items.push(item.copy())                     // ERROR "while item borrows"
    }

    mut opt = Some("v")
    match opt {
        Some(inner) => { opt = None }               // ERROR "cannot assign to opt while inner borrows"
        None        => {}
    }
    opt = None

    mut buf = strbuf()
    buf.push("x")
    let text = buf.into_string()
    mut sb = strbuf()
    grow(&sb, text)
    let tail = text[1..]
    {
        let inner = text[..1]
        print(inner)
    }
    print(tail)
}
