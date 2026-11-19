// An inout method on a field of an indexed element: accepted when the
// path starts at an inout parameter, refused when it starts at a local.
struct Till {
    line: List[int]
}

struct Shop {
    tills: List[Till]
}

fn (s: inout Shop) join(n: int) {
    s.tills[0].line.push(n)
}

fn main() {
    var tills = List[Till]()
    tills.push(Till{ line: List[int]() })
    var s = Shop{ tills: tills }
    s.join(1)
    s.tills[0].line.push(2)
    var bare = List[Till]()
    bare.push(Till{ line: List[int]() })
    bare[0].line.push(3)
    print(f"{s.tills[0].line.len()} {bare[0].line.len()}")
}
