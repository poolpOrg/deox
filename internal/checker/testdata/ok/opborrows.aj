// Operators that are methods take their operands by borrow like any
// call: on values that own memory, through a ref mut handle, on
// temporaries and on a generic type, with every result dropped once.
struct Poly {
    coef: List[int]
    name: string
}

fn (p: own Poly) drop() {
    if p.name.len() > 0 {
        print(f"drop {p.name}")
    }
}

fn Poly.of(a: int, b: int, name: string) -> Poly {
    var c = List[int]()
    c.push(a)
    c.push(b)
    return Poly{ coef: c, name: name.copy() }
}

fn (a: Poly) add(b: Poly) -> Poly {
    var c = List[int]()
    var i: size = 0
    while i < a.coef.len() || i < b.coef.len() {
        c.push((a.coef.get(i) or 0) + (b.coef.get(i) or 0))
        i += 1
    }
    return Poly{ coef: c, name: f"({a.name}+{b.name})" }
}

fn (a: Poly) neg() -> Poly {
    var c = List[int]()
    for x in a.coef {
        c.push(-x)
    }
    return Poly{ coef: c, name: f"-{a.name}" }
}

fn (a: Poly) sub(b: Poly) -> Poly {
    return a + -b
}

fn (a: Poly) at(x: int) -> int {
    var r = 0
    var i = a.coef.len()
    while i > 0 {
        i -= 1
        r = r * x + a.coef[i]
    }
    return r
}

struct Pt[T: numeric] {
    x: T
    y: T
}

fn (a: Pt[T]) add(b: Pt[T]) -> Pt[T] {
    return Pt[T]{ x: a.x + b.x, y: a.y + b.y }
}

fn (a: Pt[T]) mul(b: Pt[T]) -> Pt[T] {
    return Pt[T]{ x: a.x * b.x, y: a.y * b.y }
}

struct Holder {
    p: Poly
    total: Poly
}

fn pick(c: bool, a: Poly, b: Poly) -> int {
    return (if c { a + b } else { a - b }).at(2)
}

fn twice[T: numeric](p: Pt[T]) -> Pt[T] {
    return p + p
}

fn main() {
    let a = Poly.of(1, 2, "a")
    let b = Poly.of(3, 4, "b")
    print(f"{(a + b).at(1)} {(a - b).at(1)} {(-a).at(3)} {(a + b + a + Poly.of(5, 6, "t")).at(1)}")
    print(f"{pick(true, a, b)} {pick(false, a, b)}")
    let h = ref mut Holder{ p: Poly.of(1, 1, "hp"), total: Poly.of(0, 0, "ht") }
    h.total += h.p
    h.total += a + b
    h.total = h.total - h.p
    print(f"{h.total.at(1)} {h.total.name}")
    var xs = List[Poly]()
    xs.push(Poly.of(1, 0, "x0"))
    xs.push(Poly.of(0, 1, "x1"))
    var sum = Poly.of(0, 0, "zero")
    for x in xs {
        sum += x
    }
    sum = xs[0] + xs[1] + sum
    print(f"{sum.at(10)} {sum.name}")
    let o: Option[Poly] = Some(Poly.of(7, 7, "opt"))
    if let Some(p) = o {
        print(f"{(p + p).at(1)}")
    }
    let q = Pt[int]{ x: 1, y: 2 } + Pt[int]{ x: 10, y: 20 } * Pt[int]{ x: 2, y: 2 }
    let r = twice(Pt[f64]{ x: 0.5, y: 1.5 })
    print(f"{q.x} {q.y} {r.x} {r.y}")
    print("end")
}
