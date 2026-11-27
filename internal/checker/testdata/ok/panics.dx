// A panic runs destructors and defers on its way out, then aborts.
struct Guard {
    name: string
}
fn (g: own Guard) drop() { print(f"drop {g.name}") }

fn inner(xs: List[int]) {
    let g = Guard{ name: "inner" }
    defer print("defer inner")
    let i: size = 10
    print(f"{xs[i]}")
    print("not reached")
}

fn main() {
    let g = Guard{ name: "main" }
    defer print("defer main")
    mut xs = List[int]()
    xs.push(1)
    {
        let scoped = Guard{ name: "scoped" }
        print("in block")
    }
    inner(xs)
    print("not reached")
}
