// Hashing: FNV-1a over bytes, and the runtime's own hash of any value
// a Map can key on.

/// FNV-1a, 64 bits, over the bytes of s.
@builtin pub fn fnv64(s: string) -> u64

/// The hash a Map would use for x. Equal values hash equally; the
/// value is stable within one build, not across builds.
@builtin pub fn of[T](x: T) -> u64
