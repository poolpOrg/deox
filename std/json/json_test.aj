import "strings"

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
        None    => panic("no tags")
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

// What a text parses to, encoded again, or the error's message.
fn through(text: string) -> string {
    return match parse(text) {
        Ok(v)  => v.encode()
        Err(e) => e.message()
    }
}

fn accepted(text: string) -> bool {
    return match parse(text) {
        Ok(_)  => true
        Err(_) => false
    }
}

// The first element of a parsed array, as a number.
fn first_number(text: string) -> f64 {
    let v = parse(text) or return -12345.0
    return match v.at(0) {
        Some(x) => x.as_number() or -12345.0
        None    => -12345.0
    }
}

// Cases of the JSON test suite (github.com/nst/JSONTestSuite), by its
// file names: y_ must be accepted, n_ must be refused.
@test fn test_suite_texts_that_must_be_accepted() {
    assert(through("[]") == "[]", "y_array_empty")
    assert(through("[1,null,null,null,2]") == "[1,null,null,null,2]", "y_array_with_several_null")
    assert(through("[\"a\"]\n") == "[\"a\"]", "y_array_ending_with_newline")
    assert(through(" [1]") == "[1]" && through("[1\n]") == "[1]" && through("[[]   ]") == "[[]]", "y_array_with_leading_space, _1_and_newline, _arraysWithSpaces")
    assert(through("[0e+1]") == "[0]" && through("[0e1]") == "[0]" && through("[ 4]") == "[4]", "y_number_0e+1, _0e1, _after_space")
    assert(first_number("[1E-2]") == 0.01 && first_number("[1e+2]") == 100.0 && first_number("[123e45]") == 1.23e47, "y_number_real_capital_e_neg_exp, _real_pos_exponent, _real_exponent")
    assert(first_number("[-0]") == 0.0 && first_number("[-123]") == -123.0 && first_number("[1.5E+2]") == 150.0, "y_number_negative_zero, _negative_int, _real_capital_e_pos_exp")
    assert(first_number("[-0." + strings.repeat("0", 77) + "1]") == -1.0e-78, "y_number_double_close_to_zero")
    assert(through("{\"a\":\"b\",\"a\":\"c\"}") == "{\"a\":\"c\"}", "y_object_duplicated_key: the last stands")
    assert(through("{\"a\":\"b\",\"a\":\"b\"}") == "{\"a\":\"b\"}", "y_object_duplicated_key_and_value")
    assert(through("{\"\":0}") == "{\"\":0}" && through("{}") == "{}" && through("{\"a\":[]}") == "{\"a\":[]}", "y_object_empty_key, _empty, _with_newlines")
    assert(through("{\"asd\":\"sdf\", \"dfg\":\"fgh\"}") == "{\"asd\":\"sdf\",\"dfg\":\"fgh\"}", "y_object")
    assert(through("[\"\\u0012\"]") == "[\"\\u0012\"]", "y_string_escaped_control_character")
    assert(through("[\"\\uD834\\uDd1e\"]") == "[\"𝄞\"]", "y_string_surrogates_U+1D11E_MUSICAL_SYMBOL_G_CLEF")
    assert(through("[\"\\uD801\\udc37\"]") == "[\"𐐷\"]", "y_string_accepted_surrogate_pair")
    assert(through("[\"\\u0000\"]") == "[\"\\u0000\"]", "y_string_null_escape")
    assert(through("[\"\\\\u0000\"]") == "[\"\\\\u0000\"]", "y_string_backslash_and_u_escaped_zero")
    assert(through("[\"\\\"\\\\\\/\\b\\f\\n\\r\\t\"]") == "[\"\\\"\\\\/\\u0008\\u000c\\n\\r\\t\"]", "y_string_allowed_escapes")
    assert(through("[\"\\u2028\"]") == "[\"\u{2028}\"]" && through("[\"\xef\xbf\xbf\"]") == "[\"\xef\xbf\xbf\"]", "y_string_u+2028_line_sep, _nonCharacterInUTF-8_U+FFFF")
    assert(through("[\"\x7f\"]") == "[\"\x7f\"]" && through("[\"\\u0061\\u30af\\u30EA\\u30b9\"]") == "[\"aクリス\"]", "y_string_with_del_character, _uEscape")
    assert(through("null") == "null" && through("\"asd\"") == "\"asd\"" && through("42") == "42" && through("false") == "false", "y_structure_lonely_null, _string, _int, _false")
    assert(through(" [] ") == "[]" && through("[\"a\"]\n") == "[\"a\"]" && through("\"\"") == "\"\"", "y_structure_whitespace_array, _trailing_newline, _string_empty")
}

