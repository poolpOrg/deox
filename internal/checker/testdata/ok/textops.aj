// Text: runes and their classes, the string functions, bytes, and the
// regex package, under both backends.
import "regex"
import "strings"

fn main() {
    var it = strings.runes("aé😀!")
    var line = ""
    while let Some(r) = it.next() { line = line + f"{u32(r)} " }
    print(f"{line}| {strings.rune_count("aé😀")} {strings.reverse("abé")} {strings.rune_upper('é')} {strings.is_alpha('Q')} {strings.is_space('\t')}")
    print(f"{strings.trim("xxhixx", "x")} {strings.trim_prefix("pre-body", "pre-")} {strings.lines("a\r\nb\n").len()} {strings.count("banana", "an")} {strings.pad_left("7", 3, "0")} {strings.split_n("a,b,c", ",", 2).len()}")
    let b = strings.to_bytes("ab") + strings.to_bytes("c")
    print(f"{b.len()} {b[2]} {strings.from_bytes(b)} {b < strings.to_bytes("b")}")
    let re = regex.compile("(\\w+)@(\\w+)") or panic("compile")
    let text = "mail bob@example and ann@corp today"
    for m in re.find_all(text) {
        print(f"{m.text(text)}: {m.group_text(text, 1) or "-"} at {m.group_text(text, 2) or "-"}")
    }
    print(f"{re.replace(text, "<x>")} | {re.split(text).len()} | {re.is_match("no mail")}")
    let digits = regex.compile("\\d+") or panic("compile")
    print(digits.replace_with("a1b22", fn(m) => f"<{m.text("a1b22")}>"))
    match regex.compile("[ab") {
        Ok(_)  => print("accepted")
        Err(e) => print(e.message())
    }
}
