// The snippets of docs/from-rust.md, in one program that compiles.
import "strings"

struct Point {
    x: f64
    y: f64
}

enum Shape {
    Circle(r: f64)
    Rect(w: f64, h: f64)
    Empty
}

enum ParseError {
    Empty
    BadDigit(at: size)
}

fn (e: ParseError) message() -> string {
    return match e {
        Empty        => "nothing to parse"
        BadDigit(at) => f"bad digit at {at}"
    }
}

interface Area {
    fn area() -> f64
}

fn (s: Shape) area() -> f64 {
    return match s {
        Circle(r)  => 3.14159 * r * r
        Rect(w, h) => w * h
        Empty      => 0.0
    }
}

fn (p: Point) norm2() -> f64 { return p.x * p.x + p.y * p.y }

fn (p: inout Point) scale(k: f64) {
    p.x *= k
    p.y *= k
}

fn (p: own Point) into_tuple() -> (f64, f64) { return (p.x, p.y) }

fn length(s: string) -> size { return s.len() }

fn append(buf: inout strbuf, s: string) { buf.push(s) }

fn consume(s: own string) -> size { return s.len() }

fn first(xs: []string) -> borrow string { return xs[0] }

fn total[T: Area](xs: []T) -> f64 {
    var sum = 0.0
    for x in xs { sum += x.area() }
    return sum
}

fn largest[T: ordered + copyable](xs: []T) -> Option[T] {
    if xs.len() == 0 { return None }
    var m = xs[0].copy()
    for x in xs {
        if x > m { m = x.copy() }
    }
    return Some(m)
}

fn digits(s: string) -> Result[int, ParseError] {
    if s.len() == 0 { return Err(ParseError.Empty) }
    var n = 0
    for i in 0..s.len() {
        if s[i] < '0' || s[i] > '9' { return Err(ParseError.BadDigit(at: i)) }
        n = n * 10 + int(s[i] - '0')
    }
    return Ok(n)
}

fn sum_of(a: string, b: string) -> Result[int, ParseError] {
    let x = digits(a)?
    return Ok(x + digits(b)?)
}

struct Node {
    value: int
    parent: Option[weak mut Node]
    children: List[ref mut Node]
}

fn main() {
    let x = 5
    var count = 0
    let ratio: f64 = 0.5

    let s = "hello".copy()
    let t = s.copy()
    var buf = strbuf()
    append(&buf, s)
    print(f"{length(t)} {consume(s)} {buf.len()}")

    var p = Point{ x: 3.0, y: 4.0 }
    p.scale(ratio)
    let (px, py) = p.into_tuple()

    let shapes = [Shape.Circle(r: 1.0), Shape.Rect(w: 2.0, h: 3.0), Shape.Empty]
    print(f"{total(shapes):.2f} {px + py} {largest([x, 9, 4]) or 0}")

    let n = digits("42") or 0
    let m = digits("4x") or return
    let k = match sum_of("1", "") {
        Ok(v)  => v
        Err(e) => {
            print(e.message())
            -1
        }
    }
    if let Some(i) = strings.index("a=b", "=") { count += int(i) }
    let big = digits("7") or panic("7 is a number")
    print(f"{n} {m} {k} {count} {big}")

    var xs = List[int]()
    xs.push(1)
    let doubled = xs.map(fn(v) => v * 2)
    for v in xs { count += v }
    for i in 0..xs.len() { count += xs[i] }
    let words = ["b", "a"]
    print(f"{first(words)} {doubled.len()} {count} {u8.wrapping_add(250, 10)} {i32(x)}")

    let shared = ref Point{ x: 0.0, y: 0.0 }
    let also = shared.copy()
    let root = ref mut Node{ value: 1, parent: None, children: List() }
    let child = ref mut Node{ value: 2, parent: Some(weak root), children: List() }
    root.children.push(child.copy())
    child.value += 1
    print(f"{also.norm2()} {root.children.len()} {child.value}")

    let ch = chan string(1)
    spawn fn() { ch <- "from a task" }
}

fn dial(addr: string, timeout: int = 30) -> int {
    return int(addr.len()) + timeout
}

fn join(parts: ..string) -> string {
    var sb = strbuf()
    for p in parts { sb.push(p) }
    return sb.into_string()
}

fn arguments(a: string, b: string, list: List[string]) -> string {
    return f"{join(a, b)} {join(..list)} {dial(a)}"
}
