// Known answers from the Unicode character database. The comparison of
// every code point with Go's unicode package is a Go test beside the
// generator, internal/unicodegen.

fn up(c: u32) -> u32 { return u32(upper(rune(c))) }
fn low(c: u32) -> u32 { return u32(lower(rune(c))) }
fn tit(c: u32) -> u32 { return u32(title(rune(c))) }

@test fn latin() {
    assert(upper('a') == 'A' && lower('Z') == 'z' && upper('1') == '1' && lower('[') == '[', "ASCII")
    assert(upper('é') == 'É' && lower('É') == 'é', "Latin-1")
    assert(up(0xFF) == 0x178 && low(0x178) == 0xFF, "y with diaeresis leaves Latin-1")
    assert(up(0xB5) == 0x39C, "the micro sign raises to Greek capital mu")
    assert(up(0xD7) == 0xD7 && up(0xF7) == 0xF7, "the multiplication and division signs have no case")
    assert(up(0x101) == 0x100 && low(0x100) == 0x101 && up(0x100) == 0x100 && low(0x101) == 0x101, "Latin Extended-A alternates")
    assert(up(0x17F) == 0x53, "long s raises to S")
    assert(low(0x212A) == 0x6B && low(0x212B) == 0xE5, "the Kelvin and Angstrom signs lower to k and a with ring")
}

@test fn sharp_s_and_dotted_i() {
    assert(up(0xDF) == 0xDF, "sharp s has no single upper-case rune")
    assert(low(0x1E9E) == 0xDF, "capital sharp s lowers to sharp s")
    assert(low(0x130) == 0x69, "capital I with dot lowers to a plain i")
    assert(up(0x131) == 0x49, "dotless i raises to a plain I")
    assert(up(0x69) == 0x49 && low(0x49) == 0x69, "i and I map to each other in every locale")
}

@test fn greek() {
    assert(upper('α') == 'Α' && lower('Ω') == 'ω', "alpha and omega")
    assert(lower('Σ') == 'σ' && upper('σ') == 'Σ' && upper('ς') == 'Σ', "both small sigmas raise to one capital")
    assert(low(0x2126) == 0x3C9, "the ohm sign lowers to omega")
    assert(up(0x3AC) == 0x386, "alpha with tonos")
}

@test fn cyrillic_and_armenian() {
    assert(upper('я') == 'Я' && lower('Я') == 'я', "ya")
    assert(up(0x451) == 0x401 && low(0x401) == 0x451, "io: an offset of 80, not 32")
    assert(up(0x491) == 0x490 && low(0x490) == 0x491, "ghe with upturn alternates")
    assert(up(0x561) == 0x531 && low(0x531) == 0x561 && up(0x586) == 0x556, "Armenian")
}

@test fn georgian_and_cherokee() {
    assert(up(0x10D0) == 0x1C90 && low(0x1C90) == 0x10D0, "Mkhedruli raises to Mtavruli")
    assert(tit(0x10D0) == 0x10D0, "and is its own title case")
    assert(low(0x10A0) == 0x2D00 && up(0x2D00) == 0x10A0, "Asomtavruli and Nuskhuri")
    assert(low(0x13A0) == 0xAB70 && up(0xAB70) == 0x13A0, "Cherokee: the capitals came first")
    assert(up(0x13F8) == 0x13F0 && low(0x13F0) == 0x13F8, "the six Cherokee letters after them")
}

@test fn outside_the_bmp() {
    assert(low(0x10400) == 0x10428 && up(0x10428) == 0x10400, "Deseret")
    assert(low(0x1E900) == 0x1E922 && up(0x1E922) == 0x1E900, "Adlam")
    assert(up(0x1F600) == 0x1F600 && low(0x10FFFF) == 0x10FFFF, "no case up there otherwise")
    assert(to_upper("\u{10428}\u{10429}") == "\u{10400}\u{10401}", "four-byte sequences in a string")
}

@test fn title_case() {
    assert(tit(0x1C4) == 0x1C5 && tit(0x1C5) == 0x1C5 && tit(0x1C6) == 0x1C5, "the three forms of dz with caron share a title case")
    assert(up(0x1C5) == 0x1C4 && low(0x1C5) == 0x1C6 && up(0x1C6) == 0x1C4, "whose upper and lower differ from it")
    assert(tit(0x1F3) == 0x1F2 && tit(0x1CC) == 0x1CB, "dz and nj")
    assert(title('a') == 'A' && title('é') == 'É' && title('я') == 'Я', "otherwise title is upper")
    assert(to_title("\u{1C6}ungla") == "\u{1C5}UNGLA", "to_title maps every rune")
}

