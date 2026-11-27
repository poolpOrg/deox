// A borrow made for one call, one operator or one index counts itself
// in the object behind a ref mut handle while the operation runs, when
// what runs meanwhile could reach another handle to it (SPEC §2.9).
// Everything here goes ahead: reads through the other handle, changes
// the checker has found disjoint, and counts released where the
// operation ends.
struct Noisy {
    name: string
}

struct M {
    a: Noisy
    b: Noisy
    n: int
    list: List[Noisy]
}

struct Node {
    name: string
    next: Option[ref mut Node]
}

fn noisy(n: int) -> Noisy { return Noisy{ name: f"noisy-{n}" } }

fn mk(n: int) -> ref mut M {
    mut list = List[Noisy]()
    list.push(noisy(n + 1))
    list.push(noisy(n + 2))
    return ref mut M{ a: noisy(n), b: noisy(n + 3), n: 0, list: list }
}

fn reads(s: string, k: ref mut M) -> size { return s.len() + k.b.name.len() }

fn keeps(s: string, k: ref mut M) -> size {
    let b = k.b.name  // a second borrow of the object, through k
    return s.len() + b.len()
}

fn set_read(x: inout Noisy, s: string) -> string {
    x = noisy(90)
    return s.copy()
}

fn set_look(x: inout Noisy, k: ref mut M) -> int {
    x = noisy(91)
    return k.n  // a number is read, not borrowed
}

fn two(x: inout Noisy, y: inout Noisy) {
    x = noisy(92)
    y = noisy(93)
}

fn bump(n: inout int) -> int {
    n += 1
    return n
}

fn use3(s: string, n: int, k: ref mut M) -> size { return s.len() + size(n) + k.list.len() }

fn at(k: ref mut M) -> size { return k.list.len() - 1 }

fn suffix(k: ref mut M) -> string { return f"-{k.n}" }

fn call(s: string, f: fn() -> size) -> string { return f"{s}/{f()}" }

fn (n: Node) depth() -> int {
    return match n.next {
        Some(m) => 1 + m.depth()
        None    => 1
    }
}

fn rename(n: ref mut Node, s: string) { n.name = s.copy() }

fn main() {
    let h = mk(1)
    let k = h.copy()
    defer print(f"deferred {reads(h.a.name, k)}")
    print(f"{reads(h.a.name, k)}")
    print(f"{keeps(h.a.name, k)}")
    print(set_read(&h.a, h.b.name))
    print(f"{set_look(&h.b, k)} {h.b.name}")
    two(&h.a, &h.b)
    print(f"{h.a.name} {h.b.name}")
    print(f"{use3(h.a.name, bump(&h.n), k)}")
    print(h.a.name + suffix(k))
    print(h.list[at(k)].name)
    print(f"{h.list[at(k)].name == h.list[1].name}")
    print(call(h.a.name, fn() -> size { return k.list.len() }))
    // The count ends with the call: the object is free again.
    k.a = noisy(7)
    k.list.clear()
    print(f"{h.a.name} {h.list.len()}")

    // A method called through a handle to a type that holds handles to
    // its own type counts the object for the call.
    let tail = ref mut Node{ name: "tail", next: None }
    let head = ref mut Node{ name: "head", next: Some(tail.copy()) }
    print(f"{head.depth()}")
    rename(tail, head.name)
    print(tail.name)
}