@test fn test_suite_texts_that_must_be_refused() {
    let bad = [
        "[\"\",]",
        "[,1]",
        "[\"\": 1]",
        "[\"\"",
        "[-]",
        "[1,,2]",
        "[1 true]",
        "[\"x\"",
        "[x",
        "[3[4]]",
        "[1:2]",
        "[,]",
        "[\x0c]",
        "[*]",
        "[1,\n1\n,1",
        "[++1234]",
        "[+1]",
        "[-01]",
        "[.2e-3]",
        "[2.e3]",
        "[0x1]",
        "[0x42]",
        "[NaN]",
        "[Infinity]",
        "[-Infinity]",
        "[1.]",
        "[012]",
        "[0e]",
        "[0e+]",
        "[1eE2]",
        "[0.3e+]",
        "[.123]",
        "[1.2a-3]",
        "[1.8011670033376514H-308]",
        "[- 1]",
        "[-foo]",
        "[１]",
        "[1e\xe5]",
        "[1+2]",
        "[0.e1]",
        "[-2.]",
        "[9.e+]",
        "[1 000.0]",
        "{\"id\":0,}",
        "{'a':0}",
        "{a: \"b\"}",
        "{\"a\":",
        "{1:1}",
        "{\"a\":\"b\"}/**/",
        "{\"x\"::\"b\"}",
        "{\"x\", null}",
        "{\"a\" b}",
        "{:\"b\"}",
        "{\"a\":\"a\" 123}",
        "{key: 'value'}",
        "{\"a\":\"b\",,\"c\":\"d\"}",
        "{\"a\"",
        "{\"a\":\"b\"}#",
        "{\"a\":\"b\"}//",
        "{null:null,null:null}",
        "{\"id\":0,,,,,}",
        "{[: \"x\"}",
        "[\"\\uD800\\\"]",
        "[\"\\uD800\\u\"]",
        "[\"\\uD800\\u1\"]",
        "[\"\\x00\"]",
        "[\"\t\"]",
        "[\"new\nline\"]",
        "['single quote']",
        "[\"\\\xe5\"]",
        "[\"\\\"]",
        "[\"\\uD834\\uDd\"]",
        "[\"\\uqqqq\"]",
        "[\"\\u00A\"]",
        "[\"\\a\"]",
        "[\"\\\x00\"]",
        "[\\u0020\"asd\"]",
        "[\\n]",
        "\"",
        "[\"a\x00a\"]",
        "\"\\UA66D\"",
        "\"abc",
        "abc\"",
        "[\"x",
        "[\"\\",
        "\"\"x",
        "[][]",
        "]",
        "",
        " ",
        "[\x0c]",
        "[\xe2\x81\xa0]",
        "\xef\xbb\xbf",
        "{\"a\":\"b\"}#{}",
        "[{",
        "[1",
        "[\x00]",
        "[True]",
        "[tru]",
        "[nul]",
        "[fals]",
        "1]",
        "[1]x",
        "{}}",
        "[\"asd]",
        "<.>",
        "[<null>]",
        "{\"a",
        "{",
        "}",
        "*",
        "\\u0020",
        "[a\xe5]",
        "\xe5",
        "2@",
        "nan",
        "-",
        "--1",
        "[]]",
        "[[]",
        "{\"\":",
        "[\"a\",\n4\n,1,",
        "å",
        "\x00",
    ]
    for text in bad {
        assert(!accepted(text), f"n_ case accepted: {text}")
    }
    assert(through("[1,]") == "json: unexpected character at byte 3" && through("[1] x") == "json: trailing characters at byte 4", "what and where")
    assert(through("{\"a\":1,}") == "json: expected a string key at byte 7" && through("[1") == "json: unterminated array at byte 2", "what and where")
}

