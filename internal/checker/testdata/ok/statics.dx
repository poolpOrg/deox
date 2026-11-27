// Package-level aggregates. The constant ones are static data, built by
// no code; the others are initialised in declaration order at start-up,
// and may read the constants declared before them.

struct Point {
    x: int
    y: int
}

struct Named {
    name: string
    at: Point
    weights: [2]f64
}

enum Shape {
    Empty
    Circle(r: u8)
    Box(w: i16, h: i16)
}

let base: int = 40
let limit: u32 = 0xFFFF_FFFF

let primes: [6]int = [2, 3, 5, 7, 11, 13]
let ranges: [4](u32, u32, i32) = [(0, 9, -1), (10, 19, 2), (0x20, 0x7E, -32), (limit, limit, 0)]
let points: [3]Point = [
    Point{ x: 1, y: 2 },
    Point{ x: -3, y: 4 },
    Point{ x: base + 2, y: base * 2 },
]
let grid: [2][3]u8 = [[1, 2, 3], ['a', 'b', 255]]
let words: [4]string = ["alpha", "", "tab\there", r"raw\n"]
let named: Named = Named{ name: "origin", at: Point{ x: 0, y: 0 }, weights: [0.5, -2] }
let shapes: [4]Shape = [Shape.Empty, Shape.Circle(r: 7), Shape.Box(w: -2, h: 300), Shape.Empty]
let pair: (bool, rune, i64, u64) = (true, 'é', -9223372036854775808, 18446744073709551615)
let maybe: (Option[int], Option[int]) = (Some(base), Some(-7))

// A constant made of other constants.
let again: ([6]int, Point) = (primes, Point{ x: base - 37, y: base })
let corner: [2]Point = [Point{ x: 9, y: 9 }, Point{ x: base, y: -base }]
let wide: [2]u8 = [u8(base), 1 << 7]

// Mutable, but still laid out before the program starts.
mut counts: [3]int = [10, 20, 30]
mut cursor: Point = Point{ x: 5, y: 6 }

// Not constants: these run, in this order, after everything above exists.
let first: int = note("first", primes[5] + counts[2])
let squares: [3]int = [square(2), square(3), note("squares", square(4))]
let total: (int, string) = (note("total", first + squares[2]), words[0].copy())
mut later: [2]Point = [points[2], Point{ x: first, y: 0 }]

// A constant, but code has run by now and has stored into it: its own
// initialiser still comes last.
mut late: [2]int = [7, 8]

fn note(what: string, n: int) -> int {
    print(f"init {what} {n} (counts {counts[0]}, cursor {cursor.x})")
    counts[0] += 1
    late[1] += 100
    return n
}

fn square(n: int) -> int { return n * n }

fn area(s: Shape) -> int {
    return match s {
        Empty     => 0
        Circle(r) => 3 * int(r) * int(r)
        Box(w, h) => int(w) * int(h)
    }
}

fn sum(xs: []int) -> int {
    mut n = 0
    for x in xs { n += x }
    return n
}

fn main() {
    print(f"{sum(primes[..])} {primes[0]} {primes[5]} {base} {limit}")
    for r in ranges[..] {
        let (lo, hi, delta) = r
        print(f"{lo}-{hi} {delta}")
    }
    for p in points[..] { print(f"({p.x}, {p.y})") }
    print(f"{grid[0][0]} {grid[0][2]} {grid[1][0]} {grid[1][2]} {grid.len()} {grid[1].len()}")
    for w in words[..] { print(f"[{w}] {w.len()}") }
    print(f"{named.name} {named.at.x} {named.weights[0]} {named.weights[1]}")
    for s in shapes[..] { print(f"{area(s)}") }
    let (yes, letter, low, high) = pair
    print(f"{yes} {letter} {low} {high}")
    let (some, other) = maybe
    print(f"{some or -1} {other or -1}")
    let (copied, spot) = again
    print(f"{sum(copied[..])} {spot.x} {spot.y} {corner[1].x} {corner[1].y} {wide[0]} {wide[1]}")
    let (all, word) = total.copy()
    print(f"{first} {squares[0]} {squares[1]} {squares[2]} {all} {word}")
    print(f"{later[0].x} {later[0].y} {later[1].x} {late[0]} {late[1]}")
    counts[1] = counts[0] + counts[2]
    cursor.x += later[0].y
    cursor = Point{ x: cursor.x, y: cursor.y * 2 }
    later[1] = cursor
    print(f"{counts[0]} {counts[1]} {counts[2]} {cursor.x} {cursor.y} {later[1].y}")
}
