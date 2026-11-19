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
