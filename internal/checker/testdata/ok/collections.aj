// List.sort and map, Map, struct equality, package-level values.
struct P {
    x: int
    y: int
}

let limit = 3
mut counter = 0
let greeting = "hi"

fn main() {
    mut xs = List[int]()
    xs.push(3)
    xs.push(1)
    xs.push(2)
    xs.sort(fn(a, b) => a < b)
    let doubled = xs.map(fn(x) => x * 2)
    mut line = strbuf()
    for d in doubled { line.push(f"{d} ") }
    print(line.into_string())

    mut m = Map[string, int]()
    m.insert("a", 1)
    m.insert("b", 2)
    m.insert("a", 3)
    let a = m.get("a") or 0
    let c = m.get("c") or -1
    print(f"{a} {c} {m.len()}")

    mut big = Map[int, string]()
    for i in 0..1000 { big.insert(i, f"v{i}") }
    let hit = big.get(777) or "none"
    print(f"{big.len()} {hit}")

    let p = P{ x: 1, y: 2 }
    let q = P{ x: 1, y: 2 }
    let same = p == q
    let diff = p != q
    let pair = (1, "x") == (1, "x")
    let opt = Some(2) == Some(2)
    print(f"{same} {diff} {pair} {opt} {limit} {greeting}")
    counter += limit
    counter += 1
    print(f"{counter}")

    mut names = List[string]()
    names.push("pear")
    names.push("apple")
    names.push("fig")
    names.sort(fn(a, b) => a < b)
    let first = names.get(0) or "?"
    print(f"{first} {names.len()}")
}
