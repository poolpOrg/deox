interface Named {
    fn title() -> string
}

type Meters = int

fn (m: Meters) title() -> string { return f"{int(m)} m" }

struct Loud {
    name: string
}

fn (l: Loud) title() -> string { return f"loud {l.name}" }
fn (l: own Loud) drop() { print(f"drop {l.name}") }

struct Trip {
    far: Meters
    near: Meters
}

fn show(x: Named) -> string { return x.title() }
fn same(x: Named) -> borrow Named { return x }
fn longest(t: Trip) -> Named { return t.far }
fn either(t: Trip, n: Named, pick: int) -> string {
    return show(match pick {
        0 => t.far
        1 => same(n)
        _ => t.near
    })
}

fn count(s: string) -> size { return s.len() }
fn whole(s: string) -> borrow string { return s }

fn main() {
    mut ms = List[Meters]()
    ms.push(3)
    ms.push(40)
    let t = Trip{ far: 500, near: 6 }
    let l: Named = Loud{ name: f"lou{1}" }

    // A scalar read from a place is copied into a box the value owns.
    let k: Named = ms[0]
    let k2: Named = t.far
    print(f"{show(k)} {show(k2)} {show(ms[1])} {show(t.near)}")
    let j: Named = if ms.len() > 1 { ms[1] } else { t.near }
    print(j.title())
    print(show(if ms.len() > 5 { same(l) } else { ms[0] }))
    print(show(if ms.len() > 1 { same(l) } else { ms[0] }))
    let j2: Named = if ms.len() > 5 { l.copy() } else { ms[0] }
    print(j2.title())
    print(f"{either(t, l, 0)} {either(t, l, 1)} {either(t, l, 2)}")
    print(longest(t).title())
    mut v: Named = ms[0]
    v = t.near
    print(v.title())
    ms[0] = 7
    print(f"{k.title()} {int(ms[0])}")

    // A result that may be a borrow, then one that is not, in the
    // same slot: the second is the variable's alone to drop.
    let a = f"first{1}"
    print(f"{count(if ms.len() > 5 { whole(a) } else { f"made{2}" })}")
    let b: string = if ms.len() > 5 { a.copy() } else { f"made{3}" }
    mut c = f"made{4}"
    c = c + "!"
    print(f"{b} {c}")

    // x = x leaves x as it was.
    mut me = f"self{1}"
    me = me
    mut mine: Named = Loud{ name: f"self{2}" }
    mine = mine
    print(f"{me} {mine.title()}")
    print("end")
}
