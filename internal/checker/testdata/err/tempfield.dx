// A field of a temporary whose type has a destructor is a borrow of the
// temporary: the type is never taken apart, so the field cannot be
// kept without a copy. An element of a temporary collection is a
// borrow as well.
struct Guard {
    name: string
    fd: int
}

fn (g: own Guard) drop() { print(f"closed {g.fd}") }

struct Plain {
    name: string
    fd: int
}

fn guard() -> Guard { return Guard{ name: "g".copy(), fd: 3 } }

fn plain() -> Plain { return Plain{ name: "p".copy(), fd: 3 } }

fn keep(s: own string) -> size { return s.len() }

fn names() -> string {
    let a = plain().name
    let b = guard().name.copy()
    let c = guard().fd
    let d = guard().name                      // ERROR "this borrows a temporary that is destroyed at the end of the statement"
    discard keep(guard().name)                // ERROR "cannot pass s by own with a borrowed value"
    discard keep([plain(), plain()][0].name)  // ERROR "cannot pass s by own with a borrowed value"
    if c > 0 { return guard().name }          // ERROR "cannot return a borrow as an owned value"
    return f"{a}{b}{d}"
}

fn main() { print(names()) }
