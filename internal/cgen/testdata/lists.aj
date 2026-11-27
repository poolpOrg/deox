// lists: the two ways to make a List at its size, List.with_capacity
// and List.filled, and a Map, whose hash is keyed when the program
// starts.
fn main() {
    mut xs = List[int].with_capacity(4)
    for i in 0..10 { xs.push(i * i) }
    mut zeros = List.filled(100000, u64(0))
    zeros[99999] = 3
    mut names = List.filled(3, "n" + f"{xs.len()}")
    names[2] = "last"
    mut grid = List.filled(2, List.filled(2, 0.25))
    grid[1][0] = 4.0
    mut ages = Map[string, int]()
    ages.insert("ada", 36)
    print(f"{xs.len()} {xs[9]} {zeros.len()} {zeros[0]} {zeros[99999]} {names[0]} {names[2]} {grid[0][0]} {grid[1][0]} {ages.get("ada") or 0}")
}
