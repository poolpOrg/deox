// Shared state between tasks: a lock around a value, an atomic
// integer, and a wait group. Each is a handle to a counted cell:
// copy() hands another task the same cell, and waiting parks the task,
// never its worker thread. Channels remain the first choice (SPEC §6);
// these are for the counters and caches where a channel is too much.
//
//   let hits = sync.mutex(0)
//   hits.lock(fn(n) { n += 1 })
//   let wg = sync.wait_group()

/// A value behind a lock.
@builtin @shareable @copyable
pub struct Mutex[T] { }

/// Wraps v in a new lock. The value must be shareable: the lock is
/// handed to other tasks, and each of them reaches what it holds.
@builtin pub fn mutex[T: shareable](v: own T) -> Mutex[T]

/// Runs f with exclusive access to the value, waiting for the lock. A
/// lock that is released goes to whichever task takes it first, one
/// that was waiting or one that was not; a task that has waited a
/// millisecond is handed it ahead of the rest (SPEC §6.3).
@builtin pub fn (m: Mutex[T]) lock(f: fn(inout T))

/// Like lock, returning what f returns. A closure that returns nothing
/// is accepted here too; lock stays for a named function.
@builtin pub fn (m: Mutex[T]) get[U](f: fn(inout T) -> U) -> U

/// Replaces the value, returning the old one.
@builtin pub fn (m: Mutex[T]) swap(v: own T) -> T

/// An integer updated atomically, with sequential consistency.
@builtin @shareable @copyable
pub struct AtomicInt { }

/// A new atomic integer holding v.
@builtin pub fn atomic(v: int) -> AtomicInt
/// The current value.
@builtin pub fn (a: AtomicInt) load() -> int
/// Sets the value to v.
@builtin pub fn (a: AtomicInt) store(v: int)
/// Adds d and returns the new value.
@builtin pub fn (a: AtomicInt) add(d: int) -> int
/// Stores desired if the value is expected; whether it did.
@builtin pub fn (a: AtomicInt) compare_swap(expected: int, desired: int) -> bool

/// A count of outstanding work: add before starting it, done when it
/// ends, wait until the count is zero.
@builtin @shareable @copyable
pub struct WaitGroup { }

/// A new wait group with a count of zero.
@builtin pub fn wait_group() -> WaitGroup
/// Adds n, which may be negative, to the count, and wakes the waiting
/// tasks when it reaches zero. Panics if the count goes below zero.
@builtin pub fn (w: WaitGroup) add(n: int)
/// Takes one off the count: add(-1).
@builtin pub fn (w: WaitGroup) done()
/// Parks the task until the count is zero; returns at once when it
/// already is. Any number of tasks may wait.
@builtin pub fn (w: WaitGroup) wait()
