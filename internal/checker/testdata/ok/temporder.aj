// The temporaries of one statement are dropped at its end, in the
// reverse of the order they were made, whatever made them: a call, an
// if, an if let, a match or a block used as a value. One made for an
// earlier operand is still there when a later operand is an if.
struct Noisy {
    name: string
}

fn (n: own Noisy) drop() {
    print(f"drop {n.name}")
}

fn noisy(n: int) -> Noisy {
    return Noisy{ name: f"fresh-noisy-value-{n}" }
}

struct M {
    a: Noisy
    b: Noisy
}

fn fresh(k: int) -> M {
    return M{ a: noisy(k), b: noisy(k + 1) }
}

fn look[T](x: T) -> size {
    return 2
}

fn both(a: Noisy, b: Noisy) -> size {
    print(f"both {a.name} {b.name}")
    return a.name.len() + b.name.len()
}

fn maybe(n: int) -> Option[Noisy] {
    if n == 0 {
        return None
    }
    return Some(noisy(n))
}

fn sums(c: bool) -> size {
    return look(if c { fresh(10) } else { fresh(20) }) + look(fresh(50)) + look(if c { fresh(30) } else { fresh(40) })
}

fn second_is_if(c: bool) -> size {
    return both(noisy(1), if c { noisy(2) } else { noisy(3) })
}

fn second_is_if_let(n: int) -> size {
    return both(noisy(4), if let Some(x) = maybe(n) { x } else { noisy(6) })
}

fn second_is_match(n: int) -> size {
    return both(noisy(7), match maybe(n) {
        Some(x) => x
        None    => noisy(9)
    })
}

fn cond_has_temp(n: int) -> size {
    return both(noisy(11), if noisy(n).name.len() > 3 { noisy(12) } else { noisy(13) })
}

// A condition's temporaries end with the condition, before the branch.
fn cond_statement(n: int) {
    if noisy(n).name.len() > 3 {
        print("then")
    } else if noisy(n + 1).name.len() > 3 {
        print("else then")
    }
    var rounds = 0
    while noisy(n + 2).name.len() > size(rounds) {
        print("round")
        rounds += 100
    }
}

fn main() {
    print(f"{sums(true)}")
    print(f"{second_is_if(true)} {second_is_if(false)}")
    print(f"{second_is_if_let(5)} {second_is_if_let(0)}")
    print(f"{second_is_match(8)} {second_is_match(0)}")
    print(f"{cond_has_temp(14)}")
    cond_statement(15)
    print("end")
}
