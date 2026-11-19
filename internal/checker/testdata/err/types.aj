import "io"

enum Color { Red, Green, Blue }
struct P { x: int, y: int }

interface Named { fn name() -> string }
struct Dog : Named { }                              // ERROR "has no method name"

fn describe(c: Color) -> string {
    return match c {                                // ERROR "Blue not covered"
        Red   => "r"
        Green => "g"
    }
}

fn arith() {
    let a = 1 + 2.5
    let b: i32 = 1
    let c: i64 = 2
    let d = b + c                                   // ERROR "mismatched types i32 and i64"
    let e = "s" + 1                                 // ERROR "cannot be used as string"
    let f = true + false                            // ERROR "cannot add values of type bool"
    let g = P{ x: 1 }                               // ERROR "missing field y"
    let h = P{ x: 1, y: 2, z: 3 }                   // ERROR "has no field z"
    let i = P{ x: 1, y: 2 } == P{ x: 1, y: 2 }
    let j = 1 < "a"                                 // ERROR "cannot be used as string"
    let k = undefined_name                          // ERROR "undefined: undefined_name"
    let l = io.Error.Other(code: "x")               // ERROR "cannot use a value of type string as int"
    if 1 { }                                        // ERROR "if condition must be bool"
    let m: u8 = 300                                 // ERROR "does not fit in u8"
    let n = -1 + b
}

fn fails() -> Result[int, io.Error] { return Ok(1) }

fn propagate() -> int {
    let v = fails()?                                // ERROR "needs the enclosing function to return a Result"
    return v
}

fn ignore() {
    fails()                                         // ERROR "this Result is unused"
}

fn wrong_error() -> Result[int, Color] {
    let v = fails()?                                // ERROR "cannot convert the error type io.Error into Color"
    return Ok(v)
}

fn no_return() -> int {
    let x = 1
}                                                   // ERROR "must return a int on every path"

fn main() { }
