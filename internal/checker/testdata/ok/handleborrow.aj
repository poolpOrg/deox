// A borrow read through a counted handle holds the place the handle is
// stored in until the borrow's scope ends. These are the uses that stay
// legal next to that rule: the handle is replaced after the borrow is
// gone, or what was read is a copy or a number, or the walk takes a
// handle of its own before it moves on.
struct Noisy {
    name: string
    items: List[string]
    hits: int
}

fn (n: own Noisy) drop() { print(f"drop {n.name}") }

fn (n: Noisy) label() -> borrow string { return n.name }

fn (n: inout Noisy) hit() { n.hits += 1 }

fn mk(n: int) -> ref mut Noisy {
    var items = List[string]()
    items.push(f"item-{n}")
    return ref mut Noisy{ name: f"noisy-{n}", items: items, hits: 0 }
}

struct Node {
    name: string
    next: Option[ref mut Node]
}

fn node(n: int, next: own Option[ref mut Node]) -> ref mut Node {
    return ref mut Node{ name: f"node-{n}", next: next }
}

struct Holder {
    h: ref mut Noisy
    other: ref mut Noisy
    n: int
}

fn bump(n: inout int, by: string) { n += int(by.len()) }

// The walk copies the next handle before it lets go of the current one.
fn last(head: ref mut Node) -> string {
    var cur = head.copy()
    loop {
        let next = match cur.next {
            Some(n) => n.copy()
            None    => break
        }
        cur = next
    }
    return cur.name.copy()
}

// A binding that is itself a handle may be assigned through: it holds
// where the handle is stored, not the object.
fn rename_next(head: ref mut Node, name: string) {
    match head.next {
        Some(n) => { n.name = name.copy() }
        None    => { }
    }
}

fn main() {
    var h = mk(1)
    {
        let a = h.name
        let first = h.items[0]
        print(f"in scope: {a} {first} {h.hits}")
    }
    {
        let l = h.label()  // may point anywhere in the object
        print(f"label: {l}")
    }
    h.hit()
    h = mk(2)  // the borrows are gone
    let copied = h.name.copy()
    let count = h.items.len()
    h = mk(3)
    print(f"{copied} {count} {h.name}")

    var s = Holder{ h: mk(4), other: mk(5), n: 0 }
    bump(&s.h.hits, s.h.name)  // two fields of one object
    let a = s.h.name
    s.other = mk(6)  // a sibling place
    s.n = 7
    print(f"{a} {s.other.name} {s.n} {s.h.hits}")

    let head = node(1, Some(node(2, Some(node(3, None)))))
    rename_next(head, "second")
    print(last(head))
    if let Some(n) = head.next { print(n.name) }

    var all = List[ref mut Noisy]()
    all.push(mk(8))
    all.push(mk(9))
    for x in all {
        x.hit()
        let name = x.name
        print(f"{name} {x.hits}")
    }
    {
        let found = all.get(1) or return
        found.hit()  // through the binding, which is a handle
        print(f"{found.hits}")
    }
    all.clear()
    print("end")
}
