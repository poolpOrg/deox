// [] is the empty array: its element type comes from what is wanted,
// and it does not become a List.

fn total(xs: []int) -> int {
    return int(xs.len())
}

fn sum(xs: List[int]) -> int {
    return int(xs.len())
}

fn count[T](xs: []T) -> size {
    return xs.len()
}

fn main() {
    let a = []  // ERROR "[] has no element type here"
    let b: List[int] = []  // ERROR "an array literal does not become a List; write List[int]() for an empty list"
    let c: [3]int = []  // ERROR "[] is the empty array, and a [3]int is wanted; write [3]int{}"
    let d: []int = []  // ERROR "cannot use a value of type [0]int as []int in let"
    print(f"{sum([])}")  // ERROR "write List[int]() for an empty list"
    print(f"{count([])}")  // ERROR "[] has no element type here" // ERROR "cannot infer T for count"
    print(f"{total([])} {count[int]([])}")
}
