// Generics, interfaces, associated types, closures.
pub interface HasArea {
    fn area() -> f64
}

pub interface Iterator {
    type Item
    fn next(inout) -> Option[Item]
}

struct Square : HasArea {
    side: f64
}
fn (s: Square) area() -> f64 { return s.side * s.side }

struct Counter {
    n: int
    limit: int
}
fn (c: inout Counter) next() -> Option[int] {
    if c.n >= c.limit { return None }
    c.n += 1
    return Some(c.n)
}

fn largest[T: HasArea + copyable](xs: []T) -> Option[T] {
    var best: Option[T] = None
    for x in xs {
        let better = match best {
            Some(b) => x.area() > b.area()
            None    => true
        }
        if better { best = Some(x.copy()) }
    }
    return best
}

fn collect[I, T](it: own I) -> List[T] where I: Iterator, I.Item == T {
    var out = List[T]()
    var iter = it
    while let Some(x) = iter.next() { out.push(x) }
    return out
}

fn sum_areas[T: HasArea](xs: []T) -> f64 {
    var total = 0.0
    for x in xs { total += x.area() }
    return total
}

fn max[T: ordered + copyable](a: T, b: T) -> T {
    if a > b { return a.copy() }
    return b.copy()
}

fn apply[T, U](x: T, f: fn(T) -> U) -> U { return f(x) }

fn zeroed[N: size]() -> [N]u8 { return [N]u8{} }

fn main() {
    let squares = [Square{ side: 1.0 }, Square{ side: 2.0 }]
    let big = largest(squares[..])
    let total = sum_areas(squares[..])
    let m = max(3, 4)
    let ms = max("a", "b")
    let doubled = apply(21, fn(x) => x * 2)
    let named = apply(1, fn(x: int) -> int { return x + 1 })
    let ints: List[int] = collect(Counter{ n: 0, limit: 5 })
    let also = collect[Counter, int](Counter{ n: 0, limit: 2 })
    for c in (Counter{ n: 0, limit: 3 }) { print(f"{c}") }
    let dyn: HasArea = Square{ side: 3.0 }
    let xs = List[int]()
    let ys: List[int] = List()
    let z = zeroed[8]()
    print(f"{total} {m} {ms} {doubled} {named} {dyn.area()} {ints.len()} {also.len()} {xs.len()} {ys.len()} {z.len()}")
    match big {
        Some(s) => print(f"{s.area()}")
        None    => print("none")
    }
}
