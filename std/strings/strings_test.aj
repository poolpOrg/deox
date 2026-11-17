@test fn fields_splits_on_whitespace() {
    var it = fields("  one two\tthree\n")
    assert((it.next() or "") == "one", "first field")
    assert((it.next() or "") == "two", "second field")
    assert((it.next() or "") == "three", "third field")
    match it.next() {
        Some(x) => panic(f"extra field {x}")
        None    => {}
    }
}

@test fn split_and_join_round_trip() {
    let parts = split("a,b,,c", ",")
    assert(parts.len() == 4, "four parts including the empty one")
    assert(join(parts, ",") == "a,b,,c", "join restores the string")
    assert(split("", ",").len() == 1, "splitting the empty string gives one empty part")
}

@test fn searching() {
    assert(contains("hello world", "o w"), "contains")
    assert(!contains("hello", "z"), "not contains")
    assert((index("hello", "l") or 99) == 2, "index of first l")
    assert(starts_with("hello", "he") && ends_with("hello", "lo"), "affixes")
}

@test fn transforms() {
    assert(trim_space("  x  ") == "x", "trim")
    assert(replace("banana", "an", "AN") == "bANANa", "replace")
    assert(to_upper("abc1") == "ABC1" && to_lower("ABC1") == "abc1", "case")
    assert(repeat("ab", 3) == "ababab", "repeat")
}

@test fn parsing() -> Result[(), Error] {
    assert((parse_int("-42") or 0) == -42, "negative")
    assert((parse_int("007") or 0) == 7, "leading zeros")
    match parse_int("4x") {
        Some(v) => panic(f"parsed garbage as {v}")
        None    => {}
    }
    return Ok(())
}
