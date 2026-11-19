// A named type is distinct from what it is declared over: a literal
// adapts, a value converts, and the conversion moves.
type Pair = (int, string)
type Other = (int, string)
type Quad = [4]u8
type Text = string
type Names = List[string]

struct Point {
    x: int
    y: int
}

fn first(p: Pair) -> int {
    let (n, _) = p
    return n
}

fn length(t: Text) -> size {
    return t.len()
}

fn main() {
    let raw = (1, "one")
    let a: Pair = raw.copy()                        // ERROR "cannot use a value of type (int, string) as Pair in let"
    let b = first(raw)                              // ERROR "cannot use a value of type (int, string) as Pair in argument p of first"
    let c = Pair(raw)
    let d = raw                                     // ERROR "raw was moved at line 27"
    let e: Other = c.copy()                         // ERROR "cannot use a value of type Pair as Other in let"
    let f = Other(c)
    let g = Pair((1, 2))                            // ERROR "cannot use untyped int constant as string in tuple element"
    let two = (1, 2)
    let g2 = Pair(two)                              // ERROR "cannot convert (int, int) to Pair: Pair(x) takes a value of the type Pair is declared over, (int, string)"
    let h: Pair = (1, "one", 2)                     // ERROR "cannot use a value of type (int, string, int) as Pair in let"
    let i: Quad = [1, 2, 3]                         // ERROR "cannot use a value of type [3]u8 as Quad in let"
    let arr: [4]u8 = [1, 2, 3, 4]
    let j: Quad = arr                               // ERROR "cannot use a value of type [4]u8 as Quad in let"
    let k = [4]u16(Quad(arr))                       // ERROR "cannot convert Quad to [4]u16"
    let s = "plain"
    let l = length(s)                               // ERROR "cannot use a value of type string as Text in argument t of length"
    let m = length("literal") + length(Text(s.copy()))
    let n = Point(two)                              // ERROR "cannot convert (int, int) to Point; a struct is built from its fields: Point{ ... }"
    let o = Names(List[int]())                      // ERROR "cannot convert List[int] to Names: Names(x) takes a value of the type Names is declared over, List[string]"
    let p = (int, string)(arr)                      // ERROR "cannot convert [4]u8 to (int, string)"
    let names = Names(List[string]())
    names.push("x")                                 // ERROR "Names has no method push"
    print(f"{b} {l} {m} {first(Pair(f))}")
}
