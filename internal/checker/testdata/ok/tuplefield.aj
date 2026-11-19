type Pair = (int, string)

struct Box {
    pair: (int, (string, List[int]))
    at: Pair
}

fn bump(n: inout int) {
    n += 1
}

fn both(a: inout int, b: inout string) {
    a += 1
    b = b + "!"
}

fn second(p: Pair) -> borrow string {
    return p.1
}

fn describe(o: Option[(int, string)]) -> string {
    return match o {
        Some(t) => f"{t.0}:{t.1}"
        None    => "none"
    }
}

fn swap[A: copyable, B: copyable](t: (A, B)) -> (B, A) {
    return (t.1.copy(), t.0.copy())
}

fn main() {
    let t = (1, "two", 3.5)
    print(f"{t.0} {t.1} {t.2}")

    var m = (1, "a")
    m.0 = 10
    m.1 = "b"
    m.0 += 5
    bump(&m.0)
    both(&m.0, &m.1)
    print(f"{m.0} {m.1}")

    let n = ((1, 2), (3, (4, 5)))
    print(f"{n.0.1} {n.1.0} {n.1.1.0} {n.1.1.1} {(n.0).0}")

    let p: Pair = (7, "seven")
    print(f"{p.0} {second(p)} {p.1.len()}")

    var b = Box{ pair: (1, ("x", List[int]())), at: (2, "y") }
    b.pair.1.1.push(3)
    b.pair.0 = b.at.0 + int(b.pair.1.1.len())
    b.at.1 = b.pair.1.0 + "z"
    print(f"{b.pair.0} {b.pair.1.0} {b.pair.1.1.len()} {b.at.1}")

    let h = ref mut (1, "h")
    h.0 = 5
    h.1 = h.1 + "i"
    let r = ref (2, "r")
    print(f"{h.0} {h.1} {r.0} {r.1}")

    let xs = [(1, "one"), (2, "two")]
    var sum = 0
    for x in xs { sum += x.0 }
    print(f"{sum} {xs[1].1} {describe(Some((3, "three")))} {describe(None)}")

    let s = swap((1, "s"))
    print(f"{s.0} {s.1} {(4, 5).1}")
    let name = t.1.copy()
    print(name)
}
