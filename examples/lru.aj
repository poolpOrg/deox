// lru: a least-recently-used cache, a prefix tree and a Bloom filter,
// written as generic containers, and a tool that replays a cache trace.
//
//   lru [-cap N] FILE   replay FILE, a line per operation, `get KEY` or
//                       `put KEY VALUE`, through a cache of N entries
//                       (4 by default) and through one with no bound
//   lru selftest        a fixed trace through both, then the tree and
//                       the filter
//
// The cache keeps its entries on a doubly linked list, most recently
// used first. Each node owns the one after it through a `ref mut` and
// knows the one before it through a `weak`, so the list is no cycle;
// a map from key to node finds an entry without walking. The bounded
// cache and the unbounded one satisfy one interface, Cache, and the
// replay is a generic function over it.
import "flag"
import "hash"
import "os"
import "runtime"
import "strings"

interface Cache {
    type Key
    type Value

    fn get(inout, k: Key) -> Option[Value]
    fn put(inout, k: own Key, v: own Value)
    fn len() -> size
    fn evictions() -> size
}

struct Node[K, V] {
    key: K
    value: V
    next: Option[ref mut Node[K, V]]   // the next older entry
    prev: Option[weak mut Node[K, V]]  // the next newer one
}

struct Lru[K: hashable + equatable + copyable, V: copyable] : Cache {
    cap: size
    index: Map[K, ref mut Node[K, V]]
    newest: Option[ref mut Node[K, V]]
    oldest: Option[weak mut Node[K, V]]
    evicted: size
}

fn lru[K: hashable + equatable + copyable, V: copyable](cap: size) -> Lru[K, V] {
    return Lru[K, V]{ cap: cap, index: Map[K, ref mut Node[K, V]](), newest: None, oldest: None, evicted: 0 }
}

fn weaken[K, V](node: Option[ref mut Node[K, V]]) -> Option[weak mut Node[K, V]] {
    return match node {
        Some(n) => Some(weak n)
        None    => None
    }
}

// unlink takes a node out of the list, joining its neighbours.
fn (l: inout Lru[K, V]) unlink(node: ref mut Node[K, V]) {
    let before = match node.prev {
        Some(w) => w.upgrade()
        None    => None
    }
    let after = node.next.copy()
    node.next = None
    node.prev = None
    match after {
        Some(a) => { a.prev = weaken(before) }
        None    => { l.oldest = weaken(before) }
    }
    match before {
        Some(b) => { b.next = after }
        None    => { l.newest = after }
    }
}

// push_front makes a node the newest.
fn (l: inout Lru[K, V]) push_front(node: own ref mut Node[K, V]) {
    match l.newest {
        Some(first) => { first.prev = Some(weak node) }
        None        => { l.oldest = Some(weak node) }
    }
    node.next = l.newest.copy()
    l.newest = Some(node)
}

// find is a handle of its own on the node holding k.
fn (l: Lru[K, V]) find(k: K) -> Option[ref mut Node[K, V]] {
    return Some((l.index.get(k) or return None).copy())
}

fn (l: inout Lru[K, V]) get(k: K) -> Option[V] {
    let node = l.find(k) or return None
    l.unlink(node)
    let value = node.value.copy()
    l.push_front(node)
    return Some(value)
}

fn (l: inout Lru[K, V]) put(k: own K, v: own V) {
    if let Some(node) = l.find(k) {
        node.value = v
        l.unlink(node)
        l.push_front(node)
        return
    }
    if l.index.len() >= l.cap { l.evict() }
    let node = ref mut Node[K, V]{ key: k.copy(), value: v, next: None, prev: None }
    l.index.insert(k, node.copy())
    l.push_front(node)
}

// evict drops the oldest entry.
fn (l: inout Lru[K, V]) evict() {
    let last = match l.oldest {
        Some(w) => w.upgrade() or return
        None    => return
    }
    l.unlink(last)
    discard l.index.remove(last.key)
    l.evicted += 1
}

fn (l: Lru[K, V]) len() -> size {
    return l.index.len()
}

fn (l: Lru[K, V]) evictions() -> size {
    return l.evicted
}

// keys lists the keys, newest first.
fn (l: Lru[K, V]) keys() -> List[K] {
    var out = List[K]()
    var at = l.newest.copy()
    while let Some(node) = own at {
        out.push(node.key.copy())
        at = node.next.copy()
    }
    return out
}

// Unbounded is a cache that never forgets.
struct Unbounded[K: hashable + equatable + copyable, V: copyable] : Cache {
    entries: Map[K, V]
}

