// The bindings of an if let do not reach its else branch, where the
// pattern did not match and nothing was bound; nor do the bindings of
// one match arm reach another, or those of a while let the code after
// the loop.
fn make(n: int) -> Option[string] {
    if n > 0 { return Some(f"s{n}") }
    return None
}

enum E {
    A(x: string)
    B(y: string)
    C
}

fn value_form() -> size {
    return if let Some(p) = make(0) { p.len() } else { p.len() }  // ERROR "undefined: p"
}

fn value_chain() -> size {
    return if let Some(p) = make(0) {
        p.len()
    } else if let Some(q) = make(1) {
        q.len() + p.len()  // ERROR "undefined: p"
    } else {
        q.len()  // ERROR "undefined: q"
    }
}

fn statement_form() {
    if let Some(p) = make(0) {
        print(p)
    } else if let Some(q) = make(1) {
        print(p)  // ERROR "undefined: p"
        print(q)
    } else {
        print(q)  // ERROR "undefined: q"
    }
}

fn after_loop() {
    var i = 0
    while let Some(w) = make(i) {
        i -= 1
        print(w)
    }
    print(w)  // ERROR "undefined: w"
}

fn arms(e: E) -> size {
    return match e {
        A(x) => x.len()
        B(y) => x.len()  // ERROR "undefined: x"
        C    => y.len()  // ERROR "undefined: y"
    }
}

fn fallback() {
    let z = make(0) or z  // ERROR "undefined: z"
    print(z)
    let (a, b) = (if let Some(k) = make(1) { k } else { "b" }, k)  // ERROR "undefined: k"
    print(a)
}

fn main() {
    print(f"{value_form()} {value_chain()} {arms(E.C)}")
    statement_form()
    after_loop()
    fallback()
}
