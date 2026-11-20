// A window on the runtime: its memory management, for tests and for
// programs that want reference cycles collected at a moment they choose,
// and its profiler and task dump, for a program that wants to look at
// itself while it runs (SPEC §10).
//
//   runtime.collect_cycles()
//   let n = runtime.live_boxes()
//
//   runtime.start_cpu_profile("cpu.prof")?
//   serve_for_a_while()
//   runtime.stop_cpu_profile()?          // then: aljuna prof cpu.prof
//
//   runtime.dump_tasks()                 // every task and its stack, on stderr
//
// A whole run is profiled without touching the program, through the
// environment: ALJUNA_CPUPROFILE=FILE and ALJUNA_MEMPROFILE=FILE write
// their profiles when the program ends, and SIGQUIT dumps the tasks.

import "io"

/// Collects reference cycles left by this task now, instead of at the
/// runtime's next threshold (SPEC §2.4).
@builtin pub fn collect_cycles()

/// The number of ref boxes currently alive in the program. For tests.
@builtin pub fn live_boxes() -> size

/// The bytes left on the stack this task is running on before a call
/// would be refused as a stack overflow: what a recursion may still
/// use, less a little for the frames between here and its deepest
/// call. It is the answer for this build: one with a sanitizer or
/// without optimisation spends more stack on each call, so a depth
/// that is safe is the room divided by what one level is seen to cost,
/// not a number that held elsewhere.
@builtin pub fn stack_remaining() -> size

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

/// Starts sampling where the program spends its CPU time, into the
/// file at path, which is created at once. A timer interrupts each
/// thread a hundred times a second of the CPU time it uses
/// (ALJUNA_CPUPROFILE_HZ changes the rate) and the stack found there is
/// counted; a task that waits uses no CPU time and is not sampled. The
/// profile is written by stop_cpu_profile, or when the program ends,
/// in pprof's format: `aljuna prof FILE` and `go tool pprof FILE` read
/// it. A program built with `aljuna build -profile` or `-g` records
/// whole stacks; any other records the function each sample was in and
/// the task's entry function, nothing between. An error when a profile
/// is already being taken or the file cannot be created.
@builtin pub fn start_cpu_profile(path: string) -> Result[(), io.Error]

/// Stops the sampling start_cpu_profile began and writes the profile.
/// Nothing, and no error, when none was being taken.
@builtin pub fn stop_cpu_profile() -> Result[(), io.Error]

/// Writes the heap profile as it stands to the file at path: for every
/// place that allocates, what it has allocated since the program began
/// (alloc_space, alloc_objects) and what of that is still in use
/// (inuse_space, inuse_objects). The program must have been started
/// with ALJUNA_MEMPROFILE set, which is what turns the recording on
/// (it also names the file the profile is written to when the program
/// ends); without it this is an error. One allocation in about every
/// 512 KiB allocated is recorded (ALJUNA_MEMPROFILE_RATE, in bytes;
/// 1 records every one) and the numbers are scaled to estimate them
/// all.
@builtin pub fn write_heap_profile(path: string) -> Result[(), io.Error]

/// Prints every task to standard error: whether it is running (and on
/// which worker), runnable, in a foreign call, or parked, and then on
/// what (a channel send or receive, a select, a timer, a descriptor, a
/// WaitGroup, a mutex), with its stack. The program is stopped for the
/// instant the stacks are read and carries on. SIGQUIT does the same
/// from outside; ALJUNA_TASKDUMP names another signal (USR1, USR2 or a
/// number), or 0 for none.
@builtin pub fn dump_tasks()
