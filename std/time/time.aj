/// Monotonic nanoseconds since an arbitrary start; subtract two readings.
@builtin pub fn now() -> int
/// Nanoseconds since the Unix epoch, from the wall clock.
@builtin pub fn unix_nanos() -> int
/// Parks the task for ms milliseconds; other tasks keep running.
@builtin pub fn sleep(ms: int)

pub fn millis(ns: int) -> int { return ns / 1000000 }
