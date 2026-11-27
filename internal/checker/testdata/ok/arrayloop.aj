// A loop over an array of numbers may change the array: it is walked
// where it lies, and each round reads its element as it is then.
struct S {
    a: [4]int
}

fn main() {
    mut a = [1, 2, 3, 4]
    for x in a {
        a[3] = 9
        a[2] += 10
        print(f"{x}")
    }
    mut s = S{ a: [1, 2, 3, 4] }
    for x in s.a {
        s.a[3] = 9
        print(f"{x}")
    }
    for x in s.a {
        s = S{ a: [7, 7, 7, 7] }
        print(f"{x}")
    }
}
