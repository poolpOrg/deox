// A place inside the object behind a ref mut handle is assigned as it
// is passed by &, however deep it lies: a field of a field, an element,
// a field of an element. The assignment checks the same run-time count
// (SPEC §2.9), so a borrow of a sibling through the same handle does
// not stop it.
struct Noisy {
    name: string
}

struct Inner {
    f: Noisy
    hits: int
}

struct M {
    a: Noisy
    inner: Inner
    list: List[Noisy]
    pair: (int, string)
}

fn noisy(n: int) -> Noisy { return Noisy{ name: f"noisy-{n}" } }

fn set(x: inout string) { x = "set" }

fn main() {
    mut list = List[Noisy]()
    list.push(noisy(1))
    list.push(noisy(2))
    let h = ref mut M{ a: noisy(0), inner: Inner{ f: noisy(3), hits: 0 }, list: list, pair: (1, "one") }
    h.a.name = "renamed"
    h.inner.f.name = "inner"
    h.inner.hits += 2
    h.list[1] = noisy(5)
    h.list[0].name = "first"
    h.pair.1 = "two"
    print(f"{h.a.name} {h.inner.f.name} {h.inner.hits} {h.list[0].name} {h.list[1].name} {h.pair.1}")
    let kept = h.inner.f.name  // counted in the object until main ends
    h.a.name = "sibling"       // through the same handle, and disjoint
    set(&h.a.name)
    print(f"{kept} {h.a.name}")
}
