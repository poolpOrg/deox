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

/// Inserts x at i, shifting the rest up; i may be len().
pub fn (l: inout List[T]) insert(i: size, x: own T) {
    l.push(x)
    var j = l.len() - 1
    while j > i {
        l.swap(j, j - 1)
        j -= 1
    }
}

/// The index of x in a list sorted by less, or None.
pub fn (l: List[T]) binary_search(x: T, less: fn(T, T) -> bool) -> Option[size] {
    var lo: size = 0
    var hi = l.len()
    while lo < hi {
        let mid = lo + (hi - lo) / 2
        let y = l.get(mid) or panic("binary_search: index")
        if less(y, x) { lo = mid + 1 }
        else if less(x, y) { hi = mid }
        else { return Some(mid) }
    }
    return None
}

/// Inserts x where it keeps a list sorted by less, after equal elements.
pub fn (l: inout List[T]) insert_sorted(x: own T, less: fn(T, T) -> bool) {
    var lo: size = 0
    var hi = l.len()
    while lo < hi {
        let mid = lo + (hi - lo) / 2
        let y = l.get(mid) or panic("insert_sorted: index")
        if less(x, y) { hi = mid } else { lo = mid + 1 }
    }
    l.insert(lo, x)
}

/// Removes every element equal to the one before it, by eq.
pub fn (l: inout List[T]) dedup(eq: fn(T, T) -> bool) {
    let n = l.len()
    if n < 2 { return }
    var w: size = 0
    for r in 1..n {
        let same = eq(l.get(w) or panic("dedup: index"), l.get(r) or panic("dedup: index"))
        if !same {
            w += 1
            if w != r { l.swap(w, r) }
        }
    }
    while l.len() > w + 1 { discard l.pop() }
}

/// Consumes the list into an iterator over its elements, in order.
pub fn (l: own List[T]) into_iter() -> ListIter[T] {
    var items = l
    let n = items.len()
    var i: size = 0
    while i + 1 < n - i {
        items.swap(i, n - 1 - i)
        i += 1
    }
    return ListIter[T]{ items: items }
}

/// The elements of a list, popped from the reversed list.
pub struct ListIter[T] {
    items: List[T]
}

pub fn (it: inout ListIter[T]) next() -> Option[T] {
    return it.items.pop()
}

/// What a for loop and the adapters below drive: next() yields the
/// elements until None (SPEC §3.1). Lists, maps, sets, ranges and
/// channels are iterated directly; into_iter() and range() give
/// iterators the adapters can wrap.
pub interface Iterator {
    type Item
    fn next(inout) -> Option[Item]
}

/// The integers from lo up to hi, excluded.
pub struct RangeIter {
    i: int
    hi: int
}

pub fn range(lo: int, hi: int) -> RangeIter {
    return RangeIter{ i: lo, hi: hi }
}

pub fn (r: inout RangeIter) next() -> Option[int] {
    if r.i >= r.hi { return None }
    r.i += 1
    return Some(r.i - 1)
}

/// map(it, f): f applied to every element.
pub struct Mapped[I: Iterator, U] {
    it: I
    f: fn(I.Item) -> U
}

pub fn map[I: Iterator, U](it: own I, f: own fn(I.Item) -> U) -> Mapped[I, U] {
    return Mapped[I, U]{ it: it, f: f }
}

pub fn (m: inout Mapped[I, U]) next() -> Option[U] {
    return match m.it.next() {
        Some(x) => Some((m.f)(x))
        None    => None
    }
}

/// filter(it, keep): the elements keep accepts.
pub struct Filtered[I: Iterator] {
    it: I
    keep: fn(I.Item) -> bool
}

pub fn filter[I: Iterator](it: own I, keep: own fn(I.Item) -> bool) -> Filtered[I] {
    return Filtered[I]{ it: it, keep: keep }
}

pub fn (f: inout Filtered[I]) next() -> Option[I.Item] {
    while let Some(x) = f.it.next() {
        if (f.keep)(x) { return Some(x) }
    }
    return None
}

/// take(it, n): at most the first n elements.
pub struct Taken[I: Iterator] {
    it: I
    left: size
}

