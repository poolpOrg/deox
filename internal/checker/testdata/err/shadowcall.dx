// A name means its nearest declaration. When that is not what a call
// needs, the error says what stands in the way and what it hides.
fn at(i: size) -> size { return i + 1 }

fn u64() -> u64 { return 7 }

fn local_hides_function(xs: List[size]) -> size {
    let at = xs.len()
    return at(0)  // ERROR "at here is the variable declared at line 8:9, which hides the function at, declared at line 3:1; rename the variable"
}

fn function_hides_conversion(n: u32) -> u64 {
    return u64(n)  // ERROR "u64 here is the function declared at line 5:1, which hides the type u64 and its conversion u64(x); rename the function"
}

fn local_hides_conversion(n: u32) -> u16 {
    let u16 = 5
    return u16(n)  // ERROR "u16 here is the variable declared at line 17:9, which hides the type u16 and its conversion u16(x); rename the variable"
}

struct Holder {
    slot: at  // ERROR "at is not a type: it is the function declared at line 3:1"
}

fn main() { }
