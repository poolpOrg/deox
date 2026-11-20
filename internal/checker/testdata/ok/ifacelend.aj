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

struct Pair {
    a: Named
    b: Named
}

enum Slot {
    Full(n: Named)
    Empty
}

fn show(x: Named) -> string { return x.title() }
fn show2(x: Named, y: Named) -> string { return f"{x.title()}+{y.title()}" }
fn keep(x: own Named) -> string { return x.title() }
fn pass(x: Named) -> string { return show(x) }
fn through(c: Cat) -> string { return show(c) }
fn all(first: string, rest: ..Named) -> string {
    var s = first.copy()
    for r in rest { s = f"{s},{r.title()}" }
    return s
}
fn dflt(x: Named = Cat{ name: "default" }) -> string { return x.title() }
fn give(n: int) -> Named { return Loud{ name: f"given{n}" } }
fn pick(flag: bool, n: int) -> Named {
    if flag { return Cat{ name: f"picked{n}" } }
    return Loud{ name: f"picked{n}" }
}
fn opt(n: int) -> Option[Named] {
    if n == 0 { return None }
    return Some(Cat{ name: f"opt{n}" })
}

fn main() {
    // Borrowed arguments: a place, a temporary, twice, then the original.
    let c = Cat{ name: f"tim{1}" }
    let l = Loud{ name: f"lou{1}" }
    print(show(c))
    print(show(c))
    print(show(l))
    print(show(Cat{ name: f"tmp{1}" }))
    print(show(Loud{ name: f"tmp{2}" }))
    print(show2(c, c))
    print(show2(c, l))
    print(show2(l, Loud{ name: f"tmp{3}" }))
    print(pass(c))
    print(pass(l))
    print(through(c))
    print(c.name)
    print(l.name)

    // Variadic and default arguments.
    print(all("v", c, l, Cat{ name: f"tmp{4}" }, Loud{ name: f"tmp{5}" }))
    print(all("none"))
    print(dflt())
    print(dflt(l))

    // Owned: a parameter, a let, a var and its assignment, a return.
    print(keep(Cat{ name: f"own{1}" }))
    let moved = Loud{ name: f"own{2}" }
    print(keep(moved))
    let n: Named = Cat{ name: f"let{1}" }
    print(n.title())
    print(show(n))
    var v: Named = Loud{ name: f"var{1}" }
    print(v.title())
    v = Cat{ name: f"var{2}" }
    print(v.title())
    v = Loud{ name: f"var{3}" }
    print(show(v))
    let g = give(1)
    print(g.title())
    print(give(2).title())
    print(pick(true, 1).title())
    print(pick(false, 2).title())

    // Inside a literal: a struct, a tuple, an array, a variant, an Option.
    let p = Pair{ a: Cat{ name: f"pa{1}" }, b: Loud{ name: f"pb{1}" } }
    print(show2(p.a, p.b))
    let t: (Named, int) = (Loud{ name: f"tup{1}" }, 3)
    print(t.0.title())
    let arr: [2]Named = [Cat{ name: f"arr{0}" }, Loud{ name: f"arr{1}" }]
    for a in arr { print(a.title()) }
    let sv = Loud{ name: f"slot{1}" }
    let s = Slot.Full(sv)
    match s {
        Full(x) => print(x.title())
        Empty   => print("empty")
    }
    let o: Option[Named] = Some(Loud{ name: f"some{1}" })
    if let Some(x) = o { print(x.title()) }
    if let Some(x) = opt(4) { print(x.title()) }
    print(f"{opt(0).is_none()}")

    // A list of them.
    var xs = List[Named]()
    xs.push(Cat{ name: f"list{0}" })
    xs.push(Loud{ name: f"list{1}" })
    let extra = Loud{ name: f"list{2}" }
    xs.push(extra)
    for x in xs { print(show(x)) }
    print("end")
}
