fn append_all(dst: inout List[int], src: List[int]) {
    for x in src {
        dst.push(x)
    }
}

fn main() {
    mut xs = List[int]()
    xs.push(1)
    append_all(&xs, xs)
    print(f"{xs.len()}")
}
