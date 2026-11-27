// An assignment to a field of an element behind a ref mut handle checks
// the object's count like any other change: a borrow kept through a
// second handle makes it trap (SPEC §2.9).
struct Noisy {
    name: string
}

struct M {
    list: List[Noisy]
}

fn main() {
    mut list = List[Noisy]()
    list.push(Noisy{ name: "kept-long-enough-for-the-heap" })
    let h = ref mut M{ list: list }
    let k = h.copy()
    let b = k.list[0].name  // borrows through k until the end of main
    print("assigning")
    h.list[0].name = f"renamed-{b.len()}"  // changes the object through h: trap
    print(b)
}
