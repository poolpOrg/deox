// Known answers for normalisation, grapheme clusters, width, folding,
// categories and scripts, and the properties that hold for any input.
// The official conformance files (every line of NormalizationTest.txt
// and GraphemeBreakTest.txt) and the comparison of every code point
// with Python's unicodedata run from Go, internal/unicodegen.

fn nfc(s: string) -> string { return normalize(s, Form.Nfc) }
fn nfd(s: string) -> string { return normalize(s, Form.Nfd) }
fn nfkc(s: string) -> string { return normalize(s, Form.Nfkc) }
fn nfkd(s: string) -> string { return normalize(s, Form.Nfkd) }

@test fn normal_forms() {
    assert(nfc("e\u{301}") == "\u{E9}" && nfd("\u{E9}") == "e\u{301}", "e with acute composes and decomposes")
    assert(nfc("abc") == "abc" && nfkd("") == "", "ASCII and the empty string are every form")
    assert(nfd("\u{1E69}") == "s\u{323}\u{307}" && nfc("s\u{307}\u{323}") == "\u{1E69}", "marks are put in canonical order before composing")
    assert(nfc("\u{212B}") == "\u{C5}" && nfd("\u{212B}") == "A\u{30A}", "the Angstrom sign is a singleton: it never comes back")
    assert(nfc("\u{958}") == "\u{915}\u{93C}", "a composition exclusion stays decomposed")
    assert(nfkc("\u{FB01}") == "fi" && nfc("\u{FB01}") == "\u{FB01}", "a ligature is only a compatibility equivalent")
    assert(nfkc("\u{FF21}\u{2460}\u{B2}") == "A12", "fullwidth, circled and superscript")
    assert(nfkd("\u{1E9B}\u{323}") == "s\u{323}\u{307}" && nfkc("\u{1E9B}\u{323}") == "\u{1E69}", "long s with dot above, then a dot below")
    assert(nfc("a\u{300}\u{315}\u{300}") == "\u{E0}\u{300}\u{315}", "a mark of the same class blocks the one behind it")
}

@test fn hangul() {
    assert(nfd("\u{D55C}") == "\u{1112}\u{1161}\u{11AB}" && nfc("\u{1112}\u{1161}\u{11AB}") == "\u{D55C}", "a syllable of three jamo")
    assert(nfd("\u{AC00}") == "\u{1100}\u{1161}" && nfc("\u{1100}\u{1161}") == "\u{AC00}", "a syllable of two")
    assert(nfc("\u{AC00}\u{11A8}") == "\u{AC01}", "a final joins a syllable that has none")
    assert(nfc("\u{AC01}\u{11A8}") == "\u{AC01}\u{11A8}", "and not one that has")
    assert(nfc("\u{1100}\u{11A8}") == "\u{1100}\u{11A8}", "a lead and a final do not compose")
}

@test fn quick_check() {
    assert(is_normalized("plain", Form.Nfkd) && is_normalized("\u{E9}", Form.Nfc) && !is_normalized("\u{E9}", Form.Nfd), "composed text")
    assert(!is_normalized("e\u{301}", Form.Nfc) && is_normalized("e\u{301}", Form.Nfd), "decomposed text")
    assert(is_normalized("q\u{301}", Form.Nfc), "a mark that may compose and does not")
    assert(!is_normalized("s\u{307}\u{323}", Form.Nfd), "marks out of order")
    assert(!is_normalized("\u{D55C}", Form.Nfd) && is_normalized("\u{D55C}", Form.Nfc), "Hangul")
    assert(is_normalized("\u{FB01}", Form.Nfc) && !is_normalized("\u{FB01}", Form.Nfkc), "a ligature")
    assert(equivalent("\u{C5}", "A\u{30A}") && equivalent("\u{212B}", "\u{C5}") && !equivalent("\u{FB01}", "fi"), "canonical equivalence")
}

@test fn bytes_that_are_not_text() {
    assert(nfc("e\u{301}\xFFe\u{301}") == "\u{E9}\xFF\u{E9}", "an invalid byte passes through and ends the run")
    assert(nfd("\xC3") == "\xC3" && nfc("a\xE2\x82") == "a\xE2\x82", "a truncated sequence passes through")
    assert(is_normalized("\xFF\xFE", Form.Nfc), "and is normal, there being nothing to change")
}

// A small generator, so the test depends on nothing.
struct Xor { s: u64 }

