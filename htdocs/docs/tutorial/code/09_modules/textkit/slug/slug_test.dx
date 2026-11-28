import "strings"

@test fn plain_words() {
    assert(make("Hello, World!") == "hello-world", make("Hello, World!"))
    assert(make("  a  b  ") == "a-b", "spaces at the ends")
    assert(make("") == "", "empty")
}

@test fn is_bounded() {
    let long = strings.repeat("ab ", 100)
    assert(make(long).len() <= max_len, "longer than max_len")
}

@bench fn make_short(n: int) {
    for _ in 0..n { discard make("The Quick Brown Fox") }
}
