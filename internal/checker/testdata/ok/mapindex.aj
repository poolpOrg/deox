// A value stored in a map is changed where it is: m[k] names it, and
// update and upsert hand it to a closure. One lookup each.
struct Stats {
    served: int
    names: List[string]
}

// A value whose destructor is heard: replaced values go exactly once.
struct Loud {
    name: string
}

fn (l: own Loud) drop() {
    print(f"drop {l.name}")
}

struct Registry {
    by_id: Map[int, Stats]
}

fn (r: inout Registry) serve(id: int, who: string) {
    r.by_id[id].served += 1
    r.by_id[id].names.push(who.copy())
}

fn add_name(names: inout List[string], n: string) {
    names.push(n.copy())
}

fn next_id(n: inout int) -> int {
    n += 1
    return n
}

fn index_forms() {
    var m = Map[int, Stats]()
    m[1] = Stats{ served: 0, names: List[string]() }
    m[1].served += 1
    m[1].served += 1
    m[1].names.push("ann")
    add_name(&m[1].names, "bob")
    m[2] = Stats{ served: 7, names: List[string]() }
    print(f"{m[1].served} {m[1].names.len()} {m[2].served} {m.len()}")
    let s = m[1]
    print(f"{s.names[1]} {s.served}")

    // The key of a lookup is borrowed; the key of a store moves in.
    var counts = Map[string, int]()
    for w in ["a", "b", "a", "c", "a"] {
        if counts.contains(w) { counts[w] += 1 } else { counts[w.copy()] = 1 }
    }
    counts["a"] = counts["a"] * 10
    print(f"{counts["a"]} {counts["b"]} {counts["c"]} {counts[f"{"b"}"]} {counts.len()}")

    // An index is evaluated once.
    var n = 0
    var byn = Map[int, int]()
    byn[1] = 100
    byn[2] = 200
    byn[next_id(&n)] += 5
    byn[next_id(&n)] = 7
    print(f"{byn[1]} {byn[2]} {n}")

    // A map of maps, and a map in a struct behind inout.
    var grid = Map[int, Map[int, int]]()
    grid[3] = Map[int, int]()
    grid[3][4] = 1
    grid[3][4] += 41
    print(f"{grid[3][4]} {grid[3].len()}")
    var r = Registry{ by_id: Map[int, Stats]() }
    r.by_id[5] = Stats{ served: 0, names: List[string]() }
    r.serve(5, "zed")
    r.serve(5, "yan")
    print(f"{r.by_id[5].served} {r.by_id[5].names[1]}")

    // Through a counted handle: a number in place, the rest by method.
    let h = ref mut Registry{ by_id: Map[int, Stats]() }
    h.by_id.insert(1, Stats{ served: 1, names: List[string]() })
    h.by_id[1].served += 1
    discard h.by_id.update(1, fn(s) { s.names.push("via handle") })
    print(f"{h.by_id[1].served} {h.by_id[1].names[0]}")
}

fn drops() {
    var louds = Map[string, Loud]()
    louds["x"] = Loud{ name: "first" }
    louds["x"] = Loud{ name: "second" }
    louds["x"].name = "third"
    print("renamed")
    louds["x"] = Loud{ name: "fourth" }
    discard louds.update("x", fn(l) { l = Loud{ name: "fifth" } })
    louds.upsert("x", Loud{ name: "unused" }, fn(l) { l.name = f"{l.name}!" })
    louds.upsert("y", Loud{ name: "sixth" }, fn(l) { l.name = f"{l.name}?" })
    print(f"{louds["x"].name} {louds["y"].name} {louds.len()}")
    // One at a time: clear drops in the map's order, which is not fixed.
    discard louds.remove("y")
    louds.clear()
    print(f"cleared {louds.len()}")
    louds["z"] = Loud{ name: "last" }
    print("end of drops")
}

fn method_forms() {
    var m = Map[string, Stats]()
    print(f"{m.update("a", fn(s) { s.served += 1 })}")
    m.upsert("a", Stats{ served: 0, names: List[string]() }, fn(s) { s.served += 1 })
    m.upsert("a", Stats{ served: 50, names: List[string]() }, fn(s) { s.served += 1 })
    var seen = 0
    let ok = m.update("a", fn(s) {
        s.names.push("x")
        seen = s.served
    })
    print(f"{ok} {seen} {m["a"].names.len()} {m.len()}")

    // Growth while counting: every value survives the rehashes.
    var counts = Map[int, int]()
    for i in 0..3000 {
        counts.upsert(i % 1000, 0, fn(c) { c += 1 })
    }
    var total = 0
    for v in counts.values() { total += v }
    print(f"{counts.len()} {total} {counts[999]}")
    counts.clear()
    print(f"{counts.len()} {counts.contains(1)} {counts.values().len()}")
    counts[1] = 1
    print(f"{counts[1]}")

    var om = ordered_map[string, Stats]()
    print(f"{om.update("k", fn(s) { s.served += 1 })}")
    om.upsert("k", Stats{ served: 0, names: List[string]() }, fn(s) { s.served += 1 })
    om.upsert("j", Stats{ served: 10, names: List[string]() }, fn(s) { s.names.push("jay") })
    om.upsert("k", Stats{ served: 99, names: List[string]() }, fn(s) { s.served += 1 })
    for i in 0..200 { om.upsert(f"n{i}", Stats{ served: i, names: List[string]() }, fn(s) { s.served += 1 }) }
    print(f"{om.update("k", fn(s) { s.served *= 10 })} {(om.get("k") or panic("gone")).served}")
    let j = om.get("j") or panic("gone")
    let n150 = om.get("n150") or panic("gone")
    print(f"{j.served} {j.names.len()} {n150.served} {om.len()}")
}

fn list_forms() {
    var xs = List[string]()
    print(f"{xs.first() or "none"} {xs.last() or "none"}")
    for w in ["a", "b", "c", "d", "e"] { xs.push(w.copy()) }
    print(f"{xs.first() or "none"} {xs.last() or "none"} {xs.index_of("c") or 99} {xs.index_of("z") or 99}")
    xs.reverse()
    var more = List[string]()
    more.push("x")
    more.push("y")
    xs.extend(more)
    xs.extend(List[string]())
    var line = strbuf()
    for x in xs { line.push(x) }
    print(line.into_string())
    xs.truncate(3)
    xs.truncate(10)
    print(f"{xs.len()} {xs.last() or "none"}")
    xs.truncate(0)
    print(f"{xs.len()}")
}

fn main() {
    index_forms()
    drops()
    method_forms()
    list_forms()
}
