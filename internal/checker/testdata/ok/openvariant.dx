enum Tree[T] {
    Leaf
    Node(T)
}

struct Slot[T] {
    value: Option[T]
    weight: T
}

struct Row {
    cells: [3]Option[int]
    last: (Option[string], Result[int, string])
}

let a: [2]Option[int] = [Some(1), None]
let b: (Option[int], Option[int]) = (Some(1), None)

fn or_else[T: copyable](o: Option[T], d: T) -> T {
    return match o {
        Some(v) => v.copy()
        None    => d.copy()
    }
}

fn first_ok[T, E](r: own Result[T, E], fallback: own Result[T, E]) -> Result[T, E] {
    return match own r {
        Ok(v)  => Ok(v)
        Err(_) => fallback
    }
}

fn depth[T](t: Tree[T], unit: T) -> int {
    return match t {
        Leaf    => 0
        Node(_) => 1
    }
}

fn pair() -> (Option[int], Result[int, string]) {
    return (None, Ok(3))
}

fn many() -> [3]Result[int, string] {
    return [Ok(1), Err("no"), Ok(3)]
}

fn show(o: Option[int]) -> string {
    return match o {
        Some(v) => f"{v}"
        None    => "-"
    }
}

fn main() {
    let (x, y) = b
    print(f"{a[0] or -1} {a[1] or -1} {x or -1} {y or -1}")

    let xs = [None, Some(2), None]
    let ts: [2]Tree[int] = [Tree.Leaf, Tree.Node(4)]
    print(f"{show(xs[0])} {show(xs[1])} {depth(ts[0], 0)} {depth(ts[1], 0)} {depth(Tree.Leaf, "s")}")

    let row = Row{ cells: [None, Some(5), None], last: (None, Err("bad")) }
    let s = Slot{ value: None, weight: 2.5 }
    print(f"{show(row.cells[1])} {row.last.0.copy() or "none"} {row.last.1.copy() or -1} {s.value.copy() or 0.5} {s.weight}")

    let (p, q) = pair()
    let m = many()
    print(f"{show(p)} {q or 0} {m[0] or 0} {m[1] or -2}")

    print(f"{or_else(None, 7)} {or_else(Some("a"), "b")} {first_ok(Err("e"), Ok(9)) or 0}")

    let nested: Option[Option[int]] = None
    let inner = nested or None
    let t: (Option[int], Tree[string]) = (inner, Tree.Leaf)
    print(f"{show(t.0)} {depth(t.1, "u")}")
}
