// Borrows are per place (SPEC §2.9): each line marked here mutates,
// moves or lends a place that overlaps one a live borrow holds.

struct Noisy {
    name: string
}

enum State {
    Idle
    Running(job: Noisy)
}

struct Inner {
    field: Noisy
    hits: int
}

struct Machine {
    state: State
    other: Noisy
    inner: Inner
    list: List[Noisy]
    nums: List[int]
    other_nums: List[int]
    count: int
}

struct Table {
    rows: Map[string, List[int]]
    seen: List[int]
}

fn swap(a: inout int, b: inout int) { a += b }
fn sum(xs: []int, extra: int) -> int { return int(xs.len()) + extra }
fn more(xs: inout List[int]) -> int { xs.push(1); return 1 }
fn (m: inout Machine) reset() { m.count = 0 }
fn (m: Machine) first() -> borrow Option[Noisy] { return m.list.get(0) }
fn eat(m: own Machine) { discard m }
fn touch(m: inout Machine) { m.count += 1 }
fn rename(a: inout Noisy, b: inout Noisy) { a.name = "a"; b.name = "b" }
fn both(m: inout Machine, n: inout Noisy) { m.count += 1; n.name = "n" }
fn grow(xs: inout List[int], n: inout int) { xs.push(n) }
fn show(s: string, f: fn() -> size) { print(f"{s}{f()}") }
fn run(xs: inout List[Noisy], f: fn() -> size) { print(f"{f()}") }
fn wipe(xs: inout List[Noisy]) -> size { xs.clear(); return 0 }
fn keep(xs: own List[Noisy], f: fn() -> size) { discard xs; print(f"{f()}") }
fn drain(xs: own List[Noisy], n: Noisy) { discard xs; print(n.name) }

// A borrow into a variant's payload holds the field the enum is in.
fn payload(m: inout Machine) {
    match m.state {
        Running(job) => {
            m.state = State.Idle  // ERROR "cannot assign through m.state while job borrows m.state"
            m.other = Noisy{ name: "fine" }
            print(job.name)
        }
        Idle         => { }
    }
    if let Running(job) = m.state {
        m.state = State.Idle  // ERROR "cannot assign through m.state while job borrows m.state"
        print(job.name)
    }
}

// A borrow of a field holds the whole variable against whole-variable
// operations.
fn whole(m: inout Machine, y: own Machine) {
    let o = m.other
    m.count += 1
    m.reset()                      // ERROR "cannot call reset on m while o borrows m.other"
    touch(&m)                      // ERROR "cannot borrow mutably m while o borrows m.other"
    m = y                          // ERROR "cannot assign to m while o borrows m.other"
    m.other = Noisy{ name: "no" }  // ERROR "cannot assign through m.other while o borrows m.other"
    m.other.name = "no"            // ERROR "cannot assign through m.other.name while o borrows m.other"
    print(o.name)
}

fn moved() {
    mut m = Machine{ state: State.Idle, other: Noisy{ name: "o" }, inner: Inner{ field: Noisy{ name: "f" }, hits: 0 }, list: List[Noisy](), nums: List[int](), other_nums: List[int](), count: 0 }
    let n = m.list.get(0) or return
    m.count += 1
    eat(m)  // ERROR "cannot move m while n borrows m.list"
    print(n.name)
}

// A borrow of an element holds the collection, whichever element.
fn element(m: inout Machine) {
    let e = m.list.get(0) or return
    m.count += 1
    m.list.push(Noisy{ name: "more" })  // ERROR "cannot call push on m.list while e borrows m.list"
    m.list[1].name = "x"                // ERROR "cannot assign through m.list while e borrows m.list"
    m.list = List[Noisy]()              // ERROR "cannot assign through m.list while e borrows m.list"
    print(e.name)
    let f = m.list[0].name
    m.list.clear()  // ERROR "cannot call clear on m.list while f borrows m.list"
    print(f)
    let w = m.first() or return
    m.count += 1  // ERROR "cannot assign through m.count while w borrows m "
    print(w.name)
}

// A borrow derived from a borrow local holds the longer path.
fn reborrow(m: inout Machine) {
    let a = m.inner
    let b = a.field
    m.other = Noisy{ name: "fine" }
    m.inner.field = Noisy{ name: "no" }  // ERROR "cannot assign through m.inner.field while b borrows m.inner.field"
    print(b.name)
}

fn reborrow_inner(m: inout Machine) {
    {
        let a = m.inner
        print(a.field.name)
    }
    let b = {
        let a = m.inner
        a.field
    }
    m.inner.hits += 1
    m.inner.field = Noisy{ name: "no" }                     // ERROR "cannot assign through m.inner.field while b borrows m.inner.field"
    m.inner = Inner{ field: Noisy{ name: "no" }, hits: 0 }  // ERROR "cannot assign through m.inner while b borrows m.inner.field"
    print(b.name)
}

// A value joined from two places holds both.
fn joined(m: inout Machine, u: inout Machine, c: bool) {
    let r = if c { m.other } else { m.inner.field }
    m.other = Noisy{ name: "no" }        // ERROR "cannot assign through m.other while r borrows m.other"
    m.inner.field = Noisy{ name: "no" }  // ERROR "cannot assign through m.inner.field while r borrows m.inner.field"
    m.count += 1
    let s = if c { m.other } else { u.other }
    u.other = Noisy{ name: "no" }  // ERROR "cannot assign through u.other while s borrows u.other"
    u.count += 1
    let t = match c {
        true  => m.list.get(0) or return
        false => u.list.get(0) or return
    }
    m.list.clear()  // ERROR "cannot call clear on m.list while t borrows m.list"
    u.list.clear()  // ERROR "cannot call clear on u.list while t borrows u.list"
    print(f"{r.name}{s.name}{t.name}")
}

