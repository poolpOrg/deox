// A borrow a call returned through one ref mut handle is counted in the
// object like any other: a change through a second handle traps
// (SPEC §2.9).
struct Bag {
    items: List[string]
}

fn main() {
    var items = List[string]()
    items.push("kept")
    let a = ref mut Bag{ items: items }
    let b = a.copy()
    let first = a.items.get(0) or return  // borrows through a until the end of main
    print(first)
    b.items.clear()  // changes the object through b: trap
    print("unreachable")
}
