// A modification through one ref mut handle while a borrow through
// another handle is live traps (SPEC §2.9).
struct Counter { name: string, n: int }

fn (c: inout Counter) bump() { c.n += 1 }

fn main() {
    let a = ref mut Counter{ name: "hits", n: 0 }
    let b = a.copy()
    let name = a.name      // borrows through a until the end of main
    print(f"{name}")
    b.bump()               // modifies through b: trap
    print("unreachable")
}
