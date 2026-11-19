// Loops over a constant few turns whose bodies always leave them: by a
// break, a continue of the loop outside, a return, a panic. The C
// compiler is asked to unroll short constant loops, and gcc warns when
// the loop it is asked to unroll cannot turn twice.

fn first(xs: [3]int) -> int {
    for x in xs {
        return x
    }
    return 0
}

fn pick(n: int) -> int {
    for i in 0..4 {
        if i == n { return i } else { break }
    }
    return -1
}

fn main() {
    var sum = 0
    outer:
    for i in 0..3 {
        for _ in 0..3 {
            if i == 1 { break outer }
            continue outer
        }
    }
    sum += 1
    for i in 0..5 {
        sum += i
        break
    }
    for i in 0..2 {
        if i > 5 { panic("unreachable") }
        sum += 10
    }
    print(f"{sum} {first([7, 8, 9])} {pick(0)} {pick(2)}")
}
