// A slice kept in a variable borrows what it views until the variable's
// scope ends. These are the uses that stay legal: the view ends before
// its source changes, a view is narrowed or pointed elsewhere, it is
// returned as a borrow of the parameter it came from, and a sibling
// place is free.
struct Box {
    items: List[int]
    names: List[string]
    n: int
}

fn ints(n: int) -> List[int] {
    mut xs = List[int]()
    for i in 0..n { xs.push(i * 7) }
    return xs
}

fn sum(xs: []int) -> int {
    mut t = 0
    for x in xs { t += x }
    return t
}

// A borrowed result may derive from a slice parameter.
fn tail(xs: []int) -> borrow []int { return xs[1..] }

fn shorter(a: []int, b: []int) -> borrow []int from a {
    if a.len() < b.len() { return a }
    return a[..b.len()]
}

// A slice variable may be narrowed, in a loop too: it views nothing new.
fn trim(a: []int) -> borrow []int {
    mut s = a
    while s.len() > 0 && s[0] == 0 { s = s[1..] }
    return s
}

// An inout slice may be narrowed by the callee.
fn skip(s: inout []int, n: size) {
    mut k = n
    while k > 0 && s.len() > 0 {
        s = s[1..]
        k -= 1
    }
}

fn first_word(text: string) -> string {
    mut end = size(0)
    while end < text.len() && text[end] != ' ' { end += 1 }
    return text[..end].copy()
}

fn main() {
    mut xs = ints(6)
    {
        let s = xs[1..4]
        let t = tail(s)
        print(f"{sum(s)} {sum(t)} {shorter(s, t).len()} {trim(xs).len()}")
    }
    xs.push(100)  // the views are gone
    let n = xs[2..5].len()
    xs.push(200)
    print(f"{n} {sum(xs)}")

    mut ys = ints(4)
    mut v = xs[..]
    v = ys[1..]  // v now borrows xs and ys, to the end of main
    skip(&v, 1)
    v[0] = 99  // written through: nothing else borrows ys
    print(f"{v.len()} {v[0]} {ys[2]}")

    mut b = Box{ items: ints(3), names: List[string](), n: 0 }
    let view = b.items[..]
    b.n = sum(view)  // a sibling of b.items
    b.names.push(f"n{b.n}")
    print(f"{b.n} {b.names[0]} {view.len()}")

    mut total = 0
    for k in 0..3 {
        mut w = xs[..2]
        if k == 1 { w = ys[..3] }  // declared in the loop: a fresh variable each round
        total += sum(w)
    }
    print(f"{total}")

    match (xs[..2], ys.len()) {
        (head, count) => print(f"{head.len()} {count}")
    }
    mut text = f"hello world {total}"
    let word = first_word(text)
    text = "replaced"
    print(f"{word} {text}")
}
