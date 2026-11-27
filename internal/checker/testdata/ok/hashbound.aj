// The hashable bound: a type parameter in a key position says so, a
// user type opts in with hash() and equals(), and a key type may be
// declared after the map that uses it.
import "hash"

struct Registry {
    by_id: Map[Id, string]
    by_name: Map[Name, int]
    seen: Set[Id]
}

struct Id {
    n: int
}

// A name that compares and hashes without regard to case; the notes
// take no part in either.
struct Name {
    text: string
    notes: List[string]
}

fn lower(s: string) -> string {
    mut out = strbuf()
    for i in 0..s.len() {
        let b = s[i]
        if b >= 'A' && b <= 'Z' { out.push_byte(b + 32) } else { out.push_byte(b) }
    }
    return out.into_string()
}

fn (n: Name) hash() -> u64 {
    return hash.fnv64(lower(n.text))
}

fn (n: Name) equals(o: Name) -> bool {
    return lower(n.text) == lower(o.text)
}

fn name(s: string) -> Name {
    return Name{ text: s.copy(), notes: List[string]() }
}

struct Counter[K: hashable + equatable + copyable] {
    counts: Map[K, int]
}

fn (c: inout Counter[K]) add(k: K) {
    let n = c.counts.get(k) or 0
    c.counts.insert(k.copy(), n + 1)
}

fn (c: Counter[K]) of(k: K) -> int {
    return c.counts.get(k) or 0
}

fn distinct[T: hashable + equatable + copyable](xs: []T) -> size {
    mut seen = Set[T]()
    for x in xs { seen.insert(x.copy()) }
    return seen.len()
}

fn same_hash[T: hashable](a: T, b: T) -> bool {
    return hash.of(a) == hash.of(b)
}

fn main() {
    mut r = Registry{ by_id: Map(), by_name: Map(), seen: Set[Id]() }
    r.by_id.insert(Id{ n: 7 }, "seven")
    r.by_name.insert(name("Ada"), 1)
    r.by_name.insert(name("ADA"), 2)
    r.seen.insert(Id{ n: 7 })
    r.seen.insert(Id{ n: 7 })
    print(f"{r.by_id.get(Id{ n: 7 }) or "none"} {r.by_name.len()} {r.by_name.get(name("ada")) or 0} {r.seen.len()}")

    mut c = Counter[string]{ counts: Map() }
    for w in ["a", "b", "a", "c", "a"] { c.add(w) }
    print(f"{c.of("a")} {c.of("b")} {c.of("z")}")

    mut pairs = Counter[(int, u8)]{ counts: Map() }
    pairs.add((1, 2))
    pairs.add((1, 2))
    print(f"{pairs.of((1, 2))} {pairs.of((2, 1))}")

    let ns = [3, 1, 3, 2, 1]
    print(f"{distinct(ns[..])} {same_hash("x", "x")} {same_hash(Id{ n: 1 }, Id{ n: 2 })} {same_hash(name("Bo"), name("bO"))}")
}
