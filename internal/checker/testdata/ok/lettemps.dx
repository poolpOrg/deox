// The temporaries made for the subject of an if let, a while let or a
// match live as long as the bindings may borrow from them, and are
// dropped once: when the statement ends, each round of a loop, and on
// a return, a break or a continue out of the body. A variable that is
// discarded is read and kept.
struct Noisy {
    name: string
}

fn (n: own Noisy) drop() { print(f"drop {n.name}") }

fn noisy(n: int) -> Noisy { return Noisy{ name: f"fresh-noisy-value-{n}" } }

fn mklist(k: int) -> List[Noisy] {
    mut list = List[Noisy]()
    list.push(noisy(k + 1))
    list.push(noisy(k + 2))
    return list
}

fn t1() {
    if let Some(x) = mklist(10).get(0) {
        print(x.name)
    }
    print("after if")
}

fn t2() {
    match mklist(20).get(0) {
        Some(x) => print(x.name)
        None    => { }
    }
    print("after match")
}

fn t3() {
    mut n = 0
    while let Some(x) = mklist(30).get(0) {
        print(x.name)
        n += 1
        if n > 0 { break }
    }
    print("after while")
}

fn t4() -> int {
    if let Some(x) = mklist(40).get(0) {
        print(x.name)
        return 1
    }
    return 0
}

fn t5() -> int {
    for i in 0..2 {
        if let Some(x) = mklist(50).get(0) {
            print(x.name)
            if i == 0 { continue }
            break
        }
    }
    return 0
}

fn t6() {
    let p = noisy(60)
    discard p
    print(p.name)
}

fn main() {
    t1()
    t2()
    t3()
    discard t4()
    discard t5()
    t6()
}
