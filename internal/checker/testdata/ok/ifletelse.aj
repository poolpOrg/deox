// The names an if let binds exist in its then branch only. In the else
// branch the same name means whatever it meant outside, in the value
// form as in the statement form, and in an else-if chain.
fn make(n: int) -> Option[string] {
    if n > 0 { return Some(f"made-{n}") }
    return None
}

fn pick(n: int) -> string {
    let p = "outer"
    return if let Some(p) = make(n) { p } else { p.copy() }
}

fn chain(a: int, b: int) -> string {
    let p = f"outer-p-{a}"
    let q = f"outer-q-{b}"
    return if let Some(p) = make(a) {
        f"first {p} {q}"
    } else if let Some(q) = make(b) {
        f"second {p} {q}"
    } else {
        f"neither {p} {q}"
    }
}

fn count(xs: List[string], n: int) -> size {
    let w = "fallback"
    // The subject is a place: w borrows from xs in the then branch.
    return if let Some(w) = xs.get(size(n)) { w.len() } else { w.len() + 100 }
}

fn main() {
    print(pick(3))
    print(pick(0))
    print(chain(1, 2))
    print(chain(0, 2))
    print(chain(0, 0))
    mut xs = List[string]()
    xs.push("four")
    print(f"{count(xs, 0)} {count(xs, 5)}")
    let p = f"statement-{xs.len()}"
    if let Some(p) = make(0) {
        print(p)
    } else {
        print(p)
    }
}
