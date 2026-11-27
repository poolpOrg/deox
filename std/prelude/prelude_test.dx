@test fn list_operations() {
    mut xs = List[int]()
    xs.push(3)
    xs.push(1)
    xs.push(2)
    xs.sort(fn(a, b) => a < b)
    assert((xs.get(0) or 0) == 1 && (xs.get(2) or 0) == 3, "sorted")
    assert(xs.contains(2) && !xs.contains(9), "contains")
    assert((xs.pop() or 0) == 3, "pop returns the last")
    assert(xs.remove(0) == 1, "remove shifts")
    assert(xs.len() == 1, "one left")
    xs.clear()
    assert(xs.len() == 0, "cleared")
    let doubled = xs.map(fn(x) => x * 2)
    assert(doubled.len() == 0, "map of empty")
}

@test fn map_operations() {
    mut m = Map[string, int]()
    m.insert("a", 1)
    m.insert("b", 2)
    m.insert("a", 3)
    assert((m.get("a") or 0) == 3, "insert replaces")
    assert(m.len() == 2, "two keys")
    assert(m.contains("b") && !m.contains("z"), "contains")
    assert((m.remove("a") or 0) == 3, "remove returns the value")
    assert(!m.contains("a") && m.len() == 1, "removed")
    for i in 0..200 { m.insert(f"k{i}", i) }
    assert(m.keys().len() == 201, "keys after growth")
    for i in 0..200 { assert((m.get(f"k{i}") or -1) == i, "lookup after growth") }
}

@test fn option_and_result() {
    let some = Some(5)
    let none: Option[int] = None
    assert((some or 0) == 5 && (none or 7) == 7, "or on Option")
    let ok: Result[int, string] = Ok(1)
    assert((ok or 0) == 1, "or on Result")
}

struct Keyed {
    k: int
    i: int
}

@test fn sort_large_and_stable() {
    // A hundred thousand pseudo-random values through the run-based
    // merge, then records sorted by key alone must keep their order.
    mut xs = List[int]()
    mut seed = 7
    for _ in 0..100000 {
        seed = (seed * 1103515245 + 12345) % 2147483648
        xs.push(seed % 1000)
    }
    xs.sort(fn(a, b) => a < b)
    mut prev = -1
    mut ok = true
    for x in xs { if x < prev { ok = false }; prev = x }
    assert(ok && xs.len() == 100000, "sorted")
    mut ps = List[Keyed]()
    for i in 0..5000 { ps.push(Keyed{ k: i % 7, i: i }) }
    ps.sort(fn(a, b) => a.k < b.k)
    mut stable = true
    mut last_key = -1
    mut last_pos = -1
    for p in ps {
        if p.k == last_key && p.i < last_pos { stable = false }
        if p.k < last_key { stable = false }
        last_key = p.k
        last_pos = p.i
    }
    assert(stable, "stable")
}

@test fn sets() {
    mut s = Set[string]()
    assert(s.insert("a") && s.insert("b") && !s.insert("a"), "insert reports novelty")
    assert(s.len() == 2 && s.contains("a") && !s.contains("c"), "membership")
    assert(s.remove("a") && !s.remove("a") && s.len() == 1, "remove reports presence")
    mut items = s.items()
    assert(items.len() == 1 && (items.get(0) or "") == "b", "items")
}

@test fn deques() {
    mut d = Deque[int]()
    d.push_back(2)
    d.push_back(3)
    d.push_front(1)
    assert(d.len() == 3 && (d.front() or 0) == 1 && (d.back() or 0) == 3, "ends")
    assert((d.get(1) or 0) == 2, "indexing")
    assert((d.pop_front() or 0) == 1 && (d.pop_back() or 0) == 3 && (d.pop_front() or 0) == 2, "pops")
    assert(d.len() == 0 && (d.pop_front() or -1) == -1 && (d.back() or -1) == -1, "empty")
    for i in 0..1000 { d.push_back(i) }
    mut sum = 0
    while let Some(x) = d.pop_front() { sum += x }
    assert(sum == 499500, "drained in order")
}

