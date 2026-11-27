// Cleanup on panic: defers and destructors of every live frame run,
// innermost first, after the message.
struct Guard {
    name: string
}

fn (g: own Guard) drop() { print(f"drop {g.name}") }

fn inner(n: int) -> int {
    let g = Guard{ name: "inner" }
    defer print("inner deferred")
    if n > 2 { panic(f"too big: {n}") }
    return n
}

fn outer(n: int) -> int {
    let g = Guard{ name: "outer" }
    defer print("outer deferred")
    {
        let h = Guard{ name: "block" }
        print(f"block {h.name}")
    }
    let dead = Guard{ name: "moved" }
    let kept = dead
    return inner(n) + 1
}

fn main() {
    defer print("main deferred")
    print(f"{outer(1)}")
    print(f"{outer(3)}")
    print("unreachable")
}
