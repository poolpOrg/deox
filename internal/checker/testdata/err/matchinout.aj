// match inout changes its subject in place: the subject is a place the
// function may change, held in a variable, and while a binding names a
// part of it the subject is not replaced, moved or handed out.
struct Buf { items: List[int] }

fn (b: inout Buf) grow() { b.items.push(1) }

enum Slot {
    Empty
    One(b: Buf)
    Two(a: Buf, b: Buf)
}

fn make() -> Slot { return Slot.Empty }

fn keep(b: own Buf) { }

fn both(a: inout Buf, s: Slot) { }

fn fixed(s: Slot) {
    match inout s {  // ERROR "match inout cannot change s through a shared borrow; take it as an inout parameter"
        One(b) => b.grow()
        _      => { }
    }
}

fn through(h: ref mut Slot, m: ref mut Holder) {
    match inout h {  // ERROR "match inout cannot reach through a handle: the subject is a ref mut Slot"
        One(_) => { }
        _      => { }
    }
    if let One(b) = inout m.slot {  // ERROR "if let ... = inout cannot reach through a handle: the object may be reached by another handle"
        b.grow()
    }
}

struct Holder { slot: Slot }

fn main() {
    let frozen = Slot.Empty
    match inout frozen {  // ERROR "match inout changes frozen in place, and frozen is immutable; declare it with var"
        One(b) => b.grow()
        _      => { }
    }
    match inout make() {  // ERROR "match inout needs a place to change: a mutable variable, a field or an element of one"
        One(b) => b.grow()
        _      => { }
    }
    var s = Slot.Empty
    match inout s {
        One(b)    => {
            s = Slot.Empty  // ERROR "cannot assign to s while b borrows s.One.b"
            b.grow()
        }
        Two(a, b) => {
            keep(a)      // ERROR "cannot pass b by own with a borrow of a"
            both(&b, s)  // ERROR "s.Two.b is borrowed mutably and used again in the same call"
        }
        _         => { }
    }
    match inout s {
        all @ One(_) => all = Slot.Empty
        _            => { }
    }
    match inout s {
        all @ One(b) => all = Slot.Empty  // ERROR "all names the whole value to change, so the pattern after @ cannot name a part of it as well"
        _            => { }
    }
    while let Two(a, _) = inout s {
        let t = s  // ERROR "cannot move s while a borrows s.Two.a"
        a.grow()
    }
}
