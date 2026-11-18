// The prelude is imported into every package without a name. Everything
// exported here is reachable unqualified.

/// An optional value.
pub enum Option[T] {
    Some(T)
    None
}

/// A value or an error.
pub enum Result[T, E] {
    Ok(T)
    Err(E)
}

/// The boxed error interface (SPEC §7.1). Any type with a message()
/// method converts into it through ? and or.
pub interface Error {
    fn message() -> string
}

/// What an f-string can interpolate, beyond the built-in types.
pub interface Formattable {
    fn format() -> string
}

/// Attach context to an error on the way out (SPEC §7.3).
@builtin pub fn (r: own Result[T, E]) wrap(msg: string) -> Result[T, Error]

@builtin pub fn print(s: string)
/// Prints a line to standard error.
@builtin pub fn eprint(s: string)
/// Panics with msg unless cond holds.
@builtin pub fn assert(cond: bool, msg: string)
@builtin pub fn close[T](ch: chan T)
@builtin pub fn panic(msg: string) -> never

/// A growable, uniquely owned sequence.
@builtin @shareable @copyable
pub struct List[T] { }

@builtin pub fn (l: inout List[T]) push(x: own T)
@builtin pub fn (l: List[T]) get(i: size) -> borrow Option[T]
@builtin pub fn (l: List[T]) len() -> size
@builtin pub fn (l: inout List[T]) sort(less: fn(T, T) -> bool)
@builtin pub fn (l: List[T]) map[U](f: fn(T) -> U) -> List[U]
/// Removes and returns the last element.
@builtin pub fn (l: inout List[T]) pop() -> Option[T]
/// Removes and returns the element at i, shifting the rest down.
@builtin pub fn (l: inout List[T]) remove(i: size) -> T
@builtin pub fn (l: inout List[T]) clear()
/// Exchanges the elements at i and j.
@builtin pub fn (l: inout List[T]) swap(i: size, j: size)
@builtin pub fn (l: List[T]) contains(x: T) -> bool

/// A hash map.
@builtin @shareable @copyable
pub struct Map[K, V] { }

@builtin pub fn (m: inout Map[K, V]) insert(k: own K, v: own V)
@builtin pub fn (m: Map[K, V]) get(k: K) -> borrow Option[V]
@builtin pub fn (m: Map[K, V]) len() -> size
@builtin pub fn (m: Map[K, V]) contains(k: K) -> bool
/// Removes k and returns its value.
@builtin pub fn (m: inout Map[K, V]) remove(k: K) -> Option[V]
/// Copies of the keys, in no particular order.
@builtin pub fn (m: Map[K, V]) keys() -> List[K]

/// A growable string builder (SPEC §5.1).
@builtin @shareable @copyable
pub struct strbuf { }

@builtin pub fn (b: inout strbuf) push(s: string)
/// Appends one byte.
@builtin pub fn (b: inout strbuf) push_byte(x: u8)
/// Appends a rune as UTF-8.
@builtin pub fn (b: inout strbuf) push_rune(r: rune)
/// The bytes so far.
@builtin pub fn (b: strbuf) len() -> size
@builtin pub fn (b: own strbuf) into_string() -> string

/// A set of values, kept in a Map with unit values.
pub struct Set[T] {
    m: Map[T, ()]
}

/// Adds x; false when it was already there.
pub fn (s: inout Set[T]) insert(x: own T) -> bool {
    if s.m.contains(x) { return false }
    s.m.insert(x, ())
    return true
}

pub fn (s: Set[T]) contains(x: T) -> bool {
    return s.m.contains(x)
}

/// Removes x; false when it was not there.
pub fn (s: inout Set[T]) remove(x: T) -> bool {
    return match s.m.remove(x) {
        Some(_) => true
        None    => false
    }
}

pub fn (s: Set[T]) len() -> size {
    return s.m.len()
}

/// The members, copied, in no particular order.
pub fn (s: Set[T]) items() -> List[T] {
    return s.m.keys()
}

/// A double-ended queue: two lists meeting in the middle, so a push or
/// a pop at either end is constant time amortised.
pub struct Deque[T] {
    head: List[T]
    tail: List[T]
}

pub fn (d: inout Deque[T]) push_back(x: own T) {
    d.tail.push(x)
}

pub fn (d: inout Deque[T]) push_front(x: own T) {
    d.head.push(x)
}

pub fn (d: inout Deque[T]) pop_front() -> Option[T] {
    if d.head.len() == 0 {
        while let Some(x) = d.tail.pop() { d.head.push(x) }
    }
    return d.head.pop()
}

pub fn (d: inout Deque[T]) pop_back() -> Option[T] {
    if d.tail.len() == 0 {
        while let Some(x) = d.head.pop() { d.tail.push(x) }
    }
    return d.tail.pop()
}

pub fn (d: Deque[T]) len() -> size {
    return d.head.len() + d.tail.len()
}

/// The element at i from the front.
pub fn (d: Deque[T]) get(i: size) -> borrow Option[T] {
    let nf = d.head.len()
    if i < nf { return d.head.get(nf - 1 - i) }
    return d.tail.get(i - nf)
}

pub fn (d: Deque[T]) front() -> borrow Option[T] {
    return d.get(0)
}

pub fn (d: Deque[T]) back() -> borrow Option[T] {
    if d.len() == 0 { return None }
    return d.get(d.len() - 1)
}
