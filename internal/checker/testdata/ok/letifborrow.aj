struct Res {
    name: string
}

fn (r: own Res) drop() { print(f"drop {r.name}") }

struct Box {
    items: List[Res]
}

fn (b: Box) at(i: size) -> borrow Option[Res] { return b.items.get(i) }

fn member(b: Box, first: bool) -> Option[string] {
    let next = if first { b.at(0) } else { b.at(1) }
    return Some((next or return None).name.copy())
}

fn main() {
    var items = List[Res]()
    items.push(Res{ name: "zero" })
    items.push(Res{ name: "one" })
    let b = Box{ items: items }
    print(member(b, true) or "none")
    print(member(b, false) or "none")
    print("end")
}