// The suite's i_ cases, where RFC 8259 lets a parser choose.
@test fn where_the_rfc_leaves_a_choice() {
    // Numbers: an f64, never an infinity.
    assert(through("[1e400]") == "json: number out of range at byte 1" && through("[-1e400]") == "json: number out of range at byte 1", "i_number_huge_exp, _neg_int_huge_exp")
    assert(!accepted("[0.4e00669999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999969999999006]"), "i_number_huge_exp, as the suite spells it")
    assert(!accepted("123123e100000") && !accepted("[1.5e+9999]") && accepted("[1.7976931348623157e308]"), "i_number_pos_double_huge_exp, _real_pos_overflow, and the largest f64")
    assert(first_number("[123e-10000000]") == 0.0 && first_number("[-123123e-100000]") == 0.0, "i_number_real_underflow, _neg_real_underflow: zero")
    assert(first_number("[100000000000000000000]") == 1.0e20 && first_number("[-237462374673276894279832749832423479823246327846]") < -2.3e47, "i_number_too_big_pos_int, _very_big_negative_int: the nearest f64")
    assert(through("[9007199254740993]") == "[9007199254740992]", "an integer past 2^53 is rounded")
    assert(through("[" + strings.repeat("9", 400) + "]") == "json: number out of range at byte 1", "four hundred digits")
    assert(first_number("[0." + strings.repeat("0", 5000) + "1]") == 0.0 && first_number("[1" + strings.repeat("0", 300) + "]") == 1.0e300, "long spellings of small and large numbers")
    // Strings: UTF-8, and no half of a surrogate pair.
    assert(through("[\"\xff\"]") == "json: invalid UTF-8 in string at byte 2", "i_string_invalid_utf-8")
    assert(!accepted("[\"\xc0\xaf\"]") && !accepted("[\"\xe0\x80\xaf\"]") && !accepted("[\"\xf0\x80\x80\xaf\"]"), "i_string_overlong_sequence_2_bytes, _6_bytes, and others")
    assert(!accepted("[\"\xed\xa0\x80\"]") && !accepted("[\"\xf4\xbf\xbf\xbf\"]") && !accepted("[\"\xe6\x97\"]"), "i_string_UTF-8_invalid_sequence, _not_in_unicode_range, _truncated-utf-8")
    assert(!accepted("[\"\xe9\"]") && !accepted("[\"\x81\"]") && !accepted("[\"\xe0\xff\"]") && !accepted("[\"\xfc\x83\xbf\xbf\xbf\xbf\"]"), "i_string_iso_latin_1, _lone_utf8_continuation_byte, _invalid_utf-8, _overlong_sequence_6_bytes")
    assert(!accepted("{\"\xff\":1}") && accepted("[\"\xf4\x8f\xbf\xbf\"]") && accepted("[\"é\"]"), "a key too; U+10FFFF and ordinary text are fine")
    assert(through("[\"\\uDFAA\"]") == "json: lone low surrogate at byte 8" && !accepted("[\"\\uDADA\"]") && !accepted("[\"\\uD888\\u1234\"]"), "i_string_lone_second_surrogate, _1st_surrogate_but_2nd_missing, _1st_valid_surrogate_2nd_invalid")
    assert(!accepted("[\"\\uD800\\n\"]") && !accepted("[\"\\uDd1e\\uD834\"]") && !accepted("[\"\\ud800abc\"]") && !accepted("[\"\\uD800\\uD800\\n\"]"), "i_string_incomplete_surrogate_and_escape_valid, _inverted_surrogates_U+1D11E, _incomplete_surrogates_escape_valid")
    let pair = parse("\"\\ud83d\\ude00 \\u00e9 \\u0000\"") or panic("a valid string was refused")
    let text = pair.as_string() or ""
    assert(text == "😀 é \x00" && text.len() == 9, "escapes come out as UTF-8")
    // No byte order mark, and one value only.
    assert(!accepted("\xef\xbb\xbf{}") && !accepted("\xff\xfe[\x00]\x00"), "i_structure_UTF-8_BOM_empty_object, i_string_UTF-16LE_with_BOM")
    assert(!accepted("1 2") && !accepted("{} {}") && !accepted("[]\x00") && accepted(" \t\r\n1\n\r\t "), "trailing data")
    assert(through("{\"a\":1,\"a\":[2],\"b\":0,\"a\":null}") == "{\"a\":null,\"b\":0}", "of a repeated key the last value stands")
}

fn nested(open: string, close: string, n: size) -> string {
    return strings.repeat(open, n) + strings.repeat(close, n)
}

