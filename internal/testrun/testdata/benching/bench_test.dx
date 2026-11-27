import "strings"

@test fn passes() {
    assert(strings.repeat("a", 3) == "aaa", "repeat")
}

@bench fn repeats(n: int) {
    for _ in 0..n { discard strings.repeat("ab", 64) }
}