@test fn iterator_adapters() {
    let squares = collect(map(range(0, 4), fn(x) => x * x))
    assert(squares.len() == 4 && (squares.get(3) or 0) == 9, "map and collect")
    assert(count(filter(range(0, 10), fn(x) => x % 3 == 0)) == 4, "filter and count")
    assert(fold(take(range(1, 100), 3), 0, fn(acc, x) => acc + x) == 6, "take and fold")
    mut pairs = 0
    for (i, x) in enumerate(range(5, 8)) { pairs += int(i) + x }
    assert(pairs == 21, "enumerate")
    mut xs = List[string]()
    xs.push("a")
    xs.push("b")
    mut joined = ""
    for (n, s) in zip(range(1, 3), xs.into_iter()) { joined = joined + f"{n}{s}" }
    assert(joined == "1a2b", "zip over into_iter")
    assert(any(range(0, 5), fn(x) => x == 4) && !all(range(0, 5), fn(x) => x < 4), "any and all")
}

@test fn sorted_list_operations() {
    mut xs = List[int]()
    for x in [3, 1, 3, 2, 1] { xs.push(x) }
    xs.sort(fn(a, b) => a < b)
    xs.dedup(fn(a, b) => a == b)
    assert(xs.len() == 3, "dedup")
    xs.insert_sorted(0, fn(a, b) => a < b)
    xs.insert(4, 9)
    assert((xs.get(0) or -1) == 0 && (xs.get(4) or -1) == 9, "insert")
    assert((xs.binary_search(3, fn(a, b) => a < b) or 99) == 3, "found")
    assert((xs.binary_search(7, fn(a, b) => a < b) or 99) == 99, "absent")
}

@test fn heaps() {
    mut h = heap(fn(a: string, b: string) => a < b)
    for w in ["pear", "apple", "fig"] { h.push(w.copy()) }
    assert((h.peek() or "") == "apple" && h.len() == 3, "peek")
    assert((h.pop() or "") == "apple" && (h.pop() or "") == "fig" && (h.pop() or "") == "pear", "pop in order")
    assert(h.len() == 0, "empty")
}

@test fn map_and_set_loops() {
    mut m = Map[int, int]()
    for i in 0..5 { m.insert(i, i * i) }
    mut keys = 0
    mut vals = 0
    for (k, v) in m { keys += k; vals += v }
    assert(keys == 10 && vals == 30, "map pairs")
    mut s = Set[string]()
    s.insert("x")
    s.insert("y")
    mut n: size = 0
    for w in s { n += w.len() }
    assert(n == 2, "set members")
}

@test fn ordered_maps() {
    mut m = ordered_map[string, int]()
    for w in ["pear", "apple", "fig", "kiwi"] { m.insert(w.copy(), int(w.len())) }
    m.insert("fig", 30)
    assert(m.len() == 4 && (m.get("fig") or 0) == 30 && !m.contains("plum"), "insert and get")
    mut order = ""
    m.each(fn(k, v) { order = order + k + " " })
    assert(order == "apple fig kiwi pear ", "in key order")
    mut mid = ""
    m.each_range("b", "l", fn(k, v) { mid = mid + k + " " })
    assert(mid == "fig kiwi ", "range")
    assert((m.remove("apple") or 0) == 5 && m.len() == 3, "remove")
    assert((m.first() or 0) == 30 && (m.last() or 0) == 4, "first and last")
    mut big = ordered_map[int, int]()
    for i in 0..500 { big.insert((i * 7919) % 1000, i) }
    for i in 0..250 { discard big.remove(i * 2) }
    mut prev = -1
    mut sorted = true
    big.each(fn(k, v) { if k <= prev { sorted = false }; prev = k })
    assert(sorted, "still sorted after removals")
}

