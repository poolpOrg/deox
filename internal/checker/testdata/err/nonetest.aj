// Only a comparison with a variant that carries nothing looks at the
// tag alone; two values, or a variant with a payload, are compared in
// full and need their payloads to be equatable.
fn main() {
    let f: Option[fn(int) -> int] = Some(fn(x) => x + 1)
    let g: Option[fn(int) -> int] = None
    print(f"{f == None} {g != None}")
    print(f"{f == g}")                              // ERROR "cannot compare values of type Option[fn(int) -> int] with ==; Option[fn(int) -> int] is compared through what it holds, which has no ==; ask which variant it is with a match, or with == None"
    let n = 3
    print(f"{n == None}")                           // ERROR "mismatched types int and Option"
}
