// A closure that captured a list by move and changes it: the change
// must be made to the closure's own variable, the environment, and be
// there at the next call and when the closure is dropped.
fn main() {
    mut ms = List[string]()
    ms.push(f"first-string-long-enough-{1}")
    ms.push(f"second-string-long-enough-{2}")
    let f = fn() -> size {
        discard ms.pop()
        for i in 0..40 { ms.push(f"pushed-string-long-enough-{i}") }
        return ms.len()
    }
    print(f"{f()}")
    print(f"{f()}")
    mut n = 0
    let g = fn() -> int {
        n += 1
        return n
    }
    print(f"{g()} {g()} {g()} {n}")
}
