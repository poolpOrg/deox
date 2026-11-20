struct Res {
    name: string
}

fn (r: own Res) drop() { print(f"drop {r.name}") }

enum Event {
    Arrive(Res)
    Leave(id: int)
}

struct Timed {
    at: int
    seq: int
    event: Event
}

struct Writer {
    out: strbuf
    last: u8
}

fn (w: own Writer) finish() -> string {
    let Writer{ out, last } = w
    var o = out
    o.push_byte(last)
    return o.into_string()
}

fn describe(t: own Timed) -> string {
    let Timed{ at, seq: _, event } = t
    return match own event {
        Arrive(r) => f"{at}: {r.name} arrives"
        Leave(id) => f"{at}: {id} leaves"
    }
}

fn kind(t: Timed) -> string {
    return match t {
        Timed{ at: 0, seq: _, event: _ }     => "at the start"
        Timed{ at, seq: _, event: Leave(_) } => f"a departure at {at}"
        Timed{ at: _, seq, event: _ }        => f"number {seq}"
    }
}

fn main() {
    print(describe(Timed{ at: 3, seq: 1, event: Event.Arrive(Res{ name: "ann" }) }))
    print(describe(Timed{ at: 4, seq: 2, event: Event.Leave(id: 7) }))
    let t = Timed{ at: 0, seq: 3, event: Event.Leave(id: 1) }
    print(f"{kind(t)} | {kind(Timed{ at: 5, seq: 4, event: Event.Leave(id: 2) })} | {kind(Timed{ at: 6, seq: 5, event: Event.Arrive(Res{ name: "bob" }) })}")
    var w = Writer{ out: strbuf(), last: '!' }
    w.out.push("done")
    print(w.finish())
    if let Timed{ at, seq: 9, event: _ } = t { print(f"seq nine at {at}") } else { print("not nine") }
}
