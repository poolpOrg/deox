// rx: a grep built on the regex package.
//
//   rx PATTERN [FILE...]   print the lines that match, from the files or
//                          standard input; exit 1 when none did
//   rx selftest            run a table of patterns and print each result
import "io"
import "os"
import "regex"

fn grep(re: regex.Regex, lines: inout io.BufReader[os.File], label: string) -> Result[int, Error] {
    mut hits = 0
    while let Some(line) = lines.read_line()? {
        if re.is_match(line) {
            hits += 1
            if label.len() > 0 { print(f"{label}:{line}") } else { print(line) }
        }
    }
    return Ok(hits)
}

fn show(re: regex.Regex, text: string) -> string {
    return match re.find(text) {
        Some(m) => {
            mut sb = strbuf()
            let (s, e) = m.span()
            sb.push(f"[{s},{e}) \"{text[s..e]}\"")
            for g in 1..=re.group_count() {
                match m.group(g) {
                    Some(span) => {
                        let (gs, ge) = span
                        sb.push(f" {g}=\"{text[gs..ge]}\"")
                    }
                    None       => sb.push(f" {g}=-")
                }
            }
            sb.into_string()
        }
        None    => "no match"
    }
}

fn selftest() -> Result[(), Error] {
    mut cases = List[(string, string)]()
    cases.push(("abc", "xxabcxx"))
    cases.push(("a.c", "abc"))
    cases.push(("a*", "aaab"))
    cases.push(("a+b", "caaab"))
    cases.push(("colou?r", "the colour and the color"))
    cases.push(("^abc$", "abc"))
    cases.push(("^abc$", "abcd"))
    cases.push(("(a|b)+c", "xababc"))
    cases.push(("(\\d+)-(\\d+)", "tel 123-4567 ok"))
    cases.push(("[a-c]+", "zzabcabz"))
    cases.push(("[^a-c]+", "abcxyzabc"))
    cases.push(("\\w+@\\w+\\.com", "mail bob@example.com now"))
    cases.push(("(a*)(a*)", "aaa"))
    cases.push(("(a|ab)(c|bcd)(d*)", "abcd"))
    cases.push(("x(y)?z", "xz"))
    cases.push(("x(y)?z", "xyz"))
    cases.push(("\\s+", "no  spaces"))
    cases.push(("a\\.b", "a.b axb"))
    cases.push(("(a+)+b", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaac"))
    cases.push(("", "anything"))
    for c in cases {
        let (pat, text) = c
        match regex.compile(pat) {
            Ok(re) => print(f"{pat} ~ {text}: {show(re, text)}")
            Err(e) => print(f"{pat} ~ {text}: {e.message()}")
        }
    }
    mut bad = List[string]()
    bad.push("(ab")
    bad.push("ab)")
    bad.push("[ab")
    bad.push("*a")
    bad.push("a\\")
    for pat in bad {
        match regex.compile(pat) {
            Ok(_)  => print(f"{pat}: accepted")
            Err(e) => print(f"{pat}: {e.message()}")
        }
    }
    return Ok(())
}

fn main() -> Result[(), Error] {
    let args = os.args()
    if args.len() >= 2 && (args.get(1) or "") == "selftest" {
        selftest()?
        return Ok(())
    }
    if args.len() < 2 {
        eprint("usage: rx PATTERN [FILE...] | rx selftest")
        os.exit(2)
    }
    let re = regex.compile(args.get(1) or "")?
    mut hits = 0
    if args.len() == 2 {
        mut lines = io.buffered(os.stdin())
        hits += grep(re, &lines, "")?
    } else {
        for i in 2..args.len() {
            let name = args.get(i) or ""
            mut lines = io.buffered(os.open(name)?)
            hits += grep(re, &lines, if args.len() > 3 { name.copy() } else { "" })?
        }
    }
    if hits == 0 { os.exit(1) }
    return Ok(())
}
