/// Lazily iterates the whitespace-separated fields of a string. Each field
/// is a substring sharing the original buffer (SPEC §5.2).
@builtin @shareable @copyable
pub struct Fields { }

@builtin pub fn fields(s: string) -> Fields
@builtin pub fn (it: inout Fields) next() -> Option[string]

/// The byte offset of the first occurrence of sub in s.
@builtin pub fn index(s: string, sub: string) -> Option[size]
@builtin pub fn contains(s: string, sub: string) -> bool
@builtin pub fn starts_with(s: string, prefix: string) -> bool
