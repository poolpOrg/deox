struct Entry {
    link: string
    default: int
    borrow: bool
}

fn link(from: string, where: string) -> string {
    return f"{from} -> {where}"
}

// A subtraction with a carry, the word a keyword used to take.
fn sub(a: u8, b: u8, borrow: bool) -> (u8, bool) {
    var d = u8.wrapping_sub(a, b)
    if borrow { d = u8.wrapping_sub(d, 1) }
    return (d, a < b || (borrow && a == b))
}

fn pick(xs: List[int], default: int) -> int {
    return xs.get(0) or default
}

fn first(e: Entry) -> borrow string {
    return e.link
}

fn larger[T](a: T, b: T) -> T where T: ordered + copyable {
    if a < b { return b.copy() }
    return a.copy()
}

fn main() {
    let e = Entry{ link: "a", default: 7, borrow: true }
    let default = pick(List[int](), e.default)
    let (d, borrow) = sub(1, 2, e.borrow)
    let where = link(first(e), "b")
    let ch = chan int(1)
    ch <- larger(3, 4)
    select {
        case v := <-ch: print(f"{where} {default} {d} {borrow} {v or 0}")
        default:        print("none")
    }
    select {
        case v := <-ch:
            print(f"{v or 0}")
        default:
            print("empty")
    }
}
