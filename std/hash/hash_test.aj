@test fn fnv_vectors() {
    assert(fnv64("") == 0xcbf29ce484222325, f"{fnv64(""):x}")
    assert(fnv64("a") == 0xaf63dc4c8601ec8c, f"{fnv64("a"):x}")
    assert(fnv64("foobar") == 0x85944171f73967e8, f"{fnv64("foobar"):x}")
}

@test fn of_agrees_with_equality() {
    assert(of(42) == of(42) && of("x") == of("x"), "equal values hash equally")
    assert(of(1) != of(2) || of("a") != of("b"), "different values usually differ")
    let p = (1, "one")
    assert(of(p) == of((1, "one")), "tuples")
}