@test fn closures_write_their_captures() {
    mut n = 0
    let bump = fn(k: int) { n += k }
    bump(2)
    assert(n == 0, "a stored closure captured its own copy")
    mut m = 0
    fold(range(0, 4), 0, fn(acc, x) => { m += x; acc })
    assert(m == 6, "a passed closure writes the variable")
}

struct Tally {
    hits: int
    who: List[string]
}

@test fn map_values_in_place() {
    mut m = Map[string, Tally]()
    m["a"] = Tally{ hits: 0, who: List[string]() }
    m["a"].hits += 2
    m["a"].who.push("x")
    m["a"].who.push("y")
    assert(m["a"].hits == 2 && m["a"].who.len() == 2, "a field and a list changed where they are")
    m["a"] = Tally{ hits: 9, who: List[string]() }
    assert(m["a"].hits == 9 && m["a"].who.len() == 0 && m.len() == 1, "a store replaces")
    mut counts = Map[int, int]()
    for i in 0..5000 {
        let k = i % 700
        if counts.contains(k) { counts[k] += 1 } else { counts[k] = 1 }
    }
    assert(counts.len() == 700 && counts[0] == 8 && counts[699] == 7, "counters across growth")
    mut words = Map[string, size]()
    for w in ["to", "be", "or", "not", "to", "be"] {
        if !words.update(w, fn(n) { n += 1 }) { words[w.copy()] = 1 }
    }
    assert(words["to"] == 2 && words["or"] == 1 && words.len() == 4, "update, then insert when absent")
}

@test fn map_update_and_upsert() {
    mut m = Map[int, Tally]()
    assert(!m.update(1, fn(t) { t.hits += 1 }) && m.len() == 0, "update of an absent key does nothing")
    m.upsert(1, Tally{ hits: 10, who: List[string]() }, fn(t) { t.hits += 1 })
    m.upsert(1, Tally{ hits: 50, who: List[string]() }, fn(t) { t.who.push("again") })
    assert(m[1].hits == 11 && m[1].who.len() == 1 && m.len() == 1, "upsert keeps the value that is there")
    assert(m.update(1, fn(t) { t = Tally{ hits: 0, who: List[string]() } }) && m[1].hits == 0, "update may replace")
    for i in 0..2000 { m.upsert(i % 300, Tally{ hits: 0, who: List[string]() }, fn(t) { t.hits += 1 }) }
    mut total = 0
    for t in m.values() { total += t.hits }
    assert(m.len() == 300 && total == 2000, "upsert across growth")
}

@test fn map_values_and_clear() {
    mut m = Map[string, string]()
    for i in 0..50 { m[f"k{i}"] = f"v{i}" }
    mut vs = m.values()
    vs.sort(fn(a, b) => a < b)
    assert(vs.len() == 50 && (vs.first() or "") == "v0" && (vs.last() or "") == "v9", "values are copies of all of them")
    m.clear()
    assert(m.len() == 0 && !m.contains("k1") && m.values().len() == 0 && m.keys().len() == 0, "clear")
    m["again"] = "yes"
    assert(m["again"] == "yes" && m.len() == 1, "usable after clear")
}

@test fn ordered_map_update_and_upsert() {
    mut m = ordered_map[string, Tally]()
    assert(!m.update("a", fn(t) { t.hits += 1 }), "update of an absent key")
    for w in ["pear", "apple", "fig", "apple", "kiwi", "apple"] {
        m.upsert(w.copy(), Tally{ hits: 0, who: List[string]() }, fn(t) {
            t.hits += 1
            t.who.push("seen")
        })
    }
    for i in 0..300 { m.upsert(f"n{i}", Tally{ hits: i, who: List[string]() }, fn(t) { t.hits += 1 }) }
    {
        let apple = m.get("apple") or panic("apple is gone")
        assert(apple.hits == 3 && apple.who.len() == 3 && m.len() == 304, "upsert in place, rotations or not")
    }
    assert(m.update("fig", fn(t) { t.hits = 40 }) && (m.get("fig") or panic("fig")).hits == 40, "update")
    assert((m.get("n299") or panic("n299")).hits == 300, "the last one inserted")
    mut order = ""
    m.each_range("a", "l", fn(k, v) { order = order + k + " " })
    assert(order == "apple fig kiwi ", "still in key order")
}