fn (x: inout Xor) next() -> u64 {
    x.s = x.s ^ (x.s << 13)
    x.s = x.s ^ (x.s >> 7)
    x.s = x.s ^ (x.s << 17)
    return x.s
}

fn (x: inout Xor) below(n: u64) -> u64 { return x.next() % n }

// Text that mixes scripts, marks, Hangul, emoji and broken bytes.
fn random_text(x: inout Xor) -> string {
    var sb = strbuf()
    for _ in 0..x.below(24) {
        let kind = x.below(10)
        if kind == 0 {
            sb.push_byte(u8.truncate(x.next()))
        } else if kind == 1 {
            sb.push_rune(rune(u32(0x300 + x.below(0x70))))
        } else if kind == 2 {
            sb.push_rune(rune(u32(0x1100 + x.below(0x100))))
        } else if kind == 3 {
            sb.push_rune(rune(u32(0xAC00 + x.below(11172))))
        } else if kind == 4 {
            sb.push_rune(rune(u32(0x1F1E6 + x.below(26))))
        } else if kind == 5 {
            sb.push_rune(rune(u32(0x1F300 + x.below(0x400))))
        } else if kind == 6 {
            sb.push_rune(rune(u32(0x200D)))
        } else if kind == 7 {
            sb.push_rune(rune(u32(0xC0 + x.below(0x2000))))
        } else if kind == 8 {
            let c = u32(x.below(0x110000))
            if c < 0xD800 || c > 0xDFFF { sb.push_rune(rune(c)) }
        } else {
            sb.push_byte(u8(32 + x.below(95)))
        }
    }
    return sb.into_string()
}

@test fn properties_of_random_text() {
    var x = Xor{ s: 0x9E3779B97F4A7C15 }
    for round in 0..20000 {
        let s = random_text(&x)
        for k in 0..4 {
            let f = Form.from_ordinal(k) or panic("form")
            let n = normalize(s, f)
            assert(normalize(n, f) == n, f"round {round}: normalising twice changes the text")
            assert(is_normalized(n, f), f"round {round}: the normal form is not normalised")
            assert(is_normalized(s, f) == (n == s), f"round {round}: is_normalized disagrees with normalize")
            // Cut anywhere, a Normalizer gives the same.
            let cut = size(x.below(u64(s.len()) + 1))
            var z = normalizer(f)
            var sb = strbuf()
            sb.push(z.write(s[..cut]))
            sb.push(z.write(s[cut..]))
            sb.push(z.finish())
            assert(sb.into_string() == n, f"round {round}: a Normalizer cut at {cut} disagrees")
        }
        assert(nfd(nfc(s)) == nfd(s) && nfkd(nfkc(s)) == nfkd(s), f"round {round}: composing loses something")
        let parts = graphemes(s)
        var joined = strbuf()
        for p in parts {
            assert(p.len() > 0, f"round {round}: an empty cluster")
            joined.push(p)
        }
        assert(joined.into_string() == s, f"round {round}: the clusters do not join back")
        assert(grapheme_count(s) == parts.len(), f"round {round}: grapheme_count disagrees with graphemes")
        assert(width(s) <= 2 * s.len(), f"round {round}: an impossible width")
        let folded = fold_string(s)
        assert(fold_string(folded) == folded, f"round {round}: folding twice changes the text")
    }
}

@test fn a_long_run_of_marks_is_linear() {
    // 200 000 marks in descending class order would cost 2e10 steps by
    // insertion.
    var sb = strbuf()
    sb.push("a")
    for i in 0..100000 {
        sb.push_rune(rune(u32(0x301)))
        sb.push_rune(rune(u32(0x323)))
    }
    let n = nfd(sb.into_string())
    assert(n.len() == 1 + 400000, "nothing is lost")
    assert(n[1] == 0xCC && n[2] == 0xA3 && n[n.len() - 1] == 0x81, "the dots below come first, the acutes after")
}

