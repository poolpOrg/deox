// A struct, a tuple, an array or an enum that is trivial to copy is an
// argument like any other: handed to the callee where it lies. What
// the checker lets beside a change of it gives one answer in both
// backends: a number read first, a change made first, a sibling place,
// an explicit copy, an element stored into a literal.
struct P {
    x: int
    y: int
}

struct Big {
    p: P
    t: (int, int)
    a: [4]int
    n: int
}

fn bump(n: inout int) -> int {
    n += 100
    return n
}

fn setp(p: inout P) -> P {
    p.x += 100
    return P{ x: 5, y: 6 }
}

fn setb(b: inout Big) -> int {
    b.p.x += 100
    b.t.0 += 100
    b.a[0] += 100
    b.n += 100
    return 7
}

fn first(p: P, n: int) -> int { return p.x * 1000 + n }

fn first_own(p: own P, n: int) -> int { return p.x * 1000 + n }

fn pair(t: (int, int), n: int) -> int { return t.0 * 1000 + n }

fn head(a: [4]int, n: int) -> int { return a[0] * 1000 + n }

fn num(k: int, n: int) -> int { return k * 1000 + n }

fn both(p: P, q: P) -> int { return p.x * 1000 + q.x }

fn (p: P) plus(n: int) -> int { return p.x * 1000 + n }

fn (p: own P) doubled() -> P { return P{ x: p.x * 2, y: p.y * 2 } }

fn main() {
    var p = P{ x: 1, y: 2 }
    var q = P{ x: 3, y: 4 }
    var b = Big{ p: P{ x: 1, y: 2 }, t: (1, 2), a: [1, 2, 3, 4], n: 1 }
    // A number is finished where it is read.
    print(f"{num(p.x, bump(&p.x))} {p.x + bump(&p.x)}")
    // The change comes first.
    print(f"{first(setp(&p), p.x)} {both(setp(&p), q)}")
    // Another variable, a sibling field.
    print(f"{first(p, bump(&q.x))} {first(b.p, bump(&b.n))} {pair(b.t, bump(&b.p.x))}")
    // A copy is a value of its own: the callee sees the struct as it was.
    print(f"{first(p.copy(), bump(&p.x))} {first_own(p.copy(), bump(&p.x))} {head(b.a.copy(), setb(&b))}")
    // A literal copies each element where it is evaluated.
    let t = (p, bump(&p.x))
    let arr = [q, setp(&q)]
    print(f"{t.0.x} {t.1} {arr[0].x} {arr[1].x} {q.x}")
    // An own parameter of a trivial type takes a copy: the caller keeps its value.
    let d = p.doubled()
    print(f"{d.x} {p.x} {p.plus(1)} {first_own(p, 2)} {p.x}")
    print(f"{b.p.x} {b.t.0} {b.a[0]} {b.n}")
}
