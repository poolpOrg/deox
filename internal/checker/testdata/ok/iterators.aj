// The Iterator protocol and its adapters, the list additions, the heap,
// and for over a map and a set.
fn main() {
    let squares = collect(map(range(0, 5), fn(x) => x * x))
    print(f"{squares.len()} {squares.get(4) or -1}")
    let evens = collect(filter(range(0, 10), fn(x) => x % 2 == 0))
    print(f"{evens.len()} {evens.get(2) or -1}")
    let few = collect(take(range(0, 100), 3))
    print(f"{few.len()}")
    var total = 0
    for (i, x) in enumerate(range(10, 13)) { total += int(i) * x }
    print(f"{total}")
    var words = List[string]()
    words.push("a")
    words.push("b")
    for (n, w) in zip(range(1, 10), words.into_iter()) { print(f"{n}{w}") }
    print(f"{fold(range(1, 5), 0, fn(acc, x) => acc + x)} {count(range(0, 7))} {any(range(0, 3), fn(x) => x == 2)} {all(range(0, 3), fn(x) => x < 2)}")
    var xs = List[int]()
    for x in [5, 1, 4, 1, 3] { xs.push(x) }
    xs.sort(fn(a, b) => a < b)
    xs.dedup(fn(a, b) => a == b)
    xs.insert_sorted(2, fn(a, b) => a < b)
    xs.insert(0, 0)
    print(f"{xs.len()} {xs.binary_search(4, fn(a, b) => a < b) or 99} {xs.binary_search(9, fn(a, b) => a < b) or 99}")
    var h = heap(fn(a: int, b: int) => a < b)
    for x in [7, 3, 9, 1, 4] { h.push(x) }
    var order = List[int]()
    while let Some(x) = h.pop() { order.push(x) }
    print(f"{order.get(0) or -1} {order.get(4) or -1} {h.len()}")
    var m = Map[string, int]()
    m.insert("one", 1)
    m.insert("two", 2)
    m.insert("three", 3)
    var sum = 0
    var letters: size = 0
    for (k, v) in m { sum += v; letters += k.len() }
    var s = Set[int]()
    s.insert(10)
    s.insert(20)
    var ssum = 0
    for x in s { ssum += x }
    print(f"{sum} {letters} {ssum}")
}