@test fn clusters() {
    assert(grapheme_count("") == 0 && grapheme_count("abc") == 3, "ASCII")
    assert(grapheme_count("e\u{301}") == 1 && grapheme_count("\r\n") == 1 && grapheme_count("\n\r") == 2, "an accent, and CR LF")
    assert(grapheme_count("\u{1112}\u{1161}\u{11AB}") == 1 && grapheme_count("\u{D55C}\u{11AB}") == 1, "Hangul")
    assert(grapheme_count("🇫🇷🇩🇪") == 2 && grapheme_count("🇫🇷🇩") == 2, "flags pair up from the left")
    assert(grapheme_count("👨\u{200D}👩\u{200D}👧") == 1, "a family joined by ZWJ")
    assert(grapheme_count("👍🏽") == 1 && grapheme_count("❤\u{FE0F}") == 1, "a skin tone and a variation selector")
    assert(grapheme_count("a\u{200D}b") == 2, "a ZWJ joins only pictographs")
    let parts = graphemes("e\u{301}🇫🇷!")
    assert(parts.len() == 3 && parts[0] == "e\u{301}" && parts[1] == "🇫🇷" && parts[2] == "!", "the clusters themselves")
    assert(next_grapheme("\xFF\xFE", 0) == 1, "a byte that is not UTF-8 stands alone")
}

@test fn widths() {
    assert(width("") == 0 && width("hello") == 5, "ASCII")
    assert(width("日本語") == 6 && width("ｱ") == 1 && width("Ａ") == 2, "wide, halfwidth and fullwidth")
    assert(width("e\u{301}") == 1 && rune_width(rune(u32(0x301))) == 0, "a combining mark takes no column")
    assert(width("\u{1112}\u{1161}\u{11AB}") == 2 && width("\u{D55C}") == 2, "Hangul, composed or not")
    assert(width("👨\u{200D}👩\u{200D}👧") == 2 && width("🇫🇷") == 2 && width("👍🏽") == 2, "one picture each")
    assert(width("\u{A9}") == 1 && width("❤") == 1 && width("❤\u{FE0F}") == 2, "text or emoji presentation")
    assert(width("a\tb\n") == 2 && width("\u{200B}") == 0, "controls and format characters")
    assert(width("αβγ") == 3, "ambiguous width counts one")
}

@test fn case_folding() {
    assert(fold('A') == 'a' && fold('ß') == 'ß' && u32(fold(rune(u32(0x1E9E)))) == 0xDF, "simple folding keeps one code point")
    assert(u32(fold(rune(u32(0xAB70)))) == 0x13A0 && u32(fold(rune(u32(0x3C2)))) == 0x3C3, "Cherokee folds upwards; final sigma to sigma")
    assert(fold_string("Straße") == "strasse" && fold_string("\u{FB01}N") == "fin", "full folding")
    assert(fold_string("ΌΣΟΣ") == "όσοσ" && fold_string("İ") == "i\u{307}", "Greek, and the dotted capital I")
    assert(caseless_equal("STRASSE", "straße") && !equal_fold("STRASSE", "straße"), "which simple folding cannot match")
    assert(!caseless_equal("\u{E9}", "E\u{301}") && canonical_caseless_equal("\u{E9}", "E\u{301}"), "with and without normalisation")
}

@test fn fold_agrees_with_the_orbits() {
    // Every rune of a case orbit has the same fold, and the fold is in
    // the orbit.
    for x in 0..0x110000 {
        let c = u32(x)
        if c >= 0xD800 && c <= 0xDFFF { continue }
        let r = rune(c)
        let f = fold(r)
        assert(fold(f) == f, f"U+{c:04X}: the fold folds again")
        var o = simple_fold(r)
        var found = f == r
        while o != r {
            // U+0130 and U+0131 are in no orbit and have no simple fold.
            assert(fold(o) == f, f"U+{c:04X}: the orbit has two folds")
            if o == f { found = true }
            o = simple_fold(o)
        }
        assert(found, f"U+{c:04X}: the fold is outside the orbit")
    }
}

@test fn categories_and_scripts() {
    assert(category('A').name() == "Lu" && category('a').name() == "Ll" && category('1').name() == "Nd", "ASCII")
    assert(category('€').name() == "Sc" && category(' ').name() == "Zs" && category('\n').name() == "Cc", "currency, space, control")
    assert(category(rune(u32(0x301))).name() == "Mn" && is_mark(rune(u32(0x301))) && !is_mark('a'), "marks")
    assert(category(rune(u32(0x378))).name() == "Cn" && !is_assigned(rune(u32(0x378))) && is_assigned(rune(u32(0xE000))), "unassigned and private use")
    assert(script('a') == "Latin" && script('я') == "Cyrillic" && script('語') == "Han" && script('1') == "Common", "scripts")
    assert(script(rune(u32(0x301))) == "Inherited" && script(rune(u32(0x378))) == "Unknown" && in_script('ω', "Greek"), "inherited and unknown")
}
