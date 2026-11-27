// match inout: the bindings are the payloads of the subject, changed
// in place; if let and while let take inout the same way.
struct Buf { items: List[int], name: string }

fn (b: inout Buf) grow(n: int) -> size {
    b.items.push(n)
    return b.items.len()
}

fn (b: own Buf) drop() { print(f"drop {b.name} with {b.items.len()}") }

enum Slot {
    Empty
    One(b: Buf)
    Pair(a: Buf, count: int)
    Text(s: string)
}

struct Machine {
    slot: Slot
    ticks: int
    regs: (int, string)
}

fn buf(name: string) -> Buf { return Buf{ items: List(), name: name.copy() } }

fn bump(n: inout int) { n += 100 }

fn fill(s: inout Slot, n: int) -> size {
    return match inout s {
        One(b)         => b.grow(n)
        Pair(a, count) => {
            count += 1
            bump(&count)
            a.grow(n) + size(count)
        }
        Text(s)        => {
            s = s + "!"
            s.len()
        }
        Empty          => 0
    }
}

fn show(s: Slot) -> string {
    return match s {
        Empty          => "empty"
        One(b)         => f"one {b.name}:{b.items.len()}"
        Pair(a, count) => f"pair {a.name}:{a.items.len()} x{count}"
        Text(s)        => f"text {s}"
    }
}

fn (m: inout Machine) step() {
    match inout m.slot {
        One(b) if b.items.len() < 2 => {
            m.ticks += 1
            discard b.grow(m.ticks)
        }
        One(b)     => b.name = b.name + "+"
        Pair(a, n) => {
            n *= 2
            m.ticks += n
            discard a.grow(n)
        }
        _          => m.ticks -= 1
    }
    match inout m.regs {
        (n, label) => {
            n += 1
            label = f"{label}{n}"
        }
    }
}

fn main() {
    mut s = Slot.One(buf("first"))
    print(f"{fill(&s, 1)} {fill(&s, 2)} {show(s)}")
    s = Slot.Pair(buf("second"), 5)
    print(f"{fill(&s, 3)} {show(s)}")
    s = Slot.Text("hey")
    print(f"{fill(&s, 0)} {fill(&s, 0)} {show(s)}")
    s = Slot.Empty
    print(f"{fill(&s, 0)} {show(s)}")

    mut m = Machine{ slot: Slot.One(buf("m")), ticks: 0, regs: (0, "r") }
    for _ in 0..4 { m.step() }
    print(f"{show(m.slot)} {m.ticks} {m.regs.0} {m.regs.1}")
    m.slot = Slot.Pair(buf("p"), 1)
    m.step()
    m.step()
    print(f"{show(m.slot)} {m.ticks}")

    mut opt = Some(buf("opt"))
    if let Some(b) = inout opt {
        discard b.grow(7)
        discard b.grow(8)
    }
    if let Some(b) = opt { print(f"{b.name} has {b.items.len()}") }

    mut count = Some(3)
    mut rounds = 0
    while let Some(n) = inout count {
        n -= 1
        rounds += 1
        if n == 0 { break }
    }
    print(f"{count or 9} after {rounds}")

    mut slots = List[Slot]()
    slots.push(Slot.Text("a"))
    slots.push(Slot.One(buf("in-list")))
    for i in 0..slots.len() {
        match inout slots[i] {
            Text(t) => t = t + t
            One(b)  => { discard b.grow(1) }
            _       => { }
        }
    }
    print(f"{show(slots[0])} {show(slots[1])}")

    mut whole = Slot.Text("w")
    match inout whole {
        all @ Text(_) => all = Slot.One(buf("replaced"))
        _             => { }
    }
    print(show(whole))
    mut state = Slot.Empty
    for _ in 0..3 {
        match inout state {
            Empty   => state = Slot.Text("s")
            Text(t) => t = t + "t"
            _       => { }
        }
    }
    print(show(state))
}
