// Evaluation order: operands left to right, as written, in every
// composite expression; an assignment evaluates its right side before
// it locates its target. Each operand prints when it runs, and a read
// of a variable next to a call that changes it shows which came first.
// Both backends must agree, whatever C leaves open.
struct P {
    a: int
    b: int
    c: int
}

enum E {
    V(x: int, y: int)
    N
}

fn t(name: string, v: int) -> int {
    print(f"  {name}")
    return v
}

fn s(name: string) -> string {
    print(f"  {name}")
    return f"<{name}>"
}

fn bump(n: inout int) -> int {
    n += 10
    return n
}

fn grow(xs: inout List[int]) -> size {
    xs.push(int(xs.len()) * 100)
    return xs.len() - 1
}

fn three(a: int, b: int, c: int) -> int { return a * 100 + b * 10 + c }

fn (p: P) sum(x: int) -> int { return p.a + p.b + p.c + x }

fn mk(name: string) -> P {
    print(f"  {name}")
    return P{ a: 1, b: 2, c: 3 }
}

struct Pair {
    name: string
    count: int
}

fn refill(xs: inout List[string]) -> string {
    let k = xs.len()
    xs.clear()
    xs.push(f"refilled-{k}")
    return f"refilled-{k}"
}

fn count_up(n: inout int) -> string {
    n += 1
    return f"pair-{n}"
}

fn main() {
    print("binary")
    print(f"{t("l", 1) + t("r", 2)}")
    print(f"{t("a", 1) * t("b", 2) - t("c", 3)}")
    print(f"{t("l", 1) < t("r", 2)}")
    print(s("l") + s("m") + s("r"))
    print(f"{s("l") == s("r")}")
    var n = 1
    print(f"{n + bump(&n)}")
    print(f"{bump(&n) + n}")
    print(f"{n * 2 + bump(&n) * 3 + n}")
    print(f"{n == bump(&n)}")
    print(f"{n < bump(&n)}")
    print(f"{n << 1 | bump(&n)}")
    print("call arguments")
    print(f"{three(t("a", 1), t("b", 2), t("c", 3))}")
    print(f"{three(n, bump(&n), n)}")
    print(f"{three(c: t("c", 3), a: t("a", 1), b: t("b", 2))}")
    print(f"{mk("recv").sum(t("arg", 4))}")
    print("literals")
    let tup = (t("a", 1), t("b", 2), t("c", 3))
    let (ta, tb, tc) = tup
    print(f"{ta}{tb}{tc}")
    let (u1, u2, u3) = (n, bump(&n), n)
    print(f"{u1} {u2} {u3}")
    let arr = [t("a", 1), t("b", 2), t("c", 3)]
    print(f"{arr[0]}{arr[1]}{arr[2]}")
    let arr2 = [n, bump(&n), n]
    print(f"{arr2[0]} {arr2[1]} {arr2[2]}")
    let p = P{ c: t("c", 3), a: t("a", 1), b: t("b", 2) }
    print(f"{p.a}{p.b}{p.c}")
    let p2 = P{ a: n, b: bump(&n), c: n }
    print(f"{p2.a} {p2.b} {p2.c}")
    let e = E.V(x: n, y: bump(&n))
    match e {
        V(x, y) => print(f"{x} {y}")
        N       => { }
    }
    print("interpolation")
    print(f"{t("a", 1)} {t("b", 2)} {t("c", 3)}")
    print(f"{n} {bump(&n)} {n}")
    print("index")
    var xs = List[int]()
    xs.push(7)
    xs.push(8)
    print(f"{xs[size(t("i", 0))] + xs[size(t("j", 1))]}")
    print(f"{xs.len() + grow(&xs)}")
    print(f"{grow(&xs) + xs.len()}")
    print(f"{xs[0] + int(grow(&xs))}")
    var grid = [[1, 2], [3, 4]]
    print(f"{grid[size(t("row", 1))][size(t("col", 0))]}")
    print("conditions")
    if n < bump(&n) { print("then") } else { print("else") }
    if t("a", 1) == t("b", 1) { print("eq") }
    let w = if n > bump(&n) { t("then", 1) } else { t("else", 2) }
    print(f"{w}")
    while t("c1", n) > bump(&n) { print("never") }
    match (n, bump(&n)) {
        (a, b) => print(f"{a} {b}")
    }
    match (t("a", 1), t("b", 2)) {
        (1, 2) => print("12")
        _      => print("other")
    }
    print("ranges and slices")
    for i in t("lo", 0)..t("hi", 2) { print(f"{i}") }
    print(f"{xs[size(t("from", 1))..size(t("to", 3))].len()}")
    print("assignment")
    var ys = List[int]()
    ys.push(1)
    ys[size(t("target", 0))] = t("value", 5)
    print(f"{ys[0]}")
    ys[0] = int(grow(&ys)) + ys[0]
    print(f"{ys.len()} {ys[0]}")
    n = n + bump(&n)
    print(f"{n}")
    var q = P{ a: 0, b: 0, c: 0 }
    q.a = bump(&q.a) + q.a
    print(f"{q.a}")
    n += bump(&n)
    print(f"{n}")
    ys[size(t("ct", 0))] += t("cv", 1)
    print(f"{ys[0]}")
    print("or and short circuit")
    print(f"{t("a", 0) > 0 && t("b", 1) > 0} {t("c", 1) > 0 || t("d", 1) > 0}")
    print(f"{xs.get(size(t("k", 99))) or t("fallback", -1)}")
    print("a change before a read, and reads that are copies")
    var names = List[string]()
    names.push(f"first-{n}")
    names.push(f"second-{n}")
    print(f"{refill(&names) == names[0]}")
    print(f"{names[0]} {refill(&names)} {names.len()}")
    print(f"{names[0].len() == refill(&names).len()}")
    print(f"{names[0].copy() == refill(&names)}")
    var pr = Pair{ name: f"pair-{n}", count: 0 }
    print(f"{pr.name == count_up(&pr.count)}")
    print("nested")
    print(f"{three(t("a", 1) + t("b", 2), [t("c", 3), t("d", 4)][size(t("e", 1))], t("f", 5) * n)}")
}
