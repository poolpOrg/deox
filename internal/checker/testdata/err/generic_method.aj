interface Source {
    fn next(inout) -> Option[int]
    fn map_all[U](own, f: fn(int) -> U) -> List[U]  // ERROR "an interface method cannot have type parameters"
}

// What to write instead: the interface keeps what a method table can
// hold, and the generic part is a function bounded by it.
fn map_all[S: Source, U](s: own S, f: fn(int) -> U) -> List[U] {
    var src = s
    var out: List[U] = List()
    while let Some(n) = src.next() {
        out.push(f(n))
    }
    return out
}
