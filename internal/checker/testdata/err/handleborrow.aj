// What is read through a counted handle lives only while the handle
// stays where it is stored: a borrow taken through a handle holds that
// place, so the handle cannot be replaced, moved or dropped under it,
// and the object cannot be changed through the same place.
struct Noisy {
    name: string
    items: List[string]
}

fn (n: Noisy) label() -> borrow string { return n.name }

fn (n: inout Noisy) rename(s: own string) { n.name = s }

fn mk(n: int) -> ref mut Noisy {
    var items = List[string]()
    items.push(f"item-{n}")
    return ref mut Noisy{ name: f"noisy-{n}", items: items }
}

fn imk(n: int) -> ref Noisy { return ref Noisy{ name: f"noisy-{n}", items: List[string]() } }

struct Node {
    name: string
    next: Option[ref mut Node]
}

fn node(n: int, next: own Option[ref mut Node]) -> ref mut Node {
    return ref mut Node{ name: f"node-{n}", next: next }
}

struct Holder {
    h: ref mut Noisy
    i: ref Noisy
}

struct Pair {
    inner: ref mut Noisy
}

fn eat(h: own ref mut Noisy) { discard h }

fn swap_in(h: inout ref mut Noisy, s: string) -> size {
    h = mk(77)
    return s.len()
}

fn use_both(s: string, k: ref mut Noisy) -> size {
    k.name = f"renamed-{s.len()}"
    return s.len()
}

fn (n: Noisy) poke(k: ref mut Noisy) -> size {
    k.name = "poked"
    return n.name.len()
}

fn assign_handle() {
    var h = mk(1)
    let a = h.name
    h = mk(2)  // ERROR "cannot assign to h while a borrows h.name"
    print(a)
}

fn assign_immutable_handle() {
    var h = imk(1)
    let a = h.name
    h = imk(2)  // ERROR "cannot assign to h while a borrows h.name"
    print(a)
}

fn move_handle() {
    let h = mk(1)
    let a = h.items[0]
    eat(h)  // ERROR "cannot move h while a borrows h.items"
    print(a)
}

fn move_into_block() {
    let h = mk(1)
    let a = h.label()
    {
        let k = h  // ERROR "cannot move h while a borrows from it"
        print(k.name)
    }
    print(a)
}

fn in_loop() {
    var h = mk(1)
    for it in h.items {
        h = mk(2)  // ERROR "cannot assign to h while it borrows h.items"
        print(it)
    }
}

fn walk() -> string {
    var cur = node(1, Some(node(2, None)))
    while let Some(n) = cur.next {
        cur = n.copy()  // ERROR "cannot assign to cur while n borrows cur.next"
    }
    return cur.name.copy()
}

fn temporary() {
    let a = mk(1).name  // ERROR "this borrows a temporary"
    print(a)
    let h = imk(2)
    let w = weak h
    let b = (w.upgrade() or return).name  // ERROR "this borrows a temporary"
    print(b)
}

fn leaves_block() {
    let a = {
        let h = mk(1)
        h.name  // ERROR "this value borrows from h, which is destroyed at the end of this block"
    }
    print(a)
}

fn stored_in_a_struct() {
    var s = Holder{ h: mk(1), i: imk(2) }
    let a = s.h.name
    let b = s.i.name
    s.h = mk(3)                        // ERROR "cannot assign through s.h while a borrows s.h.name"
    s.i = imk(4)                       // ERROR "cannot assign through s.i while b borrows s.i.name"
    s = Holder{ h: mk(5), i: imk(6) }  // ERROR "cannot assign to s while"
    print(a + b)
}

fn stored_in_a_collection() {
    var xs = List[ref mut Noisy]()
    xs.push(mk(1))
    let a = xs[0].name
    xs.clear()  // ERROR "cannot call clear on xs while a borrows from it"
    var m = Map[string, ref mut Noisy]()
    m.insert("k", mk(2))
    let b = m["k"].name
    discard m.remove("k")  // ERROR "cannot call remove on m while b borrows from it"
    print(a + b)
}

fn stored_in_an_object() {
    let p = ref mut Pair{ inner: mk(1) }
    let a = p.inner.name
    p.inner = mk(3)  // ERROR "cannot assign through p.inner while a borrows p.inner.name"
    print(a)
}

fn same_handle() {
    let h = mk(1)
    let a = h.label()
    h.rename("other")  // ERROR "cannot call rename on h while a borrows from it"
    let b = h.items.get(0) or return
    h.items.clear()   // ERROR "cannot call clear on h.items while"
    h.name = "third"  // ERROR "cannot assign through h.name while a borrows h"
    print(a + b)
}

fn parameter(h: inout ref mut Noisy) {
    let a = h.name
    h = mk(2)  // ERROR "cannot assign to h while a borrows h.name"
    print(a)
}

fn closure() {
    var h = mk(1)
    let a = h.name
    let f = fn() { h = mk(2) }  // ERROR "cannot assign to h while a borrows h.name" // ERROR "cannot move h while a borrows h.name"
    f()
    print(a)
}

fn one_call() {
    var h = mk(1)
    print(f"{swap_in(&h, h.name)}")  // ERROR "h is borrowed mutably and used again in the same call"
    print(f"{use_both(h.name, h)}")  // ERROR "the call is also given that ref mut handle"
    print(f"{h.poke(h)}")            // ERROR "the call is also given that ref mut handle"
}

fn main() {
    assign_handle()
    assign_immutable_handle()
    move_handle()
    move_into_block()
    in_loop()
    print(walk())
    temporary()
    leaves_block()
    stored_in_a_struct()
    stored_in_a_collection()
    stored_in_an_object()
    same_handle()
    var h = mk(9)
    parameter(&h)
    closure()
    one_call()
}
