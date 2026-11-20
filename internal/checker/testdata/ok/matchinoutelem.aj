// match inout on an element of a list or an entry of a map: the parts
// one arm names are changed side by side (SPEC §2.9, pattern bindings).
struct Noisy {
    name: string
}

fn (n: own Noisy) drop() { print(f"drop {n.name}") }

enum Inner {
    Leaf(x: string, y: string)
    Bare
}

enum Msg {
    Pair(a: string, b: string)
    Nest(inner: Inner, tag: string)
    Kept(first: Noisy, second: Noisy)
    Num(n: int)
}

fn grow(s: inout string, by: string) { s = s + by }

fn both(x: inout string, y: inout string) {
    x = x + "!"
    y = y + "?"
}

fn exchange(a: inout Noisy, b: inout Noisy) { swap(&a, &b) }

fn show(m: Msg) -> string {
    return match m {
        Pair(a, b)            => f"pair {a} {b}"
        Nest(Leaf(x, y), tag) => f"nest {x} {y} {tag}"
        Nest(Bare, tag)       => f"bare {tag}"
        Kept(first, second)   => f"kept {first.name} {second.name}"
        Num(n)                => f"num {n}"
    }
}

fn step(xs: inout List[Msg], i: size) {
    match inout xs[i] {
        Pair(a, b)          => {
            grow(&a, "x")
            grow(&b, a)
            both(&a, &b)
            a = a + b
        }
        Nest(inner, tag)    => {
            match inout inner {
                Leaf(x, y) => {
                    both(&x, &y)
                    grow(&tag, x)
                    swap(&x, &y)
                }
                Bare       => inner = Inner.Leaf(x: f"new{i}", y: "y")
            }
        }
        Kept(first, second) => {
            exchange(&first, &second)
            first = Noisy{ name: f"fresh{i}" }
        }
        Num(n)              => n += 1
    }
}

fn main() {
    var xs = List[Msg]()
    xs.push(Msg.Pair(f"a{1}", f"b{2}"))
    xs.push(Msg.Nest(inner: Inner.Leaf(x: f"x{1}", y: f"y{2}"), tag: f"t{3}"))
    xs.push(Msg.Nest(inner: Inner.Bare, tag: "bare"))
    xs.push(Msg.Kept(first: Noisy{ name: "one" }, second: Noisy{ name: "two" }))
    xs.push(Msg.Num(41))
    for round in 0..2 {
        for i in 0..xs.len() { step(&xs, i) }
        for m in xs { print(show(m)) }
        print(f"round {round}")
    }

    var table = Map[string, Msg]()
    table["k"] = Msg.Pair(f"c{1}", f"d{2}")
    match inout table["k"] {
        Pair(a, b) => {
            both(&a, &b)
            swap(&a, &b)
        }
        _          => { }
    }
    if let Pair(a, b) = inout table["k"] {
        grow(&b, a)
    }
    print(show(table["k"]))

    var left = 3
    while let Num(n) = inout xs[4] {
        if n > 45 { break }
        n += left
        left -= 1
    }
    print(show(xs[4]))
    print("end")
}
