// `opt == None` asks which variant an Option is and looks at no
// payload, so it works for an Option of anything: a handle, a closure,
// a type with no equality. is_none() and is_some() ask the same.
struct Noisy {
    name: string
}

fn (n: own Noisy) drop() {
    print(f"drop {n.name}")
}

struct Node {
    value: int
    next: Option[ref mut Node]
}

struct Opaque {
    f: fn(int) -> int
}

enum Slot {
    Empty
    Held(Opaque)
    Taken
}

fn make(n: int) -> Option[Noisy] {
    if n == 0 {
        return None
    }
    return Some(Noisy{ name: f"made-{n}" })
}

fn length(head: ref mut Node) -> int {
    mut n = 1
    mut cur = head.copy()
    loop {
        if cur.next == None {
            return n
        }
        let next = match cur.next {
            Some(x) => x.copy()
            None    => return n
        }
        cur = next
        n += 1
    }
}

fn unset[T](o: Option[T]) -> bool {
    return o == None
}

fn main() {
    let tail = ref mut Node{ value: 2, next: None }
    let head = ref mut Node{ value: 1, next: Some(tail.copy()) }
    print(f"{length(head)} {head.next == None} {tail.next == None} {None != head.next}")
    let f: Option[fn(int) -> int] = Some(fn(x) => x + 1)
    let g: Option[fn(int) -> int] = None
    print(f"{f == None} {g == None} {f.is_some()} {g.is_none()} {unset(f)} {unset(g)}")
    // A temporary is looked at and dropped.
    print(f"{make(1) == None}")
    print(f"{make(0) == None} {make(2).is_some()}")
    let kept = make(3)
    print(f"{kept != None} {kept.is_none()}")
    let s = Slot.Held(Opaque{ f: fn(x) => x * 2 })
    print(f"{s == Slot.Empty} {s != Slot.Taken} {Slot.Taken == Slot.Taken}")
    let r: Option[ref Noisy] = Some(ref Noisy{ name: "shared" })
    print(f"{r == None} {r.is_some()}")
    print("end")
}
