// Shared state between tasks: a lock around a value, an atomic
// integer, and a wait group. Each is a handle to a counted cell:
// copy() hands another task the same cell, and waiting parks the task,
// never its worker thread. Channels remain the first choice (SPEC §6);
// these are for the counters and caches where a channel is too much.

/// A value behind a lock.
@builtin @shareable @copyable
pub struct Mutex[T] { }

/// Wraps v in a new lock.
@builtin pub fn mutex[T](v: own T) -> Mutex[T]

/// Runs f with exclusive access to the value, waiting for the lock.
@builtin pub fn (m: Mutex[T]) lock(f: fn(inout T))

/// Like lock, returning what f returns.
@builtin pub fn (m: Mutex[T]) get[U](f: fn(inout T) -> U) -> U

/// Replaces the value, returning the old one.
@builtin pub fn (m: Mutex[T]) swap(v: own T) -> T

/// An integer updated atomically, with sequential consistency.
@builtin @shareable @copyable
pub struct AtomicInt { }

@builtin pub fn atomic(v: int) -> AtomicInt
@builtin pub fn (a: AtomicInt) load() -> int
@builtin pub fn (a: AtomicInt) store(v: int)
/// Adds d and returns the new value.
@builtin pub fn (a: AtomicInt) add(d: int) -> int
/// Stores desired if the value is expected; whether it did.
@builtin pub fn (a: AtomicInt) compare_swap(expected: int, desired: int) -> bool

/// A count of outstanding work: add before starting it, done when it
/// ends, wait until the count is zero.
@builtin @shareable @copyable
pub struct WaitGroup { }

@builtin pub fn wait_group() -> WaitGroup
@builtin pub fn (w: WaitGroup) add(n: int)
@builtin pub fn (w: WaitGroup) done()
@builtin pub fn (w: WaitGroup) wait()
