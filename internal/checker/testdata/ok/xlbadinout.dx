// A place passed by & through a ref mut handle is held exclusively for
// the call, as by an inout method: the callee may not keep a borrow of
// the object through another handle while it writes through the place
// (SPEC §2.9).
struct Noisy {
    name: string
}

struct M {
    a: Noisy
}

fn noisy(n: int) -> Noisy { return Noisy{ name: f"fresh-noisy-value-{n}" } }

fn set_keep(x: inout Noisy, k: ref mut M) {
    print("called")
    let b = k.a.name  // a borrow of the object the caller holds: trap
    x = noisy(2)
    print(b)
}

fn main() {
    let h = ref mut M{ a: noisy(1) }
    let k = h.copy()
    set_keep(&h.a, k)
    print("unreachable")
}
