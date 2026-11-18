// Scalars, structs, enums, methods, control flow.
pub struct Point {
    pub x: f64
    pub y: f64
}

pub enum Shape {
    Circle(r: f64)
    Rect(w: f64, h: f64)
    Empty
}

fn (p: Point) norm() -> f64 { return p.x * p.x + p.y * p.y }
fn (p: inout Point) scale(k: f64) { p.x *= k; p.y *= k }
fn (p: own Point) into_tuple() -> (f64, f64) { return (p.x, p.y) }

fn (s: Shape) area() -> f64 {
    return match s {
        Circle(r)  => 3.14159 * r * r
        Rect(w, h) => w * h
        Empty      => 0.0
    }
}

fn classify(code: int) -> string {
    return match code {
        200 | 204 => "ok"
        400..=499 => "client error"
        _         => "other"
    }
}

fn loops(n: size) -> size {
    var total: size = 0
    for i in 0..n { total += i }
    var k = 0
    while k < 10 { k += 1 }

    outer:
    for i in 0..n {
        for j in 0..n {
            if i == j { continue outer }
            if j > i { break outer }
        }
    }
    loop { if total > 0 { break } else { total += 1 } }
    return total
}

fn values() {
    let p = Point{ x: 1.0, y: 2.0 }
    var q = Point{ x: 0.0, y: 0.0 }
    q.scale(2.0)
    let (a, b) = q.into_tuple()
    let sign = if p.x < 0.0 { -1 } else { 1 }
    let c = Shape.Circle(r: 2.0)
    let label = match c {
        Circle(_) => "round"
        _         => "angular"
    }
    let arr = [1, 2, 3]
    let zeroed = [4]u8{}
    let first = arr[0]
    let n = p.norm() + a + b + f64(sign) + f64(first) + f64(zeroed[1])
    let flag = n > 1.0 && label.len() > 0
    let bits = (1 << 4) | 0xf0 ^ ~0
    let s = f"{p.x} and {label} and {flag} and {bits}"
    print(s)
}

fn main() {
    values()
    print(classify(200))
    discard loops(3)
}
