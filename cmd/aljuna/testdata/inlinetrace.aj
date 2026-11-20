// A panic under an @inline function, for TestPanicTraceInline: a debug
// build gives each function of the source one frame, with its line.
fn limit(n: int) -> int {
    if n > 2 { panic("too many") }
    return 30
}

@inline fn mid() -> int {
    return limit(3)
}

fn outer(scale: int) -> int {
    let m = mid()
    return m * scale
}

fn main() {
    print(f"{outer(2)}")
}
