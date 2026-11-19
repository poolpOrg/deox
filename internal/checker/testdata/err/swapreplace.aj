// swap, replace and an Option's take() change the places they are
// given, under the rules of any & argument and inout receiver.
struct Pair {
    left: string
    right: string
    spare: Option[string]
}

fn read_only(p: Pair) -> string {
    return p.spare.take() or "none"  // ERROR "cannot call take on p: the method takes its receiver by inout and p is immutable"
}

fn lengths(p: inout Pair) -> size {
    let kept = p.right
    let b = replace(&p.right, "new".copy())  // ERROR "cannot borrow mutably p.right while kept borrows"
    return kept.len() + b.len()
}

fn main() {
    var p = Pair{ left: "l".copy(), right: "r".copy(), spare: None }
    swap(&p.left, &p.left)  // ERROR "p.left is borrowed mutably and used again in the same call"
    let frozen = Pair{ left: "l".copy(), right: "r".copy(), spare: Some("s".copy()) }
    let c = frozen.spare.take()  // ERROR "cannot call take on frozen: the method takes its receiver by inout and frozen is immutable"
    // Allowed: sibling fields, and a value made for the call.
    swap(&p.left, &p.right)
    let d = replace(&p.left, p.right.copy())
    print(f"{c or "-"} {d} {lengths(&p)} {read_only(p)}")
}
