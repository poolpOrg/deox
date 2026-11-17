// Unbounded recursion must end in a clean panic from the prologue stack
// check, not a segmentation fault.
fn depth(n: int) -> int {
    if n == 0 { return 0 }
    return depth(n - 1) + 1
}

fn main() {
    print(f"{depth(1000)}")
    print(f"{depth(100000000)}")
}
