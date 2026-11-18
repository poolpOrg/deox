fn main() {
    let f = 1.5
    let a = u8.truncate(f)                          // ERROR "u8.truncate takes an integer"
    let b = f64.saturate(3)                         // ERROR "only integer types have a saturate conversion"
    let c = string.truncate(3)                      // ERROR "only integer types have a truncate conversion"
    let d = u8.truncate()                           // ERROR "exactly one argument"
    let e = u8.saturate("x")                        // ERROR "u8.saturate takes a number"
    let g = u8.truncate                             // ERROR "u8.truncate is a conversion; call it"
    let h = u8.truncate(1.5)                        // ERROR "u8.truncate takes an integer"
}
