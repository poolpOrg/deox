fn main() {
    let a: i8 = 128                                 // ERROR "does not fit in i8"
    let b: u32 = -1                                 // ERROR "does not fit in u32"
    let c: i8 = -128
    let d: u64 = 18446744073709551615
    let e: u64 = 18446744073709551616               // ERROR "does not fit in u64"
    let f: u8 = a_byte() + 256                      // ERROR "does not fit in u8"
}

fn a_byte() -> u8 { return 1 }
