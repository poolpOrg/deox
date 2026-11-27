// `or continue` and `or break` in the iterable of a for loop leave the
// enclosing loop: the iterable is evaluated before the loop it feeds.

fn main() {
    mut rooms = Map[string, List[int]]()
    mut ab = List[int]()
    ab.push(1)
    ab.push(2)
    rooms.insert("a", ab)
    mut c = List[int]()
    c.push(3)
    rooms.insert("c", c)
    mut seen = List[int]()
    for room in ["a", "b", "c"] {
        for other in (rooms.get(room) or continue).copy() {
            seen.push(other)
        }
        seen.push(0)
    }
    print(f"{seen.len()} {seen[0]} {seen[1]} {seen[2]} {seen[3]} {seen[4]}")
    mut n = 0
    for room in ["a", "b", "c"] {
        for other in (rooms.get(room) or break).copy() {
            n += other
        }
    }
    print(f"{n}")
    mut keys: size = 0
    for room in ["a", "zz", "c"] {
        for (k, _) in (if room.len() == 1 { rooms.copy() } else { continue }) {
            keys += k.len()
        }
    }
    print(f"{keys}")
}
