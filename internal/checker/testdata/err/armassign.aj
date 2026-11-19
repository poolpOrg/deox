// An arm that is an assignment is a statement and yields nothing, so
// its match is not a value.
fn main() {
    var n = 0
    let o: Option[int] = Some(1)
    let v = match o {
        Some(x) => n += x
        None    => 2                                // ERROR "returns nothing and cannot be used as a value in let"
    }
    match o {
        Some(x) => n = "one"                        // ERROR "cannot use a value of type string as int"
        None    => m = 2                            // ERROR "undefined: m"
    }
}
