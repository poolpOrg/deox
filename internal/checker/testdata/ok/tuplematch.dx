// A tuple of borrows is a subject, not a value: nothing moves, and each
// binding borrows from the variable its element came from.
struct Res {
    name: string
}

fn (r: own Res) drop() { print(f"drop {r.name}") }

enum Outcome {
    Digest(string)
    Held(Res)
    Failed(string)
}

struct Done {
    name: string
    outcome: Outcome
}

fn agree(a: Done, b: Done) -> string {
    return match (a.outcome, b.outcome) {
        (Digest(x), Digest(y)) => if x == y { "same" } else { f"{x} != {y}" }
        (Held(r), Held(s))     => f"held {r.name} {s.name}"
        (Failed(_), _)         => "left failed"
        (_, Failed(why))       => f"right failed: {why}"
        _                      => "mixed"
    }
}

fn first_digest(a: Done, b: Done) -> size {
    if let (Digest(x), Digest(y)) = (a.outcome, b.outcome) {
        return x.len() + y.len()
    }
    return 0
}

fn main() {
    let a = Done{ name: "a", outcome: Outcome.Digest("abc") }
    let b = Done{ name: "b", outcome: Outcome.Digest("abd") }
    let c = Done{ name: "c", outcome: Outcome.Failed("gone") }
    let h = Done{ name: "h", outcome: Outcome.Held(Res{ name: "one" }) }
    let k = Done{ name: "k", outcome: Outcome.Held(Res{ name: "two" }) }
    print(f"{agree(a, a)} | {agree(a, b)} | {agree(c, a)} | {agree(a, c)} | {agree(h, k)} | {agree(a, h)}")
    print(f"{first_digest(a, b)} {first_digest(a, c)}")
    // Owned locals beside a borrow are borrowed too, and still there after.
    let mine = Outcome.Held(Res{ name: "mine" })
    let n = 7
    match (mine, h.outcome, n) {
        (Held(r), Held(s), 7) => print(f"{r.name} and {s.name}")
        _                     => print("other")
    }
    match mine {
        Held(r) => print(f"still {r.name}")
        _       => print("gone")
    }
    print("end")
}