// A borrow that leaves a match arm or a block still holds its place.
fn leaves(m: inout Machine) {
    let j = match m.state {
        Running(job) => job
        Idle         => return
    }
    m.state = State.Idle  // ERROR "cannot assign through m.state while j borrows m.state"
    let k = if let Some(n) = m.list.get(0) { n } else { return }
    m.list.clear()  // ERROR "cannot call clear on m.list while k borrows m.list"
    print(f"{j.name}{k.name}")
}

fn local() {
    let r = {
        mut t = List[string]()
        t.push("a")
        t.get(0) or return  // ERROR "this value borrows from t, which is destroyed at the end of this block"
    }
    print(r)
}

// The elements of a tuple subject each hold their own place.
fn pair(m: inout Machine, u: inout Machine) {
    match (m.state, u.list.get(0)) {
        (Running(job), Some(item)) => {
            m.state = State.Idle  // ERROR "cannot assign through m.state while job borrows m.state"
            u.list.clear()        // ERROR "cannot call clear on u.list while item borrows u.list"
            m.list.clear()
            u.state = State.Idle
            print(f"{job.name}{item.name}")
        }
        _ => { }
    }
}

// A binding under a struct pattern holds its own field.
fn fields(m: inout Machine) {
    match m.inner {
        Inner{ field, hits: _ } => {
            m.inner.hits += 1
            m.inner.field = Noisy{ name: "no" }  // ERROR "cannot assign through m.inner.field while field borrows m.inner.field"
            print(field.name)
        }
    }
}

// A loop holds what it iterates, whatever it binds, and a borrow taken
// in one round holds until the round ends.
fn loops(m: inout Machine) {
    for item in m.list {
        m.count += 1
        m.list.push(Noisy{ name: item.name.copy() })  // ERROR "cannot call push on m.list while item borrows m.list"
    }
    for n in m.nums {
        m.nums.push(n)  // ERROR "cannot call push on m.nums while the for loop borrows m.nums"
        m.reset()       // ERROR "cannot call reset on m while the for loop borrows m.nums"
    }
    for _ in m.nums {
        m.nums.clear()  // ERROR "cannot call clear on m.nums while the for loop borrows m.nums"
    }
    for i in 0..3 {
        let e = m.list.get(size(i)) or break
        m.list.push(Noisy{ name: "next" })  // ERROR "cannot call push on m.list while e borrows m.list"
        print(e.name)
    }
}

// Within one call, a place lent by & may not be used again.
fn calls(m: inout Machine) {
    rename(&m.other, &m.inner.field)
    rename(&m.other, &m.other)  // ERROR "m.other is borrowed mutably and used again in the same call"
    both(&m, &m.other)          // ERROR "m is borrowed mutably and used again in the same call"
    both(&m, &m.inner.field)    // ERROR "m is borrowed mutably and used again in the same call"
    grow(&m.nums, &m.count)
    grow(&m.nums, &m.nums[0])                   // ERROR "m.nums is borrowed mutably and used again in the same call"
    swap(&m.count, &m.count)                    // ERROR "m.count is borrowed mutably and used again in the same call"
    swap(&m.nums[0], &m.nums[1])                // ERROR "m.nums is borrowed mutably and used again in the same call"
    print(f"{sum(m.nums, more(&m.nums))}")      // ERROR "m is changed here while another operand of the same call borrows from it"
    print(f"{sum(m.nums[..], more(&m.nums))}")  // ERROR "m is changed here while another operand of the same call borrows from it"
    print(f"{sum(m.nums, more(&m.other_nums))}")
}

// A value in a map is all of the map, like an element of a list.
fn maps(t: inout Table) {
    let row = t.rows["a"]
    t.seen.push(1)
    t.rows["b"] = List[int]()  // ERROR "while row borrows t.rows"
    t.rows.clear()             // ERROR "cannot call clear on t.rows while row borrows t.rows"
    t.rows["a"].push(1)        // ERROR "while row borrows t.rows"
    print(f"{row.len()}")
}

// A closure handed to a call uses what it captures.
fn closures() {
    mut xs = List[Noisy]()
    xs.push(Noisy{ name: "a" })
    run(&xs, fn() => wipe(&xs))          // ERROR "this closure uses xs, which the call holds by inout"
    run(&xs, fn() => xs.len())           // ERROR "this closure uses xs, which the call holds by inout"
    show(xs[0].name, fn() => wipe(&xs))  // ERROR "xs is changed here while another operand of the same call borrows from it"
    let first = xs.get(0) or return
    show("s", fn() => wipe(&xs))  // ERROR "cannot borrow mutably xs while first borrows from it"
    print(first.name)
}

fn consumed() {
    let xs = List[Noisy]()
    keep(xs, fn() => xs.len())  // ERROR "xs is moved into this call and used again in it"
    let ys = List[Noisy]()
    drain(ys, ys[0])  // ERROR "ys is moved into this call and used again in it"
}

fn main() { }
