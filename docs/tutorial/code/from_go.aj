// The snippets of docs/from-go.md, in one program that compiles.
import "os"
import "strings"

struct Point {
    x: int
    y: int
}

enum Shape {
    Circle(r: int)
    Rect(w: int, h: int)
}

enum MathError {
    DivideByZero
}

fn (e: MathError) message() -> string { return "division by zero" }

interface Named {
    fn name() -> string
}

fn (p: Point) name() -> string { return f"({p.x}, {p.y})" }

fn (p: inout Point) scale(k: int) {
    p.x *= k
    p.y *= k
}

fn add(a: int, b: int) -> int { return a + b }

pub fn area(s: Shape) -> int {
    return match s {
        Circle(r)  => 3 * r * r
        Rect(w, h) => w * h
    }
}

fn divide(a: int, b: int) -> Result[int, MathError] {
    if b == 0 { return Err(MathError.DivideByZero) }
    return Ok(a / b)
}

fn first[T: copyable](xs: []T) -> Option[T] {
    if xs.len() == 0 { return None }
    return Some(xs[0].copy())
}

fn find(ps: []Point, x: int) -> Option[Point] {
    for p in ps {
        if p.x == x { return Some(p.copy()) }
    }
    return None
}

fn worker(ch: own chan int) {
    ch <- 42
}

fn describe[T: Named](v: T) -> string { return v.name() }

fn main() -> Result[(), Error] {
    let x = 1
    var count = 0
    let name: string = "ada"
    defer print("done")

    var xs = List[int]()
    xs.push(4)
    var m = Map[string, int]()
    m["k"] = x
    let v = m.get("k") or 0
    for i in 0..10 { count += i }
    for x in xs { count += x }
    for (k, v) in m { print(f"{k}={v}") }
    while count > 40 { count -= 1 }
    loop { break }

    let q = divide(7, 2)?
    let text = os.read_file("/etc/hostname").wrap("reading the host name") or "unknown"
    let r = divide(1, 0) or -1
    discard divide(1, 1)

    var p = Point{ x: 1, y: 2 }
    p.scale(2)
    let found = find([p.copy()], 2)
    if let Some(hit) = found { print(describe(hit)) }

    let b: u8 = 200
    let wide = int(b) + add(q, r)
    let doubled = xs.map(fn(x) => x * 2)
    let s = f"{name} has {count}"
    print(f"{s} {v} {wide} {doubled.len()} {first(xs) or 0} {area(Shape.Rect(w: 2, h: 3))}")
    print(f"{strings.trim_space(text).len() > 0}")

    let ch = chan int(1)
    spawn worker(ch.copy())
    let got = <-ch or 0
    ch <- 1
    select {
        case n := <-ch: print(f"{got} then {n or 0}")
        default:        print("nothing yet")
    }
    return Ok(())
}

fn dial(addr: string, timeout: int = 30) -> int {
    return int(addr.len()) + timeout
}

fn join(parts: ..string) -> string {
    var sb = strbuf()
    for p in parts { sb.push(p) }
    return sb.into_string()
}

fn arguments() -> string {
    let xs = ["a", "b"]
    return f"{join(..xs)} {dial("host")}"
}
