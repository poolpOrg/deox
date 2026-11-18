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
@builtin pub fn (b: own strbuf) into_string() -> string