@test fn round_trips() {
    // (first, last) of small letters whose capitals lower back to them.
    let small: [22]u32 = [
        0x61,    0x7A,    0xE0,    0xF6,    0xF8,   0xFE,
        0x3B1,   0x3C1,   0x3C3,   0x3C9,   0x430,  0x45F,
        0x561,   0x586,   0x10D0,  0x10FA,  0xAB70, 0xABBF,
        0x10428, 0x1044F, 0x1E922, 0x1E943,
    ]
    mut i: size = 0
    while i < small.len() {
        for c in small[i]..=small[i + 1] {
            let u = up(c)
            assert(u != c, f"U+{c:04X} has an upper case")
            assert(low(u) == c, f"U+{c:04X} comes back from U+{u:04X}")
            // Georgian has no title case apart from the letter itself.
            assert(tit(c) == u || (c >= 0x10D0 && c <= 0x10FA), f"title of U+{c:04X}")
        }
        i += 2
    }
    let text = "Mädchen, ΜΈΓΕΘΟΣ, размер, չափ, ზომა 42"
    assert(to_lower(to_upper(to_lower(text))) == to_lower(text), "lower of upper of lower")
    assert(to_upper(to_lower("ÀÉÎ ΑΒΓ ЖЗИ")) == "ÀÉÎ ΑΒΓ ЖЗИ", "upper of lower")
}

@test fn strings_change_case() {
    assert(to_upper("hello, wörld") == "HELLO, WÖRLD" && to_lower("HELLO, WÖRLD") == "hello, wörld", "Latin")
    assert(to_upper("привет, мир") == "ПРИВЕТ, МИР" && to_lower("ПРИВЕТ") == "привет", "Cyrillic")
    assert(to_upper("καλημέρα") == "ΚΑΛΗΜΈΡΑ", "Greek")
    assert(to_upper("") == "" && to_lower("") == "" && to_title("") == "", "empty")
    assert(to_upper("日本語 123") == "日本語 123", "text without case")
}

@test fn full_mappings() {
    assert(to_upper("straße") == "STRASSE", "sharp s becomes two letters")
    assert(to_title("ß") == "Ss" && to_lower("ß") == "ß", "and Ss in title case")
    assert(to_lower("STRASSE") == "strasse", "which does not come back")
    assert(to_upper("\u{FB01}n \u{FB04}") == "FIN FFL" && to_title("\u{FB00}") == "Ff", "Latin ligatures")
    assert(to_upper("\u{587}") == "\u{535}\u{552}" && to_title("\u{587}") == "\u{535}\u{582}", "the Armenian ligature ech yiwn")
    assert(to_upper("\u{149}") == "\u{2BC}N" && to_upper("\u{1F0}") == "J\u{30C}", "n with apostrophe, j with caron")
}

@test fn no_locale_and_no_context() {
    assert(to_lower("İstanbul") == "istanbul", "capital I with dot lowers to i alone, without a combining dot")
    assert(to_upper("ılık") == "ILIK", "dotless i raises to I")
    assert(to_upper("iı") == "II" && to_lower("Iİ") == "ii", "so the Turkish pairs collapse")
    assert(to_lower("ΟΔΟΣ") == "οδοσ", "a final sigma is not given its final form")
}

@test fn bytes_that_are_not_text_survive() {
    assert(to_upper("a\xffé\xc3") == "A\xffÉ\xc3", "a stray byte and a truncated sequence")
    assert(to_lower("\xed\xa0\x80Z") == "\xed\xa0\x80z", "an encoded surrogate")
    assert(to_title("\xf8x") == "\xf8X", "a byte that begins nothing")
    let (r, n) = decode_rune("\xe2\x82", 0)
    assert(u32(r) == 0xFFFD && n == 1, "decode_rune reports U+FFFD and one byte")
    let (e, m) = decode_rune("x€", 1)
    assert(u32(e) == 0x20AC && m == 3, "and a whole rune with its length")
}

@test fn letters() {
    assert(is_letter('a') && is_letter('Z') && is_letter('é') && is_letter('ß'), "Latin")
    assert(is_letter('λ') && is_letter('ж') && is_letter('中') && is_letter('あ') && is_letter(rune(0x5D0)) && is_letter(rune(0x10D0)), "other scripts")
    assert(is_letter(rune(0x10400)) && is_letter(rune(0x20000)), "outside the BMP")
    assert(!is_letter('1') && !is_letter(' ') && !is_letter('_') && !is_letter('×') && !is_letter(rune(0x301)) && !is_letter(rune(0x1F600)), "not letters")
    assert(is_letter('ª') && !is_lower('ª') && !is_upper('ª'), "a letter without case")
}

@test fn upper_and_lower() {
    assert(is_upper('Q') && is_upper('É') && is_upper('Σ') && is_upper('Я') && is_upper(rune(0x10400)), "upper")
    assert(is_lower('q') && is_lower('é') && is_lower('σ') && is_lower('я') && is_lower(rune(0x10428)) && is_lower('ß'), "lower")
    assert(!is_upper('q') && !is_lower('Q') && !is_upper('1') && !is_lower('中') && !is_upper('中'), "neither")
    assert(!is_upper(rune(0x1C5)) && !is_lower(rune(0x1C5)) && is_letter(rune(0x1C5)), "a title-case letter is neither upper nor lower")
    assert(!is_upper('×') && !is_lower('÷'), "the signs inside the Latin-1 letters")
}

