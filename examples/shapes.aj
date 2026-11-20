// Shapes: structs, an enum, methods in the three receiver modes, an
// interface and generic functions. SYNTAX.md §6-§7.
import "math"

struct Point {
    x: f64
    y: f64
}

// A borrowed receiver reads, an inout receiver changes the caller's
// value, an own receiver consumes it.
fn (p: Point) norm() -> f64 { return math.sqrt(p.x * p.x + p.y * p.y) }

fn (p: inout Point) scale(k: f64) {
    p.x *= k
    p.y *= k
}

fn (p: own Point) into_tuple() -> (f64, f64) { return (p.x, p.y) }

/// What the generic functions below ask of a type. It is structural: a
/// type with these methods satisfies it, claimed or not.
interface Shape {
    fn area() -> f64
    fn name() -> string
}

// A struct may claim the interface; the compiler then checks the claim
// where the struct is declared.
struct Square : Shape {
    side: f64
}

fn (s: Square) area() -> f64 { return s.side * s.side }
fn (s: Square) name() -> string { return "square" }

struct Triangle {
    a: Point
    b: Point
    c: Point
}

fn (t: Triangle) area() -> f64 {
    let twice = (t.b.x - t.a.x) * (t.c.y - t.a.y) - (t.c.x - t.a.x) * (t.b.y - t.a.y)
    return math.abs(twice) / 2.0
}

fn (t: Triangle) name() -> string { return "triangle" }

// An enum is a closed set of shapes in one type; a match names them all.
enum Figure {
    Circle(r: f64)
    Rect(w: f64, h: f64)
    Empty
}

fn (f: Figure) area() -> f64 {
    return match f {
        Circle(r)  => 3.14159 * r * r
        Rect(w, h) => w * h
        Empty      => 0.0
    }
}

fn (f: Figure) name() -> string {
    return match f {
        Circle(_)  => "circle"
        Rect(w, h) => if w == h { "square rect" } else { "rect" }
        Empty      => "nothing"
    }
}

// Generic over any Shape, compiled once per type it is used with.
fn total[T: Shape](xs: []T) -> f64 {
    var sum = 0.0
    for x in xs { sum += x.area() }
    return sum
}

// Keeping one of the elements copies it, so the bound says copyable.
fn largest[T: Shape + copyable](xs: []T) -> Option[T] {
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

fn describe[T: Shape](x: T) -> string { return f"{x.name()} of area {x.area():.2f}" }

fn main() {
    var p = Point{ x: 3.0, y: 4.0 }
    print(f"norm {p.norm():.1f}")
    p.scale(2.0)
    print(f"scaled norm {p.norm():.1f}")
    let (x, y) = p.into_tuple()
    print(f"as a tuple ({x:.1f}, {y:.1f})")

    let squares = [Square{ side: 1.0 }, Square{ side: 2.5 }, Square{ side: 2.0 }]
    print(f"squares: total {total(squares[..]):.2f}")
    match largest(squares[..]) {
        Some(s) => print(f"largest: {describe(s)}")
        None    => print("largest: none")
    }

    let figures = [
        Figure.Circle(r: 1.0),
        Figure.Rect(w: 2.0, h: 3.0),
        Figure.Rect(w: 2.0, h: 2.0),
        Figure.Empty,
    ]
    for f in figures { print(describe(f)) }
    print(f"figures: total {total(figures[..]):.2f}")
    let label = match largest(figures[..]) or Figure.Empty {
        Circle(_) => "round"
        _         => "angular"
    }
    print(f"the largest figure is {label}")

    let t = Triangle{ a: Point{ x: 0.0, y: 0.0 }, b: Point{ x: 4.0, y: 0.0 }, c: Point{ x: 0.0, y: 3.0 } }
    print(describe(t))

    // An interface is also a type: values of different types behind it,
    // the method found at run time.
    var all = List[Shape]()
    all.push(Square{ side: 3.0 })
    all.push(Figure.Circle(r: 2.0))
    all.push(t)
    var sum = 0.0
    for s in all {
        print(f"{s.name()}: {s.area():.2f}")
        sum += s.area()
    }
    print(f"all: total {sum:.2f}")

    let none = List[Square]()
    match largest(none[..]) {
        Some(s) => print(f"of no squares, the largest: {describe(s)}")
        None    => print(f"of no squares: total {total(none[..]):.2f}, no largest")
    }
}
