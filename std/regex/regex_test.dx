import "strings"

@test fn matches_and_finds() {
    let re = compile("(\\d+)-(\\d+)") or panic("compile")
    assert(re.is_match("tel 123-4567 ok") && !re.is_match("none"), "is_match")
    let m = re.find("tel 123-4567 ok") or panic("find")
    let (s, e) = m.span()
    assert(s == 4 && e == 12, "span")
    assert(m.text("tel 123-4567 ok") == "123-4567", "text")
    assert((m.group_text("tel 123-4567 ok", 1) or "") == "123" && (m.group_text("tel 123-4567 ok", 2) or "") == "4567", "groups")
    assert(re.group_count() == 2 && m.group_count() == 2, "group count")
    let later = re.find_from("1-2 and 3-4", 4) or panic("find_from")
    assert(later.text("1-2 and 3-4") == "3-4", "find_from skips the first")
}

@test fn find_all_replace_split() {
    let re = compile("a+") or panic("compile")
    let all = re.find_all("baaa caa d a")
    assert(all.len() == 3, "three runs")
    assert(re.replace("baaa caa d a", "-") == "b- c- d -", "replace")
    assert(re.replace_with("xaay", fn(m) => f"<{m.text("xaay")}>") == "x<aa>y", "replace_with")
    let parts = re.split("baaa caa d")
    assert(parts.len() == 3 && (parts.get(0) or "") == "b" && (parts.get(2) or "") == " d", "split")
    let empty = compile("x*") or panic("compile")
    assert(empty.find_all("ab").len() == 3, "empty matches advance")
    let none = compile("z") or panic("compile")
    assert(none.replace("abc", "-") == "abc" && none.split("abc").len() == 1, "no match leaves the text")
}

@test fn optional_groups_and_errors() {
    let re = compile("x(y)?z") or panic("compile")
    let m = re.find("xz") or panic("find")
    match m.group(1) {
        Some(_) => panic("group should be absent")
        None    => { }
    }
    let m2 = re.find("xyz") or panic("find")
    assert((m2.group_text("xyz", 1) or "") == "y", "present group")
    match compile("(ab") {
        Ok(_)  => panic("accepted")
        Err(e) => assert(e.message() == "regex: expected ) at offset 3", f"message: {e.message()}")
    }
}

fn compiles(pat: string) -> string {
    return match compile(pat) {
        Ok(_)  => "ok"
        Err(e) => e.message()
    }
}

// Compiles and matches on a task of its own, where the stack is the
// smallest there is.
fn match_on_a_task(pat: own string, text: own string, out: own chan string) {
    match compile(pat) {
        Ok(re) => match re.find(text) {
            Some(m) => out <- f"{re.is_match(text)} {m.text(text)}"
            None    => out <- f"{re.is_match(text)} -"
        }
        Err(e) => out <- e.message()
    }
}

fn on_a_task(pat: string, text: string) -> string {
    let out = chan string(1)
    spawn match_on_a_task(pat.copy(), text.copy(), out.copy())
    return <-out or "the task died"
}

@test fn nesting_is_limited_and_never_overflows_the_stack() {
    // Groups a hundred thousand deep were a stack overflow in the parser.
    assert(compiles(strings.repeat("(", 100000)) == "regex: nested deeper than 32 at offset 32", compiles(strings.repeat("(", 100000)))
    assert(compiles(strings.repeat("(", 100000) + "a" + strings.repeat(")", 100000)) == "regex: nested deeper than 32 at offset 32", "closed groups too")
    assert(compiles(strings.repeat("(a|", 5000) + "b" + strings.repeat(")", 5000)) == "regex: nested deeper than 32 at offset 96", "alternations in groups")
    // Repeats of repeats were one in the compiler.
    assert(compiles("a" + strings.repeat("*", 100000)) == "regex: nested deeper than 32 at offset 34", compiles("a" + strings.repeat("*", 100000)))
    assert(compiles(strings.repeat("(", 20) + "a" + strings.repeat("?", 14) + strings.repeat(")", 20)) == "regex: nested deeper than 32 at offset 34", "groups and repeats share the limit")
    match compile(strings.repeat("(", 33)) {
        Err(TooDeep(at, limit)) => assert(at == 32 && limit == max_nesting, "the error says where and what the limit is")
        _                       => panic("33 groups did not fail with TooDeep")
    }
    // At the limit, in the shape that costs the compiler most, on a
    // small stack: an alternation in a repeated group at every level.
    let deepest = strings.repeat("(c|d", max_nesting) + "a" + strings.repeat(")*e", max_nesting)
    let fits = strings.repeat("d", max_nesting) + "a" + strings.repeat("e", max_nesting)
    assert(on_a_task(deepest, "xx" + fits + "!") == "true " + fits, on_a_task(deepest, "xx" + fits + "!"))
    assert(on_a_task(strings.repeat("(", 32) + "ab" + strings.repeat(")", 32), "xaby") == "true ab", "32 groups")
    assert(on_a_task("a" + strings.repeat("?", 33) + "b", "ab") == "true ab", "33 stacked repeats are 32 deep")
    // The limit is on nesting, not on length.
    assert(on_a_task(strings.repeat("(a)?(b)*", 2000) + "c", "abc") == "true abc", "four thousand groups side by side")
    assert(compiles("(((a)))((b)(c(d)))") == "ok" && compiles("((a)") == "regex: expected ) at offset 4", "ordinary patterns are untouched")
}

