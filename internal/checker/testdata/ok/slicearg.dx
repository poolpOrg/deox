// An array or a List passed where a borrowed slice is wanted is
// borrowed whole: the one implicit conversion.
struct Stats {
    samples: [4]int
    names: List[string]
}

type Quad = [4]int

fn total(xs: []int) -> int {
    mut t = 0
    for x in xs { t += x }
    return t
}

fn bytes(xs: []u8) -> int {
    mut t = 0
    for x in xs { t += int(x) }
    return t
}

fn count[T](xs: []T) -> size {
    return xs.len()
}

fn longest(xs: []string) -> size {
    mut best: size = 0
    for i in 0..xs.len() {
        if xs[i].len() > xs[best].len() { best = i }
    }
    return best
}

fn join(xs: []string, sep: string) -> string {
    mut out = strbuf()
    for i in 0..xs.len() {
        if i > 0 { out.push(sep) }
        out.push(xs[i])
    }
    return out.into_string()
}

fn pair(a: []int, b: []int) -> int {
    return total(a) * 100 + total(b)
}

fn make() -> [2]int {
    return [7, 8]
}

fn words() -> List[string] {
    mut l = List[string]()
    l.push("made")
    l.push("fresh")
    return l
}

fn (s: Stats) sum() -> int {
    return total(s.samples)
}

fn main() {
    // Places: a variable, a field, a list.
    let a: [3]int = [1, 2, 3]
    mut l = List[int]()
    l.push(4)
    l.push(5)
    let s = Stats{ samples: [1, 1, 1, 1], names: words() }
    let q: Quad = [2, 2, 2, 2]
    print(f"{total(a)} {total(l)} {total(s.samples)} {s.sum()} {total(q)} {total(a[1..])}")

    // Temporaries live for the call: a literal, a call's result.
    print(f"{total([1, 2, 3])} {bytes([250, 5])} {total(make())} {join(words(), "-")} {join([
        "x",
        f"{a[0]}",
        "z",
    ], "")}")

    // Inference sees through the conversion, and two may be made at once.
    print(f"{count(a)} {count(l)} {count(["p", "q"])} {count(s.names)} {pair(a, l)} {pair([1], make())}")

    let names = ["ada", "grace", "alan"]
    print(f"{names[longest(names)]} {longest(s.names)} {join(names, ",")}")

    // The list is still its owner's afterwards.
    l.push(6)
    print(f"{total(l)} {l.len()}")
}
