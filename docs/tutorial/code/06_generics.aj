interface Scored {
    fn score() -> int
    fn name() -> string
}

struct Player : Scored {
    nick: string
    points: int
}

fn (p: Player) score() -> int { return p.points }
fn (p: Player) name() -> string { return p.nick.copy() }

struct Team {
    members: List[Player]
}

// Team never claims Scored. It has the methods, so it satisfies it.
fn (t: Team) score() -> int {
    var total = 0
    for m in t.members { total += m.points }
    return total
}

fn (t: Team) name() -> string { return f"team of {t.members.len()}" }

// Generic over any Scored type; compiled once per type it is used with.
// Keeping one of the elements copies it, so the bound says copyable.
fn best[T: Scored + copyable](xs: []T) -> Option[T] {
    var top: Option[T] = None
    for x in xs {
        let better = match top {
            Some(t) => x.score() > t.score()
            None    => true
        }
        if better { top = Some(x.copy()) }
    }
    return top
}

// A generic type: a stack of anything.
struct Stack[T] {
    items: List[T]
}

fn (s: inout Stack[T]) push(x: own T) { s.items.push(x) }
fn (s: inout Stack[T]) pop() -> Option[T] { return s.items.pop() }

// Comparing a T needs the bound that says it can be compared.
fn largest[T: ordered + copyable](xs: []T) -> Option[T] {
    if xs.len() == 0 { return None }
    var m = xs[0].copy()
    for x in xs {
        if x > m { m = x.copy() }
    }
    return Some(m)
}

fn main() {
    let players = [Player{ nick: "ada", points: 31 }, Player{ nick: "grace", points: 47 }]
    if let Some(p) = best(players) { print(f"best player: {p.name()}") }

    print(f"{largest([3, 9, 4]) or 0} {largest(["pear", "apple"]) or ""}")

    var s = Stack[string]{ items: List() }
    s.push("first")
    s.push("second")
    print(s.pop() or "empty")

    // An interface is also a type: different types behind it, dispatch at run time.
    var all = List[Scored]()
    all.push(Player{ nick: "edsger", points: 12 })
    all.push(Team{ members: List() })
    for x in all { print(f"{x.name()}: {x.score()}") }
}
