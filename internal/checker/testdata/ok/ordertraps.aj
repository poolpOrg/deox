// Operands that run no code are left where C computes them, unless
// both may trap: then the left one is computed first, so that its
// panic is the one reported whichever compiler built the program. A
// call is ordered against everything around it, as before.
fn noisy(s: string, v: int) -> int {
    print(s)
    return v
}

fn main() {
    let xs = [10, 20, 30]
    let fs = [1.5, 2.5]
    let i: size = 2
    let j: size = 9
    let zero = 0
    let x = 3.0
    print(f"{x * x + fs[1] * 2.0}")
    print(f"{xs[i] + noisy("call", 1)}")
    print(f"{noisy("first", 2) + xs[i] * 2}")
    print(f"{-xs[0] + xs[1] / 4}")
    print(f"{xs[0] < xs[i] && x * 2.0 > 5.0}")
    print("both trap")
    print(f"{xs[j] + 10 / zero}")
}
