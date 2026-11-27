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
    match inout frozen {  // ERROR "match inout changes frozen in place, and frozen is immutable; declare it with mut"
        One(b) => b.grow()
        _      => { }
    }
    match inout make() {  // ERROR "match inout needs a place to change: a mutable variable, a field or an element of one"
        One(b) => b.grow()
        _      => { }
    }
    mut s = Slot.Empty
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
        all @ One(b) => { }               // ERROR "all names the whole value to change, so the pattern after @ cannot name a part of it as well"
        _            => { }
    }
    while let Two(a, _) = inout s {
        let t = s  // ERROR "cannot move s while a borrows s.Two.a"
        a.grow()
    }
}

// The subject may be an element of a list or an entry of a map: the
// parts of one arm are apart, and the collection is held for the arm.
enum Cell {
    Two(a: string, b: string)
    Nest(inner: Cell2, tag: string)
    One(n: int)
}

enum Cell2 {
    Leaf(x: string, y: string)
    None2
}

fn put(s: inout string, t: string) { s = s + t }

fn two(x: inout string, y: inout string) { x = x + y }

fn elements(cells: inout List[Cell], table: inout Map[string, Cell]) {
    match inout cells[0] {
        Two(a, b) => {
            put(&a, "x")
            put(&b, a)
            two(&a, &b)
            two(&a, &a)                             // ERROR "cells[_].Two.a is borrowed mutably and used again in the same call"
            cells.push(Cell.One(n: 1))              // ERROR "cells"
            cells[1] = Cell.One(n: 2)               // ERROR "cells"
        }
        Nest(inner, tag) => {
            match inout inner {
                Leaf(x, y) => {
                    two(&x, &y)
                    put(&tag, x)
                    inner = Cell2.None2             // ERROR "while y borrows"
                }
                None2 => inner = Cell2.Leaf(x: "p", y: "q")
            }
            match inout cells[0] {                  // ERROR "cells"
                _ => { }
            }
        }
        One(n) => n += 1
    }
    match inout table["k"] {
        Two(a, b) => {
            two(&a, &b)
            table["other"] = Cell.One(n: 3)         // ERROR "table"
        }
        _ => { }
    }
    if let Two(a, b) = inout cells[1] {
        two(&b, &a)
        match inout cells[0] {                      // ERROR "cells"
            Two(_, _) => { }
            _         => { }
        }
    }
}