@test fn long_patterns_match_without_recursion() {
    // Every alternative, optional piece and group is an instruction that
    // consumes nothing: a chain of them was once a chain of frames.
    assert(on_a_task(strings.repeat("a|", 50000) + "b", "xxb") == "true b", "fifty thousand alternatives")
    assert(on_a_task(strings.repeat("a?", 50000) + "b", "xxab") == "true ab", "fifty thousand optional bytes")
    assert(on_a_task(strings.repeat("()", 2000) + "b", "xxb") == "true b", "two thousand empty groups")
    assert(on_a_task("(x*)*y", "xxxy") == "true xxxy" && on_a_task("(a|b)*c", "abbac!") == "true abbac", "loops over loops")
    // Leftmost-first priority and the captures survive the change.
    let re = compile("(a|ab)(c|bcd)(d*)") or panic("compile")
    let m = re.find("abcd") or panic("find")
    assert(m.text("abcd") == "abcd" && (m.group_text("abcd", 1) or "") == "a" && (m.group_text("abcd", 2) or "") == "bcd" && (m.group_text("abcd", 3) or "?") == "", "the first alternative that leads to a match wins")
    let opt = compile("(a?)(a?)(a*)") or panic("compile")
    let m2 = opt.find("aaa") or panic("find")
    assert((m2.group_text("aaa", 1) or "") == "a" && (m2.group_text("aaa", 2) or "") == "a" && (m2.group_text("aaa", 3) or "") == "a", "greedy, group by group")
    let lazy = compile("(x|y)*(z)?") or panic("compile")
    let m3 = lazy.find("xyxw") or panic("find")
    assert(m3.text("xyxw") == "xyx" && (m3.group_text("xyxw", 1) or "") == "x", "a repeated group keeps its last round")
    match m3.group(2) {
        Some(_) => panic("a group that took no part has offsets")
        None    => { }
    }
}

fn hit(pat: string, s: string) -> bool {
    let re = compile(pat) or panic(f"compile {pat}")
    return re.is_match(s)
}

@test fn bracket_classes() {
    assert(hit("^[a-c]+$", "abcab") && !hit("^[a-c]+$", "abd"), "a range")
    assert(hit("^[^a-c]$", "d") && !hit("^[^a-c]$", "b"), "a negated class")
    assert(hit("^[]x]+$", "]x]") && hit("^[a-]+$", "a-a"), "] first and - last are themselves")
    assert(hit("^[\\d.]+$", "3.14") && !hit("^[\\d.]+$", "3,14"), "an escape beside a literal")
    assert(hit("^[\\D]$", "a") && !hit("^[\\D]$", "5"), "a negated escape is negated inside a class")
    assert(hit("^[\\W\\d]+$", "1 2-3") && !hit("^[\\W\\d]+$", "a"), "not a word byte, or a digit")
    assert(hit("^[\\S]+$", "ab") && !hit("^[\\S]+$", "a b"), "not a space")
    assert(hit("^[^\\D]+$", "42") && !hit("^[^\\D]+$", "4x"), "negated twice is the class itself")
    assert(hit("^[\\S]$", "\xff") && hit("^[\\D]$", "\x00"), "the complement reaches both ends of the byte range")
}

