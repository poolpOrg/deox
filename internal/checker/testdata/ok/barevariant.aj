// A variant is written bare where the type wanted is its enum, and wins
// over a struct of the same name.
enum Reply {
    Nil
    Str(string)
    Ok
    Err(string)
}

struct Circle { r: f64 }

enum Shape {
    Circle(Circle)
    Empty
}

enum Tree[T] {
    Leaf
    Node(left: ref Tree[T], val: T, right: ref Tree[T])
}

enum Fail {
    Missing(name: string)
    Closed
}

struct Holder { r: Reply }

fn lookup(k: string) -> Result[Reply, Fail] {
    if k == "" { return Err(Missing(name: k.copy())) }
    if k == "closed" { return Err(Closed) }
    return Ok(Str(k.copy()))
}

fn show(r: Reply) -> string {
    return match r {
        Nil    => "nil"
        Str(s) => s.copy()
        Ok     => "OK"
        Err(m) => m.copy()
    }
}

fn main() {
    let ch = chan Reply(2)
    ch <- Ok
    ch <- Err("no")
    var r: Reply = Nil
    r = Str("set")
    var xs = List[Reply]()
    xs.push(Str("pushed"))
    let h = Holder{ r: Nil }
    let o: Option[Reply] = Some(Nil)
    let s: Shape = Circle(Circle{ r: 1.0 })
    let t: Tree[int] = Node(left: ref Leaf, val: 1, right: ref Leaf)
    let v: Reply = if xs.len() > 0 { Str("one") } else { Nil }
    let got = <-ch or Nil
    print(show(got))
    print(show(r))
    print(show(h.r))
    print(show(v))
    print(show(Str("arg")))
    discard o
    discard s
    discard t
    discard lookup("x")
}