fn (u: inout Unbounded[K, V]) get(k: K) -> Option[V] {
    return Some((u.entries.get(k) or return None).copy())
}

fn (u: inout Unbounded[K, V]) put(k: own K, v: own V) {
    u.entries.insert(k, v)
}

fn (u: Unbounded[K, V]) len() -> size {
    return u.entries.len()
}

fn (u: Unbounded[K, V]) evictions() -> size {
    return 0
}

enum Op {
    Get(key: string)
    Put(key: string, value: string)
}

// replay runs a trace through any cache and says how it went.
fn replay[C: Cache](cache: inout C, ops: List[Op]) -> string where C.Key == string, C.Value == string {
    var hits = 0
    var misses = 0
    for op in ops {
        match op {
            Get(key)        => match cache.get(key) {
                Some(_) => { hits += 1 }
                None    => { misses += 1 }
            }
            Put(key, value) => cache.put(key.copy(), value.copy())
        }
    }
    return f"{hits} hits, {misses} misses, {cache.evictions()} evictions, {cache.len()} entries"
}

fn parse_trace(text: string) -> Result[List[Op], string] {
    var ops = List[Op]()
    for (i, line) in enumerate(strings.lines(text).into_iter()) {
        var words = List[string]()
        var it = strings.fields(line)
        while let Some(w) = it.next() { words.push(w) }
        if words.len() == 0 { continue }
        let verb = words.get(0) or ""
        if verb == "get" && words.len() == 2 {
            ops.push(Op.Get(key: (words.get(1) or "").copy()))
        } else if verb == "put" && words.len() == 3 {
            ops.push(Op.Put(key: (words.get(1) or "").copy(), value: (words.get(2) or "").copy()))
        } else {
            return Err(f"line {i + 1}: want `get KEY` or `put KEY VALUE`, found `{line}`")
        }
    }
    return Ok(ops)
}

// Trie is a prefix tree from strings to values: its nodes in a list,
// each with its children by byte, in byte order.
struct Trie[V] {
    nodes: List[TrieNode[V]]
}

struct TrieNode[V] {
    kids: OrderedMap[u8, size]
    value: Option[V]
}

fn trie[V]() -> Trie[V] {
    var nodes = List[TrieNode[V]]()
    nodes.push(TrieNode[V]{ kids: ordered_map[u8, size](), value: None })
    return Trie[V]{ nodes: nodes }
}

// walk follows key down from the root as far as it goes.
fn (t: Trie[V]) walk(key: string) -> Option[size] {
    var at: size = 0
    for i in 0..key.len() {
        at = t.nodes[at].kids.get(key[i]) or return None
    }
    return Some(at)
}

fn (t: inout Trie[V]) insert(key: string, value: own V) {
    var at: size = 0
    for i in 0..key.len() {
        let next = t.nodes[at].kids.get(key[i]) or t.nodes.len()
        if next == t.nodes.len() {
            t.nodes.push(TrieNode[V]{ kids: ordered_map[u8, size](), value: None })
            t.nodes[at].kids.insert(key[i], next)
        }
        at = next
    }
    t.nodes[at].value = Some(value)
}

fn (t: Trie[V]) get(key: string) -> borrow Option[V] {
    let at = t.walk(key) or return None
    return t.nodes[at].value
}

// collect appends every key at or below a node, in order.
fn (t: Trie[V]) collect(at: size, path: inout strbuf, out: inout List[string]) {
    if let Some(_) = t.nodes[at].value { out.push(path.copy().into_string()) }
    var kids = List[(u8, size)]()
    t.nodes[at].kids.each(fn(byte, kid) { kids.push((byte, kid)) })
    for (byte, kid) in kids {
        var longer = path.copy()
        longer.push_byte(byte)
        t.collect(kid, &longer, &out)
    }
}

// with_prefix lists the keys that start with prefix, sorted.
fn (t: Trie[V]) with_prefix(prefix: string) -> List[string] {
    var out = List[string]()
    let at = t.walk(prefix) or return out
    var path = strbuf()
    path.push(prefix)
    t.collect(at, &path, &out)
    return out
}

// Bloom is a set that may say yes to a stranger and never says no to
// a member: k bits per member, chosen by two hashes of it.
struct Bloom {
    bits: List[u64]
    width: u64
    k: u64
}

fn bloom(width: size, k: u64) -> Bloom {
    var bits = List[u64]()
    for _ in 0..(width + 63) / 64 { bits.push(0) }
    return Bloom{ bits: bits, width: u64(width), k: k }
}

