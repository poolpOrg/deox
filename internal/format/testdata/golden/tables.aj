// A literal broken across lines keeps its rows; one on a single line
// stays there until it runs past column 100.

// Rows as written, columns aligned, the comma after the last element added.
let font: [20]u8 = [20]u8{
    0xF0, 0x90, 0x90, 0x90, 0xF0, 0x20, 0x60, 0x20, 0x20, 0x70,
    0xF0, 0x10, 0xF0, 0x80, 0xF0, 0xF0, 0x10, 0xF0, 0x10, 0xF0,
}

// The first row may share the bracket's line in the source, not in the output.
let joined: [8]u8 = [
    0xF0, 0x90, 0x90, 0x90,
    0xF0, 0x20, 0x60, 0x20,
]

// Cells of different widths pad to their column.
let primes = [
    2,     3,     5,    7,
    101,   103,   107,  109,
    1009,  1013,  1019, 1021,
    10007, 10009,
]

// Rows of different lengths are kept and not aligned.
let ragged = [
    1, 2, 3,
    1000, 2000,
    5,
]

// One element per line is a table of one column.
let names = [
    "ada",
    "grace",
]

// Short enough: one line.
let small = [1, 2, 3]
let typed = [3]u8{ 1, 2, 3 }
let empty: [4]u8 = [4]u8{}

// Too long for one line: one element per line.
let len_base: [29]size = [
    3,
    4,
    5,
    6,
    7,
    8,
    9,
    10,
    11,
    13,
    15,
    17,
    19,
    23,
    27,
    31,
    35,
    43,
    51,
    59,
    67,
    83,
    99,
    115,
    131,
    163,
    195,
    227,
    258,
]

fn main() {
    // A literal that closes before the margin is not what makes the line long.
    assert(sum([1, 2, 3]) == 6, "the sum of the first three numbers is six, whatever else this line goes on to say")
    for tz in [
        "CET-1CEST,M3.5.0,M10.5.0/3",
        "AEST-10AEDT,M10.1.0,M4.1.0/3",
        "<+1030>-10:30<+11>-11,M10.1.0,M4.1.0",
    ] {
        print(tz)
    }
    // Nested: the rows of the outer literal are literals themselves.
    let grid = [
        [1, 0, 0], [0, 1, 0],
        [0, 0, 1], [1, 1, 1],
    ]
    let m = Chip8{
        mem: [4096]u8{}, v: [16]u8{}, i: 0,
        delay: 0, sound: 0,
        halted: false,
    }
    print(f"{grid[0][0]} {m.i}")
}
