// List.get borrows the element at an index into a Some, None past the
// end; List.pop moves the last element out, None from an empty list.
// The LLVM backend open-codes both: elements of every shape, an Option
// whose None is a null handle, and what pop moved out dropped once.
struct Noisy {
    name: string
}

fn (n: own Noisy) drop() {
    print(f"drop {n.name}")
}

enum Shape {
    Dot
    Line(points: List[int], closed: bool)
}

fn describe(s: Shape) -> string {
    return match s {
        Dot                  => "dot"
        Line(points, closed) => f"line {points.len()} {closed}"
    }
}

fn main() {
    var xs = List[Noisy]()
    xs.push(Noisy{ name: "a" })
    xs.push(Noisy{ name: "b" })
    for i in 0..3 {
        match xs.get(size(i)) {
            Some(n) => print(f"get {i} {n.name}")
            None    => print(f"get {i} none")
        }
    }
    print(f"{xs.get(1).is_some()} {xs.get(2).is_none()} {xs.len()}")

    var hs = List[ref Noisy]()
    hs.push(ref Noisy{ name: "r0" })
    hs.push(ref Noisy{ name: "r1" })
    match hs.get(1) {
        Some(h) => print(f"ref {h.name}")
        None    => print("ref none")
    }
    print(f"ref past {hs.get(9).is_none()}")

    var bs = List[bool]()
    bs.push(true)
    bs.push(false)
    print(f"bool {bs.get(0) or false} {bs.get(1) or true} {bs.get(2) or true}")

    var ss = List[Shape]()
    ss.push(Shape.Dot)
    var pts = List[int]()
    for i in 0..3 { pts.push(i) }
    ss.push(Shape.Line(pts, true))
    for i in 0..3 {
        match ss.get(size(i)) {
            Some(s) => print(describe(s))
            None    => print("no shape")
        }
    }

    match xs.pop() {
        Some(n) => print(f"popped {n.name}")
        None    => print("empty")
    }
    print(f"left {xs.len()}")
    while let Some(n) = xs.pop() {
        print(f"loop {n.name}")
    }
    print(f"pop empty {xs.pop().is_none()}")

    while let Some(h) = hs.pop() {
        print(f"ref popped {h.name}")
    }
    print(f"refs empty {hs.pop().is_none()}")

    var ns = List[int]()
    for i in 0..4 { ns.push(i * 10) }
    var sum = 0
    while let Some(v) = ns.pop() { sum += v }
    print(f"sum {sum} {ns.len()}")
    print("end")
}
