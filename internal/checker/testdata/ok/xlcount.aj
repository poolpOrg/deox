// Every borrow kept through a ref mut handle counts itself in the
// object: a let, the bindings of a match, an if let or a while let, a
// for loop, whatever the borrow is made of. A change made through the
// same handle place that the checker has found disjoint from those
// borrows goes ahead; the count is released where the borrow ends, so a
// change through another handle is free again after it.
struct Noisy {
    name: string
    items: List[string]
    hits: int
    state: State
}

enum State {
    Idle
    Running(job: string)
}

fn (n: Noisy) label() -> borrow string { return n.name }

fn (n: inout Noisy) hit() { n.hits += 1 }

fn mk(n: int) -> ref mut Noisy {
    var items = List[string]()
    items.push(f"item-{n}-a")
    items.push(f"item-{n}-b")
    return ref mut Noisy{ name: f"noisy-{n}", items: items, hits: 0, state: State.Running(job: f"job-{n}") }
}

fn next(i: inout size) -> size {
    i += 1
    print(f"index asked {i}")
    return i - 1
}

struct Pair {
    inner: ref mut Noisy
    n: int
}

fn main() {
    let h = mk(1)
    let k = h.copy()

    // Sibling fields through the same handle, while borrows are kept.
    {
        let a = h.name
        let first = h.items.get(0) or return
        h.hits += 1
        h.state = State.Idle
        print(f"{a} {first} {h.hits}")
    }
    for it in h.items {
        h.hits += 1
        print(f"{it} {h.hits}")
    }
    {
        let a = h.label()
        print(a)
    }

    // A match holds its subject; an arm that binds nothing may replace it.
    match h.state {
        Running(job) => print(job)
        Idle         => { h.state = State.Running(job: "restarted") }
    }
    if let Running(job) = h.state {
        h.hits += 10
        print(f"{job} {h.hits}")
    } else {
        h.state = State.Idle
    }

    // The borrows above are gone: the other handle may change anything.
    k.items.clear()
    k.name = "renamed"
    k.hit()
    k.items.push("x")
    k.items.push("y")
    print(f"{h.name} {h.hits} {h.items.len()}")

    // A while let lets go of its subject each round and when it ends.
    var i = size(0)
    while let Some(it) = h.items.get(i) {
        print(it)
        i += 1
    }
    k.items.clear()

    // A borrow that leaves a block or an arm is held where it lands.
    {
        let j = match h.state {
            Running(job) => job
            Idle         => return
        }
        let n = {
            let q = h.name
            q
        }
        h.hits += 1
        print(f"{j} {n} {h.hits}")
    }
    k.state = State.Idle
    k.name = "again"

    // Two boxes on one path, and an index that runs once.
    var ps = List[Pair]()
    ps.push(Pair{ inner: mk(2), n: 0 })
    ps.push(Pair{ inner: mk(3), n: 0 })
    var at = size(0)
    {
        let name = ps[next(&at)].inner.name
        print(name)
    }
    let p = ref mut Pair{ inner: mk(4), n: 0 }
    let other = p.copy()
    {
        let name = p.inner.name
        p.n += 1
        print(f"{name} {p.n}")
    }
    other.inner = mk(5)
    print(p.inner.name)
}
