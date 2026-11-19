// The program the debugger and panic-trace tests build: the tests name
// its lines, so a change here moves the numbers in main_test.go.
import "os"

struct Point {
    x: int
    y: int
}

fn (p: Point) sum() -> int {
    let a = p.x
    let b = p.y
    return a + b
}

fn inner(n: int, names: List[string]) -> int {
    let total = n * 2
    let label = f"n={n}"
    if total > 5 {
        panic(f"boom {label}")
    }
    return total + int(names.len())
}

fn outer(n: int) -> int {
    var names = List[string]()
    names.push("a")
    let p = Point{ x: n, y: 1 }
    let s = p.sum()
    let r = inner(s, names)
    return r + 1
}

fn worker(c: own chan int, n: int) {
    let v = outer(n)
    c <- v
}

fn main() {
    let first = outer(1)
    print(f"first {first}")
    let args = os.args()
    let mode = args.get(1) or "none"
    let c = chan int()
    let c2 = c.copy()
    if mode == "main" {
        let m = outer(5)
        print(f"unreachable {m}")
    } else if mode == "task" {
        spawn worker(c.copy(), 7)
    } else if mode == "closure" {
        spawn fn() {
            let w = outer(9)
            c2 <- w
        }
    } else if mode == "apply" {
        let f = fn(n: int) -> int {
            return outer(n)
        }
        let m = f(4)
        print(f"unreachable {m}")
    } else {
        spawn worker(c.copy(), 0)
    }
    let got = <-c or 0
    print(f"got {got}")
}
