// A slice is a view of storage it does not own. A variable that holds
// one borrows that storage until its scope ends, whatever it is assigned
// later, and no other value may hold a slice at all.
struct Box {
    items: List[int]
    n: int
}

struct Keeps {
    v: (int, []int)  // ERROR "cannot be kept in a tuple"
}

enum Either {
    View(v: []int)  // ERROR "is a slice, which is a borrow"
    Nothing
}

var kept: []int  // ERROR "cannot be kept in a package-level value"

fn ints(n: int) -> List[int] {
    var xs = List[int]()
    for i in 0..n { xs.push(i) }
    return xs
}

fn (b: Box) view() -> borrow []int { return b.items[..] }

fn tail(xs: []int) -> borrow []int { return xs[1..] }

fn grow(xs: inout List[int]) { xs.push(1) }

fn eat(xs: own List[int]) { discard xs }

fn pick[T](a: T, b: T) -> borrow T from a { return a }

fn owned() -> []int {  // ERROR "declare it '-> borrow []int'"
    let xs = ints(4)
    return xs[..]  // ERROR "cannot return a borrow as an owned value"
}

fn of_a_local(n: int) -> borrow []int {  // ERROR "has no borrowed parameter to borrow from"
    let xs = ints(n)
    return xs[..]
}

fn not_from_it(a: []int) -> borrow []int {
    let ys = ints(3)
    var s = a
    s = ys[..]
    return s  // ERROR "a borrowed result must derive from parameter a"
}

fn repoint(s: inout []int, other: []int) {
    s = other  // ERROR "cannot make the inout parameter s view other"
}

fn in_a_local() {
    var xs = ints(2)
    let s = xs[0..2]
    xs.push(3)    // ERROR "cannot call push on xs while s borrows from it"
    grow(&xs)     // ERROR "cannot borrow mutably xs while s borrows from it"
    xs = ints(5)  // ERROR "cannot assign to xs while s borrows from it"
    eat(xs)       // ERROR "cannot move xs while s borrows from it"
    print(f"{s[0]}")
}

fn of_a_field() {
    var b = Box{ items: ints(2), n: 0 }
    let s = b.items[..]
    let t = b.view()
    b.items.push(3)                  // ERROR "cannot call push on b.items while"
    b = Box{ items: ints(1), n: 1 }  // ERROR "cannot assign to b while"
    print(f"{s[0]} {t[0]}")
}

fn of_a_slice() {
    var xs = ints(4)
    let s = xs[..]
    let t = tail(s)
    let u = t[1..]
    xs.clear()  // ERROR "cannot call clear on xs while"
    print(f"{u[0]}")
}

fn reassigned() {
    var xs = ints(4)
    var ys = ints(4)
    var s = xs[..]
    s = ys[..]
    ys.push(1)  // ERROR "cannot call push on ys while s borrows from it"
    xs.push(1)  // ERROR "cannot call push on xs while s borrows from it"
    var late: []int
    late = xs[1..]
    xs.clear()  // ERROR "cannot call clear on xs while"
    print(f"{s[0]} {late.len()}")
}

fn outlived() {
    var xs = ints(4)
    var s = xs[..]
    {
        var ys = ints(3)
        s = ys[..]  // ERROR "ys is declared in a block that ends before s does"
    }
    for k in 0..3 {
        var zs = ints(k)
        s = zs[..]  // ERROR "cannot make s view zs inside a loop"
    }
    s = ints(9)[..]      // ERROR "this borrows a temporary"
    let t = ints(9)[..]  // ERROR "this borrows a temporary"
    let u = {
        let a = [1, 2, 3]
        a[..]  // ERROR "this value borrows from a, which is destroyed at the end of this block"
    }
    print(f"{s.len()} {t.len()} {u.len()}")
}

fn joined() {
    var xs = ints(4)
    var ys = ints(4)
    let s = if xs.len() > 2 { xs[..2] } else { ys[..] }
    ys.push(1)  // ERROR "cannot call push on ys while s borrows from it"
    for x in s {
        xs.push(x)  // ERROR "cannot call push on xs while"
    }
}

fn stored() {
    var xs = ints(4)
    let o = Some(xs[..])           // ERROR "cannot be kept in an enum value"
    let t = (xs[..], 1)            // ERROR "cannot be kept in a tuple"
    let a = [xs[..]]               // ERROR "cannot be kept in an array"
    let r = ref xs[..]             // ERROR "cannot be kept in a counted object"
    var all = List[[]int]()        // ERROR "cannot be kept in a generic type"
    let ch = chan []int(1)         // ERROR "cannot be kept in a channel"
    let p = pick(xs[..], xs[1..])  // ERROR "cannot be kept in a generic type"
}

fn captured() -> fn() -> int {
    let xs = ints(4)
    let s = xs[..]
    return fn() -> int { return s[0] }  // ERROR "closure captures s, which is a borrow"
}

fn spawned() {
    let xs = ints(4)
    let s = xs[..]
    let done = chan int(1)
    spawn fn() { done <- s[0] }()  // ERROR "closure captures s, which is a borrow"
}

fn from_closure() {
    let xs = ints(4)
    let f = fn(v: []int) -> []int { return v[1..] }  // ERROR "cannot return a borrow of parameter v as an owned value"
    print(f"{f(xs[..]).len()}")
}

fn main() {
    in_a_local()
    of_a_field()
    of_a_slice()
    reassigned()
    outlived()
    joined()
    stored()
    from_closure()
    spawned()
    var xs = ints(3)
    var s = xs[..]
    let zs = ints(2)
    repoint(&s, zs[..])
    print(f"{owned().len()} {of_a_local(2).len()} {not_from_it(xs).len()} {captured()()}")
}
