interface Named {
    fn title() -> string
}

interface Judge {
    fn rate(x: Named) -> string
    fn take(x: own Named) -> string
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

struct Fan {
    tag: string
}

fn (f: Fan) rate(x: Named) -> string { return f"{f.tag} rates {x.title()}" }
fn (f: Fan) take(x: own Named) -> string { return f"{f.tag} takes {x.title()}" }
fn (f: Fan) meet(x: Named, y: own Named) -> string { return f"{f.tag} meets {x.title()} and {y.title()}" }

struct Home {
    pet: Named
    cat: Cat
    loud: Loud
}

struct Node {
    cat: Cat
    n: int
}

fn show(x: Named) -> string { return x.title() }
fn keep(x: Named) -> Named { return x.copy() }
fn id[T](x: own T) -> T { return x }
fn gshow[T: Named](x: T) -> string { return x.title() }
fn apply(f: fn(Named) -> string, x: Named) -> string { return f(x) }
fn make(n: int) -> fn() -> Named {
    let c = Cat{ name: f"closure{n}" }
    return fn() => c.copy()
}

fn main() {
    let c = Cat{ name: f"tim{1}" }
    let l = Loud{ name: f"lou{1}" }

    // Through an interface method and a method with interface parameters.
    let fan = Fan{ tag: f"fan{1}" }
    let j: Judge = Fan{ tag: f"judge{1}" }
    print(fan.rate(c))
    print(fan.rate(l))
    print(fan.take(Cat{ name: f"taken{1}" }))
    print(fan.meet(c, Loud{ name: f"met{1}" }))
    print(j.rate(c))
    print(j.rate(l))
    print(j.rate(Loud{ name: f"tmp{1}" }))
    print(j.take(Cat{ name: f"taken{2}" }))
    print(j.take(Loud{ name: f"taken{3}" }))

    // A function value and a closure.
    print(apply(show, c))
    print(apply(fn(x) => f"closure sees {x.title()}", l))
    let f: fn(Named) -> string = show
    print(f(c))
    print(f(l))
    print(f(Loud{ name: f"tmp{2}" }))
    let mk = make(7)
    print(mk().title())
    let c9 = Cat{ name: f"stored{1}" }
    let cl = fn() => show(c9)
    print(cl())
    print(cl())

    // Generic functions at an interface type and at a concrete one.
    let boxed: Named = id[Named](Loud{ name: f"id{1}" })
    print(boxed.title())
    print(gshow(c))
    print(gshow(boxed))

    // A copy of a lent value is a value of its own.
    let k = keep(c)
    print(k.title())
    let k2 = keep(Cat{ name: f"tmp{3}" })
    print(k2.title())
    let k3 = keep(k)
    print(k3.title())

    // Places: a field, an element, through a handle, a loop variable.
    mut home = Home{ pet: Cat{ name: f"pet{1}" }, cat: Cat{ name: f"home{1}" }, loud: Loud{ name: f"home{2}" } }
    print(show(home.cat))
    print(show(home.loud))
    print(show(home.pet))
    home.pet = Loud{ name: f"pet{2}" }
    print(show(home.pet))
    home.pet = Cat{ name: f"pet{3}" }
    let cats = [Cat{ name: f"e{0}" }, Cat{ name: f"e{1}" }]
    print(show(cats[1]))
    for x in cats { print(show(x)) }
    let h = ref Node{ cat: Cat{ name: f"handle{1}" }, n: 1 }
    print(show(h.cat))
    let hm = ref mut Node{ cat: Cat{ name: f"handle{2}" }, n: 2 }
    print(show(hm.cat))
    mut named = List[Named]()
    named.push(Cat{ name: f"l{0}" })
    named[0] = Loud{ name: f"l{1}" }
    print(named[0].title())
    mut m = Map[string, Named]()
    m["a"] = Cat{ name: f"m{0}" }
    m["a"] = Loud{ name: f"m{1}" }
    print(show(m["a"]))

    // Values of an if and a match that join a concrete value and an interface value.
    let pick: Named = if c.name.len() > 2 { Cat{ name: f"if{1}" } } else { Loud{ name: f"if{2}" } }
    print(pick.title())
    let pick2: Named = match c.name.len() {
        0 => Loud{ name: f"match{0}" }
        1 => keep(c)
        _ => Loud{ name: f"match{2}" }
    }
    print(pick2.title())

    print(c.name)
    print(l.name)
    print("end")
}
