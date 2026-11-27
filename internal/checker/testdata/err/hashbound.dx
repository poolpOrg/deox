// A key is hashable and equatable: a bare type parameter is neither,
// and a type that hashes must compare.
import "hash"

struct Cache[K, V] {
    entries: Map[K, V]                              // ERROR "K may be any type here, and this needs it to be hashable and equatable; bound it: [K: hashable + equatable]"
}

struct Half[K: equatable, V] {
    entries: Map[K, V]                              // ERROR "K may be any type here, and this needs it to be hashable; bound it: [K: equatable + hashable]"
}

fn members[T](xs: []T) -> Set[T] {                  // ERROR "bound it: [T: hashable + equatable]"
    return Set[T]()                                 // ERROR "bound it: [T: hashable + equatable]"
}

fn digest[T](x: T) -> u64 {
    return hash.of(x)                               // ERROR "T may be any type here, and this needs it to be hashable; bound it: [T: hashable]"
}

fn count[T: hashable + equatable](xs: []T) -> size {
    return xs.len()
}

struct Job {
    name: string
    run: fn() -> int
}

// Hashes, but two jobs cannot be compared.
struct Task {
    name: string
    run: fn() -> int
}

fn (t: Task) hash() -> u64 {                        // ERROR "Task has a hash() method but cannot be compared with ==: a map key is hashed and then compared, so give Task an equals(other: Task) -> bool method"
    return hash.fnv64(t.name)
}

// Compares, and the hash its fields would give disagrees.
struct Folded {
    text: string
}

fn (f: Folded) equals(o: Folded) -> bool {
    return f.text.len() == o.text.len()
}

struct Odd {
    n: int
}

fn (o: Odd) hash(seed: u64) -> u64 {                // ERROR "declare it as fn (x: Odd) hash() -> u64, with no parameters"
    return seed
}

fn main() {
    let jobs = Map[Job, int]()                      // ERROR "Job cannot be hashed, so it cannot be a key of a Map or a member of a Set"
    let folded = Map[Folded, int]()                 // ERROR "Folded cannot be hashed: it has an equals() method and no hash()"
    let lists = Set[List[int]]()                    // ERROR "List[int] cannot be hashed"
    let j = Job{ name: "a", run: fn() => 1 }
    let n = count([Job{ name: "b", run: fn() => 2 }][..]) // ERROR "Job cannot be hashed"
    let h = hash.of(j)                              // ERROR "Job cannot be hashed"
    print(f"{jobs.len()} {folded.len()} {lists.len()} {n} {h}")
}
