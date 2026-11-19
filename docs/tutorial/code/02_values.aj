fn classify(n: int) -> string {
    if n < 0 {
        return "negative"
    } else if n == 0 {
        return "zero"
    }
    return match n {
        1 | 2 | 3 => "small"
        4..=99    => "medium"
        _         => "large"
    }
}

fn main() {
    let limit = 5  // immutable, inferred int
    var total = 0  // mutable
    for i in 0..limit {
        total += i * i
    }
    print(f"sum of squares below {limit}: {total}")

    let ratio = 2.0 / 3.0  // f64
    let small: u8 = 200
    let wide = int(small) + 100  // a conversion is a call
    let wrapped = u8.wrapping_add(small, 100)
    print(f"{ratio:.3f} {wide} {wrapped} {255:08b} {0xff_ff}")

    let pair = (3, "three")  // a tuple
    let (n, word) = pair
    print(f"{n} is spelled {word}")

    var x = 27
    var steps = 0
    while x != 1 {
        x = if x % 2 == 0 { x / 2 } else { 3 * x + 1 }
        steps += 1
    }
    print(f"27 reaches 1 in {steps} steps")

    for v in [-4, 0, 2, 50, 1000] {
        print(f"{v} is {classify(v)}")
    }

    var countdown = 3
    loop {
        if countdown == 0 { break }
        countdown -= 1
    }
}
