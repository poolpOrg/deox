// Matching through a handle: the patterns apply to the enum behind a
// ref or ref mut, and the bindings borrow through it.
enum Tree {
    Leaf(int)
    Node(l: ref Tree, r: ref Tree)
}

fn sum(t: ref Tree) -> int {
    return match t {
        Leaf(v)    => v
        Node(l, r) => sum(l) + sum(r)
    }
}

fn make() -> ref Tree {
    return ref Tree.Node(l: ref Tree.Leaf(1), r: ref Tree.Node(l: ref Tree.Leaf(2), r: ref Tree.Leaf(3)))
}

enum Slot {
    Empty
    Full(name: string)
}

fn main() {
    let t = make()
    print(f"{sum(t)}")
    // A temporary handle as the subject lives for the match.
    let n = match make() {
        Node(l, _) => sum(l)
        Leaf(v)    => v
    }
    print(f"{n}")
    let s = ref mut Slot.Full(name: "pear")
    if let Full(name) = s { print(f"full of {name}") }
    let label = match s {
        Empty      => "empty"
        Full(name) => f"holding {name}"
    }
    print(label)
    // Walking down the left spine through handles: the next handle is
    // copied out before the current one is replaced.
    mut cur = make()
    mut depth = 0
    loop {
        let next = match cur {
            Node(l, _) => Some(l.copy())
            Leaf(_)    => None
        }
        match next {
            Some(n) => { cur = n.copy(); depth += 1 }
            None    => break
        }
    }
    if let Leaf(v) = cur { print(f"leaf {v} at depth {depth}") }
}
