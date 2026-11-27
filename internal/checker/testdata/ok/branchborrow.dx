struct Res {
    name: string
}

fn (r: own Res) drop() { print(f"drop {r.name}") }

fn name_of(r: Res) -> string { return r.name.copy() }

fn pick(a: Res, fresh: bool) -> string {
    return name_of(if fresh { Res{ name: "fresh" } } else { a })
}

fn label(s: string, short: bool) -> size {
    let text = if short { s } else { "a longer default" }
    return text.len()
}

fn main() {
    let a = Res{ name: "a" }
    print(pick(a, false))
    print(pick(a, true))
    print(pick(a, false))
    let n = match 2 {
        1 => name_of(a)
        _ => name_of(match true {
            true  => a
            false => Res{ name: "never" }
        })
    }
    print(f"{n} {label("abc", true)} {label("abc", false)}")
    print("end")
}
