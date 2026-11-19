// Tests are not documentation: nothing here is in the output.

/// Not shown.
pub fn only_in_tests() -> int {
    return 1
}

@test fn origin_is_zero() {
    assert(origin().is_origin(), "origin")
}
