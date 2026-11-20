// A plain value used as an interface value is lent where the interface
// value is borrowed and moved where it is kept (SPEC §3.1).

interface Named {
    fn title() -> string
}

interface Counter {
    fn bump(inout)
}

struct Cat {
    name: string
}

enum Slot {
    Full(n: Named)
    Empty
}

fn (c: Cat) title() -> string { return f"cat {c.name}" }
fn (c: inout Cat) bump() { c.name = f"{c.name}!" }

fn show(x: Named) -> string { return x.title() }
fn keep(x: own Named) -> string { return x.title() }
fn stash(x: Named, xs: inout List[Named]) { xs.push(x) }           // ERROR "cannot pass x by own with a borrow of x"
fn ret(x: Named) -> Named { return x }                             // ERROR "cannot return a borrow of parameter x as an owned value"
fn later(x: Named) -> fn() -> string { return fn() => x.title() }  // ERROR "closure captures x, which is a borrow"
fn poke(x: Counter) { x.bump() }                                   // ERROR "the method takes its receiver by inout and x is immutable"
fn twice(x: inout Counter) { x.bump() }
fn same(x: Named) -> borrow Named { return x }
fn inner(cats: List[Cat]) -> borrow Named { return cats[0] }      // ERROR "cannot return a Cat as a borrowed Named"
fn either(cats: List[Cat], n: int) -> string {
    let r: Named = if n > 0 { cats[0] } else { cats[1] }           // ERROR "cannot use a borrowed Cat as the value of this branch"
    return r.title()
}

fn main() {
    let c = Cat{ name: "tim" }
    print(keep(c))
    print(show(c))                       // ERROR "c was moved"
    let d = Cat{ name: "tom" }
    let n: Named = d
    print(d.name)                        // ERROR "d was moved"
    print(n.title())
    let e = Cat{ name: "tam" }
    let o: Option[Named] = Some(e)
    print(e.name)                        // ERROR "e was moved"
    var f = Cat{ name: "tum" }
    twice(&f)                            // ERROR "cannot pass &f of type Cat as inout Counter"
    let g = Cat{ name: "tem" }
    let xs: [1]Named = [g]
    print(show(g))                       // ERROR "g was moved"
    print(show(xs[0]))
    let h = Cat{ name: "tym" }
    let s = Slot.Full(h)
    print(h.name)                        // ERROR "h was moved"
    let i = Cat{ name: "tom" }
    let t: (Named, int) = (i, 1)
    print(i.name)                        // ERROR "i was moved"
    var v: Named = Cat{ name: "tem" }
    let j = Cat{ name: "tim" }
    v = j
    print(j.name)                        // ERROR "j was moved"
    var cats = List[Cat]()
    cats.push(Cat{ name: "tum" })
    let k: Named = cats[0]               // ERROR "cannot use a borrowed Cat as the value of this let"
    let m: Named = if cats.len() > 1 { same(v) } else { Cat{ name: "new" } }  // ERROR "one branch yields a borrow and another a new value"
    print(k.title())
    print(m.title())
    print(inner(cats).title())
    print(either(cats, 1))
    if let Some(x) = o { print(x.title()) }
    if let Full(x) = s { print(x.title()) }
    print(t.0.title())
    print(v.title())
}
