// A temporary on the right of && is dropped even when && skipped it.
fn name(i: int) -> string {
    return f"member number {i}"
}

fn main() {
    mut kept = List[string]()
    for i in 0..4 {
        if i != 1 && name(i) == "nobody" { print("found") }
        kept.push(f"kept string {i}")
        kept.push(f"another one {i}")
    }
    for k in kept { print(k) }
}
