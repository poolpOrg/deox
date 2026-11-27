// Two lists cannot be compared, so a struct holding one is not
// equatable either; the message asks for a method on List that a
// program cannot add.
struct Big {
    limbs: List[u32]
}

fn main() {
    mut x = List[u32]()
    x.push(1)
    mut y = List[u32]()
    y.push(1)
    print(f"{x == y}")
    print(f"{Big{ limbs: x } == Big{ limbs: y }}")
}
