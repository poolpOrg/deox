// Cancellation and deadlines for a tree of tasks. A Context is done
// when it is cancelled, when its deadline passes, or when its parent
// is done; a task selects on done() to find out. A Context copies and
// crosses tasks: every copy is the same context.
//
//   let ctx = context.with_timeout(context.background(), time.seconds(5))
//   select { case <-ctx.done(): return }
//   ctx.cancel()
import "sync"
import "time"

/// Why a context is done.
pub enum Error {
    /// cancel() was called on the context or on one of its ancestors.
    Cancelled
    /// The deadline of the context, or of an ancestor, passed.
    DeadlineExceeded
}

/// The reason as text: "context cancelled" or "context deadline
/// exceeded".
pub fn (e: Error) message() -> string {
    return match e {
        Cancelled        => "context cancelled"
        DeadlineExceeded => "context deadline exceeded"
    }
}

/// One node of the tree. A copy is the same context, not a child: make
/// children with with_cancel, with_deadline and with_timeout.
pub struct Context {
    done_ch: chan ()
    state: sync.AtomicInt
    deadline_ns: int
}

fn fresh(deadline_ns: int) -> Context {
    return Context{ done_ch: chan ()(1), state: sync.atomic(0), deadline_ns: deadline_ns }
}

/// A context that is never done on its own: the root of a tree.
pub fn background() -> Context {
    return fresh(0)
}

/// The channel that closes when the context is done: a select arm.
pub fn (c: Context) done() -> chan () {
    return c.done_ch.copy()
}

/// Whether the context is done, without waiting.
pub fn (c: Context) is_done() -> bool {
    return c.state.load() != 0
}

/// Why the context is done, or None while it is not.
pub fn (c: Context) err() -> Option[Error] {
    return match c.state.load() {
        1 => Some(Error.Cancelled)
        2 => Some(Error.DeadlineExceeded)
        _ => None
    }
}

/// The deadline as Unix nanoseconds, if one is set.
pub fn (c: Context) deadline() -> Option[int] {
    if c.deadline_ns == 0 { return None }
    return Some(c.deadline_ns)
}

/// How long until the deadline; None without one, zero once past.
pub fn (c: Context) remaining() -> Option[time.Duration] {
    if c.deadline_ns == 0 { return None }
    let left = c.deadline_ns - time.unix_nanos()
    return Some(time.nanoseconds(if left < 0 { 0 } else { left }))
}

// finish marks the context done for reason, once: the first caller
// closes the channel and the rest find it closed.
fn (c: Context) finish(reason: int) {
    if c.state.compare_swap(0, reason) { close(c.done_ch) }
}

/// Marks the context done as Cancelled; later calls do nothing. Every
/// child becomes done too.
pub fn (c: Context) cancel() {
    c.finish(1)
}

// propagate finishes child when parent is done, with parent's reason,
// and ends when child is done first.
fn propagate(parent: own Context, child: own Context) {
    select {
        case <-parent.done(): child.finish(parent.state.load())
        case <-child.done():  { }
    }
}

// expire finishes child as DeadlineExceeded when the deadline passes,
// unless child is done first.
fn expire(child: own Context, d: time.Duration) {
    // Nothing is left asleep until the deadline when the child is done
    // before it: a request that ends in a millisecond does not hold a
    // task for its thirty-second timeout.
    if time.sleep_or(d, child.done_ch) { child.finish(2) }
}

/// A child that is done when parent is, or when cancel() is called on
/// it; its deadline is the parent's.
pub fn with_cancel(parent: Context) -> Context {
    let child = fresh(parent.deadline_ns)
    if parent.is_done() {
        child.finish(parent.state.load())
        return child
    }
    spawn propagate(parent.copy(), child.copy())
    return child
}

/// A child that is also done once the Unix time in nanoseconds at_ns
/// passes; an earlier deadline of the parent's stands.
pub fn with_deadline(parent: Context, at_ns: int) -> Context {
    var at = at_ns
    if parent.deadline_ns != 0 && parent.deadline_ns < at { at = parent.deadline_ns }
    var child = with_cancel(parent)
    child.deadline_ns = at
    if child.is_done() { return child }
    let left = at - time.unix_nanos()
    if left <= 0 {
        child.finish(2)
        return child
    }
    spawn expire(child.copy(), time.nanoseconds(left))
    return child
}

/// A child that is also done once d has passed.
pub fn with_timeout(parent: Context, d: time.Duration) -> Context {
    return with_deadline(parent, time.unix_nanos() + d.nanos())
}
