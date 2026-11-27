fn main() {
    let a: u8 = 1
    let b: u16 = 2
    let c = u8.wrapping_add(a, b)                   // ERROR "cannot use a value of type u16 as u8"
    let d = u8.wrapping_add(a)                      // ERROR "takes two operands"
    let e = f64.wrapping_add(1.0, 2.0)              // ERROR "only integer types"
    let f = u8.saturating_add(a, 300)                // ERROR "does not fit in u8"
    let h: i8 = 128                                 // ERROR "does not fit in i8"
    let i: u32 = -1                                 // ERROR "does not fit in u32"
    let g: u8 = u8.checked_add(a, a)                // ERROR "Option[u8]"
}
