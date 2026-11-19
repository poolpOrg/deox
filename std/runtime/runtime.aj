// A window on the runtime's memory management, for tests and for
// programs that want reference cycles collected at a moment they choose.
//
//   runtime.collect_cycles()
//   let n = runtime.live_boxes()

/// Collects reference cycles left by this task now, instead of at the
/// runtime's next threshold (SPEC §2.4).
@builtin pub fn collect_cycles()

/// The number of ref boxes currently alive in the program. For tests.
@builtin pub fn live_boxes() -> size

/// Runs f on a fresh stack of at least bytes. A task's stack has a
/// fixed size (256 KiB by default, 8 MiB for the main task; SPEC §6.1),
/// so a deep recursion asks for its room here:
/// `runtime.with_stack(64 << 20, fn() { walk(tree, &out) })`. The size
/// is rounded up to a power of two and is never less than the default;
/// it is address space, committed as it is touched and given back when
/// f returns. f borrows what it captures and may do anything a task
/// may, waiting on a channel included; running out of the new stack is
/// the same panic as running out of any other.
@builtin pub fn with_stack(bytes: size, f: fn())

/// Like with_stack, returning what f returns. A closure that returns
/// nothing is accepted here too, as a `fn() -> ()`; with_stack stays
/// for a named function of type `fn()`.
@builtin pub fn with_stack_get[T](bytes: size, f: fn() -> T) -> T
