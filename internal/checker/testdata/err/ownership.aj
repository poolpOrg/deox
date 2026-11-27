import "os"

struct Holder { name: string }

fn takes(s: own string) -> size { return s.len() }
fn borrows(s: string) -> size { return s.len() }
fn grow(buf: inout strbuf) { buf.push("x") }
fn lend(s: string) -> size { return s.len() }

fn steal(s: string) -> size {
    return takes(s)                                 // ERROR "cannot pass s by own with a borrow of s"
}

fn leak(s: string) -> string {
    return s                                        // ERROR "cannot return a borrow"
}

fn local_borrow() -> borrow string {              // ERROR "has no borrowed parameter"
    let s = "x"
    return s                                        // ERROR "cannot return the local"
}

fn main() {
    let a = "hello"
    let n = takes(a)
    let m = takes(a)                                // ERROR "was moved at line 25"
    let h = Holder{ name: "n" }
    let moved_field = h.name                        // ERROR "cannot move a field"
    let b = "world"
    for _ in 0..3 {
        let t = takes(b)                            // ERROR "moved inside a loop"
    }
    let args = os.args()
    let view = args[1..]
    let stored: List[string] = List()
    let tmp = os.args()[1..]                        // ERROR "borrows a temporary"
    mut buf = strbuf()
    grow(buf)                                       // ERROR "pass it as &buf"
    let fixed = strbuf()
    grow(&fixed)                                    // ERROR "it is immutable"
    let c = "c"
    let ch = chan string(1)
    let bor = view[0]
    ch <- bor                                       // ERROR "cannot send a borrow"
    spawn fn() { print(bor) }                       // ERROR "which is a borrow"
    let lent = "lent"
    spawn lend(lent)                                // ERROR "by borrow, but the task may outlive it"
    let d = "d"
    let closure = fn() => takes(d)                  // ERROR "cannot move d out of a closure"
    print(d)                                        // ERROR "was moved at line 49"
    let immutable = 1
    immutable = 2                                   // ERROR "declared with let"
    let p = Some("p")
    if let Some(inner) = p { print(inner) }
    print(p.len())                                  // ERROR "has no method len"
}

enum Box2 { Some2(string), Nothing }

fn match_own_moves() {
    let b = Box2.Some2("x")
    let n = match own b {
        Some2(s) => s.len()
        Nothing  => 0
    }
    let again = b                                   // ERROR "moved"
}

fn if_let_own_moves() {
    let b = Box2.Some2("x")
    if let Some2(s) = own b {
        print(s)
    } else {
        let lost = b                                // ERROR "moved"
    }
    let again = b                                   // ERROR "moved"
}

fn if_let_own_of_a_borrow(b: Box2) {
    if let Some2(s) = own b { print(s) }            // ERROR "cannot use if let own with a borrow of b"
}

fn while_let_own_needs_a_new_value() {
    mut b = Box2.Some2("x")
    while let Some2(s) = own b {                    // ERROR "assign it a new value on every path"
        print(s)
    }
}

fn while_let_own_moves() {
    mut b = Box2.Some2("x")
    while let Some2(s) = own b {
        b = Box2.Nothing
    }
    let again = b                                   // ERROR "moved"
}

fn long(s: own string) -> bool { return s.len() > 100 }

fn if_condition_moves() {
    let s = "x".copy()
    if long(s) {
        print("long")
    } else {
        print(s)                                    // ERROR "moved"
    }
}

fn loop_move_reassigned_on_one_path(n: int) {
    mut s = "x".copy()
    mut i = 0
    while i < n {
        long(s)                                     // ERROR "moved inside a loop"
        if i == 1 { s = "y".copy() }
        i += 1
    }
}

fn loop_move_reaches_continue(n: int) {
    mut s = "x".copy()
    mut i = 0
    while i < n {
        i += 1
        long(s)                                     // ERROR "moved inside a loop"
        if i == 1 { continue }
        s = "y".copy()
    }
}

fn loop_move_reaches_break(n: int) {
    let s = "x".copy()
    mut i = 0
    while i < n {
        i += 1
        if i == 2 {
            long(s)
            break
        }
    }
    print(s)                                        // ERROR "moved"
}

fn loop_may_not_run(n: int) {
    mut s = "x".copy()
    long(s)
    mut i = 0
    while i < n {
        s = "y".copy()
        i += 1
    }
    print(s)                                        // ERROR "moved"
}

fn while_let_own_on_one_path(n: int) {
    mut b = Box2.Some2("x")
    while let Some2(s) = own b {                    // ERROR "on every path"
        if n > 0 { b = Box2.Nothing }
    }
}
