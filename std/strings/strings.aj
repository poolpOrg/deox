/// Lazily iterates the whitespace-separated fields of a string. Each field
/// is a substring sharing the original buffer (SPEC §5.2).
@builtin @shareable @copyable
pub struct Fields { }

@builtin pub fn fields(s: string) -> Fields
@builtin pub fn (it: inout Fields) next() -> Option[string]
