// The builtin methods that copy or compare what a collection holds ask
// for an element that can be: its own bound says nothing of it.

import "os"

struct Opaque {
    f: fn(int) -> int
}

struct Key {
    file: os.File
    id: int
}

fn (k: Key) hash() -> u64 {
    return u64(k.id)
}

fn (k: Key) equals(o: Key) -> bool {
    return k.id == o.id
}

fn all_keys[K: hashable + equatable, V](m: Map[K, V]) -> List[K] {
    return m.keys()  // ERROR "keys() copies the keys, and K cannot be copied; bound it [K: copyable], or walk the map with for (k, v) in m"
}

fn all_values[K: hashable + equatable, V](m: Map[K, V]) -> List[V] {
    return m.values()  // ERROR "values() copies the values, and V cannot be copied"
}

fn has[T](xs: List[T], x: T) -> bool {
    return xs.contains(x)  // ERROR "contains() compares the elements with ==, and T cannot be compared; bound it: [T: equatable]"
}

fn where_is[T](xs: List[T], x: T) -> Option[size] {
    return xs.index_of(x)  // ERROR "index_of() compares the elements with ==, and T cannot be compared; bound it: [T: equatable]"
}

fn members[T: hashable + equatable](s: Set[T]) -> List[T] {
    return s.items()  // ERROR "items() copies the members, and T cannot be copied; bound it [T: copyable], or walk the set with for x in s"
}

fn bounded[K: hashable + equatable + copyable, T: equatable](m: Map[K, int], xs: List[T], x: T) -> bool {
    return m.keys().len() > 0 && xs.contains(x) && (xs.index_of(x) or 0) == 0
}

fn main() {
    var files = Map[Key, int]()
    discard files.keys()  // ERROR "keys() copies the keys, and Key cannot be copied; walk the map with for (k, v) in m"
    var fs = List[Opaque]()
    let probe = Opaque{ f: fn(x) => x }
    discard fs.contains(probe)  // ERROR "contains() compares the elements with ==, and Opaque cannot be compared; give Opaque an equals(other) -> bool method"
    discard fs.index_of(probe)  // ERROR "index_of() compares the elements with ==, and Opaque cannot be compared"
    var held = Set[Key]()
    discard held.items()  // ERROR "items() copies the members, and Key cannot be copied; walk the set with for x in s"
    var names = Map[string, int]()
    discard names.keys()
    discard names.contains("a")
}
