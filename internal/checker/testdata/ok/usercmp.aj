struct Ver {
    major: int
    minor: int
}

fn (a: Ver) compare(b: Ver) -> int {
    if a.major != b.major { return if a.major < b.major { -1 } else { 1 } }
    return a.minor - b.minor
}

fn biggest[T: ordered + copyable](xs: List[T]) -> T {
    mut best = (xs.get(0) or panic("empty")).copy()
    for x in xs {
        if x > best { best = x.copy() }
    }
    return best
}

fn main() {
    let a = Ver{ major: 1, minor: 2 }
    let b = Ver{ major: 1, minor: 10 }
    print(f"{a < b} {a >= b} {b > a} {a <= a}")
    mut vs = List[Ver]()
    vs.push(Ver{ major: 2, minor: 0 })
    vs.push(Ver{ major: 3, minor: 1 })
    vs.push(Ver{ major: 1, minor: 9 })
    let top = biggest(vs)
    mut m = ordered_map[Ver, string]()
    m.insert(Ver{ major: 2, minor: 0 }, "two")
    m.insert(Ver{ major: 1, minor: 0 }, "one")
    mut keys = strbuf()
    m.each(fn(k: Ver, v: string) { print(f"{k.major}.{k.minor} {v}") })
    print(f"{top.major}.{top.minor}")
}
