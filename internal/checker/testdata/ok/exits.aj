// Early exits from nested blocks drop the temporaries of the statements
// they leave: an if's condition, a while's condition, a match subject,
// the statements of a loop body, and a ? among them.
import "strings"

fn label(n: int) -> string { return f"item-{n}" }

fn pick(xs: List[string], i: size) -> Option[string] {
    return match xs.get(i) {
        Some(s) => Some(s.copy())
        None    => None
    }
}

fn first_long(xs: List[string]) -> string {
    for i in 0..xs.len() {
        if (pick(xs, i) or "").len() > 4 { return (pick(xs, i) or "").copy() }
        if strings.trim_space(label(int(i))) == "item-1" { continue }
        if strings.to_upper(pick(xs, i) or "") == "STOP" { break }
    }
    return "none"
}

fn find(xs: List[string], want: string) -> Option[size] {
    mut i: size = 0
    while (pick(xs, i) or "").len() > 0 {
        if label(int(i)) + "!" == want + "!" { return Some(i) }
        match pick(xs, i) {
            Some(s) => { if s + "?" == want { return Some(i + 100) } }
            None    => { }
        }
        i += 1
    }
    return None
}

fn parse_all(xs: List[string]) -> Option[int] {
    mut sum = 0
    for x in xs {
        if (x + "").len() > 0 {
            let n = strings.parse_int(strings.trim_space(x + " "))?
            sum += n
        }
    }
    return Some(sum)
}

fn main() {
    mut xs = List[string]()
    for w in ["ab", "cd", "stop", "longer", "x"] { xs.push(w.copy()) }
    print(first_long(xs))
    mut ys = List[string]()
    for w in ["ab", "STOP", "longer"] { ys.push(w.copy()) }
    print(first_long(ys))
    print(f"{find(xs, "item-2") or 99} {find(xs, "stop?") or 99} {find(xs, "zzz") or 99}")
    mut ns = List[string]()
    for w in ["1", "2", "", "39"] { ns.push(w.copy()) }
    print(f"{parse_all(ns) or -1}")
    ns.push("x")
    print(f"{parse_all(ns) or -1}")
}
