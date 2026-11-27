@test fn fields_splits_on_whitespace() {
    mut it = fields("  one two\tthree\n")
    assert((it.next() or "") == "one", "first field")
    assert((it.next() or "") == "two", "second field")
    assert((it.next() or "") == "three", "third field")
    match it.next() {
        Some(x) => panic(f"extra field {x}")
        None    => { }
    }
}

// The third field of a text that only this function holds.
fn third_field(n: size) -> string {
    let text = repeat("alpha beta gamma delta\n", n)
    mut it = fields(text)
    discard it.next()
    discard it.next()
    return it.next() or ""
}

@test fn a_field_outlives_the_string_it_shares() {
    // A field is a view into the text's buffer, not a copy of its
    // bytes; it holds the buffer, so it is still good when the text
    // and the iterator are gone.
    let f = third_field(50000)
    assert(f == "gamma" && f.len() == 5 && f[4] == 'a', f)
    let b = to_bytes(third_field(3))
    assert(from_bytes(b) == "gamma" && b.len() == 5, "and so is a bytes view of one")
    mut n = 0
    for _ in fields(repeat("a b ", 1000)) { n += 1 }
    assert(n == 2000, "discarded fields are still counted")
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
        None    => { }
    }
    return Ok(())
}

// The position of sub in s as an int, -1 when absent.
fn at(s: string, sub: string) -> int {
    return match index(s, sub) {
        Some(i) => int(i)
        None    => -1
    }
}

@test fn search_across_blocks() {
    // Needles and matches placed around the sixteen-byte block boundary
    // of the vectorised search, and a needle longer than a block.
    let s = "abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz"
    assert(at(s, "a") == 0, "first byte")
    assert(at(s, "9") == 35, "single byte in the second block")
    assert(at(s, "op") == 14, "pair inside a block")
    assert(at(s, "pq") == 15, "pair across the boundary")
    assert(at(s, "9abc") == 35, "across the second boundary")
    assert(at(s, "uvwxyz0") == 20, "spanning a boundary")
    assert(at(s, "klmnopqrstuvwxyz0123456789abcdef") == 10, "longer than a block")
    assert(at(s, "yz") == 24, "first of two occurrences")
    assert(at(s, "zz") == -1, "absent with a present first and last byte")
    assert(at(s, "0123456789abcdefghijklmnopqrstuvwxyzz") == -1, "absent and long")
    assert(at(s, s) == 0, "the whole string")
    assert(contains(s, "6789abcdefghijklmnopqrstuvwxyz"), "tail match")
    assert(at("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaab", "aab") == 32, "repeated first byte")
    assert(to_upper("hello, world! abcdefghijklmnopqrstuvwxyz{`") == "HELLO, WORLD! ABCDEFGHIJKLMNOPQRSTUVWXYZ{`", "upper across a block")
    assert(to_lower("HELLO, WORLD! ABCDEFGHIJKLMNOPQRSTUVWXYZ@[") == "hello, world! abcdefghijklmnopqrstuvwxyz@[", "lower across a block")
}

@test fn last_index_finds_the_final_match() {
    assert((last_index("a/b/c", "/") or 99) == 3, "last slash")
    assert((last_index("abc", "z") or 99) == 99, "no match")
    assert((last_index("aaa", "aa") or 99) == 1, "overlapping")
    assert((last_index("", "") or 99) == 0, "empty in empty")
}

@test fn parsing_numbers() {
    assert((parse_int_base("ff", 16) or 0) == 255 && (parse_int_base("-101", 2) or 0) == -5, "bases")
    assert((parse_int_base("0x1_000", 0) or 0) == 4096 && (parse_int_base("0o17", 0) or 0) == 15 && (parse_int_base("42", 0) or 0) == 42, "prefixes")
    assert((parse_int_base("zz", 36) or 0) == 1295, "base 36")
    assert((parse_int_base("12", 1) or -1) == -1 && (parse_int_base("", 10) or -1) == -1 && (parse_int_base("1a", 10) or -1) == -1, "refusals")
    assert((parse_float("2.5") or 0.0) == 2.5 && (parse_float("-1e3") or 0.0) == -1000.0 && (parse_float("7") or 0.0) == 7.0, "floats")
    assert((parse_float("x") or -1.0) == -1.0 && (parse_float("1.5 ") or -1.0) == -1.0 && (parse_float("") or -1.0) == -1.0, "float refusals")
    // No limit on the spelling: six hundred digits are still a number.
    assert((parse_float("1" + repeat("0", 600) + "e-600") or 0.0) == 1.0 && (parse_float("0." + repeat("0", 600) + "1e601") or 0.0) == 1.0, "long floats")
    assert((parse_float(repeat("1", 600) + "x") or -1.0) == -1.0, "a long refusal")
    let big = f"{3.14159:.2f} {255:x} {7:04} {1.5e10:e}"
    assert(big == "3.14 ff 0007 1.500000e+10", f"formatted {big}")
}

