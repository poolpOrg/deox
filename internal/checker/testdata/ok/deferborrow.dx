// A deferred body that keeps borrows through a handle (a let, a for
// loop, a match) runs when the block ends and again from the panic
// handler: the handler's copy of the body has frame slots of its own
// for the borrows it counts.
struct Noisy {
    name: string
}

fn (n: own Noisy) drop() { print(f"drop {n.name}") }

struct M {
    a: Noisy
    items: List[string]
    n: int
}

fn mk(k: int) -> ref mut M {
    mut items = List[string]()
    items.push(f"item-{k}-with-a-long-name")
    return ref mut M{ a: Noisy{ name: f"noisy-{k}-with-a-long-name" }, items: items, n: k }
}

fn boom(n: int) -> int {
    if n > 0 { panic("boom") }
    return n
}

fn work(h: ref mut M, k: ref mut M, n: int) -> int {
    defer {
        let name = h.a.name
        print(f"defer sees {name} {k.n}")
        for it in h.items {
            print(f"defer item {it}")
        }
        match h.items.get(0) {
            Some(s) => print(f"defer first {s}")
            None    => { }
        }
    }
    let b = k.a.name
    print(f"work {b}")
    return boom(n)
}

fn main() {
    let h = mk(1)
    let k = mk(2)
    print(f"{work(h, k, 0)}")
    print(f"{work(h, h, 0)}")
    print(f"{work(h, k, 1)}")
}
