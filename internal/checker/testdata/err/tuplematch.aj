enum E { A(string), B }

struct S { e: E }

fn make() -> E { return E.A("t") }

fn mutate_under_a_borrow(s: S) {
    mut mine = E.A("x")
    match (mine, s.e) {
        (A(x), A(y)) => {
            mine = E.B                              // ERROR "while x borrows from it"
            print(x)
        }
        _            => { }
    }
}

fn whole_tuple_binding(s: S, t: S) {
    match (s.e, t.e) {
        pair => { }                                 // ERROR "element by element"
    }
}

fn borrow_beside_a_temporary(s: S) {
    match (s.e, make()) {                           // ERROR "cannot build a tuple with a borrow"
        _ => { }
    }
}

fn tuple_value_still_owns(s: S) {
    let t = (s.e, 1)                                // ERROR "cannot build a tuple with a borrow"
}