@test fn runes_decode_and_encode() {
    mut it = runes("aé😀\xff!")
    assert((it.next() or ' ') == 'a' && (it.next() or ' ') == 'é' && (it.next() or ' ') == rune(0x1F600), "decoded runes")
    assert((it.next() or ' ') == rune(0xFFFD) && (it.next() or ' ') == '!', "invalid byte becomes U+FFFD")
    assert(rune_count("aé😀") == 3 && rune_len('😀') == 4 && rune_len('é') == 2 && rune_len('a') == 1, "counts and lengths")
    mut rs = List[rune]()
    rs.push('o')
    rs.push('k')
    assert(from_runes(rs) == "ok", "from_runes")
    assert(reverse("abé") == "éba", "reverse by rune")
    assert(u32('A') == 65 && rune(66) == 'B' && int('é') == 233, "rune conversions")
}

@test fn rune_classes() {
    assert(is_space(' ') && is_space('\n') && !is_space('x'), "space")
    assert(is_digit('7') && !is_digit('x'), "digit")
    assert(is_upper('Q') && is_upper('É') && !is_upper('q'), "upper")
    assert(is_lower('q') && is_lower('é') && !is_lower('Q'), "lower")
    assert(is_alpha('é') && is_alnum('9') && !is_alnum('-') && is_punct('-'), "alpha, alnum, punct")
    assert(rune_upper('é') == 'É' && rune_lower('É') == 'é' && rune_upper('1') == '1', "case maps")
}

@test fn rune_classes_beyond_latin_1() {
    assert(is_space(rune(0x3000)) && is_space(rune(0xA0)) && !is_space(rune(0x200B)), "space")
    assert(is_digit(rune(0x663)) && !is_digit('½'), "digit")
    assert(is_upper('Я') && is_lower('я') && is_upper('Σ') && !is_upper('σ') && !is_lower('中'), "upper and lower")
    assert(is_alpha('中') && is_alpha('λ') && is_alpha(rune(0x10428)) && !is_alpha('×') && is_alnum(rune(0x663)), "alpha and alnum")
    assert(is_punct('+') && is_punct('!') && is_punct('¿') && is_punct('€') && is_punct(rune(0x3002)) && !is_punct('é') && !is_punct(' '), "punctuation and symbols")
    assert(rune_upper('я') == 'Я' && rune_lower('Σ') == 'σ' && u32(rune_upper('ÿ')) == 0x178 && rune_upper('ß') == 'ß', "case maps")
    assert(u32(rune_lower(rune(0x10400))) == 0x10428 && u32(rune_upper(rune(0xAB70))) == 0x13A0, "outside the BMP and Cherokee")
}

@test fn case_of_strings_beyond_ascii() {
    assert(to_upper("hello, wörld") == "HELLO, WÖRLD" && to_lower("HELLO, WÖRLD") == "hello, wörld", "Latin-1")
    assert(to_upper("привет, мир") == "ПРИВЕТ, МИР" && to_lower("ΚΑΛΗΜΈΡΑ") == "καλημέρα", "Cyrillic and Greek")
    assert(to_upper("straße") == "STRASSE" && to_lower("İ") == "i" && to_upper("ı") == "I", "sharp s and the Turkish letters")
    // A non-ASCII byte in the sixteen-byte blocks, in the tail after
    // them, and nowhere.
    assert(to_upper("abcdefghijklmnopqrstuvwxyzé0123456789abcdef") == "ABCDEFGHIJKLMNOPQRSTUVWXYZÉ0123456789ABCDEF", "in a later block")
    assert(to_upper("abcdefghijklmnopqrsé") == "ABCDEFGHIJKLMNOPQRSÉ" && to_lower("É") == "é", "in the tail")
    assert(to_upper("abcdefghijklmnopqrs") == "ABCDEFGHIJKLMNOPQRS" && to_upper("") == "" && to_lower("") == "", "all ASCII")
    assert(to_upper("a\xffb") == "A\xffB" && to_lower("A\xc3") == "a\xc3", "bytes that are not UTF-8 pass through")
    let up = to_upper
    assert(up("é") == "É", "as a function value")
}

