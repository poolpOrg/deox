// The prelude is imported into every package without a name. Everything
// exported here is reachable unqualified: Option and Result, printing
// and panicking, the collections, and the iterator adapters.
//
//   mut xs = List[int]()
//   xs.push(3)
//   let first = xs.get(0) or 0
//   print(f"{xs.len()} items, the first is {first}")

/// An optional value.
pub enum Option[T] {
    /// A value is there.
    Some(T)
    /// No value.
    None
}

/// A value or an error.
pub enum Result[T, E] {
    /// Success, with its value.
    Ok(T)
    /// Failure, with what went wrong.
    Err(E)
}

/// The boxed error interface (SPEC §7.1). Any type with a message()
/// method converts into it through ? and or.
pub interface Error {
    /// The error as text for a person, without a trailing newline.
    fn message() -> string
}

/// What an f-string can interpolate, beyond the built-in types.
pub interface Formattable {
    /// The text an f-string puts in place of `{x}`.
    fn format() -> string
}

/// Attach context to an error on the way out (SPEC §7.3).
@builtin pub fn (r: own Result[T, E]) wrap(msg: string) -> Result[T, Error]

/// Writes s and a newline to standard output, at once and whole: lines
/// from different tasks do not interleave, and nothing is buffered.
@builtin pub fn print(s: string)
/// Prints a line to standard error.
@builtin pub fn eprint(s: string)
/// Panics with msg unless cond holds.
@builtin pub fn assert(cond: bool, msg: string = "assertion failed")
/// Closes a channel. Values already sent can still be received; after
/// them a receive gives None at once and a `for` over the channel
/// ends, while a send panics. Closing twice is harmless.
@builtin pub fn close[T](ch: chan T)
/// Ends the program: writes "panic: " and msg and a stack trace to
/// standard error and aborts the whole process, every task with it.
/// For bugs; a failure a caller could handle is a Result.
@builtin pub fn panic(msg: string) -> never

/// Exchanges the values of two places: `swap(&a, &b)`, two fields,
/// `swap(&p.left, &p.right)`, or two fields of the object behind a
/// `ref mut` handle. Nothing is copied or dropped.
@builtin pub fn swap[T](a: inout T, b: inout T)

/// Puts v in a place and returns what was there, which the caller now
/// owns: the way to move a value out of a field, or of the object
/// behind a `ref mut` handle, where a plain move would leave nothing.
///
///   let old = replace(&conn.buffer, strbuf())
@builtin pub fn replace[T](place: inout T, v: own T) -> T

/// Whether a value is there. It asks nothing of T: `o != None` is the
/// same question, for an Option of anything.
pub fn (o: Option[T]) is_some() -> bool {
    return o != None
}

/// Whether no value is there: `o == None`.
pub fn (o: Option[T]) is_none() -> bool {
    return o == None
}

/// Leaves None in the option and returns what it held: the payload
/// moves out of a field without a flag or a copy.
///
///   if let Some(job) = own worker.current.take() { job.run() }
pub fn (o: inout Option[T]) take() -> Option[T] {
    return replace(&o, None)
}

/// Puts Some(v) in the option and returns what it held.
pub fn (o: inout Option[T]) replace(v: own T) -> Option[T] {
    return replace(&o, Some(v))
}

/// A growable, uniquely owned sequence.
@builtin @shareable @copyable
pub struct List[T] { }

/// An empty list with room for n elements: the first n pushes do not
/// allocate. For a list whose size is known before it is filled; one
/// that grows by pushes alone doubles its room as it goes, and holds
/// the old and the new while it moves.
///
///   mut out = List[u8].with_capacity(input.len())
@builtin pub fn List[T].with_capacity(n: size) -> List[T]
/// A list of n copies of value, allocated once and to that size.
///
///   mut seen = List.filled(n, false)
@builtin pub fn List[T].filled(n: size, value: T) -> List[T] where T: copyable

