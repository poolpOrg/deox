// Default arguments and the variadic part (SPEC §3.4).
struct Noisy {
    name: string
}

fn (n: own Noisy) drop() { print(f"drop {n.name}") }

interface Named {
    fn title() -> string
}

struct Cat {
    name: string
}

fn (c: Cat) title() -> string { return f"cat {c.name}" }

struct Dog {
    age: int
}

fn (d: Dog) title() -> string { return f"dog {d.age}" }

struct Counter {
    hits: int
    name: string
}

mut evaluated: int = 0

fn limit() -> int {
    evaluated += 1
    print(f"limit #{evaluated}")
    return 30
}

fn tag(s: string) -> Noisy {
    print(f"tag {s}")
    return Noisy{ name: s.copy() }
}

// A default is evaluated for each call that leaves the argument out,
// after the arguments that are written, in the order of the parameters.
fn connect(addr: string, timeout: int = limit(), retries: int = 3) -> string {
    return f"{addr} {timeout} {retries}"
}

fn greet(who: string = "world", from: Noisy = tag("nobody")) -> string {
    return f"hello {who} from {from.name}"
}

fn seeded(xs: List[int] = List.filled(2, 7)) -> int {
    mut s = 0
    for x in xs { s += x }
    return s
}

fn scaled[T: numeric + trivial](x: T, times: int = 2) -> T {
    mut r = x
    for _ in 1..times { r += x }
    return r
}

fn depth(n: int = 3) -> int {
    if n == 0 { return 0 }
    return 1 + depth(n - 1)
}

struct Conn {
    host: string
}

fn Conn.open(host: string, port: int = 80) -> string { return f"{host}:{port}" }

fn (c: Conn) get(path: string = "/", tries: int = 1) -> string { return f"{c.host}{path} x{tries}" }

// The callee sees a slice; each argument is borrowed for the call.
fn total(label: string, xs: ..string) -> size {
    mut n: size = label.len()
    for x in xs { n += x.len() }
    return n
}

fn sum(xs: ..int) -> int {
    mut s = 0
    for x in xs { s += x }
    return s
}

fn largest[T: ordered + copyable](first: T, rest: ..T) -> T {
    mut best = first.copy()
    for x in rest {
        if x > best { best = x.copy() }
    }
    return best
}

fn names(ns: ..Noisy) -> string {
    mut sb = strbuf()
    for n in ns {
        sb.push(n.name)
        sb.push(" ")
    }
    return sb.into_string()
}

fn titles(xs: ..Named) -> string {
    mut sb = strbuf()
    for x in xs {
        sb.push(x.title())
        sb.push(";")
    }
    return sb.into_string()
}

fn present(xs: ..Option[int]) -> int {
    mut n = 0
    for x in xs {
        if x != None { n += 1 }
    }
    return n
}

fn apply(x: int, fs: ..fn(int) -> int) -> int {
    mut r = x
    for f in fs { r = f(r) }
    return r
}

fn longest(xs: ..string) -> borrow string {
    mut best: size = 0
    for i in 0..xs.len() {
        if xs[i].len() > xs[best].len() { best = i }
    }
    return xs[best]
}

fn (c: inout Counter) add(amounts: ..int) {
    for a in amounts { c.hits += a }
}

fn count_all(lists: ..List[int]) -> size {
    mut n: size = 0
    for l in lists { n += l.len() }
    return n
}

fn bump(n: inout int) -> int {
    n += 1
    return n
}

fn main() {
    print(connect("a"))
    print(connect("b", 5))
    print(connect("c", retries: 1))
    print(connect(retries: 9, addr: "d", timeout: 8))
    print(f"evaluated {evaluated}")

    print(greet())
    print(greet("you"))
    print(greet(from: tag("me")))
    print("after greet")

    print(f"{seeded()} {seeded(List.filled(3, 1))}")
    print(f"{scaled(4)} {scaled(1.5, 3)} {scaled(2, times: 5)}")
    print(f"{depth()} {depth(5)}")
    print(Conn.open("example"))
    print(Conn.open("example", 8080))
    let c = Conn{ host: "ex" }
    print(c.get())
    print(c.get("/x"))
    print(c.get(tries: 4))

    // A function value has the function's type: every argument, the
    // variadic part as a slice.
    let f = connect
    print(f("e", 1, 2))
    let g = sum
    print(f"{g([4, 5][..])}")

    let a = f"a{1}"
    let b = f"bb{2}"
    print(f"{total("x", a, b)} {total("x")} {total("xy", a)}")
    print(f"{a} {b}")
    print(f"{sum()} {sum(1)} {sum(1, 2, 3)} {sum(sum(1, 2), sum(), sum(3))}")

    mut xs = List[int]()
    xs.push(4)
    xs.push(5)
    let arr = [1, 2, 3]
    print(f"{sum(..xs)} {sum(..arr)} {sum(..[7, 8])} {sum(..xs[1..])} {sum(..List[int]())}")
    print(f"{largest(3, 9, 4)} {largest(2.5)} {largest("b", "a", "c")}")

    let n1 = Noisy{ name: "one" }
    print(names(n1, tag("tmp"), n1, tag("other")))
    print("after names")
    print(names())

    let cat: Named = Cat{ name: "tom" }
    let dog: Named = Dog{ age: 3 }
    print(titles(cat, dog, cat))
    print(f"{present(Some(1), None, Some(3))} {present()}")
    let k = 10
    print(f"{apply(1)} {apply(1, fn(v) => v + k, fn(v) => v * 2)}")
    print(f"{longest(a, b, "c").len()} {longest(a, b)}")

    mut counter = Counter{ hits: 0, name: "c" }
    counter.add()
    counter.add(1, 2, 3)
    counter.add(..arr)
    print(f"{counter.hits}")

    let h = ref mut Counter{ hits: 1, name: f"h{1}" }
    let h2 = ref mut Counter{ hits: 2, name: f"h{2}" }
    print(f"{total(h.name, h2.name, h.name)} {sum(h.hits, h2.hits)}")
    h.add(h2.hits, 5)
    print(f"{h.hits}")

    mut n = 1
    print(f"{sum(n, bump(&n), n)}")
    print(f"{count_all(xs, List.filled(3, 0), xs)}")
    assert(evaluated == 2)
    assert(sum(1, 2) == 3, "a message of the caller's")
    print("end")
}
