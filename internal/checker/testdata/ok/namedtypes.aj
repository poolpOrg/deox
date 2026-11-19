// Named types over tuples, arrays and other non-numeric types: values
// are made by conversion or by a literal, taken apart like what they
// are declared over, and carry their own methods.
type Pair = (int, string)
type Quad = [4]u8
type Text = string
type Flag = bool
type Names = List[string]
type Step = fn(int) -> int
type Grid = [2]Quad
type Entry = (Text, Pair)

struct Holder {
    pair: Pair
    quad: Quad
    label: Text
}

enum Slot {
    Full(Pair)
    Empty
}

fn (p: Pair) describe() -> string {
    let (n, s) = p
    return f"{s}={n}"
}

fn (q: Quad) total() -> int {
    var t = 0
    for b in q { t += int(b) }
    return t
}

fn (t: Text) shout() -> string {
    return f"{t}!"
}

// A string compared by length alone: its own equals, and the hash
// that agrees with it.
type Sized = string

fn (a: Sized) equals(b: Sized) -> bool {
    return a.len() == b.len()
}

fn (a: Sized) hash() -> u64 {
    return u64(a.len())
}

fn first(p: Pair) -> int {
    let (n, _) = p
    return n
}

fn classify(p: Pair) -> string {
    return match p {
        (0, _)     => "zero"
        (_, "one") => "one"
        (n, s)     => f"{n}:{s}"
    }
}

fn make(n: int, s: string) -> Pair {
    return (n, s.copy())
}

fn swap(q: Quad) -> Quad {
    return [q[3], q[2], q[1], q[0]]
}

fn apply(f: Step, x: int) -> int {
    return f(x)
}

fn longest(names: Names) -> size {
    var best: size = 0
    for n in List[string](names.copy()) {
        if n.len() > best { best = n.len() }
    }
    return best
}

fn main() {
    // Literals adapt; values convert, and the conversion moves.
    let a: Pair = (1, "one")
    let raw = (2, "two")
    let b = Pair(raw)
    let c = Pair((3, "three"))
    print(f"{first(a)} {first(b)} {first(c)} {a.describe()} {classify(a)} {classify(c)} {classify(make(0, "x"))}")

    // The way back is the same conversion, or taking it apart.
    let plain = (int, string)(b)
    let (pn, ps) = plain
    let (n, s) = c.copy()
    print(f"{pn} {ps} {n} {s}")

    let q: Quad = [1, 2, 3, 4]
    let arr: [4]u8 = [5, 6, 7, 8]
    let q2 = Quad(arr)
    let back = [4]u8(swap(q2))
    print(f"{q.total()} {q2.total()} {q[0]} {q[1..3].len()} {back[0]} {q == Quad([1, 2, 3, 4])} {q == q2}")

    let t: Text = "hi"
    let t2 = Text(f"n{n}")
    let on: Flag = true
    print(f"{t.shout()} {string(t2)} {t == "hi"} {bool(on)} {t.len()}")

    var names = List[string]()
    names.push("ada")
    names.push("grace")
    let wrapped = Names(names)
    print(f"{longest(wrapped)}")

    let double: Step = fn(x) => x * 2
    print(f"{apply(double, 21)} {apply(fn(x) => x + 1, 1)}")

    // Inside other types, and as a map key.
    let h = Holder{ pair: (7, "seven"), quad: [9, 9, 9, 9], label: "held" }
    let g: Grid = [[1, 1, 1, 1], [2, 2, 2, 2]]
    let e: Entry = ("k", (4, "four"))
    var slots = List[Slot]()
    slots.push(Slot.Full((5, "five")))
    slots.push(Slot.Full(make(6, "six")))
    slots.push(Slot.Empty)
    var seen = Map[Pair, int]()
    for slot in slots {
        match slot {
            Full(p) => {
                seen.insert(p.copy(), first(p))
                print(p.describe())
            }
            Empty   => print("empty")
        }
    }
    let key: Pair = (5, "five")
    print(f"{h.pair.describe()} {h.quad.total()} {h.label.shout()} {g[1].total()} {seen.get(key) or 0} {seen.len()}")
    let (ek, ev) = e
    print(f"{ek.shout()} {ev.describe()}")
    let opt: Option[Pair] = Some((8, "eight"))
    if let Some((m, w)) = opt { print(f"{m} {w}") }
    let x: Sized = "abc"
    var by_len = Map[Sized, int]()
    by_len.insert("abc", 1)
    print(f"{x == "xyz"} {x != "abcd"} {by_len.get("xyz") or 0} {by_len.get("wxyz") or 0}")
    let copied = a.copy()
    print(f"{copied == a} {copied != c}")
}
