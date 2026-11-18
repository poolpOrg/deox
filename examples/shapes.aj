// Structs, enums, methods, interfaces, generics. SYNTAX.md §6-§7.
pub struct Point {
    pub x: f64
    pub y: f64
}

pub enum Shape {
    Circle(r: f64)
    Rect(w: f64, h: f64)
    Empty
}

fn (p: Point) norm() -> f64 { return (p.x * p.x + p.y * p.y).sqrt() }
fn (p: inout Point) scale(k: f64) { p.x *= k; p.y *= k }
fn (p: own Point) into_tuple() -> (f64, f64) { return (p.x, p.y) }

fn (s: Shape) area() -> f64 {
    match s {
        Circle(r)  => 3.14159 * r * r
        Rect(w, h) => w * h
        Empty      => 0.0
    }
}

fn (f: own File) drop() { close(f.fd) }

pub interface HasArea {
    fn area() -> f64
}

pub interface Iterator {
    type Item
    fn next(inout) -> Option[Item]
}

struct Circle : HasArea {
    r: f64
}

fn largest[T: HasArea](xs: []T) -> Option[T] {
    var best: Option[T] = None
    for x in xs {
        if let Some(b) = best {
            if x.area() > b.area() { best = Some(x.copy()) }
        } else {
            best = Some(x.copy())
        }
    }
    return best
}

fn collect[I, T](it: I) -> List[T] where I: Iterator, I.Item == T {
    var out = List[T]()
    while let Some(x) = it.next() { out.push(x) }
    return out
}

fn zeroed[N: size]() -> [N]u8 { return [N]u8{} }

fn (l: List[T]) get(i: size) -> borrow Option[T] { return l.items[i] }
fn pick(a: Table, b: Table, k: Key) -> borrow Row from a { return a.lookup(k) }

fn demo() {
    let p = Point{ x: 1.0, y: 2.0 }
    let c = Shape.Circle(r: 2.0)
    var q = Point{ x: 0.0, y: 0.0 }
    q.scale(2.0)
    let xs = List[int]()
    let ys: List[int] = List()
    let sign = if p.x < 0.0 { -1 } else { 1 }
    let label = match c {
        Circle(_) => "round"
        _         => "angular"
    }
    xs.sort(fn(a, b) { return a.key < b.key })
    let doubled = xs.map(fn(x) => x * 2)
}
