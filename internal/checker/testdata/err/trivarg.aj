// An argument is a borrow whatever its type: a struct, a tuple, an
// array or an enum that is trivial to copy is still handed to the
// callee where it lies, so an operand that changes it may not sit
// beside it. A number is copied where it is evaluated.
struct P {
    x: int
    y: int
}

enum Color {
    Red
    Blue
}

fn bump(n: inout int) -> int {
    n += 100
    return n
}

fn setp(p: inout P) -> P {
    p.x += 100
    return P{ x: 5, y: 6 }
}

fn seta(a: inout [4]int) -> size {
    a[0] += 100
    return 0
}

fn setc(c: inout Color) -> int {
    c = Color.Blue
    return 7
}

fn first(p: P, n: int) -> int { return p.x + n * 0 }

fn first_own(p: own P, n: int) -> int { return p.x + n * 0 }

fn pair(t: (int, int), n: int) -> int { return t.0 + n * 0 }

fn head(a: [4]int, n: size) -> int { return a[0] + int(n) * 0 }

fn shade(c: Color, n: int) -> int { return int(c) + n * 0 }

fn num(k: int, n: int) -> int { return k + n * 0 }

fn (p: P) plus(n: int) -> int { return p.x + n }

fn (p: P) equals(o: P) -> bool { return p.x == o.x && p.y == o.y }

fn main() {
    var p = P{ x: 1, y: 2 }
    var t = (1, 2)
    var a = [1, 2, 3, 4]
    var c = Color.Red
    print(f"{first(p, bump(&p.x))}")      // ERROR "p is changed here while another operand of the same call borrows from it"
    print(f"{first_own(p, bump(&p.x))}")  // ERROR "p is changed here while another operand of the same call borrows from it"
    print(f"{pair(t, bump(&t.0))}")       // ERROR "t is changed here while another operand of the same call borrows from it"
    print(f"{head(a, seta(&a))}")         // ERROR "a is changed here while another operand of the same call borrows from it"
    print(f"{shade(c, setc(&c))}")        // ERROR "c is changed here while another operand of the same call borrows from it"
    print(f"{p.plus(bump(&p.x))}")        // ERROR "p is changed here while another operand of the same call borrows from it"
    print(f"{p == setp(&p)}")             // ERROR "p is changed here while the left operand, evaluated before it, still reads from it"
    print(f"{a[seta(&a)]}")               // ERROR "a is changed here while the collection being indexed, evaluated before it, still reads from it"
    // A number is finished where it is read, the change may come
    // first, a sibling field is another place, and a copy is a value
    // of its own.
    print(f"{num(p.x, bump(&p.x))}")
    print(f"{first(setp(&p), p.x)}")
    print(f"{first(p, bump(&t.0))}")
    print(f"{first(p.copy(), bump(&p.x))}")
    print(f"{p.x + bump(&p.x)}")
}
