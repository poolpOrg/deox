fn str_at(v: Value, key: string) -> string {
    return match v.get(key) {
        Some(x) => x.as_string() or ""
        None    => ""
    }
}

fn num_at(v: Value, key: string) -> f64 {
    return match v.get(key) {
        Some(x) => x.as_number() or 0.0
        None    => 0.0
    }
}

@test fn parses_and_encodes() -> Result[(), Error] {
    let text = "{\"name\": \"aljuna\", \"tags\": [\"a\", \"b\"], \"n\": 3, \"pi\": 3.25, \"ok\": true, \"none\": null, \"nested\": {\"x\": -1e2}}"
    let v = parse(text)?
    assert(str_at(v, "name") == "aljuna", "string member")
    assert(v.len() == 7, "member count")
    match v.get("tags") {
        Some(t) => {
            assert(t.len() == 2, "two tags")
            match t.at(1) {
                Some(x) => assert((x.as_string() or "") == "b", "second tag")
                None    => panic("no second tag")
            }
        }
        None => panic("no tags")
    }
    assert(num_at(v, "n") == 3.0 && num_at(v, "pi") == 3.25, "numbers")
    match v.get("ok") {
        Some(x) => assert(x.as_bool() or false, "bool")
        None    => panic("no ok")
    }
    match v.get("none") {
        Some(x) => assert(x.is_null(), "null")
        None    => panic("no none")
    }
    match v.get("nested") {
        Some(n) => assert(num_at(n, "x") == -100.0, "exponent")
        None    => panic("no nested")
    }
    match v.get("missing") {
        Some(_) => panic("a member that is not there")
        None    => { }
    }
    match v.at(0) {
        Some(_) => panic("an object has no elements")
        None    => { }
    }
    let out = v.encode()
    assert(out == "{\"n\":3,\"name\":\"aljuna\",\"nested\":{\"x\":-100},\"none\":null,\"ok\":true,\"pi\":3.25,\"tags\":[\"a\",\"b\"]}", out)
    assert(parse(out)?.encode() == out, "round trip is stable")
    return Ok(())
}

@test fn strings_escape_and_unescape() -> Result[(), Error] {
    let v = parse("\"a\\\"b\\\\c\\n\\t\\u0041\\u00e9\\ud83d\\ude00\"")?
    let s = v.as_string() or ""
    assert(s == "a\"b\\c\n\tAé😀", s)
    let back = Value.String(s).encode()
    assert(back == "\"a\\\"b\\\\c\\n\\tAé😀\"", back)
    assert(Value.String("\u{1}").encode() == "\"\\u0001\"", "control characters as \\u")
    return Ok(())
}

@test fn rejects_bad_text() {
    var bad = List[string]()
    bad.push("")
    bad.push("{")
    bad.push("[1,]")
    bad.push("{\"a\" 1}")
    bad.push("01")
    bad.push("1.")
    bad.push("tru")
    bad.push("\"\\x\"")
    bad.push("\"\\ud800\"")
    bad.push("[1] x")
    bad.push("{1: 2}")
    for text in bad {
        match parse(text) {
            Ok(_)  => panic(f"accepted {text}")
            Err(e) => assert(e.message().len() > 0, "has a message")
        }
    }
}

@test fn numbers_encode_plainly() {
    assert(Value.Number(3.0).encode() == "3" && Value.Number(-0.5).encode() == "-0.5", "integers and fractions")
    let big = Value.Number(1.0e300).encode()
    assert(big == "1.0000000000000001e+300" || big == "1e+300", big)
    var items = List[Value]()
    items.push(Value.Number(1.0))
    items.push(Value.Array(List[Value]()))
    items.push(Value.Object(Map[string, Value]()))
    assert(Value.Array(items).encode() == "[1,[],{}]", "empty containers")
}
