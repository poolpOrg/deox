// Dynamic dispatch through an interface and closures handed to sort.
import "os"
import "strings"

interface Shape {
    fn area() -> f64
}

struct Circle : Shape {
    r: f64
}
struct Rect : Shape {
    w: f64
    h: f64
}
struct Tri : Shape {
    b: f64
    h: f64
}

fn (c: Circle) area() -> f64 { return 3.141592653589793 * c.r * c.r }
fn (r: Rect) area() -> f64 { return r.w * r.h }
fn (t: Tri) area() -> f64 { return 0.5 * t.b * t.h }

fn main() {
    let args = os.args()
    let n = strings.parse_int(args.get(1) or "1000000") or 1000000
    mut shapes = List[Shape]()
    for i in 0..n {
        let k = f64(i % 100)
        let s: Shape = match i % 3 {
            0 => Circle{ r: k }
            1 => Rect{ w: k, h: 2.0 }
            _ => Tri{ b: k, h: 3.0 }
        }
        shapes.push(s)
    }
    mut total = 0.0
    for _ in 0..10 {
        for s in shapes { total += s.area() }
    }
    mut xs = List[int]()
    mut seed = 42
    for _ in 0..n {
        seed = (seed * 1103515245 + 12345) % 2147483648
        xs.push(seed)
    }
    xs.sort(fn(a, b) => a < b)
    mut checksum = 0
    for x in xs { checksum = (checksum * 31 + x) % 1000000007 }
    print(f"{total:.1f} {xs.get(0) or 0} {xs.get(size(n - 1)) or 0} {checksum}")
}
