// maze: carve a maze, find the shortest way through it, draw both.
//
//   maze [W H [SEED]]   a W by H maze, 20 by 8 with seed 1 by default
//   maze selftest       two mazes, each solved two ways
//
// The maze is carved by a depth-first walk with an explicit stack, then
// a few walls are knocked out so there is more than one way through.
// A* over a heap finds the shortest path; a breadth-first search checks
// its length.
import "os"
import "strings"

// Rng is a 64-bit linear congruential generator, so a seed always
// gives the same maze.
struct Rng {
    state: u64
}

fn (r: inout Rng) below(n: size) -> size {
    // Overflow traps, so the product is taken wide and cut back.
    r.state = u64.truncate(u128(r.state) * 6364136223846793005 + 1442695040888963407)
    return size((r.state >> 33) % u64(n))
}

enum Dir {
    North
    East
    South
    West
}

fn (d: Dir) bit() -> u8 {
    return match d {
        North => 1
        East  => 2
        South => 4
        West  => 8
    }
}

fn (d: Dir) back() -> Dir {
    return match d {
        North => Dir.South
        East  => Dir.West
        South => Dir.North
        West  => Dir.East
    }
}

fn dirs() -> [4]Dir {
    return [Dir.North, Dir.East, Dir.South, Dir.West]
}

// A Maze holds, per cell, the directions that are open.
struct Maze {
    w: size
    h: size
    open: List[u8]
}

fn (m: Maze) step(cell: size, d: Dir) -> Option[size] {
    let x = cell % m.w
    let y = cell / m.w
    return match d {
        North => if y > 0 { Some(cell - m.w) } else { None }
        East  => if x + 1 < m.w { Some(cell + 1) } else { None }
        South => if y + 1 < m.h { Some(cell + m.w) } else { None }
        West  => if x > 0 { Some(cell - 1) } else { None }
    }
}

fn (m: Maze) is_open(cell: size, d: Dir) -> bool {
    return m.open[cell] & d.bit() != 0
}

fn (m: inout Maze) knock(cell: size, d: Dir) {
    let next = m.step(cell, d) or return
    m.open[cell] |= d.bit()
    m.open[next] |= d.back().bit()
}

fn carve(w: size, h: size, seed: u64, extra: size) -> Maze {
    var m = Maze{ w: w, h: h, open: List[u8]() }
    var seen = List[bool]()
    for _ in 0..w * h {
        m.open.push(0)
        seen.push(false)
    }
    var rng = Rng{ state: seed }
    var stack = List[size]()
    stack.push(0)
    seen[0] = true
    while let Some(cell) = stack.pop() {
        // The unvisited neighbours, one of them picked at random.
        var ways = List[Dir]()
        for d in dirs() {
            if let Some(next) = m.step(cell, d) {
                if !seen[next] { ways.push(d) }
            }
        }
        if ways.len() == 0 { continue }
        let d = ways.remove(rng.below(ways.len()))
        let next = m.step(cell, d) or continue
        m.knock(cell, d)
        seen[next] = true
        stack.push(cell)
        stack.push(next)
    }
    for _ in 0..extra {
        let cell = rng.below(w * h)
        let d = dirs()[rng.below(4)]
        m.knock(cell, d)
    }
    return m
}

struct Visit {
    cell: size
    cost: size  // steps from the start
    rank: size  // cost plus the distance still to go, at best
}

fn (m: Maze) ahead(cell: size, goal: size) -> size {
    let dx = if cell % m.w > goal % m.w { cell % m.w - goal % m.w } else { goal % m.w - cell % m.w }
    let dy = if cell / m.w > goal / m.w { cell / m.w - goal / m.w } else { goal / m.w - cell / m.w }
    return dx + dy
}

// trace walks the came-from links back from the goal.
fn trace(from: List[Option[size]], goal: size) -> List[size] {
    var path = List[size]()
    var at = goal
    loop {
        path.push(at)
        match from[at] {
            Some(prev) => { at = prev }
            None       => break
        }
    }
    var i: size = 0
    var j = path.len() - 1
    while i < j {
        path.swap(i, j)
        i += 1
        j -= 1
    }
    return path
}

