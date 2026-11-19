fn id(x: i32) -> i32 { return x }

fn main() {
    let a: i32 = -2147483648
    let b: i8 = -128
    print(f"{a} {b} {id(-2147483648)}")
    more()
}

fn neg(x: i8) -> i8 { return -x }

fn more() {
    let m: int = -9223372036854775808
    let w: i64 = -(9223372036854775808)
    let s: i16 = -32768
    print(f"{m} {w} {s} {neg(5)}")
    print(f"{neg(-128)}")
}
