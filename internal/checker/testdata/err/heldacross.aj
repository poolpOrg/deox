// Operands are evaluated left to right. One that is read where it lies,
// a borrow or a collection being indexed, may not be followed in the
// same expression by one that changes or moves what it reads from: the
// operation still needs the first after the second has run.
struct P {
    name: string
    n: int
}

struct Bag {
    items: List[string]
}

fn strs(n: int) -> List[string] {
    var xs = List[string]()
    for i in 0..n { xs.push(f"s{i}") }
    return xs
}

fn take_all(xs: inout List[string]) -> string {
    xs.clear()
    return "taken"
}

fn reset(xs: inout List[string]) -> size {
    xs.clear()
    xs.push("only")
    return 0
}

fn eat(xs: own List[string]) -> string {
    discard xs
    return "eaten"
}

fn first(xs: List[string]) -> borrow string { return xs[0] }

fn rename(p: inout P) -> string {
    p.name = "renamed"
    return "old"
}

fn wipe(b: ref mut Bag) -> string {
    b.items.clear()
    return "wiped"
}

fn main() {
    var xs = strs(2)
    print(f"{xs[0] == take_all(&xs)}")           // ERROR "xs is changed here while the left operand, evaluated before it, still reads from it"
    print(xs[0] + take_all(&xs))                 // ERROR "xs is changed here while the left operand"
    print(f"{xs[0] < take_all(&xs)}")            // ERROR "xs is changed here while the left operand"
    print(f"{first(xs) == take_all(&xs)}")       // ERROR "xs is changed here while the left operand"
    if xs[0] == take_all(&xs) { print("same") }  // ERROR "xs is changed here while the left operand"
    let ys = strs(2)
    print(f"{xs[0] == ys[reset(&xs)]}")  // ERROR "xs is changed here while the left operand"
    var p = P{ name: "p", n: 1 }
    print(f"{p.name == rename(&p)}")    // ERROR "p is changed here while the left operand"
    print(xs[reset(&xs)])               // ERROR "xs is changed here while the collection being indexed"
    print(f"{xs[reset(&xs)..].len()}")  // ERROR "xs is changed here while the collection being indexed"
    xs[reset(&xs)] = "target"           // ERROR "xs is changed here while the collection being indexed"
    var m = Map[string, List[string]]()
    m.insert("k", strs(1))
    print(f"{m["k"][reset(&m["k"])]}")  // ERROR "m is changed here while the collection being indexed"
    match (xs.get(0), reset(&xs)) {     // ERROR "xs is changed here while an earlier element of the tuple"
        (Some(a), n) => print(f"{a} {n}")
        (None, n)    => print("none")
    }
    let h = ref mut Bag{ items: strs(2) }
    print(f"{h.items[0] == wipe(h)}")  // ERROR "h is changed here while the left operand"
    let zs = strs(2)
    print(f"{zs[0] == eat(zs)}")  // ERROR "zs is changed here while the left operand"
}
