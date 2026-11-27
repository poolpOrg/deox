// A literal inside a variant takes its type from the other side of ==
// only when it can be of that type.

fn main() {
    mut bytes = List[u8]()
    bytes.push(65)
    mut names = List[string]()
    names.push("a")
    let n: i64 = 65

    print(f"{bytes.get(0) == Some(300)}")      // ERROR "the constant 300 does not fit in u8"
    print(f"{bytes.get(0) == Some(-1)}")       // ERROR "the constant -1 does not fit in u8"
    print(f"{bytes.get(0) == Some(1.5)}")      // ERROR "mismatched types"
    print(f"{names.get(0) == Some(65)}")       // ERROR "mismatched types"
    print(f"{bytes.get(0) == Some(n)}")        // ERROR "mismatched types"
    print(f"{Some(n) == bytes.get(0)}")        // ERROR "mismatched types"
}
