// The value of a branch, a match arm or a block owns what it holds. A
// binding that owns a temporary's payload gives up one field through a
// struct pattern, which drops the others there, or through a copy, which
// leaves the binding whole; a variable that is the value of a branch is
// moved on that path.
struct Noisy {
    name: string
}

fn (n: own Noisy) drop() { print(f"drop {n.name}") }

struct Reply {
    status: int
    body: Noisy
    extra: Noisy
}

fn make(n: int) -> Result[Reply, string] {
    if n < 0 { return Err(f"negative {n}") }
    return Ok(Reply{ status: n, body: Noisy{ name: f"body-{n}" }, extra: Noisy{ name: f"extra-{n}" } })
}

struct Page {
    title: string
    text: string
}

fn page(n: int) -> Option[Page] {
    if n < 0 { return None }
    return Some(Page{ title: f"title-{n}", text: f"text-{n}" })
}

fn apart(n: int) -> Noisy {
    return match make(n) {
        Ok(Reply{ body, status: _, extra: _ }) => body
        Err(e) => Noisy{ name: e }
    }
}

fn copied(n: int) -> string {
    return match page(n) {
        Some(p) => p.text.copy()
        None    => "no page"
    }
}

fn title(n: int) -> string {
    return if let Some(Page{ title, text: _ }) = page(n) { title } else { f"untitled-{n}" }
}

fn whole(n: int) -> Reply {
    return match make(n) {
        Ok(r)  => r
        Err(e) => Reply{ status: -1, body: Noisy{ name: e }, extra: Noisy{ name: "none" } }
    }
}

fn longer(a: own string, b: own string) -> string {
    return if a.len() > b.len() { a } else { b }
}

fn shorter(a: string, b: string) -> size {
    let pick = if a.len() < b.len() { a } else { b }
    return pick.len()
}

fn main() {
    let a = apart(1)
    print(f"got {a.name}")
    let b = apart(-1)
    print(f"got {b.name}")
    print(copied(2))
    print(copied(-2))
    print(title(3))
    print(title(-3))
    let w = whole(4)
    print(f"whole {w.status} {w.body.name}")
    print(longer(f"one-{w.status}", f"three-{w.status}"))
    print(f"{shorter("ab", "abc")}")
    let made = {
        let n = Noisy{ name: f"block-{w.status}" }
        n
    }
    print(f"made {made.name}")
}
