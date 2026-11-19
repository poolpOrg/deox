// A place inside the object behind a ref mut handle is assigned through
// the handle (ok/xlassign.aj). What is reached through a shared borrow
// stays read-only: a borrowed parameter, a borrow local read through the
// handle, an immutable handle.
struct Noisy {
    name: string
}

struct M {
    a: Noisy
    list: List[Noisy]
}

fn through_param(m: M) {
    m.a.name = "x"  // ERROR "cannot assign through m: it is immutable"
}

fn through_local(h: ref mut M) {
    let b = h.a
    b.name = "x"  // ERROR "cannot assign through b: it is immutable"
    let e = h.list[0]
    e.name = "x"  // ERROR "cannot assign through e: it is immutable"
}

fn through_ref(r: ref M) {
    r.a.name = "x"  // ERROR "the target is immutable"
    r.list[0] = Noisy{ name: "x" }  // ERROR "the target is immutable"
}

fn main() {}
