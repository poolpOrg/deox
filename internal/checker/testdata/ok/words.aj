// with, from and in are contextual keywords: names elsewhere.
struct Span {
    from: int
    to: int
}

fn width(from: int, to: int) -> int {
    let in = to - from
    return in
}

fn (s: Span) start() -> borrow int from s { return s.from }

fn make_span(from: int, to: int) -> Span { return Span{ from: from, to: to } }

fn main() {
    var xs = List[int]()
    for in in 0..3 { xs.push(in) }
    let span = Span{ from: 2, to: 9 }
    let with = width(span.from, span.to)
    with w = make_span(1, 4) {
        print(f"{with} {w.to - w.from} {xs.len()} {span.start()}")
    }
}
