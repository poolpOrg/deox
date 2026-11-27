// @noinline keeps a function out of line, where @inline puts its body
// at every call; neither changes what the program does.
@noinline fn slow_path(n: int) -> int {
    return n * 3 + 1
}

@inline fn fast_path(n: int) -> int {
    return n / 2
}

struct Counter {
    n: int
}

@noinline fn (c: inout Counter) bump(by: int) {
    c.n += by
}

@noinline fn pick[T: copyable](a: T, b: T, first: bool) -> T {
    if first {
        return a.copy()
    }
    return b.copy()
}

fn main() {
    mut x = 27
    mut steps = 0
    while x != 1 {
        x = if x % 2 == 0 { fast_path(x) } else { slow_path(x) }
        steps += 1
    }
    mut c = Counter{ n: 0 }
    c.bump(steps)
    c.bump(1)
    print(f"{steps} {c.n} {pick("a", "b", false)} {pick(1, 2, true)}")
}
