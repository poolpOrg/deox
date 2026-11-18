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
