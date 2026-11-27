// Arrays of no elements, as a local, a field and an argument, and
// strings that would spell a C trigraph.
struct Row {
    cells: [0]string
    n: int
}

fn count(xs: []string) -> size {
    return xs.len()
}

fn total(xs: []int) -> int {
    mut t = 0
    for x in xs { t += x }
    return t
}

fn main() {
    let none: [0]string = []
    let ints: [0]int = []
    let row = Row{ cells: [], n: 3 }
    print(f"{count(none)} {total(ints)} {count(row.cells)} {row.n} {count([])}")
    for s in none { print(s) }
    print("/a/../??/a ??= ??( ??) ??< ??> ??! ??' ??- ???")
    let q = "what??/"
    print(f"{q} {q.len()}")
}
