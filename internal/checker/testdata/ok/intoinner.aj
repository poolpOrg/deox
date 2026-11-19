// Taking apart a type that has a destructor, in the package that
// declares it: the fields move out and the destructor does not run.
struct Sink { name: string, lines: List[string] }

fn (s: own Sink) drop() { print(f"drop sink {s.name} with {s.lines.len()}") }

struct Writer {
    sink: Sink
    pending: strbuf
    label: string
    closed: bool
}

fn writer(sink: own Sink, label: string) -> Writer {
    return Writer{ sink: sink, pending: strbuf(), label: label.copy(), closed: false }
}

fn (w: inout Writer) write(s: string) { w.pending.push(s) }

fn (w: inout Writer) flush() {
    if w.pending.len() > 0 {
        let old = replace(&w.pending, strbuf())
        w.sink.lines.push(old.into_string())
    }
}

fn (w: own Writer) drop() {
    if w.closed { return }
    print(f"drop writer {w.label}")
    var last = w
    last.closed = true
    last.flush()
}

/// Flushes, and gives the sink back: the writer's destructor does not run.
fn (w: own Writer) into_inner() -> Sink {
    var last = w
    last.flush()
    let Writer{ sink, pending: _, label: _, closed: _ } = last
    return sink
}

fn (w: own Writer) parts() -> (string, size) {
    return match own w {
        Writer{ sink: _, pending, label, closed: _ } => (label, pending.len())
    }
}

fn peek(w: Writer) -> size {
    let Writer{ sink, pending, label: _, closed: _ } = w
    return sink.lines.len() + pending.len()
}

fn main() {
    var w = writer(Sink{ name: "a", lines: List() }, "first")
    w.write("one")
    print(f"{peek(w)}")
    let sink = w.into_inner()
    print(f"got {sink.name} with {sink.lines.len()}")
    var again = writer(sink, "second")
    again.write("two")
    if true {
        var dropped = writer(Sink{ name: "b", lines: List() }, "third")
        dropped.write("x")
    }
    var p = writer(Sink{ name: "c", lines: List() }, "fourth")
    p.write("12345")
    let (label, n) = p.parts()
    print(f"{label} {n}")
    print("end")
}
