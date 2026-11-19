// A field and a method may share a name: x.key is the field, x.key()
// the method. An interpolated expression is a full expression: the
// strings and runes in it keep their escapes, their braces, their
// colons and their quotes.
struct Box {
    key: int
    name: string
    run: fn(int) -> int
}

fn (b: Box) key() -> int { return b.key + 1 }

fn (b: Box) name() -> string { return f"<{b.name}>" }

fn (b: Box) len() -> size { return b.name.len() }

fn quote(s: string) -> string { return f"[{s}]" }

fn count(s: string, c: u8) -> int {
    var n = 0
    for i in 0..s.len() {
        if s[i] == c { n += 1 }
    }
    return n
}

fn main() {
    let b = Box{ key: 1, name: "box".copy(), run: fn(x: int) -> int => x * 2 }
    // The method in a call, the field elsewhere; a field that holds a
    // function is called when no method has its name.
    print(f"{b.key} {b.key()} {b.name} {b.name()} {b.len()} {b.run(21)} {(b.run)(4)}")
    let h = ref Box{ key: 5, name: "ref".copy(), run: fn(x: int) -> int => x }
    print(f"{h.key} {h.key()} {h.name()}")
    // Strings and runes inside the braces.
    print(f"{quote("a\"b")} {quote("{x}")} {quote("a:b")} {quote("}")} {quote(r"\d+\.\d")}")
    print(f"{count("a}b}c", '}')} {count("a:b", ':')} {count("it's", '\'')} {count("q\"q", '"')}")
    print(f"{quote("pad"):8}|{"a:b":5}|{count("x:y", ':'):3}|")
}
