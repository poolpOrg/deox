// A panic unwinds frames whose owned locals are not initialised yet:
// their drop flags must read as clear whatever the stack held before.
struct Grid {
    w: size
    cells: List[u8]
}

// dirty leaves non-zero bytes where the next call's frame will be.
fn dirty(n: u8) -> int {
    var junk = [256]u8{}
    for i in 0..size(256) { junk[i] = n }
    var total = 0
    for i in 0..size(256) { total += int(junk[i]) }
    return total
}

fn build(w: size) -> Grid {
    var x: u64 = 1 << 62
    x = x * u64(w)
    return Grid{ w: size(x), cells: List[u8]() }
}

fn find(g: Grid) -> Option[(List[size], size)] {
    return None
}

fn solve(w: size) {
    let g = build(w)
    match find(g) {
        Some((path, taken)) => print(f"{path.len()} {taken}")
        None                => print("no way")
    }
    var names = List[string]()
    names.push("never reached")
}

fn main() {
    print(f"{dirty(255)}")
    solve(12)
}