pub fn take[I: Iterator](it: own I, n: size) -> Taken[I] {
    return Taken[I]{ it: it, left: n }
}

pub fn (t: inout Taken[I]) next() -> Option[I.Item] {
    if t.left == 0 { return None }
    t.left -= 1
    return t.it.next()
}

/// enumerate(it): (index, element) pairs.
pub struct Enumerated[I: Iterator] {
    it: I
    i: size
}

pub fn enumerate[I: Iterator](it: own I) -> Enumerated[I] {
    return Enumerated[I]{ it: it, i: 0 }
}

pub fn (e: inout Enumerated[I]) next() -> Option[(size, I.Item)] {
    return match e.it.next() {
        Some(x) => {
            e.i += 1
            Some((e.i - 1, x))
        }
        None => None
    }
}

/// zip(a, b): pairs until either runs out.
pub struct Zipped[A: Iterator, B: Iterator] {
    a: A
    b: B
}

pub fn zip[A: Iterator, B: Iterator](a: own A, b: own B) -> Zipped[A, B] {
    return Zipped[A, B]{ a: a, b: b }
}

pub fn (z: inout Zipped[A, B]) next() -> Option[(A.Item, B.Item)] {
    let x = z.a.next() or return None
    let y = z.b.next() or return None
    return Some((x, y))
}

/// fold(it, init, f): f over the elements, from init.
pub fn fold[I: Iterator, A](it: own I, init: own A, f: fn(A, I.Item) -> A) -> A {
    var i = it
    var acc = init
    while let Some(x) = i.next() {
        acc = f(acc, x)
    }
    return acc
}

/// The number of elements.
pub fn count[I: Iterator](it: own I) -> size {
    var i = it
    var n: size = 0
    while let Some(_) = i.next() { n += 1 }
    return n
}

/// The elements, in a list.
pub fn collect[I, T](it: own I) -> List[T] where I: Iterator, I.Item == T {
    var i = it
    var out = List[T]()
    while let Some(x) = i.next() { out.push(x) }
    return out
}

/// Whether some element satisfies pred.
pub fn any[I: Iterator](it: own I, pred: fn(I.Item) -> bool) -> bool {
    var i = it
    while let Some(x) = i.next() {
        if pred(x) { return true }
    }
    return false
}

/// Whether every element satisfies pred.
pub fn all[I: Iterator](it: own I, pred: fn(I.Item) -> bool) -> bool {
    var i = it
    while let Some(x) = i.next() {
        if !pred(x) { return false }
    }
    return true
}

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

/// A binary heap ordered by less: pop() yields the least element first.
pub struct Heap[T] {
    items: List[T]
    less: fn(T, T) -> bool
}

pub fn heap[T](less: own fn(T, T) -> bool) -> Heap[T] {
    return Heap[T]{ items: List[T](), less: less }
}

fn (h: Heap[T]) before(i: size, j: size) -> bool {
    let a = h.items.get(i) or panic("heap: index")
    let b = h.items.get(j) or panic("heap: index")
    return (h.less)(a, b)
}

pub fn (h: inout Heap[T]) push(x: own T) {
    h.items.push(x)
    var i = h.items.len() - 1
    while i > 0 {
        let parent = (i - 1) / 2
        if !h.before(i, parent) { break }
        h.items.swap(i, parent)
        i = parent
    }
}

/// Removes and returns the least element.
pub fn (h: inout Heap[T]) pop() -> Option[T] {
    let n = h.items.len()
    if n == 0 { return None }
    h.items.swap(0, n - 1)
    let out = h.items.pop()
    var i: size = 0
    let m = n - 1
    loop {
        let l = 2 * i + 1
        let r = l + 1
        var best = i
        if l < m && h.before(l, best) { best = l }
        if r < m && h.before(r, best) { best = r }
        if best == i { break }
        h.items.swap(i, best)
        i = best
    }
    return out
}

/// The least element, without removing it.
pub fn (h: Heap[T]) peek() -> borrow Option[T] {
    return h.items.get(0)
}

pub fn (h: Heap[T]) len() -> size {
    return h.items.len()
}
