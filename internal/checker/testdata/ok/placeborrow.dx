// Borrows are per place: a borrow of one field leaves its siblings free
// (SPEC §2.9). Every type here prints when it is dropped, so a mutation
// that freed what a live borrow reads would show in the output.

struct Noisy {
    name: string
}

fn (n: own Noisy) drop() { print(f"drop {n.name}") }

fn noisy(name: string, n: int) -> Noisy {
    return Noisy{ name: f"{name}{n}" }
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
    count: int
    log: List[string]
}

fn machine() -> Machine {
    mut list = List[Noisy]()
    list.push(noisy("item", 0))
    list.push(noisy("item", 1))
    return Machine{
        state: State.Running(job: noisy("job", 1)),
        other: noisy("other", 1),
        inner: Inner{ field: noisy("field", 1), hits: 0 },
        list: list,
        count: 0,
        log: List[string](),
    }
}

// The case that started it: a lookup in one field, a push to another.
struct Broker {
    members: Map[int, string]
    slow: List[int]
}

fn (b: inout Broker) note(id: int) {
    let m = b.members.get(id) or return
    if m.len() > 3 { b.slow.push(id) }
}

// A borrow into a variant's payload leaves the other fields free.
fn payload(m: inout Machine) {
    match m.state {
        Running(job) => {
            m.other = noisy("other", 2)
            m.count += 1
            m.log.push(f"ran {job.name}")
            print(f"payload {job.name} {m.other.name}")
        }
        Idle         => print("idle")
    }
}

// A borrow of one field, an assignment to its sibling.
fn sibling(m: inout Machine) {
    let o = m.other
    m.state = State.Idle
    m.inner.hits += 1
    print(f"sibling {o.name}")
}

// A borrow of an element leaves the counters beside the list free.
fn element(m: inout Machine) {
    let first = m.list.get(0) or return
    m.count += 10
    m.log.push(first.name.copy())
    print(f"element {first.name} {m.count}")
}

// A borrow derived from a borrow local holds the longer path.
fn reborrow(m: inout Machine) {
    let a = m.inner
    let b = a.field
    m.other = noisy("other", 3)
    m.count += 100
    print(f"reborrow {b.name} {a.hits}")
}

// A value joined from two places holds both, and nothing else.
fn joined(m: inout Machine, first: bool) {
    let r = if first { m.other } else { m.inner.field }
    m.count += 1000
    m.state = State.Running(job: noisy("job", 2))
    print(f"joined {r.name}")
}

fn rename(a: inout Noisy, b: inout Noisy, n: int) {
    a = noisy("left", n)
    b = noisy("right", n)
}

fn bump(count: inout int, log: inout List[string], what: string) {
    count += 1
    log.push(what.copy())
}

// Two disjoint fields of one variable may be passed by & together, and
// a third may be read meanwhile.
fn together(m: inout Machine) {
    rename(&m.other, &m.inner.field, 4)
    bump(&m.count, &m.log, m.other.name)
    print(f"together {m.other.name} {m.inner.field.name}")
}

// The elements of a tuple subject each hold their own place.
fn pair(m: inout Machine) {
    match (m.state, m.list.get(1)) {
        (Running(job), Some(item)) => {
            m.other = noisy("other", 5)
            m.count += 1
            print(f"pair {job.name} {item.name}")
        }
        _ => print("pair nothing")
    }
}

// A binding under a struct pattern borrows its own field.
fn fields(m: inout Machine) {
    match m.inner {
        Inner{ field, hits: _ } => {
            m.inner.hits += 1
            m.other = noisy("other", 6)
            print(f"fields {field.name} {m.inner.hits}")
        }
    }
}

// A loop over one field may mutate another, and a borrow that ended
// with one round does not hold the next.
fn loops(m: inout Machine) {
    for item in m.list {
        m.count += 1
        m.log.push(item.name.copy())
    }
    for i in 0..2 {
        {
            let item = m.list.get(size(i)) or break
            print(f"loop {item.name}")
        }
        m.list.push(noisy("item", i + 2))
    }
    print(f"loops {m.list.len()} {m.log.len()}")
}

fn total(xs: List[int], extra: int) -> int {
    mut n = extra
    for x in xs { n += x }
    return n
}

fn more(xs: inout List[int]) -> int {
    xs.push(int(xs.len()))
    return 1
}

struct Table {
    rows: Map[string, List[int]]
    seen: List[int]
    spare: List[int]
}

// What the rule leaves alone: a loop over an array that changes it, a
// loop over an index that grows the list, an operand that changes one
// field beside one that borrows another, and a value in a map beside a
// change to a sibling of the map.
fn kept() {
    mut xs = List[int]()
    xs.push(1)
    xs.push(2)
    mut arr = [1, 2, 3]
    for x in arr { arr[0] += x }
    for i in 0..xs.len() {
        if xs[i] == 2 { xs.push(9) }
    }
    mut t = Table{ rows: Map[string, List[int]](), seen: xs, spare: List[int]() }
    t.rows["a"] = List[int]()
    t.rows["a"].push(4)
    let sum = total(t.seen, more(&t.spare))
    {
        let row = t.rows["a"]
        t.seen.push(int(row.len()))
        print(f"kept {t.seen.len()} {arr[0]} {sum} {row.len()}")
    }
    t.rows["a"].push(more(&t.spare))
    print(f"kept {t.spare.len()} {(t.rows.get("a") or return).len()}")
}

fn main() {
    kept()
    mut b = Broker{ members: Map[int, string](), slow: List[int]() }
    b.members.insert(1, "alice")
    b.members.insert(2, "bob")
    b.note(1)
    b.note(2)
    b.note(3)
    print(f"slow {b.slow.len()}")

    mut m = machine()
    payload(&m)
    sibling(&m)
    element(&m)
    reborrow(&m)
    joined(&m, true)
    joined(&m, false)
    together(&m)
    pair(&m)
    fields(&m)
    loops(&m)
    print(f"count {m.count} log {m.log.len()}")
}
