// A borrow made for one call is counted in the object while the call
// runs when the callee is also handed a ref mut handle that may lead to
// the same object: a change through that handle traps instead of
// freeing what the argument points at (SPEC §2.9).
struct Noisy {
    name: string
}

fn mk(n: int) -> ref mut Noisy { return ref mut Noisy{ name: f"fresh-noisy-value-{n}" } }

fn use_both(s: string, k: ref mut Noisy) -> string {
    print("called")
    k.name = f"renamed-{s.len()}-long-enough-for-the-heap"  // s points at the name: trap
    return s.copy()
}

fn main() {
    let h = mk(1)
    let k = h.copy()
    print(use_both(h.name, k))
    print("unreachable")
}
