struct P {
    x: int
    y: int
}

enum E {
    A(int, int)
    B
}

fn add(
    a: int,
    b: int,
) -> int {
    return a + b
}

fn first[T: copyable, U](a: T, b: U) -> T {
    return a.copy()
}

fn main() {
    let xs = [
        1,
        2,
        3,
    ]
    let t = (
        1,
        "two",
    )
    let p = P{
        x: 1,
        y: 2,
    }
    let m: Map[string, int] = Map()
    let e = E.A(
        1,
        2,
    )
    match e {
        A(a, b) => print(f"{a + b}")
        B       => print("b")
    }
    let (n, s) = t
    let f = fn(a: int, b: int) => a + b
    print(f"{xs[2]} {n} {s} {p.x + p.y} {m.len()} {add(1, 2)} {first(1, "x")} {f(2, 3)}")
}