// astar returns the cells of a shortest path and how many cells it
// took off the heap to find it.
fn astar(m: Maze, start: size, goal: size) -> Option[(List[size], size)] {
    let unreached = m.w * m.h + 1
    var best = List[size]()
    var from = List[Option[size]]()
    for _ in 0..m.w * m.h {
        best.push(unreached)
        from.push(None)
    }
    var queue = heap(fn(a: Visit, b: Visit) => a.rank < b.rank || (a.rank == b.rank && a.cost > b.cost))
    queue.push(Visit{ cell: start, cost: 0, rank: m.ahead(start, goal) })
    best[start] = 0
    var taken: size = 0
    while let Some(v) = queue.pop() {
        if v.cost > best[v.cell] {
            continue  // a stale entry: a shorter way was found since
        }
        taken += 1
        if v.cell == goal { return Some((trace(from, goal), taken)) }
        for d in dirs() {
            if !m.is_open(v.cell, d) { continue }
            let next = m.step(v.cell, d) or continue
            if v.cost + 1 < best[next] {
                best[next] = v.cost + 1
                from[next] = Some(v.cell)
                queue.push(Visit{ cell: next, cost: v.cost + 1, rank: v.cost + 1 + m.ahead(next, goal) })
            }
        }
    }
    return None
}

// bfs returns the number of steps on a shortest path.
fn bfs(m: Maze, start: size, goal: size) -> Option[size] {
    var dist = List[Option[size]]()
    for _ in 0..m.w * m.h { dist.push(None) }
    var queue = Deque[size]()
    queue.push_back(start)
    dist[start] = Some(0)
    while let Some(cell) = queue.pop_front() {
        let here = dist[cell] or continue
        if cell == goal { return Some(here) }
        for d in dirs() {
            if !m.is_open(cell, d) { continue }
            let next = m.step(cell, d) or continue
            if let Some(_) = dist[next] { continue }
            dist[next] = Some(here + 1)
            queue.push_back(next)
        }
    }
    return None
}

fn draw(m: Maze, path: List[size]) -> string {
    var on = List[bool]()
    for _ in 0..m.w * m.h { on.push(false) }
    for cell in path { on[cell] = true }
    var out = strbuf()
    out.push(strings.repeat("+--", m.w))
    out.push("+\n")
    for y in 0..m.h {
        var row = strbuf()
        var floor = strbuf()
        row.push("|")
        floor.push("+")
        for x in 0..m.w {
            let cell = y * m.w + x
            row.push(if on[cell] { "()" } else { "  " })
            row.push(if m.is_open(cell, Dir.East) { " " } else { "|" })
            floor.push(if m.is_open(cell, Dir.South) { "  +" } else { "--+" })
        }
        out.push(row.into_string())
        out.push("\n")
        out.push(floor.into_string())
        out.push("\n")
    }
    return out.into_string()
}

fn solve(w: size, h: size, seed: u64) {
    let m = carve(w, h, seed, w * h / 10)
    let goal = w * h - 1
    match astar(m, 0, goal) {
        Some((path, taken)) => {
            print(draw(m, path))
            let steps = bfs(m, 0, goal) or 0
            print(f"{w}x{h} seed {seed}: {path.len() - 1} steps, breadth-first says {steps}, A* took {taken} of {w * h} cells")
        }
        None                => print(f"{w}x{h} seed {seed}: no way through")
    }
}

fn number(args: List[string], i: size, default_: size) -> size {
    let text = args.get(i) or return default_
    let n = strings.parse_int(text) or 0
    if n < 1 || n > 200 {
        eprint(f"maze: {text} is not a size between 1 and 200")
        os.exit(2)
    }
    return size(n)
}

fn main() {
    let args = os.args()
    if args.len() == 2 && (args.get(1) or "") == "selftest" {
        solve(12, 5, 7)
        solve(30, 10, 2026)
        solve(1, 1, 1)
        return
    }
    let seed = strings.parse_int(args.get(3) or "1") or 1
    solve(number(args, 1, 20), number(args, 2, 8), u64(seed))
}
