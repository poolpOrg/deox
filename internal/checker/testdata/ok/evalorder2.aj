// Evaluation order, the forms evalorder.aj does not hold: a compound
// assignment whose value changes its target, for every kind of target;
// a callee that is computed; a place passed by & whose index has an
// effect; chains of strings; a map store. Each operand prints when it
// runs. Both backends must agree under any C compiler: C leaves the
// order of a call's arguments and of an operator's operands open.
struct P {
    a: int
    b: int
}

struct Box {
    n: int
    items: List[int]
}

mut global: int = 1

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

fn bump_global() -> int {
    global += 10
    return global
}

fn bump_box(b: ref mut Box) -> int {
    b.n += 10
    return b.n
}

fn double(x: int) -> int { return x * 2 }

fn negate(x: int) -> int { return -x }

fn pick(name: string) -> fn(int) -> int {
    print(f"  pick {name}")
    if name == "double" { return double }
    return negate
}

fn add_to(slot: inout int, v: int) {
    print(f"  add_to {v}")
    slot += v
}

fn two(a: inout int, b: inout int) { a += b }

fn through(p: inout P) {
    p.a += bump(&p.a)
    p.b -= bump(&p.a)
}

fn param(n: inout int) {
    n += bump(&n)
    n *= bump(&n)
}

fn sum(xs: ..int) -> int {
    mut r = 0
    for x in xs { r = r * 10 + x }
    return r
}

fn opt(a: int, b: int = t("default b", 7), c: int = t("default c", 8)) -> int { return a * 100 + b * 10 + c }

fn (b: Box) plus(x: int) -> int { return b.n + x }

fn make_box(name: string) -> Box {
    print(f"  box {name}")
    return Box{ n: 1, items: List.filled(2, 0) }
}

fn main() {
    print("compound assignment: the value, then the target as the value left it")
    mut n = 1
    n += bump(&n)
    print(f"{n}")
    n -= bump(&n)
    print(f"{n}")
    n = 3
    n *= bump(&n)
    print(f"{n}")
    n <<= bump(&n) - 170
    print(f"{n}")
    n |= bump(&n)
    print(f"{n}")
    mut p = P{ a: 1, b: 2 }
    p.a += bump(&p.a)
    p.b += bump(&p.a)
    print(f"{p.a} {p.b}")
    through(&p)
    print(f"{p.a} {p.b}")
    mut tup = (1, 2)
    tup.0 += bump(&tup.0)
    tup.1 *= bump(&tup.0)
    print(f"{tup.0} {tup.1}")
    param(&n)
    print(f"{n}")
    global += bump_global()
    print(f"{global}")
    global *= bump_global() - 30
    print(f"{global}")
    let h = ref mut Box{ n: 1, items: List.filled(3, 1) }
    h.n += bump_box(h.copy())
    print(f"{h.n}")
    mut xs = List.filled(3, 1)
    xs[size(t("index", 1))] += t("value", 5)
    xs[0] += bump(&xs[0])
    xs[2] -= bump(&xs[0])
    print(f"{xs[0]} {xs[1]} {xs[2]}")
    mut arr = [1, 2, 3]
    arr[size(t("ai", 2))] *= t("av", 4)
    arr[0] += bump(&arr[0])
    print(f"{arr[0]} {arr[1]} {arr[2]}")
    mut m = Map[string, int]()
    m[s("key")] = t("stored", 3)
    m[s("key")] += t("added", 4)
    print(f"{m["<key>"]}")
    mut f = 1.5
    f += f64(bump(&n)) / 1000.0
    print(f"{f > 1.0}")

    print("a callee that is computed, a receiver that is made")
    print(f"{pick("double")(t("arg", 21))}")
    print(f"{pick("negate")(pick("double")(t("inner", 4)))}")
    print(f"{make_box("recv").plus(t("plus", 2))}")
    print(f"{make_box("a").plus(1) + make_box("b").plus(2) * make_box("c").plus(3)}")

    print("a place passed by & and what stands beside it")
    add_to(&xs[size(t("slot", 1))], t("amount", 9))
    add_to(&arr[size(t("aslot", 0))], t("aamount", 2))
    two(&xs[size(t("left", 0))], &arr[size(t("right", 1))])
    add_to(&h.items[size(t("hslot", 2))], t("hamount", 6))
    print(f"{xs[0]} {xs[1]} {arr[0]} {h.items[2]}")

    print("strings and literals")
    print(s("a") + s("b") + s("c"))
    print(f"{s("x") + s("y") == s("z") + s("w")}")
    print(f"{s("p") < s("q")} {s("r").len() + s("st").len()}")
    let lit = P{ b: t("field b", 2), a: t("field a", 1) }
    let pair = (t("first", 1), [t("e0", 2), t("e1", 3)], s("third"))
    print(f"{lit.a} {lit.b} {pair.0} {pair.1[1]} {pair.2}")
    n = 5
    print(f"{n + bump(&n)} {bump(&n) + n} {n * bump(&n) - n}")
    print(f"{t("l", 1) << size(t("r", 3))} {t("m", 7) % t("d", 4)} {-t("neg", 5) + t("pos", 6)}")
    print(f"{t("c1", 1) > 0 && bump(&n) > 0 || t("never", 1) > 0} {n}")

    print("a variadic part and defaults")
    print(f"{sum(t("v1", 1), t("v2", 2), t("v3", 3))}")
    print(f"{sum(n, bump(&n) - n, n - bump(&n))}")
    print(f"{opt(t("a", 1))} {opt(c: t("named c", 3), a: t("named a", 2))}")
    print(f"{n} {global} {tup.0}")
}
