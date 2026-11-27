// An arm that is an assignment is a statement and yields nothing, so
// its match is not a value.
fn main() {
    mut n = 0
    let o: Option[int] = Some(1)
    let v = match o {
        Some(x) => n += x                           // ERROR "this arm yields no value: it is an assignment"
        None    => 2
    }
    match o {
        Some(x) => n = "one"                        // ERROR "cannot use a value of type string as int"
        None    => m = 2                            // ERROR "undefined: m"
    }
}