@test fn list_ends_and_order() {
    mut xs = List[string]()
    assert((xs.first() or "none") == "none" && (xs.last() or "none") == "none", "ends of an empty list")
    for w in ["a", "b", "c", "b"] { xs.push(w.copy()) }
    assert((xs.first() or "") == "a" && (xs.last() or "") == "b", "first and last")
    assert((xs.index_of("b") or 99) == 1 && (xs.index_of("z") or 99) == 99, "index_of finds the first")
    xs.reverse()
    assert((xs.first() or "") == "b" && (xs.get(1) or "") == "c" && (xs.last() or "") == "a", "reverse")
    mut more = List[string]()
    for i in 0..100 { more.push(f"m{i}") }
    xs.extend(more)
    xs.extend(List[string]())
    assert(xs.len() == 104 && (xs.get(4) or "") == "m0" && (xs.last() or "") == "m99", "extend moves them on, in order")
    xs.truncate(200)
    assert(xs.len() == 104, "truncate past the end")
    xs.truncate(2)
    assert(xs.len() == 2 && (xs.last() or "") == "c", "truncate")
    mut one = List[int]()
    one.push(7)
    one.reverse()
    assert((one.first() or 0) == 7, "reverse of one")
}

@test fn lists_made_to_size() {
    // Room for n: empty, and a list like any other from then on.
    mut xs = List[int].with_capacity(100)
    assert(xs.len() == 0 && (xs.pop() or -1) == -1, "a list with room is empty")
    for i in 0..250 { xs.push(i) }
    assert(xs.len() == 250 && xs[0] == 0 && xs[99] == 99 && xs[100] == 100 && xs[249] == 249, "pushes within the room and past it")
    mut none = List[string].with_capacity(0)
    assert(none.len() == 0, "room for none")
    none.push("a")
    assert(none.len() == 1 && none[0] == "a", "and it grows")

    // n copies: of zero, of another number, of a value that owns
    // memory, each copy its own.
    mut zeros = List.filled(1000, u64(0))
    assert(zeros.len() == 1000 && zeros[0] == 0 && zeros[999] == 0, "a thousand zeros")
    zeros[500] = 7
    zeros.push(9)
    assert(zeros[500] == 7 && zeros[499] == 0 && zeros[1000] == 9 && zeros.len() == 1001, "writable, and it grows")
    let sevens = List.filled(5, 7)
    assert(sevens.len() == 5 && sevens[0] == 7 && sevens[4] == 7, "five sevens")
    let halves = List.filled(3, 0.5)
    assert(halves.len() == 3 && halves[2] == 0.5, "three halves")
    mut words = List.filled(3, "word " + f"{1 + 1}")
    words[1] = "other"
    assert(words.len() == 3 && words[0] == "word 2" && words[1] == "other" && words[2] == "word 2", "three strings")
    mut rows = List.filled(4, List.filled(2, 1))
    rows[0][1] = 5
    assert(rows[0][1] == 5 && rows[1][1] == 1 && rows[3][0] == 1 && rows.len() == 4, "each row is its own list")
    let empty = List.filled(0, "x")
    assert(empty.len() == 0, "no copies")
    let pairs = List.filled(3, (0, false))
    assert(pairs.len() == 3 && pairs[2].0 == 0 && !pairs[2].1, "three tuples of zeros")
}

struct Slot {
    held: Option[string]
    name: string
    other: string
}

