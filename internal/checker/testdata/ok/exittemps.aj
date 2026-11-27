// A return or a ? inside a nested value context while the statement
// around it holds temporaries: every temporary made before the exit
// must be dropped.
struct Tok { name: string }

fn (t: own Tok) drop() { print(f"drop {t.name}") }

fn tok(name: string) -> Tok { return Tok{ name: name + "!" } }

fn label(n: int) -> string { return f"label-{n}-with-a-long-tail-so-it-allocates" }

fn join(a: Tok, b: int, c: string) -> int { return int(a.name.len()) + b + int(c.len()) }

fn half(n: int) -> Result[int, string] {
    if n % 2 != 0 { return Err(f"{n} is odd, and this message allocates") }
    return Ok(n / 2)
}

fn via_match(n: int) -> Result[int, string] {
    let r = join(tok("m"), match n {
        0 => return Err(label(n))
        1 => half(n)?
        _ => n
    }, label(n))
    return Ok(r)
}

fn via_if(n: int) -> Result[int, string] {
    let r = join(tok("i"), if n == 0 { return Err(label(n)) } else { half(n)? }, label(n))
    return Ok(r)
}

fn via_or(xs: List[int], n: size) -> Result[int, string] {
    let r = join(tok("o"), xs.get(n) or return Err(label(int(n))), label(1))
    return Ok(r)
}

fn via_block(n: int) -> Result[int, string] {
    let r = label(n) + match half(n) {
        Ok(h)  => label(h)
        Err(e) => {
            let extra = label(9)
            if extra.len() > 3 { return Err(e + extra) }
            extra
        }
    } + label(n + 1)
    return Ok(int(r.len()))
}

fn in_loop(xs: List[int]) -> int {
    mut total = 0
    for x in xs {
        total += join(tok("l"), match x {
            3 => continue
            5 => break
            _ => x
        }, label(x))
    }
    return total
}

fn show(r: Result[int, string]) {
    match r {
        Ok(n)  => print(f"ok {n}")
        Err(e) => print(f"err {e}")
    }
}

fn main() {
    for n in 0..4 {
        show(via_match(n))
        show(via_if(n))
        show(via_block(n))
    }
    mut xs = List[int]()
    for i in 1..7 { xs.push(i) }
    show(via_or(xs, 2))
    show(via_or(xs, 20))
    print(f"{in_loop(xs)}")
}
