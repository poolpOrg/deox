// A large borrowed parameter is passed by address. Every way a function
// is reached gives it the same value: a direct call with a local, a
// field, an element, a temporary, a package-level var, the object
// behind a handle; a function value, a method value, an interface, a
// closure, a spawned call, a generic instance; and the helpers behind
// ==, <, a Map key and an f-string.
struct State {
    w: [8]u64
    n: int
    name: string
}

struct Block {
    w: [16]u64
}

struct Holder {
    s: State
    b: Block
}

interface Summed {
    fn total() -> u64
}

var counter: Block = Block{ w: [16]u64{} }

fn state(k: u64) -> State {
    var w = [8]u64{}
    for i in 0..size(8) { w[i] = k + u64(i) }
    return State{ w: w, n: int(k), name: f"state-{k}" }
}

fn block(k: u64) -> Block {
    var w = [16]u64{}
    for i in 0..size(16) { w[i] = k * u64(i + 1) }
    return Block{ w: w }
}

fn sum(s: State) -> u64 {
    var t: u64 = 0
    for x in s.w { t += x }
    return t + u64(s.name.len())
}

fn (s: State) total() -> u64 { return sum(s) }

fn (s: State) equals(o: State) -> bool { return s.n == o.n && s.name == o.name }

fn (s: State) compare(o: State) -> int { return s.n - o.n }

fn (s: State) hash() -> u64 { return u64(s.n) * 31 + sum(s) }

fn (s: State) format() -> string { return f"<{s.name} {s.n}>" }

fn (s: State) name_of() -> borrow string { return s.name }

fn (b: Block) fold() -> u64 {
    var t: u64 = 0
    for i in 0..size(16) { t = t * 3 + b.w[i] }
    return t
}

// Reads the block it was given after the package-level one has been
// changed: its parameter is the value at the call, whatever it was read
// from.
fn fold_after_bump(b: Block) -> u64 {
    counter.w[0] += 1000
    return b.fold()
}

fn two(a: Block, b: Block, s: State, k: u64) -> u64 { return a.fold() + b.fold() * 2 + sum(s) + k }

fn deferred(s: State) -> u64 {
    defer print(f"deferred {s.name}")
    return sum(s)
}

fn pick[T](a: T, b: T, first: bool) -> borrow T from a {
    if first { return a }
    return a
}

fn walk(s: State, depth: int) -> u64 {
    if depth == 0 { return sum(s) }
    return walk(s, depth - 1) + 1
}

fn apply(f: fn(State) -> u64, s: State) -> u64 { return f(s) }

fn through(x: Summed) -> u64 { return x.total() }

fn on_task(b: Block, out: own chan u64) { out <- b.fold() }

fn main() {
    let s = state(1)
    let b = block(2)
    var h = Holder{ s: state(3), b: block(4) }
    let arr = [block(5), block(6)]
    var list = List[State]()
    list.push(state(7))
    // Direct calls.
    print(f"{sum(s)} {s.total()} {b.fold()} {h.b.fold()} {sum(h.s)} {arr[1].fold()} {sum(list[0])} {sum(state(8))} {block(9).fold()}")
    print(f"{two(b, h.b, s, 1)} {two(arr[0], arr[1], h.s, 2)} {two(block(1), b, state(2), 3)}")
    // A package-level var is read at the call.
    for i in 0..size(16) { counter.w[i] = u64(i) }
    print(f"{fold_after_bump(counter)} {counter.w[0]} {counter.fold()}")
    // Through handles.
    let r = ref state(10)
    let m = ref mut Holder{ s: state(11), b: block(12) }
    print(f"{r.total()} {m.b.fold()} {sum(m.s)} {two(m.b, b, m.s, 4)}")
    // Function values, method values, an interface, a closure.
    let f = sum
    let kept = state(20)
    let k = fn(x: State) -> u64 => sum(x) + sum(kept)
    print(f"{f(s)} {k(h.s)} {apply(sum, s)} {apply(k, h.s)} {apply(fn(x) => x.total(), s)} {through(state(13))}")
    // The helpers.
    let s2 = state(1)
    var keyed = Map[State, int]()
    keyed[state(14)] = 1
    keyed[state(14)] = 2
    print(f"{s == s2} {s == h.s} {s < h.s} {keyed.len()} {s} {h.s.name_of()} {pick(s, h.s, true).n}")
    // A deferred statement, recursion, a generic instance, a task.
    print(f"{deferred(h.s)} {walk(s, 50)} {pick(b, h.b, false).fold()}")
    let out = chan u64(1)
    spawn on_task(b, out.copy())
    print(f"{<-out or 0}")
    h.s.n += 1
    print(f"{sum(h.s)} {h.s}")
}