@test fn swap_and_replace_move_between_places() {
    mut a = "a".copy()
    mut b = "b".copy()
    swap(&a, &b)
    assert(a == "b" && b == "a", "swap exchanges two variables")
    mut s = Slot{ held: Some("x".copy()), name: "n".copy(), other: "o".copy() }
    swap(&s.name, &s.other)
    assert(s.name == "o" && s.other == "n", "swap exchanges two fields")
    let old = replace(&s.name, "new".copy())
    assert(old == "o" && s.name == "new", "replace returns what the place held")
    mut xs = List[string]()
    xs.push("first".copy())
    let was = replace(&xs[0], "second".copy())
    assert(was == "first" && xs[0] == "second", "replace on an element")
}

@test fn option_take_and_replace() {
    mut s = Slot{ held: Some("x".copy()), name: "n".copy(), other: "o".copy() }
    let got = s.held.take() or "none"
    assert(got == "x", "take returns the payload")
    assert(s.held == None, "take leaves None")
    assert(s.held.take() == None, "take of None is None")
    assert(s.held.replace("y".copy()) == None, "replace of None returns None")
    let prev = s.held.replace("z".copy()) or "none"
    assert(prev == "y", "replace returns the old payload")
    assert((s.held.take() or "none") == "z", "and leaves the new one")
    let h = ref mut Slot{ held: Some("h".copy()), name: "n".copy(), other: "o".copy() }
    let through = h.held.take() or "none"
    assert(through == "h" && h.held == None, "take through a ref mut handle")
}

// What copy_within must do, one byte at a time.
fn copy_model(seed: string, from: size, n: size) -> string {
    mut sb = strbuf()
    sb.push(seed)
    mut at = from
    for _ in 0..n {
        sb.push_byte(sb.get(at) or 0)
        at += 1
    }
    return sb.into_string()
}

fn pattern(len: size, salt: u64) -> string {
    mut sb = strbuf()
    mut x = salt
    for _ in 0..len {
        x = u64.wrapping_add(u64.wrapping_mul(x, 6364136223846793005), 1442695040888963407)
        sb.push_byte(u8.truncate(x >> 33))
    }
    return sb.into_string()
}

@test fn strbuf_copy_within_matches_a_byte_at_a_time() {
    // Every start and length over every short builder: distances
    // below, at and above the sixteen bytes the fast path copies, with
    // and without overlap, on a fresh builder and on one with room.
    for len in 1..size(41) {
        let seed = pattern(len, u64(len))
        for from in 0..len {
            for n in 0..size(71) {
                mut a = strbuf()
                a.push(seed)
                a.copy_within(from, n)
                mut b = strbuf()
                b.reserve(4096)
                b.push(seed)
                b.copy_within(from, n)
                let want = copy_model(seed, from, n)
                assert(a.into_string() == want, f"copy_within({from}, {n}) on {len} bytes")
                assert(b.into_string() == want, f"copy_within({from}, {n}) on {len} bytes, with room")
            }
        }
    }
    // Long ones at random.
    mut x: u64 = 88172645463325252
    for round in 0..size(300) {
        x = x ^ (x << 13)
        x = x ^ (x >> 7)
        x = x ^ (x << 17)
        let len = 1 + size(x % 5000)
        let from = size((x >> 16) % u64(len))
        let n = size((x >> 32) % 70000)
        let seed = pattern(len, x)
        mut a = strbuf()
        a.push(seed)
        a.copy_within(from, n)
        assert(a.into_string() == copy_model(seed, from, n), f"round {round}: copy_within({from}, {n}) on {len} bytes")
    }
    // Chained, as a decoder does: each copy reads what the last wrote.
    mut c = strbuf()
    mut m = strbuf()
    c.push("abc")
    m.push("abc")
    for i in 0..size(2000) {
        let from = (i * 7) % c.len()
        let n = (i * 13) % 40
        c.copy_within(from, n)
        mut at = from
        for _ in 0..n {
            m.push_byte(m.get(at) or 0)
            at += 1
        }
    }
    assert(c.into_string() == m.into_string(), "chained copies")
    mut e = strbuf()
    e.copy_within(0, 0)
    assert(e.len() == 0, "nothing from an empty builder")
}

