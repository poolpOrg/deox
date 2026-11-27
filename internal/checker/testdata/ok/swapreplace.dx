// swap and replace move values between places that cannot be moved out
// of: a field, an element, the object behind a ref mut handle. An
// Option's take() and replace() do the same for its payload.
struct Noisy {
    name: string
}

fn (n: own Noisy) drop() { print(f"drop {n.name}") }

fn noisy(n: int) -> Noisy { return Noisy{ name: f"noisy-{n}" } }

struct Conn {
    buf: strbuf
    current: Option[Noisy]
    next: Option[ref mut Conn]
    left: Noisy
    right: Noisy
    hits: int
}

fn conn(k: int) -> Conn {
    mut buf = strbuf()
    buf.push(f"buffer-{k}")
    return Conn{ buf: buf, current: Some(noisy(k)), next: None, left: noisy(k + 1), right: noisy(k + 2), hits: k }
}

fn (c: inout Conn) flush() -> string {
    return replace(&c.buf, strbuf()).into_string()
}

fn main() {
    mut a = 1
    mut b = 2
    swap(&a, &b)
    mut s = "left".copy()
    mut t = "right".copy()
    swap(&s, &t)
    print(f"{a} {b} {s} {t}")
    let old = replace(&s, "new".copy())
    print(f"{old} {s} {replace(&a, 9)} {a}")

    mut c = conn(10)
    swap(&c.left, &c.right)
    print(f"{c.left.name} {c.right.name} {c.flush()} {c.buf.len()}")
    // The payload moves out of the field and None stays behind.
    if let Some(job) = own c.current.take() {
        print(f"took {job.name}")
    }
    print(f"{c.current == None}")
    let was = c.current.replace(noisy(20))
    print(f"{was == None}")
    let prev = c.current.replace(noisy(21)) or noisy(0)
    print(f"replaced {prev.name}")

    // Through a ref mut handle, and a handle moved out of an object.
    let h = ref mut conn(30)
    h.next = Some(ref mut conn(40))
    swap(&h.left, &h.right)
    let taken = h.current.take() or noisy(0)
    let rest = h.next.take()
    let gone = match h.next { Some(_) => "still there", None => "gone" }
    print(f"{h.left.name} {taken.name} {gone} {replace(&h.hits, 0)} {h.hits}")
    match rest {
        Some(n) => print(f"next was {n.hits}")
        None    => print("no next")
    }
    mut xs = List[Noisy]()
    xs.push(noisy(50))
    xs.push(noisy(51))
    let first = replace(&xs[0], noisy(52))
    swap(&xs[0], &c.left)
    print(f"{first.name} {xs[0].name} {c.left.name}")
    mut o: Option[string] = None
    print(f"{o.take() == None} {o.replace("x".copy()) == None} {o.take() or "?"} {o == None}")
    print("end")
}
