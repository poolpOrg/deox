// A named function is a fn value: passed where a fn type is wanted,
// stored in a struct or a list, bound by a let, from this package or
// another.
import "strings"

fn by_len(a: string, b: string) -> bool { return a.len() < b.len() }
fn shout(s: string) -> string { return strings.to_upper(s) + "!" }
fn twice(f: fn(string) -> string, s: string) -> string { return f(f(s)) }
fn count_down(n: int, out: chan int) {
    var i = n
    while i > 0 { out <- i; i -= 1 }
}

// A named function or a closure without captures has no environment:
// it crosses into a task and copies, so a type parameter bounded by
// its fn type can ask for shareable and copyable.
fn run_all[F: fn(string) -> string + shareable + copyable](f: own F, words: own List[string], out: own chan string) {
    let g = f.copy()
    for w in words { out <- g(w) + f(w) }
}

fn apply_all(steps: List[fn(string) -> string], s: string) -> string {
    var out = s.copy()
    for st in steps { out = st(out) }
    return out
}

fn main() {
    var h = heap(by_len)
    for w in ["ccc", "a", "bb"] { h.push(w.copy()) }
    print(f"{h.pop() or "?"} {h.pop() or "?"} {h.pop() or "?"}")
    print(twice(shout, "hi"))
    print(f"[{twice(strings.trim_space, "  x  ")}]")
    let upper = strings.to_upper
    print(upper("abc"))
    var steps = List[fn(string) -> string]()
    steps.push(shout)
    steps.push(strings.to_lower)
    steps.push(fn(s) => s + s)
    print(apply_all(steps, "Mixed"))
    let run: fn(int, chan int) = count_down
    let ch = chan int(8)
    run(3, ch.copy())
    print(f"{<-ch or 0} {<-ch or 0} {<-ch or 0}")
    var xs = List[string]()
    for w in ["pear", "fig", "banana"] { xs.push(w.copy()) }
    xs.sort(by_len)
    print(strings.join(xs, ","))
    let out = chan string(8)
    var ws = List[string]()
    ws.push("a")
    spawn run_all(shout, ws, out.copy())
    var ws2 = List[string]()
    ws2.push("c")
    spawn run_all(fn(s) => s + "?", ws2, out.copy())
    let first = <-out or "?"
    let second = <-out or "?"
    print(if first < second { first + " " + second } else { second + " " + first })
}