@test fn strbuf_with_capacity_is_empty_and_grows() {
    mut b = strbuf.with_capacity(16)
    assert(b.len() == 0, "empty")
    for i in 0..40 { b.push_byte(u8(65 + i % 26)) }
    assert(b.len() == 40 && (b.get(0) or 0) == 65 && (b.get(39) or 0) == 78, "grows past its capacity")
    let none = strbuf.with_capacity(0)
    assert(none.into_string() == "", "of nothing")
    mut wide = strbuf.with_capacity(1 << 16)
    wide.push("x")
    assert(wide.into_string() == "x", "room is not content")
}

@test fn strbuf_bulk_bytes() {
    mut sb = strbuf()
    let block: [5]u8 = [104, 101, 108, 108, 111]
    sb.push_bytes(block)
    sb.push_bytes(block[1..3])
    sb.push_bytes(block[5..])
    mut list = List[u8]()
    list.push(33)
    sb.push_bytes(list)
    assert(sb.substring(0, sb.len()) == "helloel!", "push_bytes of an array, a view and a list")
    sb.push_repeat('-', 3)
    sb.push_repeat('x', 0)
    assert(sb.substring(8, 11) == "---" && sb.substring(3, 3) == "", "push_repeat and substring")
    if sb.len() == 11 {
        let view = sb.as_bytes()
        assert(view.len() == 11 && view[0] == 104 && view[10] == 45, "as_bytes is the bytes so far")
    }
    sb.truncate(100)
    assert(sb.len() == 11, "truncate past the end changes nothing")
    sb.truncate(5)
    sb.remove_front(2)
    sb.remove_front(0)
    assert(sb.len() == 3, "truncate and remove_front")
    sb.reserve(1000)
    sb.push("!")
    assert(sb.into_string() == "llo!", "what is left")
    mut empty = strbuf()
    assert(empty.as_bytes().len() == 0 && empty.substring(0, 0) == "", "an empty builder")
    // Nothing pushed onto a builder that has no memory yet.
    empty.push("")
    empty.push_bytes(block[2..2])
    empty.push_repeat(0, 0)
    assert(empty.len() == 0, "still empty")
    empty.truncate(0)
    empty.remove_front(0)
    assert(empty.into_string() == "", "and its string")
}

@test fn strbuf_into_string_keeps_every_byte() {
    // The builder's block becomes the string: at every length around
    // the sizes it grows by, the string is what was pushed.
    for n in 0..size(300) {
        let want = pattern(n, 7)
        mut sb = strbuf()
        for i in 0..n { sb.push_byte(want[i]) }
        let got = sb.into_string()
        assert(got == want && got.len() == n, f"{n} bytes")
        let again = got + got
        assert(again.len() == 2 * n && again[n..] == want, f"{n} bytes, joined")
    }
    // Short pushes take a path of their own: from the middle and the
    // end of a longer string, and from a string of their own.
    let text = pattern(100, 9)
    for at in 0..size(100) {
        for k in 0..size(20) {
            if at + k > 100 { continue }
            mut sb = strbuf()
            sb.push("0123456789abcdef0123456789abcdef")
            sb.push(text[at..at + k])
            sb.push(text[at..at + k].copy())
            sb.push("|")
            let got = sb.into_string()
            assert(got.len() == 33 + 2 * k && got[32..32 + k] == text[at..at + k] && got[32 + k..32 + 2 * k] == text[at..at + k] && got[32 + 2 * k] == 124, f"push of {k} bytes at {at}")
        }
    }
}
