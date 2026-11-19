struct Word {
    text: string
    n: int
}

fn first(xs: []string) -> borrow string {
    return xs[0]
}

fn longest(ws: []Word) -> borrow Word {
    var best: size = 0
    for i in 0..ws.len() {
        if ws[i].text.len() > ws[best].text.len() { best = i }
    }
    return ws[best]
}

fn tail(xs: []string) -> borrow []string {
    return xs[1..]
}

fn pick(a: []string, b: []string, i: size) -> borrow string from b {
    return b[i]
}

fn name_of(ws: []Word, i: size) -> borrow string {
    return ws[i].text
}

fn first_int(xs: []int) -> borrow int {
    return xs[0]
}

fn whole(xs: []string) -> borrow []string {
    return xs
}

fn middle(xs: []string) -> borrow []string {
    return tail(xs)[..1]
}

fn main() {
    let xs = ["a", "bb", "c"]
    let ws = [Word{ text: "one", n: 1 }, Word{ text: "three", n: 3 }]
    var list = List[string]()
    list.push("x")
    list.push("y")
    let f = first(xs)
    let l = longest(ws)
    let t = tail(xs[..])
    print(f"{f} {l.text} {l.n} {t.len()} {t[0]} {pick(xs, list, 1)} {name_of(ws, 0)} {first(list)}")
    print(f"{first(tail(xs))} {first_int([7, 8])} {whole(xs).len()} {middle(xs)[0]} {first(middle(list[..]))}")
    var grown = List[Word]()
    grown.push(Word{ text: "a", n: 1 })
    let n = name_of(grown, 0).len()
    grown.push(Word{ text: "bb", n: 2 })
    print(f"{n} {longest(grown).text}")
}