// find_all searches with one pair of thread lists and one step count
// for all its matches: each must be what a fresh search from the end
// of the one before finds, groups included, where matches are empty
// and where a search ends with threads still waiting.
fn same_one_by_one(pat: string, text: string) {
    let re = compile(pat) or panic("compile")
    let all = re.find_all(text)
    mut pos: size = 0
    mut n: size = 0
    while pos <= text.len() {
        let m = re.find_from(text, pos) or break
        let a = all.get(n) or panic("find_all stopped early")
        let (s, e) = a.span()
        assert(s == m.start && e == m.end, f"{pat}: span of match {n}")
        for g in 1..=re.group_count() {
            assert((a.group_text(text, g) or "-") == (m.group_text(text, g) or "-"), f"{pat}: group {g} of match {n}")
        }
        n += 1
        pos = if m.end > m.start { m.end } else { m.end + 1 }
    }
    assert(n == all.len(), f"{pat}: {all.len()} matches, {n} one by one")
}

@test fn find_all_is_find_from_repeated() {
    same_one_by_one("(a+)(b|c)?", "aab ac aaa a bca aabbc")
    same_one_by_one("(a*)(b|c)?", "aab ac aaa a bca aabbc")
    same_one_by_one("([a-z]+)([0-9]+)|_", "word1 word22_ _x3 9 end7")
}

// The skip to where a match can start must change nothing a search
// finds: every pattern here, run on every text, finds with the filter
// what it finds trying every position, spans and groups, from every
// offset, and is_match agrees.
fn same_unfiltered(pat: string, text: string) {
    let re = compile(pat) or panic("compile")
    mut plain = compile(pat) or panic("compile")
    plain.filter = false
    assert(re.is_match(text) == plain.is_match(text), f"{pat} on {text}: is_match")
    let a = re.find_all(text)
    let b = plain.find_all(text)
    assert(a.len() == b.len(), f"{pat} on {text}: {a.len()} matches, {b.len()} unfiltered")
    for i in 0..a.len() {
        let x = a.get(i) or panic("a")
        let y = b.get(i) or panic("b")
        assert(x.span() == y.span(), f"{pat} on {text}: span of match {i}")
        for g in 1..=re.group_count() {
            assert((x.group_text(text, g) or "-") == (y.group_text(text, g) or "-"), f"{pat} on {text}: group {g} of match {i}")
        }
    }
    for from in 0..=text.len() {
        let x = re.find_from(text, from)
        let y = plain.find_from(text, from)
        match x {
            Some(m) => {
                let n = y or panic(f"{pat} on {text}: from {from}, only the filter finds")
                assert(m.span() == n.span(), f"{pat} on {text}: from {from}")
            }
            None    => assert(y.is_none(), f"{pat} on {text}: from {from}, only unfiltered finds")
        }
    }
}

@test fn the_filter_finds_what_every_position_finds() {
    let pats = [
        "error: \\d+", "(ab)c", "a|ab", "ab*c", "aa+b", "[^x]y",        "\\d+-\\d+",         "(x|y)z", "(\\w+)@(\\w+)\\.com",
        "^ab",         "ab$",   "a*",   ".b",   "x?y",  "[a-c]+[0-9]+", "\xc3\xa9t\xc3\xa9", "abab",   "b(a)?c",
    ]
    let texts = [
        "",                      "ab",          "aab abc aaab", "error: 404 and error: x error: 7", "xy zy -y",                     "tel 555-0199 1-", "xz yz zz",
        "me@host.com you@x.com", "abab ababab", "aabaab",       "word1 word22 x",                   "\xc3\xa9t\xc3\xa9 et\xc3\xa9", "bc bac bxc",      "y",
    ]
    for p in pats {
        for t in texts { same_unfiltered(p, t) }
    }
}

@test fn the_filter_is_off_where_a_match_can_start_anywhere() {
    for p in ["a*", "^a", "$|b", ".x", "(a|)", "x?", "[\\s\\S]y"] {
        let re = compile(p) or panic("compile")
        assert(!re.filter, f"{p}: filtered")
    }
    let lit = compile("(err)or: \\d") or panic("compile")
    assert(lit.filter && lit.prefix == "error: ", "a prefix runs through a group")
    let alt = compile("ab|cd") or panic("compile")
    assert(alt.filter && alt.prefix == "" && alt.first[size(u8('a'))] && alt.first[size(u8('c'))] && !alt.first[size(u8('b'))], "the first bytes of an alternation")
}