/// Appends x, in constant time amortised.
@builtin pub fn (l: inout List[T]) push(x: own T)
/// The element at i, borrowed from the list; None when i is len() or
/// more.
@builtin pub fn (l: List[T]) get(i: size) -> borrow Option[T]
/// The number of elements.
@builtin pub fn (l: List[T]) len() -> size
/// Sorts the list in place so that less(b, a) holds for no a before b.
/// The sort is stable: elements neither less than the other keep their
/// order.
@builtin pub fn (l: inout List[T]) sort(less: fn(T, T) -> bool)
/// A new list of f applied to every element, in order.
@builtin pub fn (l: List[T]) map[U](f: fn(T) -> U) -> List[U]
/// Removes and returns the last element.
@builtin pub fn (l: inout List[T]) pop() -> Option[T]
/// Removes and returns the element at i, shifting the rest down.
@builtin pub fn (l: inout List[T]) remove(i: size) -> T
/// Removes every element, keeping the list's storage for reuse.
@builtin pub fn (l: inout List[T]) clear()
/// Exchanges the elements at i and j.
@builtin pub fn (l: inout List[T]) swap(i: size, j: size)
/// Whether some element equals x by `==`, searching from the front: a
/// linear scan.
@builtin pub fn (l: List[T]) contains(x: T) -> bool
/// The index of the first element equal to x.
@builtin pub fn (l: List[T]) index_of(x: T) -> Option[size]
/// Moves the elements of other onto the end, in order.
@builtin pub fn (l: inout List[T]) extend(other: own List[T])

/// The first element.
pub fn (l: List[T]) first() -> borrow Option[T] {
    return l.get(0)
}

/// The last element.
pub fn (l: List[T]) last() -> borrow Option[T] {
    if l.len() == 0 { return None }
    return l.get(l.len() - 1)
}

/// Reverses the order of the elements, in place.
pub fn (l: inout List[T]) reverse() {
    let n = l.len()
    mut i: size = 0
    while i + 1 < n - i {
        l.swap(i, n - 1 - i)
        i += 1
    }
}

/// Drops the elements from index n on; a list of n or fewer is left alone.
pub fn (l: inout List[T]) truncate(n: size) {
    while l.len() > n { discard l.pop() }
}

/// Inserts x at i, shifting the rest up; i may be len().
pub fn (l: inout List[T]) insert(i: size, x: own T) {
    l.push(x)
    mut j = l.len() - 1
    while j > i {
        l.swap(j, j - 1)
        j -= 1
    }
}

/// The index of x in a list sorted by less, or None.
pub fn (l: List[T]) binary_search(x: T, less: fn(T, T) -> bool) -> Option[size] {
    mut lo: size = 0
    mut hi = l.len()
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
    mut lo: size = 0
    mut hi = l.len()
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
    mut w: size = 0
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
    mut items = l
    items.reverse()
    return ListIter[T]{ items: items }
}

/// The elements of a list, popped from the reversed list.
pub struct ListIter[T] {
    items: List[T]
}

/// The next element of the list, moved out of the iterator, or None
/// after the last.
pub fn (it: inout ListIter[T]) next() -> Option[T] {
    return it.items.pop()
}

/// What a for loop and the adapters below drive: next() yields the
/// elements until None (SPEC §3.1). Lists, maps, sets, ranges and
/// channels are iterated directly; into_iter() and range() give
/// iterators the adapters can wrap.
pub interface Iterator {
    type Item
    /// The next element, or None when there are no more.
    fn next(inout) -> Option[Item]
}

/// The integers from lo up to hi, excluded.
pub struct RangeIter {
    i: int
    hi: int
}

/// An iterator over lo, lo + 1, and so on up to hi - 1; none at all
/// when hi is not above lo. A `for` loop writes the same as `lo..hi`.
pub fn range(lo: int, hi: int) -> RangeIter {
    return RangeIter{ i: lo, hi: hi }
}

/// The next integer, or None once hi is reached.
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

/// An iterator over f applied to each element of it. Nothing is
/// computed until the result is driven, and then one element at a time.
pub fn map[I: Iterator, U](it: own I, f: own fn(I.Item) -> U) -> Mapped[I, U] {
    return Mapped[I, U]{ it: it, f: f }
}

/// f applied to the next element of the iterator underneath, or None
/// at its end.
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

/// An iterator over the elements of it for which keep returns true, in
/// order.
pub fn filter[I: Iterator](it: own I, keep: own fn(I.Item) -> bool) -> Filtered[I] {
    return Filtered[I]{ it: it, keep: keep }
}

/// The next element keep accepts, skipping those it refuses, or None
/// at the end.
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

