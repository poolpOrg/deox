// What a function declared on a type refuses.
struct Point {
    x: int
}

struct Pair[A, B] {
    a: A
    b: B
}

enum Level {
    Low
    High
}

type Meters = u32

fn Point.origin() -> Point { return Point{ x: 0 } }

fn Point.origin() -> Point { return Point{ x: 1 } } // ERROR "Point.origin is already declared at"

fn (p: Point) twice() -> int { return p.x * 2 }

fn Point.twice() -> int { return 2 }                // ERROR "Point has a method twice"

fn Point.shift() -> int { return 1 }

fn (p: Point) shift() -> int { return p.x }         // ERROR "Point has a function Point.shift"

fn Pair[A].first(a: own A) -> int { return 1 }      // ERROR "Pair has 2 type parameter(s): name each of them, as in fn Pair[A, B].first(...)"

fn Level.Low() -> Level { return Level.High }       // ERROR "Level has a variant Low"

fn Level.count() -> int { return 9 }                // ERROR "Level.count is built in for this type; pick another name"

fn Meters.max() -> Meters { return 5 }              // ERROR "Meters.max is built in for this type"

fn string.shout(s: string) -> string { return s }   // ERROR "string is not a type declared in this package; a function is declared on a type"

fn Pair[A, B].same(a: A, b: A) -> bool where A: equatable {
    return a == b
}

fn Pair[A, B].of(a: own A, b: own B) -> Pair[A, B] {
    return Pair[A, B]{ a: a, b: b }
}

fn main() {
    let p = Point.origin()
    discard p.origin()                              // ERROR "Point has no field or method origin"
    discard Point.twice(p)                          // ERROR "twice is a method of Point and is called on a value, x.twice(...)"
    discard Point.missing()                         // ERROR "Point has no function missing; one is declared as fn Point.missing(...)"
    discard Pair.same(1, 2)                         // ERROR "cannot infer B for Pair.same; write the type's arguments, Pair[...].same(...)"
    discard Pair[fn(), int].same(main, main)        // ERROR "does not satisfy equatable"
    let q = Pair[int, string].of(1, 2)              // ERROR "cannot use untyped int constant as string in argument b of Pair.of"
    discard Pair[int, string].of[bool](1, "x")      // ERROR "Pair.of is not generic"
    discard u8.epsilon                              // ERROR "u8.epsilon: only a float type has an epsilon"
    let big: u8 = u16.max                           // ERROR "cannot use a value of type u16 as u8"
    discard q
}
