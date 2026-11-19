// Floats as keys. Keys that compare equal hash alike: 0.0 and -0.0 are
// one key, alone and inside a tuple or a struct. A NaN equals nothing,
// itself included, so it is never found again: each insert of one adds
// an entry that only a walk of the map reaches (SPEC §8.2).
struct Point {
    x: f64
    y: f64
}

fn main() {
    let zero = 0.0
    let neg = -zero
    var m = Map[f64, string]()
    m.insert(zero, "zero")
    print(f"{m.get(neg) or "missing"} {m.contains(neg)} {neg == zero}")
    m.insert(neg, "negative zero")
    print(f"{m.len()} {m.get(zero) or "missing"}")

    var pairs = Map[(f64, int), int]()
    pairs.insert((zero, 1), 10)
    pairs.insert((neg, 1), 11)
    print(f"{pairs.len()} {pairs.get((zero, 1)) or 0}")

    var points = Set[Point]()
    points.insert(Point{ x: zero, y: neg })
    points.insert(Point{ x: neg, y: zero })
    print(f"{points.len()} {points.contains(Point{ x: 0.0, y: 0.0 })}")

    var small = Map[f32, int]()
    small.insert(f32(zero), 1)
    small.insert(f32(neg), 2)
    print(f"{small.len()} {small.get(0.0) or 0}")

    let nan = zero / zero
    m.insert(nan, "first")
    m.insert(nan, "second")
    print(f"{m.len()} {m.contains(nan)} {m.get(nan) or "never found"}")
    var nans = 0
    for (k, _) in m {
        if k != k { nans += 1 }
    }
    print(f"{nans}")
}