/// An iterator over the first n elements of it, or all of them when it
/// has fewer. It asks it for no more than n.
pub fn take[I: Iterator](it: own I, n: size) -> Taken[I] {
    return Taken[I]{ it: it, left: n }
}

/// The next element while fewer than n have been given; None after.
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

/// An iterator over (index, element) pairs, the index counting from 0.
pub fn enumerate[I: Iterator](it: own I) -> Enumerated[I] {
    return Enumerated[I]{ it: it, i: 0 }
}

/// The next element with its index, or None at the end.
pub fn (e: inout Enumerated[I]) next() -> Option[(size, I.Item)] {
    return match e.it.next() {
        Some(x) => {
            e.i += 1
            Some((e.i - 1, x))
        }
        None    => None
    }
}

/// zip(a, b): pairs until either runs out.
pub struct Zipped[A: Iterator, B: Iterator] {
    a: A
    b: B
}

/// An iterator over pairs of the elements of a and b, ending when
/// either one ends.
pub fn zip[A: Iterator, B: Iterator](a: own A, b: own B) -> Zipped[A, B] {
    return Zipped[A, B]{ a: a, b: b }
}

/// The next pair, or None once either iterator has ended.
pub fn (z: inout Zipped[A, B]) next() -> Option[(A.Item, B.Item)] {
    let x = z.a.next() or return None
    let y = z.b.next() or return None
    return Some((x, y))
}

/// fold(it, init, f): f over the elements, from init.
pub fn fold[I: Iterator, A](it: own I, init: own A, f: fn(A, I.Item) -> A) -> A {
    mut i = it
    mut acc = init
    while let Some(x) = i.next() {
        acc = f(acc, x)
    }
    return acc
}

/// The number of elements.
pub fn count[I: Iterator](it: own I) -> size {
    mut i = it
    mut n: size = 0
    while let Some(_) = i.next() { n += 1 }
    return n
}

/// The elements, in a list.
pub fn collect[I, T](it: own I) -> List[T] where I: Iterator, I.Item == T {
    mut i = it
    mut out = List[T]()
    while let Some(x) = i.next() { out.push(x) }
    return out
}

/// Whether some element satisfies pred.
pub fn any[I: Iterator](it: own I, pred: fn(I.Item) -> bool) -> bool {
    mut i = it
    while let Some(x) = i.next() {
        if pred(x) { return true }
    }
    return false
}

/// Whether every element satisfies pred.
pub fn all[I: Iterator](it: own I, pred: fn(I.Item) -> bool) -> bool {
    mut i = it
    while let Some(x) = i.next() {
        if !pred(x) { return false }
    }
    return true
}

/// A hash map. A key is hashed and then compared, so its type is
/// hashable and equatable. m[k] is the value of a key that is there, to
/// read or to change in place, and panics on a key that is not;
/// m[k] = v inserts or replaces; get() is the lookup that may find
/// nothing.
@builtin @shareable @copyable
pub struct Map[K: hashable + equatable, V] { }

/// Sets the value of k to v, replacing the value of a key already
/// present.
@builtin pub fn (m: inout Map[K, V]) insert(k: own K, v: own V)
/// An empty map with room for n entries: the first n inserts do not
/// grow the table, which a map that starts empty rehashes several
/// times on its way up.
@builtin pub fn Map[K, V].with_capacity(n: size) -> Map[K, V]
/// The value of k, borrowed from the map, or None when k is not a key.
@builtin pub fn (m: Map[K, V]) get(k: K) -> borrow Option[V]
/// The number of keys.
@builtin pub fn (m: Map[K, V]) len() -> size
/// Whether k is a key.
@builtin pub fn (m: Map[K, V]) contains(k: K) -> bool
/// Removes k and returns its value.
@builtin pub fn (m: inout Map[K, V]) remove(k: K) -> Option[V]
/// Copies of the keys, in no particular order.
@builtin pub fn (m: Map[K, V]) keys() -> List[K]
/// Copies of the values, in no particular order.
@builtin pub fn (m: Map[K, V]) values() -> List[V]
/// Removes every pair.
@builtin pub fn (m: inout Map[K, V]) clear()
/// Runs f on the value of k, in place; false when k is absent. f
/// cannot reach the map: the call holds it.
@builtin pub fn (m: inout Map[K, V]) update(k: K, f: fn(inout V)) -> bool
/// Inserts init under k when k is absent, then runs f on the value of
/// k, in place. A key that is there keeps its value, and k and init
/// are dropped.
@builtin pub fn (m: inout Map[K, V]) upsert(k: own K, init: own V, f: fn(inout V))

