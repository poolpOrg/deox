// Match guards and `name @ pattern`: an arm with a guard is taken only
// when the pattern matches and the guard holds; until then its bindings
// borrow, and an owning match hands them over once the guard has held.
struct Noisy {
    name: string
}

fn (n: own Noisy) drop() {
    print(f"drop {n.name}")
}

enum Msg {
    Text(body: string)
    Pair(a: Noisy, b: Noisy)
    Num(n: int)
    Stop
}

fn classify(n: int) -> string {
    return match n {
        0                => "zero"
        x if x < 0       => "negative"
        d @ 1..=9        => f"digit {d}"
        t @ 10 | 20 | 30 => f"round {t}"
        x if x % 2 == 0  => "even"
        _                => "odd"
    }
}

fn keep(n: own Noisy) -> string {
    return n.name.copy()
}

fn route(m: own Msg) -> string {
    return match own m {
        Text(s) if s.len() == 0 => "empty"
        Text(s) if s[0] == '!'  => s
        Text(s)                 => f"text {s}"
        Pair(a, _) if a.name == "first" => keep(a)
        Pair(_, b) if b.name.len() > 6  => f"long {keep(b)}"
        Pair(a, b)              => f"{a.name}+{b.name}"
        Num(n) if n > 100       => "big"
        Num(n)                  => f"num {n}"
        Stop                    => "stop"
    }
}

fn borrowed(m: Msg, limit: int) -> int {
    match m {
        Num(n) if n > limit => return n
        Num(_)              => return limit
        whole @ Text(_)     => {
            if let Text(s) = whole {
                return int(s.len())
            }
            return -1
        }
        _                   => return 0
    }
}

fn make(n: int) -> Option[Noisy] {
    if n == 0 {
        return None
    }
    return Some(Noisy{ name: f"made-{n}" })
}

fn tick(n: inout int, x: int) -> bool {
    n += 1
    return x > 2
}

// A guard runs once for each arm it is tried in, in order, and not at
// all once an arm above it was taken.
fn calls() -> int {
    var n = 0
    for i in 0..5 {
        match i {
            0                => { }
            x if tick(&n, x) => { }
            x if tick(&n, x) => { }
            _                => { }
        }
    }
    return n
}

fn main() {
    for n in [0, -4, 7, 20, 44, 45] {
        print(classify(n))
    }
    print(route(Msg.Text("")))
    print(route(Msg.Text("!bang-with-a-long-tail")))
    print(route(Msg.Text("plain")))
    print(route(Msg.Pair(Noisy{ name: "first" }, Noisy{ name: "second" })))
    print(route(Msg.Pair(Noisy{ name: "one" }, Noisy{ name: "a-long-name" })))
    print(route(Msg.Pair(Noisy{ name: "x" }, Noisy{ name: "y" })))
    print(route(Msg.Num(500)))
    print(route(Msg.Num(5)))
    print(route(Msg.Stop))
    let m = Msg.Num(42)
    print(f"{borrowed(m, 10)} {borrowed(m, 99)} {borrowed(Msg.Text("four"), 0)} {borrowed(Msg.Stop, 1)}")
    // A temporary subject: the binding owns the payload once the guard
    // has held, and the value is dropped where no arm takes it.
    for i in 0..3 {
        match make(i) {
            Some(n) if n.name == "made-1" => print(f"got {keep(n)}")
            Some(_) => print("another")
            None    => print("none")
        }
    }
    let got = match make(7) {
        whole @ Some(_) if true => whole
        other                   => other
    }
    if let Some(n) = got {
        print(n.name)
    }
    print(f"{calls()}")
    print("end")
}
