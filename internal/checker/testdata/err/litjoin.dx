// A literal takes the other side's type only when every element can:
// the shape must agree and the numbers must fit.
fn opt() -> Option[[2]u8] {
    return Some([1, 2])
}

fn main() {
    let w: [2]u32 = [1, 2]
    let small: [2]u8 = [1, 2]
    let n = 5
    let a = w == [1, 2, 3]                          // ERROR "mismatched types [2]u32 and [3]int"
    let b = small == [1, 300]                       // ERROR "the constant 300 does not fit in u8"
    let c = small == [1, -1]                        // ERROR "the constant -1 does not fit in u8"
    let d = w == [1, n]                             // ERROR "mismatched types [2]u32 and [2]int"
    let e = w == [1.5, 2.0]                         // ERROR "mismatched types [2]u32 and [2]f64"
    let f = w == small                              // ERROR "mismatched types [2]u32 and [2]u8"
    let g = match opt() {
        Some(x) => x
        None    => [0, 0, 0]                        // ERROR "branches have different types [2]u8 and [3]int"
    }
    let h = if n > 1 { [n, 0] } else { small }      // ERROR "branches have different types [2]int and [2]u8"
    let i = if n > 1 { (1, "a") } else { (2, 3) }   // ERROR "branches have different types (int, string) and (int, int)"
    let t: (u8, i64) = (1, 2)
    let j = t == (1, "two")                         // ERROR "mismatched types (u8, i64) and (int, string)"
    let k = [99999999999999999999]u8{}              // ERROR "the array length 99999999999999999999 is not a size"
    print(f"{a} {b} {c} {d} {e} {f} {j}")
}
