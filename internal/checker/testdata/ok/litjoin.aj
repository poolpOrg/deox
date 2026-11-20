// An array or tuple literal in a branch or beside a comparison takes
// its type from the other side, whichever comes first, as a number
// does.
type Pair = (u8, string)
type Text = string

fn opt(present: bool) -> Option[[2]u8] {
    if present { return Some([1, 2]) }
    return None
}

fn pick(n: int, key: [2]u8) -> [2]u8 {
    return match n {
        0 => [0, 0]
        1 => [9, 9]
        2 => key
        _ => [255, 1]
    }
}

fn label(t: Text, short: bool) -> Text {
    let l = if short { "s" } else { t.copy() }
    return l
}

fn main() {
    // A later branch takes the earlier one's type.
    let m = match opt(false) {
        Some(a) => a
        None    => [7, 8]
    }
    // An earlier branch takes a later one's.
    let key: [2]u8 = [3, 4]
    let n = if m[0] == 0 { [0, 0] } else { key }
    let total: u8 = m[0] + n[1]
    print(f"{m[0]} {m[1]} {n[0]} {n[1]} {total} {pick(0, key)[1]} {pick(2, key)[0]} {pick(5, key)[0]}")

    // A branch that never yields decides nothing.
    let o = match opt(true) {
        None    => return
        Some(a) => if a[0] > 1 { [0, 0] } else { a }
    }
    print(f"{o[0]} {o[1]}")

    // Comparisons, either way round, and nested.
    let w: [2]u32 = [1, 2]
    let grid: [2][2]i16 = [[1, -2], [3, 4]]
    let f: [2]f32 = [1, 2.5]
    print(f"{w == [1, 2]} {[2, 1] == w} {w != [1, 2]} {grid == [[1, -2], [3, 4]]} {f == [1.0, 2.5]} {f == [
        1,
        3,
    ]}")

    // Tuples too.
    let t: (u8, i64) = (1, 2)
    let p: Pair = (5, "five")
    let q = if w[0] == 1 { (6, "six") } else { p.copy() }
    let (qn, qs) = q
    let sum: u8 = qn + 1
    print(f"{t == (1, 2)} {(1, 3) == t} {sum} {qs} {label("long", false)} {label("long", true)}")
    let len: [0x10]u8 = [0x10]u8{}
    let wide = [0b100]u8{ 1 }
    let many = [1_0]int{}
    print(f"{len.len()} {wide.len()} {many.len()}")
}
