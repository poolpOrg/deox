// spawn f(args) where f is a function value: a named function held in
// a variable, one passed to a generic function under a bound, a
// closure without captures. The value and the arguments are evaluated
// where the spawn is written.
struct R {
    parts: List[string]
    n: int
}

struct Add {
    k: int
}

fn (a: own Add) run(out: own chan int) { out <- a.k + 1 }

fn (a: Add) peek(out: own chan int) { out <- a.k + 2 }

fn show(r: own R, out: own chan int) { out <- r.n + int(r.parts.len()) }

fn twice(n: int, out: own chan int) -> string {
    out <- n * 2
    return f"a result nobody reads: {n}"
}

fn run_value[F: fn(own R, own chan int) + shareable + copyable](f: own F, r: own R, out: own chan int) {
    spawn f(r, out)
}

fn main() {
    let out = chan int(8)
    mut r = R{ parts: List[string](), n: 7 }
    r.parts.push("x".copy())
    run_value(show, r, out.copy())
    print(f"{<-out or -1}")
    let f = show
    spawn f(R{ parts: List[string](), n: 20 }, out.copy())
    print(f"{<-out or -1}")
    // The function is still the caller's after the spawn.
    f(R{ parts: List[string](), n: 21 }, out.copy())
    print(f"{<-out or -1}")
    mut n = 30
    let g = twice
    spawn g(n, out.copy())
    n = 99
    print(f"{<-out or -1}")
    let h = fn(k: int, to: own chan int) { to <- k + 5 }
    spawn h(50, out.copy())
    print(f"{<-out or -1}")
    spawn Add{ k: 60 }.run(out.copy())
    print(f"{<-out or -1}")
    let a = Add{ k: 70 }
    spawn a.peek(out.copy())
    print(f"{<-out or -1}")
}
