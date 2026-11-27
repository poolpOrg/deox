// The untyped numbers of one array literal take one type together: that
// of an element that has one, or else float when any of them is.

fn main() {
    let n = 3
    let small: u8 = 7
    let a = [1, 2.5, n]  // ERROR "cannot use untyped float constant as int in array element"
    let b = [300, small]  // ERROR "the constant 300 does not fit in u8"
    let c = [1, "one"]  // ERROR "cannot use untyped int constant as string in array element"
    let d = [1, 2.5]
    let e: [2]int = [1, 2.5]  // ERROR "cannot use untyped float constant as int in array element"
    let f: int = d[0]  // ERROR "cannot use a value of type f64 as int in let"
}