// bit is where the nth probe of s lands: one hash, then steps of a
// second derived from it.
fn (b: Bloom) bit(s: string, n: u64) -> u64 {
    let h1 = hash.fnv64(s)
    let h2 = u64.wrapping_mul(h1 ^ (h1 >> 29), 0xbf58476d1ce4e5b9) | 1
    return u64.wrapping_add(h1, u64.wrapping_mul(n, h2)) % b.width
}

fn (b: inout Bloom) add(s: string) {
    for n in 0..b.k {
        let at = b.bit(s, n)
        b.bits[size(at / 64)] |= 1 << (at % 64)
    }
}

fn (b: Bloom) may_contain(s: string) -> bool {
    for n in 0..b.k {
        let at = b.bit(s, n)
        if b.bits[size(at / 64)] & (1 << (at % 64)) == 0 { return false }
    }
    return true
}

// collatz is the number of steps from n down to 1, remembering what it
// has worked out in a cache of numbers.
fn collatz[C: Cache](n: int, memo: inout C) -> int where C.Key == int, C.Value == int {
    if n == 1 { return 0 }
    if let Some(known) = memo.get(n) { return known }
    let steps = 1 + collatz(if n % 2 == 0 { n / 2 } else { 3 * n + 1 }, &memo)
    memo.put(n, steps)
    return steps
}

fn selftest() -> Result[(), string] {
    let ops = parse_trace("put a 1\nput b 2\nput c 3\nget a\nput d 4\nget b\nget c\nput a 10\nget a\nput e 5\nget d\nget e\nget a\n")?
    var small = lru[string, string](3)
    var all = Unbounded[string, string]{ entries: Map[string, string]() }
    print(f"three entries: {replay(&small, ops)}")
    print(f"no bound:      {replay(&all, ops)}")
    print(f"newest first:  {strings.join(small.keys(), " ")}; a is {small.get("a") or "gone"}, b is {small.get("b") or "gone"}")
    print(f"boxes alive: {runtime.live_boxes()}")
    small = lru[string, string](1)
    print(f"boxes alive after the cache is dropped: {runtime.live_boxes()}")

    var memo = lru[int, int](64)
    var longest = 0
    for n in 1..300 {
        let steps = collatz(n, &memo)
        if steps > longest { longest = steps }
    }
    print(f"collatz below 300: longest {longest} steps, through 27 in {collatz(27, &memo)}; the memo holds {memo.len()} after {memo.evictions()} evictions")

    var words = trie[int]()
    for (i, w) in enumerate(strings.split("tea ten to inn in tent i team teapot", " ").into_iter()) {
        words.insert(w, int(i))
    }
    print(f"te*: {strings.join(words.with_prefix("te"), " ")}")
    print(f"i*:  {strings.join(words.with_prefix("i"), " ")}")
    print(f"x*:  {words.with_prefix("x").len()} words; all: {words.with_prefix("").len()} words in {words.nodes.len()} nodes")
    print(f"tent is {words.get("tent") or -1}, te is {words.get("te") or -1}, tents is {words.get("tents") or -1}")

    var seen = bloom(2048, 4)
    for i in 0..200 { seen.add(f"key{i}") }
    var members = 0
    var strangers = 0
    for i in 0..200 {
        if seen.may_contain(f"key{i}") { members += 1 }
    }
    for i in 200..2200 {
        if seen.may_contain(f"key{i}") { strangers += 1 }
    }
    print(f"filter: {members} of 200 members found, {strangers} of 2000 strangers mistaken for one")
    return Ok(())
}

fn main() -> Result[(), Error] {
    let args = os.args()
    if args.len() == 2 && (args.get(1) or "") == "selftest" {
        match selftest() {
            Ok(_)    => return Ok(())
            Err(why) => {
                eprint(f"lru: {why}")
                os.exit(1)
            }
        }
    }
    var flags = flag.set("lru", "replay a trace of get and put lines through a cache")
    flags.int("cap", "n", 4, "entries the cache holds")
    flags.parse_or_exit(args)
    let cap = flags.get_int("cap")
    if flags.rest().len() != 1 || cap < 1 {
        eprint(flags.usage())
        os.exit(2)
    }
    let text = os.read_file(flags.rest().get(0) or "").wrap("reading the trace")?
    let ops = match parse_trace(text) {
        Ok(ops)  => ops
        Err(why) => {
            eprint(f"lru: {why}")
            os.exit(1)
        }
    }
    var bounded = lru[string, string](size(cap))
    var all = Unbounded[string, string]{ entries: Map[string, string]() }
    print(f"{cap} entries: {replay(&bounded, ops)}")
    print(f"no bound: {replay(&all, ops)}")
    print(f"newest first: {strings.join(bounded.keys(), " ")}")
    return Ok(())
}
