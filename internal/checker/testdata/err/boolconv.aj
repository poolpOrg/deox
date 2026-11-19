// A bool converts to an integer type and to nothing else, and no number
// converts to a bool: that is written as a comparison.
fn main() {
    let n: u64 = 3
    let yes = n > 2
    let a = bool(n)            // ERROR "cannot convert u64 to bool: a number is not a truth value; write the comparison, x != 0"
    let b = bool(1)            // ERROR "cannot convert int to bool: a number is not a truth value"
    let c = f64(yes)           // ERROR "cannot convert bool to f64; a bool converts to an integer type only, 0 for false and 1 for true: u8(b)"
    let d = u8.truncate(yes)   // ERROR "u8.truncate takes a number, not a bool; a bool is converted with u8(b)"
    let e = i32.saturate(yes)  // ERROR "i32.saturate takes a number, not a bool"
    let f = rune(yes)          // ERROR "cannot convert bool to rune"
    let g: u64 = yes           // ERROR "cannot use a value of type bool as u64"
    let h = n + u64(yes)
    print(f"{h}")
}
