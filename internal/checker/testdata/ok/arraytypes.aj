// Array literals take their element type from where they are used,
// through nesting, tuples, and an index or a slice of the literal.

struct Grid {
    cells: [2][2]u32
}

fn (g: Grid) sum_with(m: [2][2]u32) -> u32 {
    return g.cells[0][0] + m[1][1]
}

fn make() -> [2][2]u32 {
    return [[1, 2], [3, 4]]
}

fn take(m: own [3][2]u32) -> u32 {
    return m[2][1]
}

fn pick(c: bool) -> [2][2]u32 {
    return if c { [[1, 2], [3, 4]] } else { [[5, 6], [7, 8]] }
}

fn rows(m: [][2]u32) -> size {
    return m.len()
}

fn flat(xs: []u32) -> u32 {
    mut t: u32 = 0
    for x in xs { t += x }
    return t
}

fn wide(x: u64) -> u64 {
    return x
}

fn pairs(ps: [](u8, i64)) -> i64 {
    mut t: i64 = 0
    for p in ps {
        let (a, b) = p
        t += i64(a) + b
    }
    return t
}

fn main() {
    let g = Grid{ cells: [[1, 2], [3, 4]] }
    mut v: [2][2]u32 = [[0, 0], [0, 0]]
    v = [[9, 9], [9, 9]]
    v[0] = [7, 8]
    mut l: List[[2][2]u16] = List()
    l.push([[1, 2], [3, 4]])
    let t: ([2]u8, [1][1]i64) = ([1, 2], [[3]])
    let (ta, tb) = t
    let z: [2][2][1]u8 = [[[1], [2]], [[3], [4]]]
    print(f"{g.sum_with([[1, 2], [3, 4]])} {make()[1][0]} {take([[1, 2], [3, 4], [5, 6]])} {v[0][1]} {l.len()}")
    print(f"{ta[1]} {tb[0][0]} {z[1][1][0]} {pick(false)[0][0]}")
    // Indexed or sliced where it is written.
    let a: u8 = [1, 2][0]
    let b: [2]u8 = [[1, 2], [3, 4]][1]
    let c: (u8, i64) = [(1, 2), (3, 4)][1]
    let (ca, cb) = c
    print(f"{a} {b[0]} {ca} {cb} {wide([1, 2, 3][2])} {flat([1, 2][..])} {flat([4, 5, 6][1..])}")
    print(f"{rows([[1, 2], [3, 4]][..])} {rows(([[1, 2], [3, 4]])[1..])} {pairs([(1, 2), (3, 4)][..])}")
}
