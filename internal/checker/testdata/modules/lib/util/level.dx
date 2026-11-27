/// May grow: other packages match it with a wildcard arm.
@nonexhaustive
pub enum Level {
    Low
    High
}

/// The package that declares it sees every variant.
pub fn rank(l: Level) -> int {
    return match l {
        Low  => 0
        High => 1
    }
}

/// The declaring package may number its own variants.
pub fn code(l: Level) -> u8 {
    return u8(l)
}
