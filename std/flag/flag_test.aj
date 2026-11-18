import "time"

fn sample() -> Flags {
    var f = set("tool", "does a thing")
    f.bool("verbose", "v", "say more")
    f.int("jobs", "j", 4, "parallel jobs")
    f.string("name", "", "world", "who to greet")
    f.float("ratio", "", 0.5, "a number")
    f.duration("wait", "w", 2 * time.second, "how long")
    return f
}

fn args(parts: List[string]) -> List[string] {
    var out = List[string]()
    out.push("tool")
    for p in parts { out.push(p.copy()) }
    return out
}

@test fn defaults_and_long_flags() {
    var f = sample()
    var a = List[string]()
    a.push("--verbose")
    a.push("--jobs=8")
    a.push("--name")
    a.push("bob")
    a.push("in.txt")
    match f.parse(args(a)) {
        Ok(_)  => { }
        Err(e) => panic(e.message())
    }
    assert(f.get_bool("verbose") && f.get_int("jobs") == 8 && f.get_string("name") == "bob", "given values")
    assert(f.get_float("ratio") == 0.5 && f.get_duration("wait") == 2 * time.second, "defaults")
    assert(f.rest().len() == 1 && (f.rest().get(0) or "") == "in.txt", "positional")
}

@test fn short_flags_and_double_dash() {
    var f = sample()
    var a = List[string]()
    a.push("-j")
    a.push("2")
    a.push("-w")
    a.push("1h30m")
    a.push("--verbose=false")
    a.push("--")
    a.push("--not-a-flag")
    a.push("-")
    match f.parse(args(a)) {
        Ok(_)  => { }
        Err(e) => panic(e.message())
    }
    assert(f.get_int("jobs") == 2 && f.get_duration("wait") == 90 * time.minute && !f.get_bool("verbose"), "short and explicit values")
    let rest = f.rest()
    assert(rest.len() == 2 && (rest.get(0) or "") == "--not-a-flag" && (rest.get(1) or "") == "-", "after --")
}

@test fn errors_and_help() {
    var f = sample()
    var a = List[string]()
    a.push("--nope")
    match f.parse(args(a)) {
        Ok(_)  => panic("accepted an unknown flag")
        Err(e) => assert(e.message() == "unknown flag --nope", e.message())
    }
    var b = List[string]()
    b.push("--jobs")
    match f.parse(args(b)) {
        Ok(_)  => panic("accepted a missing value")
        Err(e) => assert(e.message() == "flag --jobs needs a value", e.message())
    }
    var c = List[string]()
    c.push("--jobs=many")
    match f.parse(args(c)) {
        Ok(_)  => panic("accepted a bad value")
        Err(e) => assert(e.message() == "flag --jobs=many: bad value many", e.message())
    }
    var d = List[string]()
    d.push("-h")
    match f.parse(args(d)) {
        Ok(_)  => panic("help did not stop parsing")
        Err(e) => match e {
            Help => { }
            _    => panic(e.message())
        }
    }
    let text = f.usage()
    assert(text.len() > 0, "usage")
}
