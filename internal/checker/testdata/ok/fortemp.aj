// A for loop over a temporary list drops it however the loop is left:
// by its end, a return, a break or a jump to an outer loop. The
// elements are counted handles, so a list that is not dropped shows in
// the count of live boxes. And a list of an interface type takes any
// value that satisfies it.
import "runtime"

struct Cell {
    v: int
}

fn cells(n: int) -> List[ref mut Cell] {
    var out = List[ref mut Cell]()
    for i in 0..n { out.push(ref mut Cell{ v: i }) }
    return out
}

fn find(n: int, want: int) -> bool {
    for c in cells(n) {
        if c.v == want { return true }
    }
    return false
}

fn first_over(n: int, limit: int) -> Result[int, string] {
    for c in cells(n) {
        if c.v > limit { return Err(f"{c.v} is over {limit}") }
    }
    return Ok(n)
}

fn jumps() -> int {
    var seen = 0

    outer:
    for a in cells(4) {
        for b in cells(4) {
            if b.v > a.v { continue outer }
            if a.v == 3 { break outer }
            seen += 1
        }
    }
    for c in cells(5) {
        if c.v == 2 { break }
        seen += 10
    }
    return seen
}

interface Named {
    fn name() -> string
}

struct Dog { }

struct Cat {
    lives: int
}

fn (d: Dog) name() -> string { return "dog" }
fn (c: Cat) name() -> string { return f"cat with {c.lives} lives" }

fn main() {
    print(f"{find(5, 3)} {find(5, 9)} {runtime.live_boxes()}")
    match first_over(6, 2) {
        Ok(n)  => print(f"ok {n}")
        Err(e) => print(e)
    }
    print(f"{first_over(3, 5) or -1} {runtime.live_boxes()}")
    print(f"{jumps()} {runtime.live_boxes()}")

    var pets = List[Named]()
    pets.push(Dog{})
    pets.push(Cat{ lives: 9 })
    let rex: Named = Dog{}
    pets.push(rex)
    for p in pets { print(p.name()) }
}
