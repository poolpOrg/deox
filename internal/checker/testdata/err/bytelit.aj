fn main() {
    let s = "héllo"
    let a: u8 = 'é'                                 // ERROR "cannot use a value of type rune as u8"
    let b = s[0] == 'é'                             // ERROR "mismatched types u8 and rune"
    let c: int = 'a'                                // ERROR "as int"
    let d: u16 = 'a'                                // ERROR "as u16"
}
