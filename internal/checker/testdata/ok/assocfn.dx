// Functions declared on a type: `fn Point.origin()` has no receiver and
// lives in the type's namespace, beside the methods that are called on
// a value. On a generic type it names the type's parameters, and the
// call gives them, `Stack[int].of(3)`, or leaves them to inference.
struct Point {
    x: int
    y: int
}

fn Point.origin() -> Point {
    return Point{ x: 0, y: 0 }
}

fn Point.at(x: int, y: int) -> Point {
    return Point{ x: x, y: y }
}

fn (p: Point) plus(q: Point) -> Point {
    return Point.at(p.x + q.x, p.y + q.y)
}

struct Stack[T] {
    items: List[T]
    limit: size
}

fn Stack[T].with_limit(limit: size) -> Stack[T] {
    return Stack[T]{ items: List[T](), limit: limit }
}

fn Stack[T].of(x: own T) -> Stack[T] {
    mut s = Stack[T].with_limit(8)
    s.items.push(x)
    return s
}

// A where clause narrows the type's parameter for this function alone.
fn Stack[T].repeat(x: T, n: size) -> Stack[T] where T: copyable {
    mut s = Stack[T].with_limit(n)
    for _ in 0..n {
        s.items.push(x.copy())
    }
    return s
}

// A parameter of its own, after the type's.
fn Stack[T].mapped[U](from: List[U], f: fn(U) -> T) -> Stack[T] {
    mut s = Stack[T].with_limit(from.len())
    for u in from {
        s.items.push(f(u))
    }
    return s
}

fn (s: Stack[T]) len() -> size {
    return s.items.len()
}

enum Level {
    Low
    High
}

fn Level.parse(s: string) -> Option[Level] {
    return match s {
        "low"  => Some(Level.Low)
        "high" => Some(Level.High)
        _      => None
    }
}

type Celsius = f64

fn Celsius.freezing() -> Celsius {
    return 0.0
}

struct Noisy {
    name: string
}

fn (n: own Noisy) drop() {
    print(f"drop {n.name}")
}

fn Noisy.named(name: string) -> Noisy {
    return Noisy{ name: name.copy() }
}

fn apply(make: fn(int, int) -> Point) -> Point {
    return make(3, 4)
}

fn main() {
    let p = Point.origin().plus(Point.at(1, 2))
    print(f"{p.x} {p.y}")
    let a = Stack[int].of(7)
    let b: Stack[string] = Stack.with_limit(2)
    let c = Stack.of("inferred")
    let d = Stack.repeat(1.5, 3)
    mut words = List[string]()
    words.push("one")
    words.push("three")
    let e = Stack[size].mapped(words, fn(w) => w.len())
    let f = Stack[int].mapped[string](words, fn(w: string) -> int { return int(w.len()) * 2 })
    print(f"{a.len()} {a.limit} {b.len()} {b.limit} {c.items[0]} {d.len()} {d.items[2]} {e.items[1]} {f.items[0]}")
    match Level.parse("high") {
        Some(Level.High) => print("high")
        _                => print("other")
    }
    print(f"{int(Level.High)} {Level.count()} {f64(Celsius.freezing())}")
    let n = Noisy.named("kept")
    discard Noisy.named("temp")
    let q = apply(Point.at)
    print(f"{n.name} {q.x} {q.y}")
    // The prelude's own: a list made at its size.
    mut xs = List[int].with_capacity(16)
    xs.push(1)
    let zeros = List.filled(4, u8(0))
    let m = Map[string, int].with_capacity(64)
    print(f"{xs.len()} {zeros.len()} {zeros[3]} {m.len()}")
}
