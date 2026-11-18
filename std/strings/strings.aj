/// Lazily iterates the whitespace-separated fields of a string. Each field
/// is a substring sharing the original buffer (SPEC §5.2).
@builtin @shareable @copyable
pub struct Fields { }

@builtin pub fn fields(s: string) -> Fields
@builtin pub fn (it: inout Fields) next() -> Option[string]

/// The byte offset of the first occurrence of sub in s.
@builtin pub fn index(s: string, sub: string) -> Option[size]
@builtin pub fn contains(s: string, sub: string) -> bool
/// The position of the last occurrence of sub in s.
@builtin pub fn last_index(s: string, sub: string) -> Option[size]
@builtin pub fn starts_with(s: string, prefix: string) -> bool

@builtin pub fn ends_with(s: string, suffix: string) -> bool
/// The pieces of s between occurrences of sep; an empty sep splits bytes.
@builtin pub fn split(s: string, sep: string) -> List[string]
/// parts joined with sep between them.
@builtin pub fn join(parts: List[string], sep: string) -> string
/// s without leading and trailing ASCII whitespace.
@builtin pub fn trim_space(s: string) -> string
/// s with every occurrence of old replaced by new.
@builtin pub fn replace(s: string, old: string, new: string) -> string
/// ASCII case changes; other bytes pass through.
@builtin pub fn to_upper(s: string) -> string
@builtin pub fn to_lower(s: string) -> string
/// s repeated n times.
@builtin pub fn repeat(s: string, n: size) -> string
/// A decimal integer with an optional sign, or None.
@builtin pub fn parse_int(s: string) -> Option[int]
/// An integer in a base from 2 to 36, with an optional sign and
/// underscores between digits; base 0 reads a 0x, 0o or 0b prefix and
/// is otherwise 10.
@builtin pub fn parse_int_base(s: string, base: int) -> Option[int]
/// A float in the usual syntax, including exponents, inf and nan; the
/// whole string must be the number.
@builtin pub fn parse_float(s: string) -> Option[f64]
