// The bindings of a match on a field read through a ref mut handle hold
// every box on the way: replacing the inner object through a second
// handle to the outer one traps (SPEC §2.9).
struct Inner {
    state: Option[string]
}

struct Outer {
    inner: ref mut Inner
}

fn main() {
    let a = ref mut Outer{ inner: ref mut Inner{ state: Some("running") } }
    let b = a.copy()
    match a.inner.state {
        Some(s) => {
            print(s)
            b.inner = ref mut Inner{ state: None }  // drops the object s points into: trap
            print("unreachable")
        }
        None    => { }
    }
}
