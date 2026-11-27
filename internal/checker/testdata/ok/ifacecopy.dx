interface Named {
    fn title() -> string
}

struct Loud {
    name: string
}

fn (l: Loud) title() -> string { return f"loud {l.name}" }
fn (l: own Loud) drop() { print(f"drop {l.name}") }

fn keep(x: Named) -> Named { return x.copy() }

fn main() {
    let owned: Named = Loud{ name: f"owned{1}" }
    let shared = keep(owned)
    print(shared.title())
    let l = Loud{ name: f"lou{1}" }
    let k = keep(l)
    print(k.title())
}
