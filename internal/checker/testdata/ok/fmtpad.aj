// A width in an f-string is refused for a Formattable value.
struct Id : Formattable {
    n: int
}

fn (i: Id) format() -> string {
    return f"#{i.n}"
}

fn main() {
    let id = Id{ n: 7 }
    print(f"[{id:6}] [{id:-6}]")
}
