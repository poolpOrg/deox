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