@test fn trims_lines_counts_pads() {
    assert(trim("xxhixx", "x") == "hi" && trim_left("xxhi", "x") == "hi" && trim_right("hixx", "x") == "hi", "trim by cutset")
    assert(trim_prefix("prefix-body", "prefix-") == "body" && trim_suffix("body.txt", ".txt") == "body" && trim_prefix("a", "b") == "a", "prefix and suffix")
    let ls = lines("one\r\ntwo\nthree\n")
    assert(ls.len() == 3 && (ls.get(0) or "") == "one" && (ls.get(2) or "") == "three", "lines")
    assert(count("banana", "an") == 2 && count("aaa", "aa") == 1, "count")
    let parts = split_n("a,b,c,d", ",", 2)
    assert(parts.len() == 2 && (parts.get(1) or "") == "b,c,d", "split_n")
    assert(pad_left("é", 3, "-") == "--é" && pad_right("ab", 4, ".") == "ab..", "padding by runes")
}

// The pieces of a list between bars, with their number in front.
fn bars(l: List[string]) -> string {
    return f"{l.len()}:{join(l, "|")}"
}

@test fn empty_separator_splits_bytes() {
    assert(bars(split("abcd", "")) == "4:a|b|c|d", bars(split("abcd", "")))
    assert(bars(split("a", "")) == "1:a" && bars(split("", "")) == "0:", "one byte and none")
    // Bytes, not runes: é is two pieces, and joining them restores it.
    let e = split("é!", "")
    assert(e.len() == 3 && (e.get(0) or "") == "\xc3" && join(e, "") == "é!", "a rune is cut into its bytes")
    assert(bars(split_n("abc", "", 3)) == "3:a|b|c", bars(split_n("abc", "", 3)))
    assert(bars(split_n("abc", "", 2)) == "2:a|bc" && bars(split_n("abc", "", 1)) == "1:abc", "split_n keeps the rest")
    assert(bars(split_n("abc", "", 9)) == "3:a|b|c" && bars(split_n("", "", 3)) == "0:", "more pieces asked than bytes")
    assert(split_n("abc", "", 0).len() == 0 && split_n("abc", ",", 0).len() == 0, "no pieces asked")
    // What split_n gives with room for every piece is what split gives.
    assert(bars(split_n("a,b,,c,", ",", 99)) == bars(split("a,b,,c,", ",")), "split_n agrees with split")
    assert(bars(split_n("", ",", 3)) == "1:" && bars(split("a,", ",")) == "2:a|", "empty pieces with a separator")
    assert(bars(split("abab", "ab")) == "3:||" && bars(split("abc", "abc")) == "2:|", "separators only")
}

@test fn empty_needle_occurs_at_every_offset() {
    assert((index("abc", "") or 99) == 0 && (index("", "") or 99) == 0, "index")
    assert((last_index("abc", "") or 99) == 3 && (last_index("", "") or 99) == 0, "last_index")
    assert(contains("abc", "") && contains("", "") && !contains("", "a"), "contains")
    assert(starts_with("abc", "") && ends_with("abc", "") && starts_with("", "") && ends_with("", ""), "affixes")
    assert(count("abc", "") == 4 && count("", "") == 1 && count("", "a") == 0, "count")
    assert(replace("abc", "", "-") == "-a-b-c-" && replace("", "", "-") == "-" && replace("abc", "", "") == "abc", "replace")
    // count is the number of replacements replace makes.
    assert(replace("abc", "", "-").len() == 3 + count("abc", ""), "count and replace agree")
    assert(replace("", "a", "b") == "" && replace("aaa", "a", "") == "" && replace("aaa", "aa", "b") == "ba", "replace with a needle")
    assert(trim_prefix("abc", "") == "abc" && trim_suffix("abc", "") == "abc", "empty affix removes nothing")
    assert(trim_prefix("", "") == "" && trim_suffix("", "") == "" && trim_prefix("", "a") == "" && trim_suffix("", "a") == "", "empty string")
    assert(trim_prefix("aaa", "a") == "aa" && trim_suffix("abc", "abc") == "", "one removal, and the whole string")
}

@test fn bytes_round_trip() {
    let b = to_bytes("ab") + to_bytes("c")
    assert(b.len() == 3 && b[1] == 98 && from_bytes(b) == "abc", "bytes concat and back")
    assert(to_bytes("a") < to_bytes("b") && to_bytes("x") == to_bytes("x"), "bytes compare")
}

@test fn common_prefix_counts_equal_bytes() {
    assert(common_prefix("", "") == 0 && common_prefix("abc", "") == 0 && common_prefix("abc", "abd") == 2, "short ones")
    let a = repeat("0123456789", 5)
    for k in 0..size(50) {
        let b = a[..k] + "x" + a[k + 1..]
        assert(common_prefix(a, b) == k && common_prefix(b, a) == k, f"differ at {k}")
        assert(common_prefix(a[..k], a) == k, f"a prefix {k} long")
        assert(common_prefix(a[k..], a[k..]) == 50 - k, f"the same tail from {k}")
    }
}

@bench fn split_and_join(n: int) {
    let line = repeat("alpha,beta,gamma,", 20)
    for _ in 0..n { discard join(split(line, ","), ";") }
}
