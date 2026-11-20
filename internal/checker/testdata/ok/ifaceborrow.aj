interface Named {
    fn title() -> string
}

struct Cat {
    name: string
}

fn (c: Cat) title() -> string { return f"cat {c.name}" }

struct Loud {
    name: string
}

fn (l: Loud) title() -> string { return f"loud {l.name}" }
fn (l: own Loud) drop() { print(f"drop {l.name}") }

fn same(x: Named) -> borrow Named { return x }
fn first(x: Named, y: Named) -> borrow Named from x { return x }
fn show(x: Named) -> string { return x.title() }
fn depth(x: Named, n: int) -> string {
    if n == 0 { return x.title() }
    return depth(x, n - 1)
}
fn relend(c: Cat, n: int) -> string {
    if n == 0 { return show(c) }
    return relend(c, n - 1)
}

fn main() {
    let c = Cat{ name: f"tim{1}" }
    let l = Loud{ name: f"lou{1}" }
    let r = same(c)
    print(r.title())
    let pick = c.name.len() > 2
    let r2 = if pick { same(c) } else { same(l) }
    let r3 = if pick { first(l, c) } else { first(c, l) }
    print(show(r2))
    print(show(r3))
    print(r2.title())
    for i in 0..3 {
        let each = same(l)
        print(f"{i} {each.title()} {same(c).title()}")
    }
    print(depth(c, 3))
    print(depth(l, 3))
    print(relend(c, 3))
    print(first(same(c), l).title())
    print("end")
}
