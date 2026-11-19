// A field moved out of a temporary takes the temporary apart: the field
// leaves and the fields that stay behind are dropped one by one. Every
// form below used to drop the whole temporary as well, the field that
// had left with it.
import "strings"

struct Reply {
    status: int
    body: string
    extra: string
}

struct Outer {
    name: string
    inner: Reply
    tags: List[string]
}

struct Pair[T] {
    left: T
    right: T
}

struct Guard {
    name: string
    log: ref mut List[string]
}

fn (g: own Guard) drop() {
    g.log.push(f"drop {g.name}")
}

fn make(n: size) -> Reply {
    return Reply{ status: 200, body: strings.repeat("x", n), extra: strings.repeat("e", n + 1) }
}

fn maker(n: size) -> Result[Reply, string] {
    if n == 0 { return Err("none".copy()) }
    return Ok(make(n))
}

fn makeo(n: size) -> Option[Reply] {
    if n == 0 { return None }
    return Some(make(n))
}

fn outer(n: size) -> Outer {
    var tags = List[string]()
    tags.push(strings.repeat("t", n))
    return Outer{ name: strings.repeat("n", n), inner: make(n), tags: tags }
}

fn tup(n: size) -> (string, string, int) {
    return (strings.repeat("a", n), strings.repeat("b", n + 1), 7)
}

fn pair[T: copyable](x: T) -> Pair[T] {
    return Pair[T]{ left: x.copy(), right: x.copy() }
}

fn right_of[T: copyable](x: T) -> T {
    return pair(x).right
}

fn of_call(n: size) -> string { return make(n).body }

fn of_try(n: size) -> Result[string, string] { return Ok(maker(n)?.body) }

fn of_block(n: size) -> string {
    return {
        let k = n + 1
        make(k)
    }.body
}

fn of_if(n: size, c: bool) -> string { return (if c { make(n) } else { make(n + 1) }).body }

fn of_match(n: size) -> string {
    return (match makeo(n) {
        Some(r) => r
        None    => make(1)
    }).extra
}

fn of_or(n: size) -> string { return (makeo(n) or make(1)).extra }

fn of_tuple(n: size) -> string { return tup(n).1 }

fn of_literal(n: size) -> string {
    return Reply{ status: 1, body: strings.repeat("q", n), extra: "zz".copy() }.body
}

fn nested(n: size) -> string { return outer(n).inner.extra }

fn nested_tuple(n: size) -> string { return (make(n), outer(n)).1.inner.body }

fn field_then_try(n: size) -> Option[string] {
    let p = Pair[Option[string]]{ left: Some(strings.repeat("l", n)), right: None }
    let q = Pair[Option[string]]{ left: Some(strings.repeat("m", n)), right: p.left.copy() }
    discard p
    return Some((if n > 0 { q } else { Pair[Option[string]]{ left: None, right: None } }).right?)
}

fn into(s: own string) -> size { return s.len() }

fn of_guard(log: ref mut List[string]) -> string {
    // A type with a destructor is not taken apart: its field is a
    // borrow of the temporary, copied to be kept.
    return Guard{ name: "g".copy(), log: log.copy() }.name.copy()
}

fn main() {
    let a = of_call(3)
    let b = of_try(4) or "?"
    let b0 = of_try(0) or "?"
    let c = of_block(5)
    let d = of_if(6, true)
    let e = of_match(7)
    let e0 = of_match(0)
    let f = of_or(0)
    let g = of_tuple(8)
    let h = of_literal(9)
    print(f"{a} {b} {b0} {c} {d} {e} {e0} {f} {g} {h}")
    let i = nested(2)
    let j = nested_tuple(3)
    let k = field_then_try(4) or "none"
    let l = right_of("generic".copy())
    let m = right_of(41) + 1
    print(f"{i} {j} {k} {l} {m}")
    // A let, an own argument, a list element, a struct field, a match
    // subject and a for loop each keep or read the field.
    let body = make(2).body
    let n = into(outer(3).name)
    var xs = List[string]()
    xs.push(make(1).extra)
    let o = Outer{ name: make(2).body, inner: make(1), tags: outer(2).tags }
    let p = match makeo(3) {
        Some(r) => r.status
        None    => 0
    }
    var count: size = 0
    for t in outer(4).tags { count += t.len() }
    // Read and not kept: the temporary is dropped whole.
    let q = make(5).body.len() + size(make(1).status)
    print(f"{body} {n} {xs[0]} {o.name} {o.tags[0]} {p} {count} {q}")
    let log = ref mut List[string]()
    let r = of_guard(log.copy())
    print(f"{r} {log.len()} {log.get(0) or "-"}")
}