/// A growable string builder (SPEC §5.1).
@builtin @shareable @copyable
pub struct strbuf { }

/// Appends the bytes of s.
@builtin pub fn (b: inout strbuf) push(s: string)
/// Appends one byte.
@builtin pub fn (b: inout strbuf) push_byte(x: u8)
/// Appends a rune as UTF-8.
@builtin pub fn (b: inout strbuf) push_rune(r: rune)
/// The bytes so far.
@builtin pub fn (b: strbuf) len() -> size
/// The byte at i of what has been pushed so far, or None past the end.
@builtin pub fn (b: strbuf) get(i: size) -> Option[u8]
/// Everything pushed, as a string. The builder is consumed: start a
/// new strbuf() for more.
@builtin pub fn (b: own strbuf) into_string() -> string
/// Appends the bytes of xs, an array, a List or a slice of bytes, in
/// one copy.
@builtin pub fn (b: inout strbuf) push_bytes(xs: []u8)
/// Appends n bytes read from the builder itself, starting at offset
/// `from`, as if one byte at a time: when from + n passes the end, the
/// bytes just appended are read in turn, so the last len() - from
/// bytes repeat. This is the match copy of an LZ77 decoder, at the
/// cost of a memory copy. `from` must be below len(), or equal to it
/// when n is 0; anything else panics as an index out of range does.
@builtin pub fn (b: inout strbuf) copy_within(from: size, n: size)
/// Appends the byte x, n times.
@builtin pub fn (b: inout strbuf) push_repeat(x: u8, n: size)
/// Drops the bytes from offset n on; a builder of n bytes or fewer is
/// left alone. The memory is kept for what is pushed next.
@builtin pub fn (b: inout strbuf) truncate(n: size)
/// Makes room for `extra` more bytes now, so that pushing them does
/// not allocate.
@builtin pub fn (b: inout strbuf) reserve(extra: size)
/// An empty buffer with room for n bytes: the pushes that fit in them
/// allocate nothing, and the buffer grows as any other past them.
///
///   mut out = strbuf.with_capacity(input.len())
pub fn strbuf.with_capacity(n: size) -> strbuf {
    mut b = strbuf()
    b.reserve(n)
    return b
}
/// Removes the first n bytes and moves the rest down; n above len()
/// panics.
@builtin pub fn (b: inout strbuf) remove_front(n: size)
/// A copy of the bytes from lo up to hi, as a string; the builder is
/// left as it is. Bounds are checked as a slice's are.
@builtin pub fn (b: strbuf) substring(lo: size, hi: size) -> string
/// The bytes so far as a slice, without a copy. The slice borrows the
/// builder: nothing can be pushed while it is in use.
@builtin pub fn (b: strbuf) as_bytes() -> borrow []u8

/// A set of values, kept in a Map with unit values.
pub struct Set[T: hashable + equatable] {
    m: Map[T, ()]
}

/// Adds x; false when it was already there.
pub fn (s: inout Set[T]) insert(x: own T) -> bool {
    if s.m.contains(x) { return false }
    s.m.insert(x, ())
    return true
}

/// Whether x is a member.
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

/// The number of members.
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

/// Adds x at the back.
pub fn (d: inout Deque[T]) push_back(x: own T) {
    d.tail.push(x)
}

/// Adds x at the front.
pub fn (d: inout Deque[T]) push_front(x: own T) {
    d.head.push(x)
}

/// Removes and returns the front element; None when the deque is
/// empty.
pub fn (d: inout Deque[T]) pop_front() -> Option[T] {
    if d.head.len() == 0 {
        while let Some(x) = d.tail.pop() { d.head.push(x) }
    }
    return d.head.pop()
}

/// Removes and returns the back element; None when the deque is empty.
pub fn (d: inout Deque[T]) pop_back() -> Option[T] {
    if d.tail.len() == 0 {
        while let Some(x) = d.head.pop() { d.tail.push(x) }
    }
    return d.tail.pop()
}

/// The number of elements.
pub fn (d: Deque[T]) len() -> size {
    return d.head.len() + d.tail.len()
}

