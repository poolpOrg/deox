struct Conn {
    name: string
    sent: int
}

// Borrow, the default: the function reads and the caller keeps the value.
fn label(c: Conn) -> string { return f"{c.name} ({c.sent} sent)" }

// inout: the function changes the caller's value. The call says so with &.
fn send(c: inout Conn, msg: string) {
    c.sent += int(msg.len())
}

// own: the function takes the value. The caller cannot use it afterwards.
fn finish(c: own Conn) {
    print(f"closing {c.name}")
}

// A result that is a borrow says so; it borrows from the one parameter.
fn longest(words: List[string]) -> borrow string {
    var best: size = 0
    for i in 0..words.len() {
        if words[i].len() > words[best].len() { best = i }
    }
    return words[best]
}

fn main() {
    var c = Conn{ name: "db", sent: 0 }
    send(&c, "hello")
    print(label(c))

    let spare = c.copy()  // an explicit copy: two values now
    finish(c)             // c is gone
    print(label(spare))   // spare is not

    var words = List[string]()
    words.push("borrow")
    words.push("own")
    {
        let w = longest(words)  // a borrow of words, until the block ends
        print(w)
    }
    let kept = longest(words).copy()  // an owned string
    words.push("inout")               // fine: nothing borrows words any more
    print(f"{kept} is still here; {words.len()} words")
}