@test fn digits_and_numbers() {
    assert(is_digit('0') && is_digit('9') && is_digit(rune(0x663)) && is_digit(rune(0x96F)) && is_digit(rune(0xFF19)) && is_digit(rune(0x1D7D8)), "decimal digits of several scripts")
    assert(!is_digit('a') && !is_digit(rune(0x2167)) && !is_digit('½') && !is_digit('²'), "numbers that are not decimal digits")
    assert(is_number('7') && is_number(rune(0x2167)) && is_number('½') && is_number('²') && is_number(rune(0x663)), "numbers")
    assert(!is_number('x') && !is_number('.'), "not numbers")
}

@test fn spaces_and_controls() {
    assert(is_space(' ') && is_space('\t') && is_space('\n') && is_space('\r') && is_space(rune(0xB)) && is_space(rune(0xC)), "ASCII")
    assert(is_space(rune(0x85)) && is_space(rune(0xA0)) && is_space(rune(0x1680)) && is_space(rune(0x2003)) && is_space(rune(0x2028)) && is_space(rune(0x202F)) && is_space(rune(0x3000)), "beyond")
    assert(!is_space('x') && !is_space(rune(0x200B)) && !is_space(rune(0xFEFF)) && !is_space(rune(0x1C)), "a zero-width space is not White_Space")
    assert(is_control('\n') && is_control(rune(0)) && is_control(rune(0x7F)) && is_control(rune(0x9F)), "controls")
    assert(!is_control(' ') && !is_control(rune(0xA0)) && !is_control(rune(0x200E)), "format characters are not controls")
}

@test fn punctuation_and_symbols() {
    assert(is_punct('!') && is_punct('-') && is_punct('_') && is_punct('¿') && is_punct(rune(0x2014)) && is_punct(rune(0x3002)) && is_punct(rune(0x60C)), "punctuation")
    assert(!is_punct('+') && !is_punct('$') && !is_punct('a') && !is_punct(' ') && !is_punct('€'), "symbols are not punctuation")
    assert(is_symbol('+') && is_symbol('$') && is_symbol('<') && is_symbol('^') && is_symbol('€') && is_symbol('©') && is_symbol(rune(0x2211)) && is_symbol(rune(0x1F600)), "symbols")
    assert(!is_symbol('!') && !is_symbol('a') && !is_symbol('1'), "not symbols")
}

@test fn folding() {
    assert(simple_fold('A') == 'a' && simple_fold('a') == 'A' && simple_fold('1') == '1', "pairs, and a rune without case")
    assert(simple_fold('K') == 'k' && u32(simple_fold('k')) == 0x212A && simple_fold(rune(0x212A)) == 'K', "the orbit of k has three members")
    assert(simple_fold('Σ') == 'ς' && simple_fold('ς') == 'σ' && simple_fold('σ') == 'Σ', "and so has sigma's")
    assert(u32(simple_fold(rune(0x130))) == 0x130 && u32(simple_fold(rune(0x131))) == 0x131, "the Turkish letters fold to nothing else")
    assert(u32(simple_fold(rune(0x10400))) == 0x10428, "Deseret")
}

@test fn comparing_without_case() {
    assert(equal_fold("Hello, World", "hELLO, wORLD") && equal_fold("", ""), "ASCII")
    assert(!equal_fold("abc", "abd") && !equal_fold("a", "ab") && !equal_fold("ab", "a") && !equal_fold("@", "`") && !equal_fold("[", "{"), "ASCII that differs")
    assert(equal_fold("Straße", "STRAßE") && !equal_fold("straße", "STRASSE"), "simple folding does not expand sharp s")
    assert(equal_fold("ΟΔΟΣ", "οδος") && equal_fold("ΟΔΟΣ", "οδοσ"), "both sigmas")
    assert(equal_fold("ПРИВЕТ, мир", "привет, МИР") && equal_fold("ՀԱՅ", "հայ"), "Cyrillic and Armenian")
    assert(equal_fold("K", "\u{212A}") && equal_fold("\u{212A}elvin", "kelvin"), "the Kelvin sign")
    assert(equal_fold("\u{1C4}", "\u{1C6}") && equal_fold("\u{1C5}", "\u{1C4}"), "upper, title and lower")
    assert(equal_fold("\u{10400}x", "\u{10428}X"), "Deseret")
    assert(!equal_fold("İ", "i") && !equal_fold("ı", "I") && !equal_fold("é", "e"), "no locale and no accents folded")
    assert(equal_fold("a\xffb", "A\xffB") && !equal_fold("\xff", "\xfe") && !equal_fold("\xff", "\u{FFFD}"), "bytes that are not text match only themselves")
}

@test fn states_its_version() {
    assert(version.len() >= 5 && version[0] >= '1' && version[0] <= '9', f"version {version}")
}