/// The element at i from the front.
pub fn (d: Deque[T]) get(i: size) -> borrow Option[T] {
    let nf = d.head.len()
    if i < nf { return d.head.get(nf - 1 - i) }
    return d.tail.get(i - nf)
}

/// The front element, borrowed; None when the deque is empty.
pub fn (d: Deque[T]) front() -> borrow Option[T] {
    return d.get(0)
}

/// The back element, borrowed; None when the deque is empty.
pub fn (d: Deque[T]) back() -> borrow Option[T] {
    if d.len() == 0 { return None }
    return d.get(d.len() - 1)
}

/// A binary heap ordered by less: pop() yields the least element first.
pub struct Heap[T] {
    items: List[T]
    less: fn(T, T) -> bool
}

/// An empty heap ordered by less, which says whether its first
/// argument comes out before its second.
pub fn heap[T](less: own fn(T, T) -> bool) -> Heap[T] {
    return Heap[T]{ items: List[T](), less: less }
}

fn (h: Heap[T]) before(i: size, j: size) -> bool {
    let a = h.items.get(i) or panic("heap: index")
    let b = h.items.get(j) or panic("heap: index")
    return (h.less)(a, b)
}

/// Adds x, in time logarithmic in the heap's size.
pub fn (h: inout Heap[T]) push(x: own T) {
    h.items.push(x)
    mut i = h.items.len() - 1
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
    mut i: size = 0
    let m = n - 1
    loop {
        let l = 2 * i + 1
        let r = l + 1
        mut best = i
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

/// The number of elements.
pub fn (h: Heap[T]) len() -> size {
    return h.items.len()
}

/// A map whose keys stay sorted: an AVL tree over index-linked nodes
/// in a list, so no handles and no pointers. Lookups, inserts and
/// removals are logarithmic; each() walks the pairs in key order.
pub struct OrderedMap[K: ordered, V] {
    nodes: List[TreeNode[K, V]]
    root: size
    dead: size
}

/// A node: its value in a one-element list, so get() can lend it and
/// remove() can take it; children and height for balancing.
pub struct TreeNode[K: ordered, V] {
    key: K
    vals: List[V]
    left: size
    right: size
    height: int
}

/// The index of no node.
let tree_nil: size = 18446744073709551615

/// An empty OrderedMap.
pub fn ordered_map[K: ordered, V]() -> OrderedMap[K, V] {
    return OrderedMap[K, V]{ nodes: List[TreeNode[K, V]](), root: tree_nil, dead: tree_nil }
}

/// The number of keys.
pub fn (m: OrderedMap[K, V]) len() -> size {
    return m.nodes.len()
}

/// Removes every key.
pub fn (m: inout OrderedMap[K, V]) clear() {
    m.nodes.clear()
    m.root = tree_nil
}

fn (m: OrderedMap[K, V]) find(k: K) -> size {
    mut n = m.root
    while n != tree_nil {
        let node = m.nodes.get(n) or panic("ordered map: index")
        if k < node.key { n = node.left }
        else if node.key < k { n = node.right }
        else { return n }
    }
    return tree_nil
}

/// The value of k, borrowed from the map, or None when k is not a key.
pub fn (m: OrderedMap[K, V]) get(k: K) -> borrow Option[V] {
    let n = m.find(k)
    if n == tree_nil { return None }
    let node = m.nodes.get(n) or panic("ordered map: index")
    return node.vals.get(0)
}

/// Whether k is a key.
pub fn (m: OrderedMap[K, V]) contains(k: K) -> bool {
    return m.find(k) != tree_nil
}

/// Runs f on the value of k, in place; false when k is absent.
pub fn (m: inout OrderedMap[K, V]) update(k: K, f: fn(inout V)) -> bool {
    let n = m.find(k)
    if n == tree_nil { return false }
    f(&m.nodes[n].vals[0])
    return true
}

/// Inserts init under k when k is absent, then runs f on the value of
/// k, in place. A key that is there keeps its value, and k and init
/// are dropped.
pub fn (m: inout OrderedMap[K, V]) upsert(k: own K, init: own V, f: fn(inout V)) {
    mut n = m.find(k)
    if n == tree_nil {
        // A new node is always the last of the list, wherever the
        // rotations link it.
        m.insert(k, init)
        n = m.nodes.len() - 1
    }
    f(&m.nodes[n].vals[0])
}

fn (m: OrderedMap[K, V]) height_of(n: size) -> int {
    if n == tree_nil { return 0 }
    let node = m.nodes.get(n) or panic("ordered map: index")
    return node.height
}

fn (m: inout OrderedMap[K, V]) refresh(n: size) {
    let hl = m.height_of(m.left_of(n))
    let hr = m.height_of(m.right_of(n))
    m.nodes[n].height = (if hl > hr { hl } else { hr }) + 1
}

fn (m: OrderedMap[K, V]) balance_of(n: size) -> int {
    let node = m.nodes.get(n) or panic("ordered map: index")
    return m.height_of(node.left) - m.height_of(node.right)
}

fn (m: OrderedMap[K, V]) left_of(n: size) -> size {
    let node = m.nodes.get(n) or panic("ordered map: index")
    return node.left
}

fn (m: OrderedMap[K, V]) right_of(n: size) -> size {
    let node = m.nodes.get(n) or panic("ordered map: index")
    return node.right
}

fn (m: inout OrderedMap[K, V]) rotate_right(n: size) -> size {
    let l = m.left_of(n)
    let lr = m.right_of(l)
    m.nodes[n].left = lr
    m.nodes[l].right = n
    m.refresh(n)
    m.refresh(l)
    return l
}

fn (m: inout OrderedMap[K, V]) rotate_left(n: size) -> size {
    let r = m.right_of(n)
    let rl = m.left_of(r)
    m.nodes[n].right = rl
    m.nodes[r].left = n
    m.refresh(n)
    m.refresh(r)
    return r
}

/// Restores the AVL invariant at n after a change below it.
fn (m: inout OrderedMap[K, V]) rebalance(n: size) -> size {
    m.refresh(n)
    let b = m.balance_of(n)
    if b > 1 {
        if m.balance_of(m.left_of(n)) < 0 {
            let nl = m.rotate_left(m.left_of(n))
            m.nodes[n].left = nl
        }
        return m.rotate_right(n)
    }
    if b < -1 {
        if m.balance_of(m.right_of(n)) > 0 {
            let nr = m.rotate_right(m.right_of(n))
            m.nodes[n].right = nr
        }
        return m.rotate_left(n)
    }
    return n
}

/// Inserts under n, returning the subtree's new root; a present key
/// takes the new value.
fn (m: inout OrderedMap[K, V]) insert_at(n: size, k: own K, v: own V) -> size {
    if n == tree_nil {
        mut vals = List[V]()
        vals.push(v)
        m.nodes.push(TreeNode[K, V]{ key: k, vals: vals, left: tree_nil, right: tree_nil, height: 1 })
        return m.nodes.len() - 1
    }
    let goes_left = { let node = m.nodes.get(n) or panic("ordered map: index"); k < node.key }
    let goes_right = { let node = m.nodes.get(n) or panic("ordered map: index"); node.key < k }
    if goes_left {
        let nl = m.insert_at(m.left_of(n), k, v)
        m.nodes[n].left = nl
    } else if goes_right {
        let nr = m.insert_at(m.right_of(n), k, v)
        m.nodes[n].right = nr
    } else {
        m.nodes[n].vals.clear()
        m.nodes[n].vals.push(v)
        return n
    }
    return m.rebalance(n)
}

/// Inserts k with v, replacing the value of a key already present.
pub fn (m: inout OrderedMap[K, V]) insert(k: own K, v: own V) {
    let r = m.insert_at(m.root, k, v)
    m.root = r
}

fn (m: OrderedMap[K, V]) min_of(n: size) -> size {
    mut cur = n
    while m.left_of(cur) != tree_nil { cur = m.left_of(cur) }
    return cur
}

/// Exchanges the keys and values of two nodes, leaving their places in
/// the tree as they are.
fn (m: inout OrderedMap[K, V]) swap_payloads(a: size, b: size) {
    let al = m.left_of(a)
    let ar = m.right_of(a)
    let ah = m.height_of(a)
    let bl = m.left_of(b)
    let br = m.right_of(b)
    let bh = m.height_of(b)
    m.nodes.swap(a, b)
    m.nodes[a].left = al
    m.nodes[a].right = ar
    m.nodes[a].height = ah
    m.nodes[b].left = bl
    m.nodes[b].right = br
    m.nodes[b].height = bh
}

/// Unlinks the node holding k under n, returning the subtree's new root
/// and leaving the node's index in m.dead.
fn (m: inout OrderedMap[K, V]) remove_at(n: size, k: K) -> size {
    if n == tree_nil { return tree_nil }
    let goes_left = { let node = m.nodes.get(n) or panic("ordered map: index"); k < node.key }
    let goes_right = { let node = m.nodes.get(n) or panic("ordered map: index"); node.key < k }
    if goes_left {
        let nl = m.remove_at(m.left_of(n), k)
        m.nodes[n].left = nl
        return m.rebalance(n)
    }
    if goes_right {
        let nr = m.remove_at(m.right_of(n), k)
        m.nodes[n].right = nr
        return m.rebalance(n)
    }
    let l = m.left_of(n)
    let r = m.right_of(n)
    if l == tree_nil || r == tree_nil {
        m.dead = n
        return if l == tree_nil { r } else { l }
    }
    // Two children: the successor's payload comes here, and the
    // successor's node, now holding k, leaves from the right subtree.
    let s = m.min_of(r)
    m.swap_payloads(n, s)
    let nr = m.remove_at(r, k)
    m.nodes[n].right = nr
    return m.rebalance(n)
}

/// Moves the node at index from to index to, keeping the tree linked.
fn (m: inout OrderedMap[K, V]) relocate(from: size, to: size) {
    if from == to { return }
    m.nodes.swap(from, to)
    if m.root == from {
        m.root = to
        return
    }
    mut n = m.root
    loop {
        let l = m.left_of(n)
        let r = m.right_of(n)
        if l == from {
            m.nodes[n].left = to
            return
        }
        if r == from {
            m.nodes[n].right = to
            return
        }
        let goes_left = {
            let node = m.nodes.get(n) or panic("ordered map: index")
            let moved = m.nodes.get(to) or panic("ordered map: index")
            moved.key < node.key
        }
        n = if goes_left { l } else { r }
    }
}

/// Removes k, returning its value.
pub fn (m: inout OrderedMap[K, V]) remove(k: K) -> Option[V] {
    if m.find(k) == tree_nil { return None }
    m.dead = tree_nil
    let r = m.remove_at(m.root, k)
    m.root = r
    let d = m.dead
    let v = m.nodes[d].vals.pop()
    let last = m.nodes.len() - 1
    m.relocate(last, d)
    discard m.nodes.pop()
    return v
}

/// The value of the smallest key.
pub fn (m: OrderedMap[K, V]) first() -> borrow Option[V] {
    if m.root == tree_nil { return None }
    let node = m.nodes.get(m.min_of(m.root)) or panic("ordered map: index")
    return node.vals.get(0)
}

/// The value of the largest key.
pub fn (m: OrderedMap[K, V]) last() -> borrow Option[V] {
    if m.root == tree_nil { return None }
    mut cur = m.root
    while m.right_of(cur) != tree_nil { cur = m.right_of(cur) }
    let node = m.nodes.get(cur) or panic("ordered map: index")
    return node.vals.get(0)
}

/// Calls f on every pair in key order.
pub fn (m: OrderedMap[K, V]) each(f: fn(K, V)) {
    mut stack = List[size]()
    mut n = m.root
    while n != tree_nil || stack.len() > 0 {
        while n != tree_nil {
            stack.push(n)
            n = m.left_of(n)
        }
        n = stack.pop() or panic("ordered map: stack")
        let node = m.nodes.get(n) or panic("ordered map: index")
        f(node.key, node.vals.get(0) or panic("ordered map: value"))
        n = node.right
    }
}

/// Calls f on every pair whose key is in [lo, hi), in key order.
pub fn (m: OrderedMap[K, V]) each_range(lo: K, hi: K, f: fn(K, V)) {
    mut stack = List[size]()
    mut n = m.root
    while n != tree_nil || stack.len() > 0 {
        while n != tree_nil {
            stack.push(n)
            let node = m.nodes.get(n) or panic("ordered map: index")
            n = if node.key < lo { tree_nil } else { node.left }
        }
        n = stack.pop() or panic("ordered map: stack")
        let node = m.nodes.get(n) or panic("ordered map: index")
        if !(node.key < lo) {
            if !(node.key < hi) { return }
            f(node.key, node.vals.get(0) or panic("ordered map: value"))
        }
        n = node.right
    }
}
