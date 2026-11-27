fn rows(m: [][2]u8) -> size {
    return m.len()
}

// The wanted type reaches the elements of a literal that is indexed or
// sliced, so they are checked against it.
fn main() {
    let a: u8 = [1, 300][0]                         // ERROR "does not fit in u8"
    let b: [2]u8 = [[1, 2], [3, 256]][1]            // ERROR "does not fit in u8"
    let n = rows([[1, 2], [3, "x"]][..])            // ERROR "cannot use a value of type string as u8"
    let i: int = 7
    let c: u8 = [i, i][0]                           // ERROR "cannot use a value of type int as u8"
    let d = [1, 2][0]
    let e: u8 = d                                   // ERROR "cannot use a value of type int as u8"
}