// Parses, copies, encodes and drops text on a task of its own, where
// the stack is the smallest there is; what encode gave comes back.
fn handle_on_a_task(text: own string, out: own chan string) {
    match parse(text) {
        Ok(v)  => {
            let twin = v.copy()
            out <- twin.encode()
        }
        Err(e) => out <- e.message()
    }
}

@test fn nesting_is_limited_and_never_overflows_the_stack() {
    // The suite's n_structure_100000_opening_arrays, and twice that.
    assert(through(strings.repeat("[", 100000)) == "json: nested deeper than 128 at byte 128", through(strings.repeat("[", 100000)))
    assert(through(strings.repeat("[", 200000)) == "json: nested deeper than 128 at byte 128", "two hundred thousand open arrays")
    assert(through(strings.repeat("{\"a\":", 200000)) == "json: nested deeper than 128 at byte 640", "two hundred thousand open objects")
    assert(through(strings.repeat("[{\"k\":", 100000)) == "json: nested deeper than 128 at byte 384", "arrays and objects in turn")
    // n_structure_open_array_object, 50 000 times over.
    assert(!accepted(strings.repeat("[{\"\":", 50000)) && !accepted(nested("[", "]", 129)) && !accepted("[" + nested("[", "]", 128) + "]"), "one level too many")
    match parse(nested("[", "]", 129)) {
        Err(TooDeep(at, limit)) => assert(at == 128 && limit == max_depth, "the error says where and what the limit is")
        _                       => panic("129 levels did not fail with TooDeep")
    }
    // Exactly at the limit, of arrays and of objects, with the Value
    // then copied, encoded and dropped on a small stack.
    let out = chan string(1)
    let arrays = nested("[", "]", max_depth)
    spawn handle_on_a_task(arrays.copy(), out.copy())
    assert((<-out or "") == arrays, "128 arrays survive a round trip")
    let objects = strings.repeat("{\"k\":", max_depth - 1) + "{}" + strings.repeat("}", max_depth - 1)
    spawn handle_on_a_task(objects.copy(), out.copy())
    assert((<-out or "") == objects, "128 objects survive a round trip")
    // Wide is not deep.
    let wide = "[" + strings.repeat("[[1]],", 50000) + "{\"a\":{\"b\":[]}}]"
    assert(through(wide).len() == wide.len(), "fifty thousand siblings")
    // A limit of the caller's.
    match parse_depth("[[1]]", 2) {
        Ok(v)  => assert(v.encode() == "[[1]]", "two levels under a limit of 2")
        Err(e) => panic(e.message())
    }
    match parse_depth("[[1]]", 1) {
        Ok(_)  => panic("two levels under a limit of 1")
        Err(e) => assert(e.message() == "json: nested deeper than 1 at byte 1", e.message())
    }
    match (parse_depth("7", 0), parse_depth("[]", 0), parse_depth("{}", 0)) {
        (Ok(_), Err(_), Err(_)) => { }
        _                       => panic("a limit of 0 allows scalars and nothing else")
    }
    // The suite's i_structure_500_nested_arrays, for a caller who asks.
    match parse_depth(nested("[", "]", 500), 500) {
        Ok(v)  => assert(v.len() == 1, "five hundred levels, parsed and dropped")
        Err(e) => panic(e.message())
    }
}

@test fn encode_always_writes_json() -> Result[(), Error] {
    // A String built by hand may hold anything; what is written parses.
    let odd = Value.String("ok \xff\xc3 é \xed\xa0\x80 end")
    assert(odd.encode() == "\"ok \u{FFFD}\u{FFFD} é \u{FFFD}\u{FFFD}\u{FFFD} end\"", odd.encode())
    assert(parse(odd.encode())?.encode() == odd.encode(), "and round trips from there")
    var m = Map[string, Value]()
    m.insert("k\xfe", Value.Number(1.0e308 * 10.0))
    m.insert("nan", Value.Number(0.0 / 0.0))
    let text = Value.Object(m).encode()
    assert(text == "{\"k\u{FFFD}\":null,\"nan\":null}", text)
    assert(accepted(text), "the output is JSON")
    // Every finite number is written as a number, up to the largest.
    assert(Value.Number(1.5e308).encode() == "1.5e+308" && parse("1.5e308")?.encode() == "1.5e+308", Value.Number(1.5e308).encode())
    assert(Value.Number(-1.7976931348623157e308).encode() == "-1.7976931348623157e+308", "the most negative f64")
    return Ok(())
}
