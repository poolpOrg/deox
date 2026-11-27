// A None takes what it holds from what is wanted of it; where nothing
// says, the error asks for a type.

struct Slot[T] {
    value: Option[T]
    other: Option[T]
}

fn pick[T](a: Option[T], b: Option[T]) -> Option[T] {
    return None
}

fn main() {
    let xs = [None, None]  // ERROR "this None does not say what it holds, and no other element does"
    let t = (1, None)  // ERROR "this None does not say what it holds, and nothing here does"
    let ys: [2]Option[int] = [None, Some("s")]  // ERROR "cannot use a value of type string as int in Option[int].Some"
    let zs = [Some(1), None, Some("s")]  // ERROR "cannot use a value of type string as int in Option[int].Some"
    let s = Slot{ value: None, other: None }  // ERROR "cannot infer T for Slot"
    discard pick(None, None)  // ERROR "cannot infer T for pick"
}
