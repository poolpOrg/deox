// Exclusivity through ref mut handles: borrows and modifications that
// never overlap, including through two handles to one object.
struct Counter {
    name: string
    n: int
}

fn (c: inout Counter) bump() { c.n += 1 }

// Assigning a counted field through an inout receiver.
fn (c: inout Counter) rename(s: string) { c.name = s.copy() }

enum Tag {
    Named(name: string)
    Anonymous
}

fn (t: inout Tag) rename(s: string) { t = Tag.Named(name: s.copy()) }

fn main() {
    let a = ref mut Counter{ name: "hits", n: 0 }
    let b = a.copy()
    a.bump()
    b.bump()
    {
        let name = a.name  // a borrow through a, released at the end of the block
        print(f"{name} {b.n}")
    }
    b.bump()  // fine: the borrow is gone
    a.n = 10  // an assignment through a handle: no live borrow
    b.rename("count")
    let t = ref mut Tag.Named(name: "first")
    let u = t.copy()
    if let Named(name) = t { print(f"{name} {a.n}") }
    u.rename("second")  // fine: the if-let's borrow ended with the if
    let shown = match u {
        Named(name) => name.copy()
        Anonymous   => "anonymous"
    }
    t.rename("third")  // fine: the match's borrow ended with the match
    b.bump()
    print(f"{shown} {a.n}")
}
