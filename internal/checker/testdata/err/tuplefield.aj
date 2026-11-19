// A tuple's elements are places named by position: t.0, t.1.

struct P {
    x: int
}

fn both(a: inout string, b: inout string) {
    a = a + b
}

fn grow(s: inout string) {
    s = s + "!"
}

fn view(s: string) -> borrow string {
    return s
}

fn main() {
    let t = (1, "two")
    print(f"{t.2}")  // ERROR "(int, string) has 2 elements, numbered from 0; there is no .2"
    t.0 = 3  // ERROR "cannot assign through t: it is immutable"
    let p = P{ x: 1 }
    print(f"{p.0}")  // ERROR "P is not a tuple; .0 selects an element of one"
    print(f"{p.x.0}")  // ERROR "int is not a tuple"

    var m = ("a", "b", 1)
    both(&m.0, &m.1)
    both(&m.0, &m.0)  // ERROR "m.0 is borrowed mutably and used again in the same call"
    let held = view(m.1)
    grow(&m.0)
    grow(&m.1)  // ERROR "cannot borrow mutably m.1 while held borrows m.1"
    m.2 = 2
    print(held)
    let moved = m.0  // ERROR "cannot move a field out of m"
    print(moved)
}
