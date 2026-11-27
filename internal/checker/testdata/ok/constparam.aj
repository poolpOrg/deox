// A constant parameter is a number as well as a length: inside the
// generic function N is a constant of the type it was declared with,
// usable wherever a value is (SPEC §3.1).
fn zeroed[N: size]() -> [N]u8 { return [N]u8{} }

// fill writes 0, 1, 2, ... into a buffer of any length.
fn fill[N: size](buf: inout [N]u8) {
    for i in 0..N { buf[i] = u8.truncate(i) }
}

fn total[N: size](xs: [N]int) -> int {
    mut sum = 0
    mut i: size = 0
    while i < N {
        sum += xs[i]
        i += 1
    }
    return sum
}

// describe uses N in arithmetic, in a comparison, in a closure and as an
// argument, and passes it on as a parameter.
fn describe[N: size](xs: [N]int) -> string {
    let half = N / 2
    let big = N > 3
    let scale = fn(k: size) -> size => k * N
    mut copy = zeroed[N]()
    fill(&copy)
    return f"{N} {half} {big} {scale(3)} {copy.len()} {copy[N - 1]} {int(N) + total(xs)}"
}

fn main() {
    mut buf = zeroed[5]()
    fill(&buf)
    print(f"{buf[0]} {buf[4]} {buf.len()}")
    print(describe([1, 2, 3]))
    print(describe([10, 20, 30, 40, 50, 60]))
}
